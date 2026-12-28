//go:build windows

package win32

import (
	"errors"
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

// Options configure a window.
type Options struct {
	Title string
	// Width and Height are the first client size in DIPs.
	Width, Height float64
	// MinWidth and MinHeight are the smallest client size in DIPs (main 960×600).
	MinWidth, MinHeight float64
	// Dark gives the title bar the dark look (Windows 10 2004 and later honour it).
	Dark bool
	// IconResource names the program's icon group (1-based ordinal), 0 for none.
	IconResource int
	// OnClose decides whether a close request closes the window.
	OnClose func() bool
	// OnFocus runs on the UI thread when the window gains keyboard focus.
	OnFocus func()
	// Ready runs on the UI thread once the window exists.
	Ready func(w *Window)
	// Placement, when valid, is where the window opens (a placement it
	// reported before, already fitted to a monitor); Width and Height are
	// used otherwise.
	Placement Placement
	// OnPlacement receives the window's placement when the user finishes
	// moving or resizing it, maximizes or restores it, when Windows ends the
	// session and when the window closes (only when it changed).
	OnPlacement func(Placement)
	// OnSettingChange runs on the UI thread when a Windows setting changes
	// (light or dark apps among them).
	OnSettingChange func()
	// OnFault, when set, hears of a fault in the interface's own code (its
	// value and stack) once the window has painted, and the window stays
	// open: copies and cutovers run in the same process, so a fault in a
	// screen must not end them. A fault before the first paint still ends
	// the program, so an update that can't open is rolled back.
	OnFault func(fault any, stack []byte)
}

// Window is one top-level window that hosts a nativeui.UI. All methods except
// Post must be called on the window's thread.
type Window struct {
	hwnd           uintptr
	dropTarget     *oleFileTarget
	dropApartment  bool
	dropRegistered bool
	acc            accState
	trace          *tracer // nil unless TraceEnv is set
	UI             *nativeui.UI
	opts           Options
	// painted is set once the window has shown its first picture.
	// changed is set by any repaint but an animation's next frame.
	changed bool
	painted bool
	scale   float64
	// dpiScale is the monitor's DIP-to-pixel factor; scale is dpiScale times
	// zoom, the user's Interface size (1 = full size).
	dpiScale float64
	zoom     float64
	paint    *canvas
	full     fullScreenState
	measure  *canvas
	back     struct {
		dc, bmp, old uintptr
		bits         unsafe.Pointer
		w, h         int32
	}
	timers    map[uintptr]timer
	asked     bool      // the interface, not Windows, wants a repaint
	heldSince time.Time // posted work waits for an opening animation
	nextTimer uintptr
	cursor    nativeui.Cursor
	pic       cursorPic
	tracking  bool
	buttons   int
	lastClick struct {
		at     time.Time
		pos    nativeui.Point
		button int
		count  int
	}
	highSurrogate uint16
	// placement is the last normal frame and maximized state (placed once
	// the frame is known); reported is what OnPlacement last received.
	placement, reported Placement
	placed, shown       bool
	mu                  sync.Mutex
	posted              []func()
}

// ClassName is the class of every window this package opens.
const ClassName = "ServerInventoryMigrationManagerNativeWindow"

var (
	windowsMu  sync.Mutex
	windowsBy  = map[uintptr]*Window{}
	creating   *Window
	classOnce  sync.Once
	classErr   error
	gdipOnce   sync.Once
	gdipErr    error
	className  = u16(ClassName)
	wndProcPtr = syscall.NewCallback(wndProc)
)

func startGDIPlus() error {
	gdipOnce.Do(func() {
		var token uintptr
		in := gdiplusStartupInput{Version: 1}
		if r := call(pGdiplusStartup, uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&in)), 0); r != 0 {
			gdipErr = errors.New("GDI+ could not start")
		}
	})
	return gdipErr
}

func register() error {
	classOnce.Do(func() {
		inst := call(pGetModuleHandleW, 0)
		wc := wndClassEx{
			Size:      uint32(unsafe.Sizeof(wndClassEx{})),
			Style:     csHRedraw | csVRedraw,
			WndProc:   wndProcPtr,
			Instance:  inst,
			Cursor:    call(pLoadCursorW, 0, idcArrow),
			ClassName: className,
		}
		if call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc))) == 0 {
			classErr = errors.New("the window class could not be registered")
		}
	})
	return classErr
}

// EnableDPIAwareness makes the process DPI aware as far as this Windows
// allows: per-monitor v2 on Windows 10 / Server 2016 and later, per-monitor
// (v1, shcore) on Server 2012 R2, and system DPI on Server 2012. The
// program's manifest normally does this already.
func EnableDPIAwareness() {
	switch {
	case pSetProcessDpiAwareCtx.Find() == nil:
		call(pSetProcessDpiAwareCtx, ^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	case pSetProcessDpiAwareness.Find() == nil:
		call(pSetProcessDpiAwareness, 2) // PROCESS_PER_MONITOR_DPI_AWARE
	case pSetProcessDPIAware.Find() == nil:
		call(pSetProcessDPIAware)
	}
}

// Run creates the window and runs its message loop until it is destroyed.
// root is the interface; theme its first theme. It locks the OS thread.
func Run(opts Options, theme nativeui.Theme, root nativeui.Widget) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := startGDIPlus(); err != nil {
		return err
	}
	if err := register(); err != nil {
		return err
	}
	w := &Window{opts: opts, scale: 1, dpiScale: 1, zoom: 1, timers: map[uintptr]timer{}, nextTimer: 1, trace: newTracer(os.Getenv(TraceEnv))}
	w.paint = newCanvas(1)
	w.measure = newCanvas(1)
	w.measure.dc = call(pCreateCompatibleDC, 0)
	w.UI = nativeui.NewUI(theme, w, root)
	inst := call(pGetModuleHandleW, 0)
	windowsMu.Lock()
	creating = w
	windowsMu.Unlock()
	x, y, cw, ch := uintptr(cwUseDefault), uintptr(cwUseDefault), uintptr(cwUseDefault), uintptr(cwUseDefault)
	restored := opts.Placement.valid()
	if restored {
		p := opts.Placement
		x, y, cw, ch = uintptr(p.Left), uintptr(p.Top), uintptr(p.Right-p.Left), uintptr(p.Bottom-p.Top)
	}
	hwnd := call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(u16(opts.Title))),
		wsOverlappedWindow|wsClipChildren, x, y, cw, ch, 0, 0, inst, 0)
	windowsMu.Lock()
	creating = nil
	windowsMu.Unlock()
	if hwnd == 0 {
		return errors.New("the window could not be created")
	}
	if w.enableOLEDrop() {
		defer func() {
			w.revokeOLEDrop()
			if w.dropApartment {
				call(pDropOleUninit)
			}
			runtime.KeepAlive(w.dropTarget)
		}()
	} else {
		call(pDragAcceptFiles, hwnd, 1)
	}
	w.setDPI(w.dpi())
	fitMax := false
	if !restored && opts.Width > 0 && opts.Height > 0 {
		w.sizeClient(opts.Width, opts.Height)
		fitMax = w.fitFirstFrame()
	}
	if opts.IconResource > 0 {
		for _, big := range []uintptr{1, 0} {
			sz := uintptr(32)
			if big == 0 {
				sz = 16
			}
			if ic := call(pLoadImageW, inst, uintptr(opts.IconResource), 1 /* IMAGE_ICON */, sz, sz, 0); ic != 0 {
				call(pPostMessageW, hwnd, 0x0080 /* WM_SETICON */, big, ic)
			}
		}
	}
	w.SetDark(opts.Dark)
	// The normal frame is known before a maximized start, so Restore
	// returns to it.
	w.trackPlacement()
	show := uintptr(swShowNormal)
	if (restored && opts.Placement.Maximized) || fitMax {
		show = swShowMaximized
	}
	call(pShowWindow, hwnd, show)
	call(pUpdateWindow, hwnd)
	w.trackPlacement()
	w.shown = true
	w.reported = w.placement
	if opts.Ready != nil {
		opts.Ready(w)
	}
	var m msg
	for {
		// GetMessage and DispatchMessage can reenter Go through WndProc.
		// Keep MSG's address pinned in the syscall argument expression.
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func (w *Window) dpi() uint32 {
	if pGetDpiForWindow.Find() == nil { // Windows 10 / Server 2016 and later
		if d := uint32(call(pGetDpiForWindow, w.hwnd)); d > 0 {
			return d
		}
	}
	if pGetDpiForMonitor.Find() == nil { // Server 2012 R2
		const monitorDefaultToNearest = 2
		if mon := call(pMonitorFromWindow, w.hwnd, monitorDefaultToNearest); mon != 0 {
			var x, y uint32
			if r, _, _ := pGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); r == 0 && x > 0 {
				return x
			}
		}
	}
	return systemDPI() // Server 2012
}

// systemDPI is the screen's logical DPI (GetDeviceCaps LOGPIXELSX), which
// every Windows version has.
func systemDPI() uint32 {
	const logPixelsX = 88
	dc := call(pGetDC, 0)
	if dc == 0 {
		return 96
	}
	defer call(pReleaseDC, 0, dc)
	if d := uint32(call(pGetDeviceCaps, dc, logPixelsX)); d > 0 {
		return d
	}
	return 96
}

func (w *Window) setDPI(dpi uint32) {
	w.dpiScale = float64(dpi) / 96
	w.applyScale()
}

func (w *Window) applyScale() {
	w.scale = w.dpiScale * w.zoom
	w.paint.setScale(w.scale)
	w.measure.setScale(w.scale)
	w.UI.Zoom = w.zoom
}

// Scale is the current DIP-to-pixel factor.
func (w *Window) Scale() float64 { return w.scale }

// Zoom is the Interface size in use (1 = full size).
func (w *Window) Zoom() float64 { return w.zoom }

// SetZoom draws the whole interface at zoom times its size (Interface size,
// owner request after v1.21.91): the layout sees a window 1/zoom times larger,
// as a browser's zoom does, so a small display leaves more room for content.
// The window keeps its size on screen.
func (w *Window) SetZoom(zoom float64) {
	if !(zoom >= 0.25 && zoom <= 4) || math.Abs(zoom-w.zoom) < 0.001 {
		return
	}
	w.zoom = zoom
	w.applyScale()
	var cr rect
	call(pGetClientRect, w.hwnd, uintptr(unsafe.Pointer(&cr)))
	w.UI.Resize(nativeui.Size{W: float64(cr.Right-cr.Left) / w.scale, H: float64(cr.Bottom-cr.Top) / w.scale})
	w.Invalidate()
}

var (
	pMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW   = user32.NewProc("GetMonitorInfoW")
)

// WorkArea is the size of the work area (screen less the taskbar) of the
// window's monitor in DIPs, without the zoom; 0, 0 when unknown.
func (w *Window) WorkArea() (float64, float64) {
	mon := call(pMonitorFromWindow, w.hwnd, 2 /* MONITOR_DEFAULTTONEAREST */)
	if mon == 0 {
		return 0, 0
	}
	var mi struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if call(pGetMonitorInfoW, mon, uintptr(unsafe.Pointer(&mi))) == 0 {
		return 0, 0
	}
	return float64(mi.Work.Right-mi.Work.Left) / w.dpiScale, float64(mi.Work.Bottom-mi.Work.Top) / w.dpiScale
}

// HWND is the native handle.
func (w *Window) HWND() uintptr { return w.hwnd }

func (w *Window) sizeClient(cw, ch float64) {
	var cr, wr rect
	call(pGetClientRect, w.hwnd, uintptr(unsafe.Pointer(&cr)))
	getWindowRect(w.hwnd, &wr)
	fw := (wr.Right - wr.Left) - (cr.Right - cr.Left)
	fh := (wr.Bottom - wr.Top) - (cr.Bottom - cr.Top)
	call(pSetWindowPos, w.hwnd, 0, 0, 0, uintptr(int32(math.Round(cw*w.dpiScale))+fw), uintptr(int32(math.Round(ch*w.dpiScale))+fh), swpNoZOrder|swpNoActivate|0x0002 /* SWP_NOMOVE */)
}

var pGetWindowRect = user32.NewProc("GetWindowRect")

func getWindowRect(h uintptr, r *rect) { call(pGetWindowRect, h, uintptr(unsafe.Pointer(r))) }

// SetTitle changes the window title.
func (w *Window) SetTitle(s string) {
	call(pSetWindowTextW, w.hwnd, uintptr(unsafe.Pointer(u16(s))))
}

// SetDark switches the title bar between the light and dark look.
func (w *Window) SetDark(dark bool) {
	if pDwmSetWindowAttribute.Find() != nil {
		return
	}
	v := int32(0)
	if dark {
		v = 1
	}
	call(pDwmSetWindowAttribute, w.hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&v)), 4)
}

// Post runs fn on the window thread soon. Safe from any goroutine.
func (w *Window) Post(fn func()) {
	w.mu.Lock()
	w.posted = append(w.posted, fn)
	w.mu.Unlock()
	call(pPostMessageW, w.hwnd, wmApp, 0, 0)
}

// longestHold is how long posted work waits for an opening animation at most.
const longestHold = 600 * time.Millisecond

func (w *Window) runPosted() {
	// Filling a panel can take longer than its whole animation on a slow
	// server, so the panel comes in first.
	if w.UI.Entering() {
		if w.heldSince.IsZero() {
			w.heldSince = time.Now()
		}
		if time.Since(w.heldSince) < longestHold {
			return
		}
	}
	w.heldSince = time.Time{}
	w.mu.Lock()
	fns := w.posted
	w.posted = nil
	w.mu.Unlock()
	if len(fns) == 0 {
		return
	}
	for _, fn := range fns {
		w.guarded(fn)
	}
	w.Invalidate()
}

// release hands on the work that waited for an animation.
func (w *Window) release() {
	if !w.heldSince.IsZero() && (!w.UI.Entering() || time.Since(w.heldSince) >= longestHold) {
		call(pPostMessageW, w.hwnd, wmApp, 0, 0)
	}
}

// guarded runs fn; a fault in it is reported (OnFault) and goes no further.
func (w *Window) guarded(fn func()) {
	defer w.fault()
	fn()
}

// fault is deferred around the interface's code.
func (w *Window) fault() {
	if w.opts.OnFault == nil || !w.painted {
		return
	}
	if r := recover(); r != nil {
		w.opts.OnFault(r, debug.Stack())
	}
}

// Host implementation.

func (w *Window) Invalidate() {
	w.changed = true
	w.InvalidateFrame()
}

// InvalidateFrame asks for an animation's next frame (nativeui.UI.Frame).
// One pixel asks for the repaint; onPaint shows what it finds changed. A
// larger area was uncovered on the screen and is shown again as it is.
func (w *Window) InvalidateFrame() {
	w.asked = true
	one := rect{0, 0, 1, 1}
	call(pInvalidateRect, w.hwnd, uintptr(unsafe.Pointer(&one)), 0)
}

func (w *Window) SetCursor(c nativeui.Cursor) {
	w.cursor = c
	call(pSetCursor, cursorHandle(c))
	w.pic.drop()
}

func cursorHandle(c nativeui.Cursor) uintptr {
	id := uintptr(idcArrow)
	switch c {
	case nativeui.CursorHand:
		id = idcHand
	case nativeui.CursorText:
		id = idcIBeam
	case nativeui.CursorResizeEW:
		id = idcSizeWE
	case nativeui.CursorResizeNS:
		id = idcSizeNS
	case nativeui.CursorNotAllowed:
		id = idcNo
	case nativeui.CursorMove:
		id = 32646 // IDC_SIZEALL
	case nativeui.CursorCross:
		id = 32515 // IDC_CROSS
	}
	return call(pLoadCursorW, 0, id)
}

func (w *Window) ClipboardText() (string, bool) {
	if call(pOpenClipboard, w.hwnd) == 0 {
		return "", false
	}
	defer call(pCloseClipboard)
	h := call(pGetClipboardData, cfUnicodeText)
	if h == 0 {
		return "", false
	}
	p := call(pGlobalLock, h)
	if p == 0 {
		return "", false
	}
	defer call(pGlobalUnlock, h)
	var n int
	for *(*uint16)(unsafe.Add(ptrOf(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(ptrOf(p)), n)), true
}

func (w *Window) SetClipboardText(s string) bool {
	u := syscall.StringToUTF16(s)
	if call(pOpenClipboard, w.hwnd) == 0 {
		return false
	}
	defer call(pCloseClipboard)
	call(pEmptyClipboard)
	h := call(pGlobalAlloc, gmemMoveable, uintptr(len(u)*2))
	if h == 0 {
		return false
	}
	p := call(pGlobalLock, h)
	if p == 0 {
		call(pGlobalFree, h)
		return false
	}
	copy(unsafe.Slice((*uint16)(ptrOf(p)), len(u)), u)
	call(pGlobalUnlock, h)
	if call(pSetClipboardData, cfUnicodeText, h) == 0 {
		call(pGlobalFree, h)
		return false
	}
	return true
}

// timer is a waiting call; frame marks an animation's next frame.
type timer struct {
	fn    func()
	frame bool
}

func (w *Window) After(d time.Duration, fn func()) func() { return w.after(d, timer{fn, false}) }

// AfterFrame implements nativeui's next frame of an animation.
func (w *Window) AfterFrame(d time.Duration, fn func()) func() { return w.after(d, timer{fn, true}) }

func (w *Window) after(d time.Duration, t timer) func() {
	id := w.nextTimer
	w.nextTimer++
	w.timers[id] = t
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	call(pSetTimer, w.hwnd, id, uintptr(ms), 0)
	return func() {
		if _, ok := w.timers[id]; ok {
			delete(w.timers, id)
			call(pKillTimer, w.hwnd, id)
		}
	}
}

func (w *Window) Measurer() nativeui.Canvas { return w.measure }

func (w *Window) Close() { call(pPostMessageW, w.hwnd, wmClose, 0, 0) }

// Back buffer.

func (w *Window) ensureBack(cw, ch int32) {
	if cw < 1 {
		cw = 1
	}
	if ch < 1 {
		ch = 1
	}
	if w.back.dc != 0 && w.back.w == cw && w.back.h == ch {
		return
	}
	w.freeBack()
	w.back.dc = call(pCreateCompatibleDC, 0)
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: cw, Height: -ch, Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	w.back.bmp = call(pCreateDIBSection, w.back.dc, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	w.back.old = call(pSelectObject, w.back.dc, w.back.bmp)
	w.back.bits, w.back.w, w.back.h = bits, cw, ch
}

func (w *Window) freeBack() {
	w.UI.Forget() // a new picture can lie where the old one was
	w.asked = true
	if w.back.dc == 0 {
		return
	}
	call(pSelectObject, w.back.dc, w.back.old)
	call(pDeleteObject, w.back.bmp)
	call(pDeleteDC, w.back.dc)
	w.back.dc, w.back.bmp, w.back.bits = 0, 0, nil
}

func (w *Window) onPaint() {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	// Take the address at EndPaint itself, not before Layout and Paint can
	// grow the Go stack (also possible during a nested Windows drag loop).
	defer func() { pEndPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps))) }()
	var cr rect
	call(pGetClientRect, w.hwnd, uintptr(unsafe.Pointer(&cr)))
	w.ensureBack(cr.Right, cr.Bottom)
	c := w.paint
	if c.dc != w.back.dc {
		// Fonts belong to no DC, but metrics were read on the old one: keep them.
		c.dc = w.back.dc
	}
	c.bits, c.w, c.h = w.back.bits, w.back.w, w.back.h
	c.begin()
	whole := false
	defer func() {
		// A fault half way leaves its clips on the DC: start on a new one.
		if !whole {
			c.end()
			w.freeBack()
		}
	}()
	asked, changed := w.asked, w.changed
	w.asked, w.changed = false, false
	var parts []nativeui.Rect
	if asked || !w.painted {
		parts = w.UI.Frame(c, changed)
	}
	c.end()
	whole, w.painted = true, true
	// What Windows uncovered, then what changed. BeginPaint's own DC only
	// reaches the first.
	if p := ps.Paint; !asked || p.Right-p.Left > 1 || p.Bottom-p.Top > 1 {
		w.show(hdc, p)
	}
	if len(parts) == 0 {
		return
	}
	dc := call(pGetDC, w.hwnd)
	if dc == 0 {
		return
	}
	for _, p := range parts {
		w.show(dc, rect{int32(math.Floor(p.X * w.scale)), int32(math.Floor(p.Y * w.scale)), int32(math.Ceil(p.Right() * w.scale)), int32(math.Ceil(p.Bottom() * w.scale))})
	}
	call(pReleaseDC, w.hwnd, dc)
}

// show copies a part of the picture to the window.
func (w *Window) show(dc uintptr, r rect) {
	r = rect{max(r.Left, 0), max(r.Top, 0), min(r.Right, w.back.w), min(r.Bottom, w.back.h)}
	if r.Right > r.Left && r.Bottom > r.Top {
		call(pBitBlt, dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), w.back.dc, uintptr(r.Left), uintptr(r.Top), srcCopy)
	}
}

// Input.

func mods() nativeui.Mods {
	var m nativeui.Mods
	if int16(call(pGetKeyState, vkShift)) < 0 {
		m |= nativeui.ModShift
	}
	if int16(call(pGetKeyState, vkControl)) < 0 {
		m |= nativeui.ModCtrl
	}
	if int16(call(pGetKeyState, vkMenu)) < 0 {
		m |= nativeui.ModAlt
	}
	return m
}

func (w *Window) pos(lp uintptr) nativeui.Point {
	x, y := int16(lp&0xFFFF), int16((lp>>16)&0xFFFF)
	return nativeui.Point{X: float64(x) / w.scale, Y: float64(y) / w.scale}
}

func (w *Window) mouseDown(button int, p nativeui.Point) {
	now := time.Now()
	lc := &w.lastClick
	if lc.button == button && now.Sub(lc.at) <= time.Duration(call(pGetDoubleClickTime))*time.Millisecond &&
		math.Abs(p.X-lc.pos.X) <= 4 && math.Abs(p.Y-lc.pos.Y) <= 4 {
		lc.count++
	} else {
		lc.count = 1
	}
	lc.at, lc.pos, lc.button = now, p, button
	if w.buttons == 0 {
		call(pSetCapture, w.hwnd)
	}
	w.buttons |= 1 << button
	w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseDown, Pos: p, Button: button, Clicks: lc.count, Mods: mods(), Time: now})
}

func (w *Window) mouseUp(button int, p nativeui.Point) {
	w.buttons &^= 1 << button
	if w.buttons == 0 {
		call(pReleaseCapture)
	}
	w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseUp, Pos: p, Button: button, Clicks: w.lastClick.count, Mods: mods(), Time: time.Now()})
}

// ReleasePointer lets the mouse capture go, so a modal loop such as OLE's
// DoDragDrop can take the gesture over.
func (w *Window) ReleasePointer() { call(pReleaseCapture) }

// EndPointer ends the interface's own press after another loop took the
// gesture: the release went there, so every held button gets its MouseUp
// at the pointer's position.
func (w *Window) EndPointer() {
	var pt struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pScreenToClient.Call(w.hwnd, uintptr(unsafe.Pointer(&pt)))
	p := nativeui.Point{X: float64(pt.X) / w.scale, Y: float64(pt.Y) / w.scale}
	for b := 1; b <= 3; b++ {
		if w.buttons&(1<<b) != 0 {
			w.buttons &^= 1 << b
			w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseUp, Pos: p, Button: b, Mods: mods(), Time: time.Now()})
		}
	}
	w.buttons = 0
	w.Invalidate()
}

func wndProc(hwnd uintptr, m uint32, wp, lp uintptr) uintptr {
	windowsMu.Lock()
	w := windowsBy[hwnd]
	if w == nil && creating != nil {
		w = creating
		w.hwnd = hwnd
		windowsBy[hwnd] = w
	}
	windowsMu.Unlock()
	if w == nil {
		return call(pDefWindowProcW, hwnd, uintptr(m), wp, lp)
	}
	if m != wmDestroy {
		defer w.fault()
	}
	if w.trace != nil {
		defer w.trace.message(m, time.Now())
	}
	return w.message(hwnd, m, wp, lp)
}

func (w *Window) message(hwnd uintptr, m uint32, wp, lp uintptr) uintptr {
	switch m {
	case wmDropFiles:
		w.receiveFiles(wp)
		return 0
	case wmSettingChange:
		w.UI.Forget() // the way Windows draws text may be another
		w.Invalidate()
		if w.opts.OnSettingChange != nil {
			w.opts.OnSettingChange()
		}
	case wmPaint:
		from := time.Now()
		w.onPaint()
		drawn := time.Now()
		w.afterPaint()
		w.release()
		w.trace.say("drawn in %s%s%s, told to other programs in %s", traceMS(drawn.Sub(from)), w.traceStep(), w.traceCost(), traceMS(time.Since(drawn)))
		return 0
	case wmGetObject:
		if r, ok := w.getObject(wp, lp); ok {
			return r
		}
	case wmEraseBkgnd:
		return 1
	case wmSize:
		switch wp {
		case sizeRestored:
			w.placement.Maximized = false
			w.trackPlacement()
			// Restoring from maximized is saved at once. WM_MOVE comes
			// first and already tracked the frame, so compare with what
			// was last reported, not with the tracked state.
			if w.reported.Maximized {
				w.reportPlacement()
			}
		case sizeMaximized:
			w.placement.Maximized = true
			w.reportPlacement()
		}
		cw, ch := float64(lp&0xFFFF), float64((lp>>16)&0xFFFF)
		w.UI.Resize(nativeui.Size{W: cw / w.scale, H: ch / w.scale})
		w.Invalidate()
		return 0
	case wmMove:
		w.trackPlacement()
	case wmExitSizeMove:
		w.trackPlacement()
		w.reportPlacement()
	case wmQueryEndSession:
		w.trackPlacement()
		w.reportPlacement()
		return 1
	case wmDpiChanged:
		w.setDPI(uint32(wp & 0xFFFF))
		r := (*rect)(ptrOf(lp))
		call(pSetWindowPos, hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		w.Invalidate()
		return 0
	case wmGetMinMaxInfo:
		if w.opts.MinWidth > 0 && w.hwnd != 0 {
			mm := (*minMaxInfo)(ptrOf(lp))
			var cr, wr rect
			call(pGetClientRect, hwnd, uintptr(unsafe.Pointer(&cr)))
			getWindowRect(hwnd, &wr)
			fw := (wr.Right - wr.Left) - (cr.Right - cr.Left)
			fh := (wr.Bottom - wr.Top) - (cr.Bottom - cr.Top)
			least := point{int32(math.Round(w.opts.MinWidth*w.dpiScale)) + fw, int32(math.Round(w.opts.MinHeight*w.dpiScale)) + fh}
			// Scaling can make the least size larger than the screen
			// (1366x768 at 150%): the window may then shrink to fit it.
			if work, ok := monitorWork(call(pMonitorFromWindow, hwnd, 2)); ok {
				least = leastTrack(least, work)
			}
			mm.MinTrackSize = least
		}
		return 0
	case wmSetCursor:
		if lp&0xFFFF == htClient {
			if w.pic.handle != 0 {
				call(pSetCursor, w.pic.handle)
			} else {
				call(pSetCursor, cursorHandle(w.cursor))
			}
			return 1
		}
	case wmMouseMove:
		if !w.tracking {
			t := trackMouseEvent{Size: uint32(unsafe.Sizeof(trackMouseEvent{})), Flags: tmeLeave, Track: hwnd}
			call(pTrackMouseEvent, uintptr(unsafe.Pointer(&t)))
			w.tracking = true
		}
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseMove, Pos: w.pos(lp), Mods: mods(), Time: time.Now()})
		return 0
	case wmCaptureChanged:
		// OS takeover/capture loss must not submit the active file-row drag.
		// Normal MouseUp and intentional OLE takeover have already cleared
		// the cue, so this does not change those existing gesture paths.
		if w.buttons != 0 && w.UI.CancelCopyDragHint() {
			w.buttons = 0
		}
	case wmMouseLeave:
		w.tracking = false
		if w.buttons == 0 {
			w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseLeave})
		}
		return 0
	case wmLButtonDown, wmLButtonDbl:
		w.mouseDown(nativeui.ButtonLeft, w.pos(lp))
		return 0
	case wmRButtonDown:
		w.mouseDown(nativeui.ButtonRight, w.pos(lp))
		return 0
	case wmMButtonDown:
		w.mouseDown(nativeui.ButtonMiddle, w.pos(lp))
		return 0
	case wmLButtonUp:
		w.mouseUp(nativeui.ButtonLeft, w.pos(lp))
		return 0
	case wmRButtonUp:
		w.mouseUp(nativeui.ButtonRight, w.pos(lp))
		return 0
	case wmMButtonUp:
		w.mouseUp(nativeui.ButtonMiddle, w.pos(lp))
		return 0
	case wmMouseWheel:
		pt := point{int32(int16(lp & 0xFFFF)), int32(int16((lp >> 16) & 0xFFFF))}
		call(pScreenToClient, hwnd, uintptr(unsafe.Pointer(&pt)))
		delta := float64(int16((wp>>16)&0xFFFF)) / 120
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseWheel, Pos: nativeui.Point{X: float64(pt.X) / w.scale, Y: float64(pt.Y) / w.scale}, Wheel: delta * wheelLines(spiGetWheelScrollLines), Mods: mods()})
		return 0
	case wmMouseHWheel:
		// The tilt wheel and a touchpad's sideways swipe: a sideways scroll,
		// as Shift+wheel (positive delta moves the content's right side in).
		pt := point{int32(int16(lp & 0xFFFF)), int32(int16((lp >> 16) & 0xFFFF))}
		call(pScreenToClient, hwnd, uintptr(unsafe.Pointer(&pt)))
		delta := float64(int16((wp>>16)&0xFFFF)) / 120
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.MouseWheel, Pos: nativeui.Point{X: float64(pt.X) / w.scale, Y: float64(pt.Y) / w.scale}, Wheel: -delta * wheelLines(spiGetWheelScrollChars), Mods: mods() | nativeui.ModShift})
		return 0
	case wmKeyDown, wmSysKeyDown:
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.KeyDown, Key: nativeui.Key(wp), Mods: mods(), Time: time.Now()})
		if m == wmSysKeyDown && (wp == 0x73 /* F4 */ || wp == 0x20) {
			break // Alt+F4 and the system menu keep their Windows meaning.
		}
		return 0
	case wmKeyUp, wmSysKeyUp:
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.KeyUp, Key: nativeui.Key(wp), Mods: mods()})
		if m == wmSysKeyUp {
			break
		}
		return 0
	case wmChar:
		u := uint16(wp)
		switch {
		case u >= 0xD800 && u < 0xDC00:
			w.highSurrogate = u
			return 0
		case u >= 0xDC00 && u < 0xE000:
			if w.highSurrogate != 0 {
				r := (rune(w.highSurrogate)-0xD800)<<10 + (rune(u) - 0xDC00) + 0x10000
				w.highSurrogate = 0
				w.UI.Dispatch(&nativeui.Event{Kind: nativeui.Char, Rune: r, Mods: mods()})
			}
			return 0
		case u < 32 || u == 127:
			return 0 // control characters arrive as KeyDown
		}
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.Char, Rune: rune(u), Mods: mods()})
		return 0
	case wmSetFocus, wmKillFocus:
		if m == wmSetFocus && w.opts.OnFocus != nil {
			w.opts.OnFocus()
		}
		w.Invalidate()
		return 0
	case wmTimer:
		if t, ok := w.timers[wp]; ok {
			delete(w.timers, wp)
			call(pKillTimer, hwnd, wp)
			t.fn()
			if !t.frame {
				w.Invalidate()
			}
			w.release()
		}
		return 0
	case wmApp:
		w.runPosted()
		return 0
	case wmClose:
		if w.opts.OnClose == nil || w.opts.OnClose() {
			call(pDestroyWindow, hwnd)
		}
		return 0
	case wmDestroy:
		w.closeAccess()
		w.revokeOLEDrop()
		w.trackPlacement()
		w.reportPlacement()
		w.freeBack()
		w.paint.dropFonts()
		w.measure.dropFonts()
		windowsMu.Lock()
		delete(windowsBy, hwnd)
		windowsMu.Unlock()
		call(pPostQuitMessage, 0)
		return 0
	}
	return call(pDefWindowProcW, hwnd, uintptr(m), wp, lp)
}

// Raise restores a minimized window and asks Windows to bring it to the
// front (the owner engine allowed this process first; otherwise Windows
// flashes the taskbar button instead).
func (w *Window) Raise() {
	if r, _, _ := pIsIconic.Call(w.hwnd); r != 0 {
		call(pShowWindow, w.hwnd, 9) // SW_RESTORE
	}
	call(pSetForegroundWindow, w.hwnd)
}
