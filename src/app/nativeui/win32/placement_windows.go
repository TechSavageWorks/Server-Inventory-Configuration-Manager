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
	wmSettingChange   = 0x001A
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

// FitPlacement fits a saved placement into the work area of the monitor
// nearest to it, so a window saved on a larger or removed screen opens
// whole on the screen there is now. ok is false when it can't be fitted.
func FitPlacement(p Placement) (Placement, bool) {
	if !p.valid() {
		return p, false
	}
	r := rect{p.Left, p.Top, p.Right, p.Bottom}
	work, ok := monitorWork(call(pMonitorFromRect, uintptr(unsafe.Pointer(&r)), 2 /* MONITOR_DEFAULTTONEAREST */))
	if !ok {
		return p, false
	}
	f := fitRect(r, work)
	return Placement{Left: f.Left, Top: f.Top, Right: f.Right, Bottom: f.Bottom, Maximized: p.Maximized}, true
}

// leastTrack keeps the smallest window size within the work area.
func leastTrack(least point, work rect) point {
	if w := work.Right - work.Left; least.X > w {
		least.X = w
	}
	if h := work.Bottom - work.Top; least.Y > h {
		least.Y = h
	}
	return least
}

// fitRect shrinks r to fit work and moves it inside work.
func fitRect(r, work rect) rect {
	w, h := r.Right-r.Left, r.Bottom-r.Top
	if ww := work.Right - work.Left; w > ww {
		w = ww
	}
	if wh := work.Bottom - work.Top; h > wh {
		h = wh
	}
	x, y := r.Left, r.Top
	if x+w > work.Right {
		x = work.Right - w
	}
	if y+h > work.Bottom {
		y = work.Bottom - h
	}
	if x < work.Left {
		x = work.Left
	}
	if y < work.Top {
		y = work.Top
	}
	return rect{x, y, x + w, y + h}
}

// fitFirstFrame keeps a first window (no saved placement) inside its
// monitor's work area and centers it there, so a 1366x768 default never
// runs off a 1024x768 screen. A window that fills the work area starts
// maximized.
func (w *Window) fitFirstFrame() (maximize bool) {
	var wr rect
	getWindowRect(w.hwnd, &wr)
	work, ok := monitorWork(call(pMonitorFromWindow, w.hwnd, 2))
	if !ok {
		return false
	}
	ww, wh := work.Right-work.Left, work.Bottom-work.Top
	fw, fh := wr.Right-wr.Left, wr.Bottom-wr.Top
	maximize = fw >= ww || fh >= wh
	if fw > ww {
		fw = ww
	}
	if fh > wh {
		fh = wh
	}
	x, y := work.Left+(ww-fw)/2, work.Top+(wh-fh)/2
	call(pSetWindowPos, w.hwnd, 0, uintptr(x), uintptr(y), uintptr(fw), uintptr(fh), swpNoZOrder|swpNoActivate)
	return maximize
}
