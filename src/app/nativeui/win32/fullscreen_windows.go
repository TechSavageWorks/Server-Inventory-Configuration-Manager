//go:build windows

package win32

import "unsafe"

// Full screen for the console window's Full screen button (the page's
// requestFullscreen): the frame is removed and the window covers its
// monitor; the second press puts the frame, size and place back.

var (
	pGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
)

const (
	gwlStyle        = ^uintptr(15) // GWL_STYLE (-16)
	swpFrameChanged = 0x0020
	swMaximize      = 3
)

type fullScreenState struct {
	on        bool
	style     uintptr
	frame     rect
	maximized bool
}

// ToggleFullScreen switches full screen on or off and reports whether it is on.
func (w *Window) ToggleFullScreen() bool {
	if w.hwnd == 0 {
		return false
	}
	fs := &w.full
	if fs.on {
		fs.on = false
		call(pSetWindowLongPtrW, w.hwnd, gwlStyle, fs.style)
		r := fs.frame
		call(pSetWindowPos, w.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpFrameChanged)
		if fs.maximized {
			call(pShowWindow, w.hwnd, swMaximize)
		}
		return false
	}
	var mi struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}
	mi.Size = uint32(unsafe.Sizeof(mi))
	mon := call(pMonitorFromWindow, w.hwnd, 2 /* MONITOR_DEFAULTTONEAREST */)
	if mon == 0 || call(pGetMonitorInfoW, mon, uintptr(unsafe.Pointer(&mi))) == 0 {
		return false
	}
	fs.on = true // from here the saved place stays the one before
	fs.maximized = call(pIsZoomed, w.hwnd) != 0
	if fs.maximized {
		call(pShowWindow, w.hwnd, 9 /* SW_RESTORE */)
	}
	// Read once the window is restored: a saved WS_MAXIMIZE would make Windows
	// take the window for maximized later, and SW_MAXIMIZE do nothing.
	fs.style = call(pGetWindowLongPtrW, w.hwnd, gwlStyle)
	getWindowRect(w.hwnd, &fs.frame)
	call(pSetWindowLongPtrW, w.hwnd, gwlStyle, fs.style&^uintptr(wsOverlappedWindow))
	m := mi.Monitor
	call(pSetWindowPos, w.hwnd, 0, uintptr(m.Left), uintptr(m.Top), uintptr(m.Right-m.Left), uintptr(m.Bottom-m.Top), swpNoZOrder|swpFrameChanged)
	return true
}
