package main

import (
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	windowTitle = "Железяка " + appVersion
	wmClose     = 0x10
	wmSize      = 5
	wmHotkey    = 0x312
	wmTray      = 0x8001
	wmShow      = 0x8002
	wmLeftUp    = 0x202
	wmRightUp   = 0x205
)

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	controlsDLL = windows.NewLazySystemDLL("comctl32.dll")
	notifyIcon  = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
)

// NOTIFYICONDATAW for the legacy mouse callback layout on Windows 10.
type iconData struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	Title               [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}

func wide(text string) *uint16 {
	ptr, _ := windows.UTF16PtrFromString(text)
	return ptr
}

func showError(err error) {
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(err.Error()))), uintptr(unsafe.Pointer(wide(windowTitle))), 0x10)
}

func activateExisting() error {
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(wide("webview"))), uintptr(unsafe.Pointer(wide(windowTitle))))
	if hwnd == 0 {
		return fmt.Errorf("Железяка уже запускается. Открой окно через значок в трее.")
	}
	user32.NewProc("PostMessageW").Call(hwnd, wmShow, 0, 0)
	return nil
}

func botIcon() uintptr {
	// Two eyes on the same green speech bubble as the chat logo.
	var pixels [32 * 32]uint32
	var mask [32 * 4]byte
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			dx, dy := max(0, abs(x-16)-9), max(0, abs(y-15)-6)
			if dx*dx+dy*dy > 36 && !(x >= 2 && x <= 12 && y >= 19 && y <= 31-x/2) {
				mask[(31-y)*4+x/8] |= 0x80 >> (x % 8)
				continue
			}
			color := uint32(0xffc0f68b)
			if y >= 10 && y <= 19 && (x >= 10 && x <= 13 || x >= 19 && x <= 22) { // symmetric around x=16
				color = 0xff162019
			}
			pixels[(31-y)*32+x] = color
		}
	}
	icon, _, _ := user32.NewProc("CreateIcon").Call(0, 32, 32, 1, 32, uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&pixels[0])))
	if icon == 0 {
		icon, _, _ = user32.NewProc("LoadIconW").Call(0, 32512)
	}
	return icon
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func trayMenu(hwnd uintptr) {
	menu, _, _ := user32.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer user32.NewProc("DestroyMenu").Call(menu)
	for index, label := range []string{"Открыть Железяку", "Выход"} {
		user32.NewProc("AppendMenuW").Call(menu, 0, uintptr(index+1), uintptr(unsafe.Pointer(wide(label))))
	}
	var pt struct{ X, Y int32 }
	user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
	user32.NewProc("SetForegroundWindow").Call(hwnd)
	item, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	switch item {
	case 1:
		user32.NewProc("PostMessageW").Call(hwnd, wmShow, 0, 0)
	case 2:
		user32.NewProc("DestroyWindow").Call(hwnd)
	}
}

func installTray(view webview.WebView) (func(), error) {
	hwnd := uintptr(view.Window())
	data := iconData{Window: hwnd, ID: 1, Flags: 7, Callback: wmTray, Icon: botIcon()}
	data.Size = uint32(unsafe.Sizeof(data))
	for _, size := range []uintptr{0, 1} {
		user32.NewProc("SendMessageW").Call(hwnd, 0x80, size, data.Icon)
	}
	taskbarCreated, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	addIcon := func() bool {
		ok, _, _ := notifyIcon.Call(0, uintptr(unsafe.Pointer(&data)))
		return ok != 0
	}
	inTray := false
	show := func() {
		user32.NewProc("ShowWindow").Call(hwnd, 5)
		minimized, _, _ := user32.NewProc("IsIconic").Call(hwnd)
		if minimized != 0 {
			user32.NewProc("ShowWindow").Call(hwnd, 9)
		}
		user32.NewProc("SetForegroundWindow").Call(hwnd)
		view.Dispatch(func() {
			view.Eval("if(!document.querySelector('dialog[open]')) document.getElementById('input')?.focus()")
		})
	}
	defProc := controlsDLL.NewProc("DefSubclassProc")
	callback := windows.NewCallback(func(h, msg, wp, lp, id, ref uintptr) uintptr {
		switch {
		case msg == wmHotkey && wp == 2: // Ctrl+Alt+S: screenshot into the chat
			go func() {
				png, err := captureWithoutWindow()
				if err != nil {
					showError(err)
					return
				}
				storeShot(png)
				view.Dispatch(func() { view.Eval("window.onScreenshot&&window.onScreenshot()") })
			}()
			return 0
		case msg == wmHotkey && wp == 4: // Ctrl+Alt+C: clipboard into the chat with quick actions
			show()
			view.Dispatch(func() { view.Eval("window.onClipboard&&window.onClipboard()") })
			return 0
		case msg == wmHotkey && wp == 3: // Ctrl+Alt+V: talk
			show()
			view.Dispatch(func() { view.Eval("window.startVoice&&window.startVoice()") })
			return 0
		case msg == wmShow || msg == wmHotkey || (msg == wmTray && lp == wmLeftUp):
			show()
			return 0
		case msg == wmTray && lp == wmRightUp:
			trayMenu(h)
			return 0
		case inTray && (msg == wmClose || (msg == wmSize && wp == 1)):
			user32.NewProc("ShowWindow").Call(h, 0)
			return 0
		case taskbarCreated != 0 && msg == taskbarCreated:
			inTray = addIcon()
			if !inTray {
				show()
			}
		}
		result, _, _ := defProc.Call(h, msg, wp, lp)
		return result
	})
	ok, _, err := controlsDLL.NewProc("SetWindowSubclass").Call(hwnd, callback, 1, 0)
	if ok == 0 {
		return nil, fmt.Errorf("Не удалось подключить трей: %w", err)
	}
	// MOD_CONTROL | MOD_ALT | MOD_NOREPEAT
	registered, _, _ := user32.NewProc("RegisterHotKey").Call(hwnd, 1, 0x4003, 'B')
	shotKey, _, _ := user32.NewProc("RegisterHotKey").Call(hwnd, 2, 0x4003, 'S')
	voiceKey, _, _ := user32.NewProc("RegisterHotKey").Call(hwnd, 3, 0x4003, 'V')
	user32.NewProc("RegisterHotKey").Call(hwnd, 4, 0x4003, 'C')
	mainWindow = hwnd
	hotkeysTaken = shotKey == 0 || voiceKey == 0
	hint := "Железяка"
	if registered != 0 {
		hint += " · Ctrl+Alt+B"
	}
	copy(data.Tip[:], windows.StringToUTF16(hint))
	inTray = addIcon()
	if !inTray {
		return nil, fmt.Errorf("Не удалось создать значок в трее. Перезапусти Железяку.")
	}
	if registered == 0 {
		showError(fmt.Errorf("Ctrl+Alt+B уже занято. Открывай Железяку через значок в трее."))
	}
	return func() {
		notifyIcon.Call(2, uintptr(unsafe.Pointer(&data)))
		for id := uintptr(1); id <= 4; id++ {
			user32.NewProc("UnregisterHotKey").Call(hwnd, id)
		}
		user32.NewProc("DestroyIcon").Call(data.Icon)
	}, nil
}

// Ctrl+Alt+S / Ctrl+Alt+V can be taken by other programs; the buttons still work.
var hotkeysTaken bool

func configureGit(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func runDesktop(dir string, server *http.Server, ln net.Listener) error {
	if version, err := webviewloader.GetInstalledVersion(); err != nil || version == "" {
		message := "Для окна Железяки нужен Microsoft Edge WebView2 Runtime. Открыть страницу Microsoft? Скачай Evergreen Bootstrapper, установи и снова запусти Железяку."
		answer, _, _ := user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(message))), uintptr(unsafe.Pointer(wide(windowTitle))), 0x24)
		if answer == 6 {
			rc, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide("https://developer.microsoft.com/microsoft-edge/webview2/#download"))), 0, 0, 1)
			if rc <= 32 {
				return fmt.Errorf("Открой сайт Microsoft Edge и скачай WebView2 Evergreen Runtime.")
			}
		}
		return nil
	}
	dpi := perMonitorDPI()
	scale := func(n uint) uint { return n * dpi / 96 }
	width, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	height, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	view := webview.NewWithOptions(webview.WebViewOptions{
		DataPath: filepath.Join(dir, "WebView2"), AutoFocus: true,
		WindowOptions: webview.WindowOptions{Title: windowTitle, IconId: 1, Width: min(scale(1100), uint(width)*9/10), Height: min(scale(790), uint(height)*9/10), Center: true},
	})
	if view == nil {
		return fmt.Errorf("Не удалось создать окно WebView2. Обнови Microsoft Edge WebView2 Runtime.")
	}
	view.SetSize(int(scale(540)), int(scale(430)), webview.HintMin)
	followDPI(uintptr(view.Window()))
	cleanup, err := installTray(view)
	if err != nil {
		return err
	}
	defer cleanup()
	exitAfterUpdate = func() { view.Dispatch(view.Terminate) }
	go func() {
		if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
			showError(err)
			view.Dispatch(view.Terminate)
		}
	}()
	view.Navigate("http://" + address + "/")
	view.Run()
	return nil
}

// Per-monitor DPI (0.14.1): with the old system-wide awareness Windows stretched the window as a bitmap on a monitor
// with another scale, and the text got blurry. Per-monitor v2 lets WebView2 render sharply at every scale.
// Returns the primary monitor's DPI for the initial window size (96 = 100 %).
func perMonitorDPI() uint {
	const perMonitorV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		if ok, _, _ := p.Call(perMonitorV2); ok == 0 {
			// Windows 10 before 1703, or awareness already set: fall back step by step.
			if s := windows.NewLazySystemDLL("shcore.dll").NewProc("SetProcessDpiAwareness"); s.Find() == nil {
				s.Call(2) // PROCESS_PER_MONITOR_DPI_AWARE
			}
		}
	} else if s := windows.NewLazySystemDLL("shcore.dll").NewProc("SetProcessDpiAwareness"); s.Find() == nil {
		s.Call(2)
	} else {
		user32.NewProc("SetProcessDPIAware").Call()
	}
	if p := user32.NewProc("GetDpiForSystem"); p.Find() == nil {
		if d, _, _ := p.Call(); d >= 96 && d <= 480 {
			return uint(d)
		}
	}
	return 96
}

var dpiSubclass = windows.NewCallback(func(hwnd, msg, wp, lp, id, data uintptr) uintptr {
	const wmDPIChanged = 0x02E0
	if msg == wmDPIChanged && lp != 0 {
		// Windows suggests a rectangle that keeps the window's size in the new scale.
		r := (*struct{ Left, Top, Right, Bottom int32 })(unsafe.Pointer(lp))
		user32.NewProc("SetWindowPos").Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x0004|0x0010) // SWP_NOZORDER|SWP_NOACTIVATE
		return 0
	}
	ret, _, _ := windows.NewLazySystemDLL("comctl32.dll").NewProc("DefSubclassProc").Call(hwnd, msg, wp, lp)
	return ret
})

// followDPI resizes the window when it moves to a monitor with another scale.
func followDPI(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if p := windows.NewLazySystemDLL("comctl32.dll").NewProc("SetWindowSubclass"); p.Find() == nil {
		p.Call(hwnd, dpiSubclass, 1, 0)
	}
}
