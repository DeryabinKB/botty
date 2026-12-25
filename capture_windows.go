package main

// 0.5.0: screenshots (GDI, whole virtual desktop) and reminder pop-ups.

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	gdi32      = windows.NewLazySystemDLL("gdi32.dll")
	mainWindow uintptr
)

func notifyUser(title, text string) {
	user32.NewProc("MessageBeep").Call(0x40)
	// MB_OK | MB_ICONINFORMATION | MB_SETFOREGROUND | MB_TOPMOST
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide(title+" · Железяка"))), 0x40|0x10000|0x40000)
}

type bitmapInfoHeader struct {
	Size                         uint32
	Width, Height                int32
	Planes, BitCount             uint16
	Compression, SizeImage       uint32
	XPelsPerMeter, YPelsPerMeter int32
	ClrUsed, ClrImportant        uint32
}

func captureScreen() ([]byte, error) {
	metric := func(i uintptr) int32 { v, _, _ := user32.NewProc("GetSystemMetrics").Call(i); return int32(v) }
	x, y, w, h := metric(76), metric(77), metric(78), metric(79)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("Не удалось определить размер экрана.")
	}
	screen, _, _ := user32.NewProc("GetDC").Call(0)
	if screen == 0 {
		return nil, fmt.Errorf("Нет доступа к экрану.")
	}
	defer user32.NewProc("ReleaseDC").Call(0, screen)
	mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(screen)
	defer gdi32.NewProc("DeleteDC").Call(mem)
	bmp, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(screen, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, fmt.Errorf("Не хватило памяти для скриншота.")
	}
	defer gdi32.NewProc("DeleteObject").Call(bmp)
	old, _, _ := gdi32.NewProc("SelectObject").Call(mem, bmp)
	ok, _, _ := gdi32.NewProc("BitBlt").Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(x), uintptr(y), 0x00CC0020|0x40000000)
	gdi32.NewProc("SelectObject").Call(mem, old)
	if ok == 0 {
		return nil, fmt.Errorf("Windows не дала снять экран.")
	}
	hdr := bitmapInfoHeader{Width: w, Height: -h, Planes: 1, BitCount: 32}
	hdr.Size = uint32(unsafe.Sizeof(hdr))
	buf := make([]byte, int(w)*int(h)*4)
	lines, _, _ := gdi32.NewProc("GetDIBits").Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&hdr)), 0)
	if lines == 0 {
		return nil, fmt.Errorf("Не удалось прочитать скриншот.")
	}
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for i := 0; i < len(buf); i += 4 { // BGRA -> RGBA
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = buf[i+2], buf[i+1], buf[i], 255
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Hide Железяка so she is not in the picture, capture, then bring the window back.
func captureWithoutWindow() ([]byte, error) {
	visible := uintptr(0)
	if mainWindow != 0 {
		visible, _, _ = user32.NewProc("IsWindowVisible").Call(mainWindow)
		if visible != 0 {
			user32.NewProc("ShowWindow").Call(mainWindow, 0)
			time.Sleep(350 * time.Millisecond) // let the desktop repaint
		}
	}
	png, err := captureScreen()
	if mainWindow != 0 {
		user32.NewProc("PostMessageW").Call(mainWindow, wmShow, 0, 0)
	}
	return png, err
}

func showMainWindow() {
	if mainWindow != 0 {
		user32.NewProc("PostMessageW").Call(mainWindow, wmShow, 0, 0)
	}
}

type browseInfo struct {
	Owner       uintptr
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

// pickFolder shows the standard Windows «choose a folder» dialog.
func pickFolder() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := windows.NewLazySystemDLL("ole32.dll")
	ole.NewProc("CoInitializeEx").Call(0, 2) // COINIT_APARTMENTTHREADED
	defer ole.NewProc("CoUninitialize").Call()
	shell := windows.NewLazySystemDLL("shell32.dll")
	name := make([]uint16, 260)
	bi := browseInfo{Owner: mainWindow, DisplayName: &name[0], Title: wide("Папка, в которой Железяке можно читать и создавать файлы"),
		Flags: 0x1 | 0x40 | 0x10} // RETURNONLYFSDIRS | NEWDIALOGSTYLE | EDITBOX
	pidl, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", fmt.Errorf("Папка не выбрана.")
	}
	defer ole.NewProc("CoTaskMemFree").Call(pidl)
	path := make([]uint16, 32768)
	ok, _, _ := shell.NewProc("SHGetPathFromIDListEx").Call(pidl, uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)), 0)
	if ok == 0 {
		return "", fmt.Errorf("Это не обычная папка на диске.")
	}
	return windows.UTF16ToString(path), nil
}

// readClipboard returns the text on the Windows clipboard (CF_UNICODETEXT).
func readClipboard() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	for i := 0; i < 10; i++ { // another app may hold the clipboard for a moment
		if ok, _, _ := user32.NewProc("OpenClipboard").Call(0); ok != 0 {
			defer user32.NewProc("CloseClipboard").Call()
			h, _, _ := user32.NewProc("GetClipboardData").Call(13)
			if h == 0 {
				return "", fmt.Errorf("В буфере обмена нет текста.")
			}
			p, _, _ := kernel.NewProc("GlobalLock").Call(h)
			if p == 0 {
				return "", fmt.Errorf("Не удалось прочитать буфер обмена.")
			}
			defer kernel.NewProc("GlobalUnlock").Call(h)
			text := windows.UTF16PtrToString((*uint16)(unsafe.Pointer(p)))
			if len([]rune(text)) > 40000 {
				text = string([]rune(text)[:40000])
			}
			return text, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return "", fmt.Errorf("Буфер обмена занят другой программой.")
}
