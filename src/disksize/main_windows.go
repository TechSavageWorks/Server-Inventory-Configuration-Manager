//go:build windows

// Disk-Size-Calculator.exe is a small standalone window that shows the same
// disk size calculator as the application's Tools > Disk size calculator
// (AGENTS rule 225). It reads and writes nothing but its own WebView2 data
// folder, needs no administrator rights and makes no network request; when
// Microsoft Edge WebView2 is missing it opens the same page in the default
// browser instead.
package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

//go:embed calculator.html
var calculatorHTML string

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	shell32          = syscall.NewLazyDLL("shell32.dll")
	pRegisterClassEx = user32.NewProc("RegisterClassExW")
	pCreateWindowEx  = user32.NewProc("CreateWindowExW")
	pDefWindowProc   = user32.NewProc("DefWindowProcW")
	pShowWindow      = user32.NewProc("ShowWindow")
	pGetMessage      = user32.NewProc("GetMessageW")
	pTranslate       = user32.NewProc("TranslateMessage")
	pDispatch        = user32.NewProc("DispatchMessageW")
	pPostQuit        = user32.NewProc("PostQuitMessage")
	pDestroyWindow   = user32.NewProc("DestroyWindow")
	pLoadIcon        = user32.NewProc("LoadIconW")
	pLoadCursor      = user32.NewProc("LoadCursorW")
	pMessageBox      = user32.NewProc("MessageBoxW")
	pSetDPIContext   = user32.NewProc("SetThreadDpiAwarenessContext")
	pGetModuleHandle = kernel32.NewProc("GetModuleHandleW")
	pShellExecute    = shell32.NewProc("ShellExecuteW")
)

const (
	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	wmSize             = 0x0005
	wmClose            = 0x0010
	wmDestroy          = 0x0002
	swShow             = 5
)

type wndClassEx struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	IconSm                             uintptr
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

var view *edge.Chromium

func wndProc(hwnd, m, w, l uintptr) uintptr {
	switch m {
	case wmSize:
		if view != nil {
			view.Resize()
		}
	case wmClose:
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuit.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, m, w, l)
	return r
}

func dataFolder() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "Server Inventory Configuration Manager", "Disk-Size-Calculator")
}

// openInBrowser writes the page into the calculator's own folder and opens it
// with the default browser, for computers without WebView2.
func openInBrowser() {
	dir := dataFolder()
	path := filepath.Join(dir, "Disk-Size-Calculator.html")
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(path, []byte(calculatorHTML), 0o600) != nil {
		text, _ := syscall.UTF16PtrFromString("The calculator could not open. Install Microsoft Edge WebView2, or open the calculator in the application's Tools menu.")
		title, _ := syscall.UTF16PtrFromString("Disk Size Calculator")
		pMessageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
		return
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(path)
	pShellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, swShow)
}

func main() {
	runtime.LockOSThread()
	if pSetDPIContext.Find() == nil {
		pSetDPIContext.Call(^uintptr(3)) // per-monitor aware v2
	}
	instance, _, _ := pGetModuleHandle.Call(0)
	icon, _, _ := pLoadIcon.Call(instance, 1)
	cursor, _, _ := pLoadCursor.Call(0, 32512)
	className, _ := syscall.UTF16PtrFromString("DiskSizeCalculatorWindow")
	title, _ := syscall.UTF16PtrFromString("Disk Size Calculator")
	class := wndClassEx{Size: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(wndProc),
		Instance: instance, Icon: icon, Cursor: cursor, ClassName: className, IconSm: icon}
	pRegisterClassEx.Call(uintptr(unsafe.Pointer(&class)))
	hwnd, _, _ := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, cwUseDefault, cwUseDefault, 860, 680, 0, 0, instance, 0)
	if hwnd == 0 {
		openInBrowser()
		return
	}
	chromium := edge.NewChromium()
	chromium.DataPath = dataFolder()
	chromium.SetErrorCallback(func(error) {})
	if !chromium.Embed(hwnd) {
		pDestroyWindow.Call(hwnd)
		openInBrowser()
		return
	}
	if settings, err := chromium.GetSettings(); err == nil {
		_ = settings.PutAreDevToolsEnabled(false)
		_ = settings.PutIsStatusBarEnabled(false)
	}
	view = chromium
	pShowWindow.Call(hwnd, swShow)
	chromium.Resize()
	chromium.NavigateToString(calculatorHTML)
	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslate.Call(uintptr(unsafe.Pointer(&m)))
		pDispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}
