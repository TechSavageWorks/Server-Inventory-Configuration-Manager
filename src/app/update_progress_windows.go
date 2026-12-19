package main

// The install progress window (owner, 2026-12-19: "make the updater more
// like the one for Network Toolkit"). The update helper is the downloaded
// version itself (rule 9); while it waits for the old copy to close,
// replaces the file and waits for the new window, it shows this small
// native window, as Network Toolkit's updater does, so the person never
// sees the app simply vanish. Plain Win32 (user32 and the common-controls
// progress bar), which Windows Server 2012 has.
//
// Its title deliberately leaves out the app's name: findApplicationWindow
// and isApplicationTitle look for top-level windows by that name, and this
// window must never be taken for the application's own window.

import (
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"unsafe"
)

var (
	updateProgressUser       = syscall.NewLazyDLL("user32.dll")
	updateProgressCreate     = updateProgressUser.NewProc("CreateWindowExW")
	updateProgressDestroy    = updateProgressUser.NewProc("DestroyWindow")
	updateProgressDefault    = updateProgressUser.NewProc("DefWindowProcW")
	updateProgressPost       = updateProgressUser.NewProc("PostMessageW")
	updateProgressText       = updateProgressUser.NewProc("SetWindowTextW")
	updateProgressSend       = updateProgressUser.NewProc("SendMessageW")
	updateProgressRegister   = updateProgressUser.NewProc("RegisterClassExW")
	updateProgressUnregister = updateProgressUser.NewProc("UnregisterClassW")
	updateProgressGetMessage = updateProgressUser.NewProc("GetMessageW")
	updateProgressTranslate  = updateProgressUser.NewProc("TranslateMessage")
	updateProgressDispatch   = updateProgressUser.NewProc("DispatchMessageW")
	updateProgressMetrics    = updateProgressUser.NewProc("GetSystemMetrics")
	updateProgressQuit       = updateProgressUser.NewProc("PostQuitMessage")
	updateProgressShow       = updateProgressUser.NewProc("ShowWindow")
	updateProgressPaint      = updateProgressUser.NewProc("UpdateWindow")
	updateProgressProcedure  = syscall.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
		if msg == 0x10 { // WM_CLOSE: replacing the file is not cancelled by closing a window.
			return 0
		}
		if msg == 2 { // WM_DESTROY
			updateProgressQuit.Call(0)
			return 0
		}
		result, _, _ := updateProgressDefault.Call(hwnd, msg, wparam, lparam)
		return result
	})
)

const (
	updateProgressSetText = 0x8001 // WM_APP+1: show the latest text
	updateProgressEnd     = 0x8002 // WM_APP+2: close the window
)

// updateProgressWindow is what the helper tells about its steps.
type updateProgressWindow interface {
	Set(text string)
	Close()
}

// silentUpdateProgress is used when no window can be made; the install
// goes on exactly the same.
type silentUpdateProgress struct{}

func (silentUpdateProgress) Set(string) {}
func (silentUpdateProgress) Close()     {}

type updateProgressClass struct {
	size, style                        uint32
	procedure                          uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}

type updateProgressMessage struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	point          struct{ x, y int32 }
	private        uint32
}

type nativeUpdateProgress struct {
	mu     sync.Mutex
	hwnd   uintptr
	text   string
	closed bool
	done   chan struct{}
}

func (p *nativeUpdateProgress) Set(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.text = text
		updateProgressPost.Call(p.hwnd, updateProgressSetText, 0, 0)
	}
}

func (p *nativeUpdateProgress) Close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		updateProgressPost.Call(p.hwnd, updateProgressEnd, 0, 0)
	}
	p.mu.Unlock()
	<-p.done
}

// updateProgressTitle is the window's title. It names the version, not the
// app (see the note at the top of this file).
func updateProgressTitle(version string) string {
	return "Installing update " + version
}

// startUpdateProgressWindow shows the progress window on its own thread and
// returns once it is on screen (or a silent stand-in when it can't be made).
func startUpdateProgressWindow(version string) updateProgressWindow {
	ready := make(chan updateProgressWindow, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		wide := func(text string) *uint16 { value, _ := syscall.UTF16PtrFromString(text); return value }
		instance, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		className := wide("SIMMUpdateProgress-" + strconv.Itoa(syscall.Getpid()))
		class := updateProgressClass{procedure: updateProgressProcedure, instance: instance, background: 16, name: className}
		class.size = uint32(unsafe.Sizeof(class))
		// The app's own icon (resource 1, linked by build_resources.py).
		class.icon, _, _ = updateProgressUser.NewProc("LoadIconW").Call(instance, 1)
		class.smallIcon = class.icon
		atom, _, _ := updateProgressRegister.Call(uintptr(unsafe.Pointer(&class)))
		if atom == 0 {
			ready <- silentUpdateProgress{}
			return
		}
		defer updateProgressUnregister.Call(uintptr(unsafe.Pointer(className)), instance)
		controls := struct{ size, classes uint32 }{8, 0x20} // ICC_PROGRESS_CLASS
		if ok, _, _ := syscall.NewLazyDLL("comctl32.dll").NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&controls))); ok == 0 {
			ready <- silentUpdateProgress{}
			return
		}
		screenWidth, _, _ := updateProgressMetrics.Call(0)
		screenHeight, _, _ := updateProgressMetrics.Call(1)
		width, height := uintptr(500), uintptr(176)
		x, y := uintptr(0), uintptr(0)
		if screenWidth > width {
			x = (screenWidth - width) / 2
		}
		if screenHeight > height {
			y = (screenHeight - height) / 2
		}
		// WS_EX_DLGMODALFRAME; WS_POPUP|WS_CAPTION (no close box).
		hwnd, _, _ := updateProgressCreate.Call(0x1, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(wide(updateProgressTitle(version)))), 0x80c00000, x, y, width, height, 0, 0, instance, 0)
		if hwnd == 0 {
			ready <- silentUpdateProgress{}
			return
		}
		child := func(class, text string, style, x, y, w, h uintptr) uintptr {
			c, _, _ := updateProgressCreate.Call(0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(text))), 0x50000000|style, x, y, w, h, hwnd, 0, instance, 0)
			return c
		}
		label := child("STATIC", "Waiting for the app to close...", 0, 20, 18, 450, 36)
		bar := child("msctls_progress32", "Installation progress", 8, 20, 60, 450, 14) // PBS_MARQUEE
		hint := child("STATIC", "Server Inventory and Migration Manager opens again by itself. Your settings, jobs and saved sign-ins are kept.", 0, 20, 86, 450, 40)
		if label == 0 || bar == 0 || hint == 0 {
			updateProgressDestroy.Call(hwnd)
			ready <- silentUpdateProgress{}
			return
		}
		font, _, _ := syscall.NewLazyDLL("gdi32.dll").NewProc("GetStockObject").Call(17) // DEFAULT_GUI_FONT
		updateProgressSend.Call(label, 0x30, font, 1)                                    // WM_SETFONT
		updateProgressSend.Call(hint, 0x30, font, 1)
		updateProgressSend.Call(bar, 0x040a, 1, 30) // PBM_SETMARQUEE
		updateProgressShow.Call(hwnd, 10)           // SW_SHOWDEFAULT consumes an inherited SW_HIDE
		updateProgressShow.Call(hwnd, 5)            // SW_SHOW
		updateProgressPaint.Call(hwnd)
		progress := &nativeUpdateProgress{hwnd: hwnd, done: make(chan struct{})}
		ready <- progress
		defer close(progress.done)
		var msg updateProgressMessage
		for {
			result, _, _ := updateProgressGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(result) <= 0 {
				break
			}
			if msg.hwnd == hwnd && msg.message == updateProgressEnd {
				updateProgressDestroy.Call(hwnd)
				continue // WM_DESTROY posts the quit message that ends the loop
			}
			if msg.hwnd == hwnd && msg.message == updateProgressSetText {
				progress.mu.Lock()
				text := progress.text
				progress.mu.Unlock()
				updateProgressText.Call(label, uintptr(unsafe.Pointer(wide(text))))
				continue
			}
			updateProgressTranslate.Call(uintptr(unsafe.Pointer(&msg)))
			updateProgressDispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
		progress.mu.Lock()
		progress.closed = true
		progress.mu.Unlock()
	}()
	return <-ready
}
