//go:build windows

package win32

import "unsafe"

// Window placement (owner report on 1.21.130: "after every restart and
// update, it forgets its window size and position"). The window reports its
// normal bounds and whether it is maximized, and opens where it was.

// Placement is a window's normal (restored) frame in physical pixels and
// screen coordinates, and whether it is maximized.
type Placement struct {
	Left, Top, Right, Bottom int32
	Maximized                bool
}

func (p Placement) valid() bool {
	w, h := int64(p.Right)-int64(p.Left), int64(p.Bottom)-int64(p.Top)
	return w > 0 && h > 0 && w <= 65536 && h <= 65536
}

const (
	wmMove            = 0x0003
	wmQueryEndSession = 0x0011
	wmExitSizeMove    = 0x0232
	sizeRestored      = 0
	sizeMaximized     = 2
	swShowMaximized   = 3
)

var pIsZoomed = user32.NewProc("IsZoomed")

// trackPlacement keeps the normal frame while the window is neither
// minimized nor maximized, and whether it is maximized (a minimized window
// keeps the state it had before).
func (w *Window) trackPlacement() {
	if w.hwnd == 0 || w.full.on {
		return
	}
	if r, _, _ := pIsIconic.Call(w.hwnd); r != 0 {
		return
	}
	if r, _, _ := pIsZoomed.Call(w.hwnd); r != 0 {
		w.placement.Maximized = true
		w.followMonitor()
		return
	}
	var wr rect
	getWindowRect(w.hwnd, &wr)
	p := Placement{Left: wr.Left, Top: wr.Top, Right: wr.Right, Bottom: wr.Bottom}
	if p.valid() {
		w.placement = p
		w.placed = true
	}
}

// reportPlacement passes the placement to Options.OnPlacement once the window
// is shown and its normal frame is known.
func (w *Window) reportPlacement() {
	if !w.shown || !w.placed || w.opts.OnPlacement == nil {
		return
	}
	if w.placement == w.reported {
		return
	}
	w.reported = w.placement
	w.opts.OnPlacement(w.placement)
}

var pMonitorFromRect = user32.NewProc("MonitorFromRect")

// monitorWork is the work area of a monitor in screen pixels.
func monitorWork(mon uintptr) (rect, bool) {
	var mi struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if mon == 0 || call(pGetMonitorInfoW, mon, uintptr(unsafe.Pointer(&mi))) == 0 {
		return rect{}, false
	}
	return mi.Work, true
}

// followMonitor moves the kept normal frame to the monitor a maximized
// window is on (Win+Shift+Arrow moves it while maximized), at the same place
// in that monitor's work area, so the next start maximizes there.
// LoadWindowPlacement fits it into that work area again.
func (w *Window) followMonitor() {
	if !w.placed {
		return
	}
	normal := rect{w.placement.Left, w.placement.Top, w.placement.Right, w.placement.Bottom}
	from := call(pMonitorFromRect, uintptr(unsafe.Pointer(&normal)), 2 /* MONITOR_DEFAULTTONEAREST */)
	to := call(pMonitorFromWindow, w.hwnd, 2)
	if from == to {
		return
	}
	a, okA := monitorWork(from)
	b, okB := monitorWork(to)
	if !okA || !okB {
		return
	}
	dx, dy := b.Left-a.Left, b.Top-a.Top
	w.placement.Left += dx
	w.placement.Right += dx
	w.placement.Top += dy
	w.placement.Bottom += dy
}
