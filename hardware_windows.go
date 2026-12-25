package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/cpu"
	"golang.org/x/sys/windows"
)

// DXGI_ADAPTER_DESC1 uses SIZE_T. Win32_VideoController.AdapterRAM is only 32 bits.
type adapterDesc struct {
	Name                                [128]uint16
	Vendor, Device, Subsystem, Revision uint32
	Dedicated, System, Shared           uintptr
	Luid                                [2]uint32
	Flags                               uint32
}

func graphicsCards() []card {
	create := windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	if create.Find() != nil {
		return nil
	}
	iid := windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	var factory **[14]uintptr
	if hr, _, _ := create.Call(uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&factory))); hr != 0 || factory == nil {
		return nil
	}
	defer syscall.SyscallN((*factory)[2], uintptr(unsafe.Pointer(factory)))
	var cards []card
	for i := uintptr(0); i < 32; i++ {
		var adapter **[11]uintptr
		// IDXGIFactory1::EnumAdapters1, IDXGIAdapter1::GetDesc1, IUnknown::Release.
		if hr, _, _ := syscall.SyscallN((*factory)[12], uintptr(unsafe.Pointer(factory)), i, uintptr(unsafe.Pointer(&adapter))); hr != 0 || adapter == nil {
			break
		}
		var d adapterDesc
		hr, _, _ := syscall.SyscallN((*adapter)[10], uintptr(unsafe.Pointer(adapter)), uintptr(unsafe.Pointer(&d)))
		syscall.SyscallN((*adapter)[2], uintptr(unsafe.Pointer(adapter)))
		if hr == 0 && d.Flags&2 == 0 {
			cards = append(cards, card{windows.UTF16ToString(d.Name[:]), uint64(d.Dedicated), d.Vendor})
		}
	}
	return cards
}

func diskFree(dir string) *uint64 {
	if !filepath.IsAbs(dir) || filepath.VolumeName(dir) == "" || len(filepath.VolumeName(dir)) != 2 {
		return nil
	}
	for {
		var n uint64
		if windows.GetDiskFreeSpaceEx(wide(dir), &n, nil, nil) == nil {
			return &n
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
		dir = filepath.Dir(dir)
	}
}
func inspectMachine(s *machine) {
	s.Cards = graphicsCards()
	s.Build = windows.RtlGetVersion().BuildNumber
	s.AVX2 = cpu.X86.HasAVX2
	if p, e := exec.LookPath("winget.exe"); e == nil && filepath.IsAbs(p) {
		s.Winget = true
	} else if local := os.Getenv("LOCALAPPDATA"); local != "" {
		_, e := os.Stat(filepath.Join(local, "Microsoft", "WindowsApps", "winget.exe"))
		s.Winget = e == nil
	}
	var m struct {
		Size, Load                                                       uint32
		Total, Available, Page, FreePage, Virtual, FreeVirtual, Extended uint64
	}
	m.Size = uint32(unsafe.Sizeof(m))
	if ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m))); ok != 0 {
		s.RAM = m.Total
		s.Free = m.Available
	}
	dir := os.Getenv("OLLAMA_MODELS")
	if dir == "" {
		if home, e := os.UserHomeDir(); e == nil {
			dir = filepath.Join(home, ".ollama", "models")
		}
	}
	s.ModelSpace = diskFree(dir)
	s.SetupSpace = diskFree(appDir)
	for _, p := range ollamaPaths() {
		if fi, e := os.Stat(p); e == nil && fi.Mode().IsRegular() {
			s.Installed = true
			break
		}
	}
}
