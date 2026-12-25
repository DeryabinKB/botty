package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func pcStatus() (string, error) {
	var mem struct {
		Size, Load                                                       uint32
		Total, Available, Page, FreePage, Virtual, FreeVirtual, Extended uint64
	}
	mem.Size = uint32(unsafe.Sizeof(mem))
	lines := []string{}
	add := func(label string, free, total uint64) {
		if total > 0 {
			lines = append(lines, fmt.Sprintf("%s — свободно %.1f из %.1f ГиБ", label, float64(free)/(1<<30), float64(total)/(1<<30)))
		}
	}
	if ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&mem))); ok != 0 {
		add("Оперативная память", mem.Available, mem.Total)
	}
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		drive := string(rune('A'+i)) + ":"
		root := wide(drive + "\\")
		if windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var free, total, all uint64
		if windows.GetDiskFreeSpaceEx(root, &free, &total, &all) == nil {
			add("Диск "+drive, free, total)
		}
	}
	if len(lines) == 0 {
		return "", errors.New("Windows не сообщила объём памяти и дисков.")
	}
	return strings.Join(lines, "\n"), nil
}

var (
	pcTitle      = user32.NewProc("GetWindowTextW")
	pcIconic     = user32.NewProc("IsIconic")
	pcShow       = user32.NewProc("ShowWindowAsync")
	pcFocus      = user32.NewProc("SetForegroundWindow")
	pcForeground = user32.NewProc("GetForegroundWindow")
)

func describeWindow(h uintptr) (pcWindow, bool) {
	var pid uint32
	hwnd := windows.HWND(h)
	if !windows.IsWindowVisible(hwnd) {
		return pcWindow{}, false
	}
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 || pid == uint32(os.Getpid()) {
		return pcWindow{}, false
	}
	var class [128]uint16
	windows.GetClassName(hwnd, &class[0], int32(len(class)))
	switch windows.UTF16ToString(class[:]) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return pcWindow{}, false
	}
	var buf [512]uint16
	n, _, _ := pcTitle.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return pcWindow{}, false
	}
	title := strings.TrimSpace(windows.UTF16ToString(buf[:]))
	if title == "" {
		return pcWindow{}, false
	}
	minimized, _, _ := pcIconic.Call(h)
	return pcWindow{ID: windowID(h, pid, title), Title: title, Minimized: minimized != 0, handle: h}, true
}

// EnumWindows invokes this callback synchronously. Allocate its thunk once.
var collectWindow = windows.NewCallback(func(h uintptr, data unsafe.Pointer) uintptr {
	list := (*[]pcWindow)(data)
	if item, ok := describeWindow(h); ok && len(*list) < 128 {
		*list = append(*list, item)
	}
	return 1
})

func pcWindows() ([]pcWindow, error) {
	list := []pcWindow{}
	if err := windows.EnumWindows(collectWindow, unsafe.Pointer(&list)); err != nil {
		return nil, errors.New("Не удалось прочитать список окон.")
	}
	return list, nil
}

func pcChange(item pcWindow, op string) error {
	h := item.handle
	now, ok := describeWindow(h)
	if !ok || now.ID != item.ID {
		return errors.New("Окно изменилось. Выбери его заново.")
	}
	if op == "minimize" {
		if now.Minimized {
			return nil
		}
		pcShow.Call(h, 6) // SW_MINIMIZE
	} else if op == "focus" {
		if now.Minimized {
			pcShow.Call(h, 9)
		} // SW_RESTORE
		pcFocus.Call(h)
	} else {
		return errors.New("Недоступная операция.")
	}
	for i := 0; i < 20; i++ {
		minimized, _, _ := pcIconic.Call(h)
		front, _, _ := pcForeground.Call()
		if (op == "focus" && front == h && minimized == 0) || (op == "minimize" && minimized != 0) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("Windows не подтвердила переключение или сворачивание. Проверь окно на панели задач.")
}
