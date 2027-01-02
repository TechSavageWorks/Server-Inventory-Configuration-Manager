package nativeui

import (
	"math"
	"strings"
	"time"
)

// Host is what the window system provides to the interface.
type Host interface {
	// Invalidate asks for a repaint soon (coalesced).
	Invalidate()
	SetCursor(Cursor)
	ClipboardText() (string, bool)
	SetClipboardText(string) bool
	// After runs fn on the UI thread after d; the returned func cancels it.
	After(d time.Duration, fn func()) (cancel func())
	// Measurer measures text without a paint in progress.
	Measurer() Canvas
	// Close asks to close the window (the app's normal close path decides).
	Close()
}

// Ctx is passed to every widget call.
type Ctx struct {
	Theme Theme
	Host  Host
	UI    *UI
}

// Invalidate requests a repaint.
func (x *Ctx) Invalidate() {
	if x.UI != nil && x.UI.adopting {
		return
	}
	if x.Host != nil {
		x.Host.Invalidate()
	}
}

// Focused reports whether w has keyboard focus.
func (x *Ctx) Focused(w Widget) bool {
	if x.UI == nil || x.UI.focus != w {
		return false
	}
	x.UI.ringAsked = true
	return true
}

// FocusVisible reports whether w has focus that came from the keyboard
// (:focus-visible): true after Tab or another key press, false after a
// mouse press, so a clicked control shows no focus ring.
func (x *Ctx) FocusVisible(w Widget) bool { return x.Focused(w) && x.UI.keyboard }

// Hovered reports whether the pointer is over w (or a child of w).
func (x *Ctx) Hovered(w Widget) bool {
	if x.UI == nil || x.UI.hover == nil {
		return false
	}
	return x.UI.hover == w || x.UI.hoverChain[w]
}

// PointerTarget reports the visible target at p, respecting modal overlays.
func (x *Ctx) PointerTarget(p Point) Widget {
	if x.UI == nil {
		return nil
	}
	return x.UI.hit(p)
}

// PointerWithin reports whether p belongs to a visible subtree, with the
// same modal, overlapping-window and scroll visibility checks as dispatch.
func (x *Ctx) PointerWithin(root Widget, p Point) bool {
	target := x.PointerTarget(p)
	return root != nil && target != nil && target == HitTest(root, p)
}

// Pressed reports whether w holds the pointer capture with a button down.
func (x *Ctx) Pressed(w Widget) bool { return x.UI != nil && x.UI.capture == w && x.UI.buttonDown }

// Focus moves keyboard focus to w (nil clears it).
func (x *Ctx) Focus(w Widget) {
	if x.UI != nil {
		x.UI.SetFocus(w)
	}
}

// Capture sends pointer events to w until the button is released.
func (x *Ctx) Capture(w Widget) {
	if x.UI != nil {
		x.UI.capture = w
	}
}

// WindowSize is the window's size (for rules that depend on it, as CSS
// media queries on the viewport do).
func (x *Ctx) WindowSize() Size {
	if x.UI == nil {
		return Size{}
	}
	return x.UI.size
}

// Measure is the host measurer's MeasureText.
func (x *Ctx) Measure(f Font, s string) Size {
	if x.Host == nil || x.Host.Measurer() == nil {
		return Size{W: float64(len([]rune(s))) * f.Size * 0.55, H: LineHeight(f)}
	}
	return x.Host.Measurer().MeasureText(f, s)
}

// Overlay is a layer above the page: a menu, dropdown list, dialog or toast.
type Overlay struct {
	Widget Widget
	// Modal overlays draw the backdrop and keep input from what is under them.
	Modal bool
	// PassShortcuts lets passive notifications coexist with window commands.
	// Menus and dialogs underneath a notification still reserve their keys.
	PassShortcuts bool
	// Dismiss is called on Escape and, for non-modal overlays, on a press
	// and release both outside the overlay (never on a drag that ends outside).
	Dismiss func()
	// Anchor positions a popup: Place returns its rectangle in the window.
	Place func(x *Ctx, window Rect) Rect
	// Motion is how the overlay opens (motion.go); MotionNone appears at once.
	Motion MotionKind
	// Backdrop overrides the theme's backdrop color for a modal overlay
	// (the drawers' rgba(16,24,40,.34)).
	Backdrop Color
	// ToolScoped overlays belong to the tool showing under them (a pane
	// drawer); CloseToolScoped closes them when the tool or tab changes.
	ToolScoped bool
	// Flyout overlays (the fold and pane drawers) are part of the page they
	// lie over: one shows at a time, Tab reaches their controls, and a
	// press back on the page closes them and still does what it hit
	// (Stay keeps them open then, as the page's logs do).
	Flyout, Stay bool
	closeHook    func() bool
	// Stage overlays (the app menu, Activity) use the dark Stage tokens in
	// place of the Classic theme.
	Stage bool
	// restore is the focus to return to when the overlay closes.
	restore Widget
	// restoreAt is the part of it that was used (KeyParter), where it was.
	restoreAt      Rect
	restorePart    string
	pressedOutside bool
	enter          *Transition
	shifted        Point // the offset the widget is laid out at now
}

// UI is one window's interface: a root widget plus overlays.
type UI struct {
	rowOf    *List // the list being drawn
	Ctx      Ctx
	Root     Widget
	overlays []*Overlay
	// entering are the opening animations, still the pictures of the one
	// that runs (stills.go).
	entering []*Transition
	still    *stills
	// marks are the steps of the picture on the canvas at at, under the
	// picture below what opened last, notes the newest steps (repaint.go).
	marks    []mark
	under    base
	notes    recorder
	at       pictureAt
	shown    int      // overlays in the last picture
	leaveOut *Overlay // one Paint passes over
	// Cost is where the time of the last Frame went.
	Cost FrameCost
	size Size
	// TopInset is the height of a bar above the window's own top bar (the
	// update bar); the drawers that start under the top bar allow for it.
	TopInset       float64
	fileDrag       bool
	fileDragAt     Point
	copyHint       copyDragHint
	explorerNotice *explorerCopyNotice

	part int // the focused part of a KeyParter
	// partName is that part's name when the focus got there (PartNamer).
	partName string
	// ring is the focus ring the layer being painted left for its end.
	ring       *focusMark
	ringAsked  bool // the focused control looked for its focus as it was drawn
	painting   bool
	focusIdx   int // focus's place in the Tab order when it got there
	focus      Widget
	hover      Widget
	hoverChain map[Widget]bool
	capture    Widget
	pressAt    Point // where the button went down, and where capture was then
	pressBox   Rect
	buttonDown bool
	// keyboard is the focus-visible mode: the last interaction was a key.
	keyboard bool
	lastPos  Point
	// Zoom is the Interface size the window draws at (1 = full size; set by
	// the window, read by App settings).
	Zoom float64
	// Notice shows a short pop-up notice (the page's notice()).
	Notice func(text string, bad bool)
	// NoticeErr shows why a request was refused, with what to do and its
	// Details when the answer has them.
	NoticeErr func(err error)
	// Shortcut sees every key before the focused control (app shortcuts).
	Shortcut func(x *Ctx, e *Event) bool
	// CtrlWheel gets a Ctrl+wheel that no control under the pointer took
	// (the Terminal and the Text Editor zoom their own text with it), as a
	// browser zooms the page with it (the Interface size).
	CtrlWheel func(x *Ctx, e *Event)

	// ZoomKey gets Ctrl+Plus (1), Ctrl+Minus (-1) and Ctrl+0 (0) that no
	// control took, as a browser zooms the page with them.
	ZoomKey func(dir int)

	// adopting is true while keepFocus hands the focus to a control's new
	// copy: nothing looks different, so nothing is drawn again.
	adopting     bool
	tooltip      string
	tooltipAt    Point
	tooltipTimer func()
	// tipPart is the TipAt text the pending or shown tooltip came from, so
	// moving onto another part of the same control (a grip) restarts it.
	tipPart string
	// tipPressed is the tooltip of what was pressed last. As in Chromium, it
	// stays away until the pointer has rested on something else, also when
	// the press put a new control under the pointer.
	tipPressed string
	tipOver    string // the tooltip of what is under the pointer
	// tipHeld: the pointer still rests at tipHeldAt, where it pressed. No
	// tooltip comes up there, whatever the press opened or put under it.
	tipHeld   bool
	tipHeldAt Point
	// tipCard is the card that shows for a part of the control under the
	// pointer, and tipCardAt that part (TipCarder).
	tipCard   Widget
	tipCardAt Rect
}

// NewUI makes the interface for a window.
func NewUI(theme Theme, host Host, root Widget) *UI {
	u := &UI{Root: root, hoverChain: map[Widget]bool{}}
	u.Ctx = Ctx{Theme: theme, Host: host, UI: u}
	return u
}

// SetTheme switches light/dark and repaints.
func (u *UI) SetTheme(t Theme) {
	u.Ctx.Theme = t
	u.Ctx.Invalidate()
}

// WindowSize is the client size Resize last set (a window's vh).
func (u *UI) WindowSize() Size { return u.size }

// Resize lays the tree out for a new client size.
func (u *UI) Resize(s Size) {
	u.size = s
	u.Layout()
}

// Layout lays out the root and overlays again (after a change of content).
func (u *UI) Layout() {
	x := &u.Ctx
	win := Rect{0, 0, u.size.W, u.size.H}
	if u.Root != nil {
		u.Root.Layout(x, win)
	}
	for _, o := range u.overlays {
		r := win
		if o.Place != nil {
			r = o.Place(x, win)
		} else {
			s := MeasureOf(x, o.Widget, Size{win.W - 40, win.H - 40})
			s.W, s.H = minf(s.W, win.W-40), minf(s.H, win.H*0.9)
			r = Rect{(win.W - s.W) / 2, (win.H - s.H) / 2, s.W, s.H}
		}
		o.Widget.Layout(x, r)
		o.shifted = Point{}
	}
	u.keepFocus()
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// Paint draws the whole window.
func (u *UI) Paint(c Canvas) {
	x := &u.Ctx
	win := Rect{0, 0, u.size.W, u.size.H}
	c.FillRect(win, x.Theme.Bg)
	if u.Root != nil {
		u.paintLayer(x, c, u.Root)
	}
	for _, o := range u.overlays {
		if o == u.leaveOut || o.enter != nil && o.enter.held == heldOut {
			continue
		}
		u.paintOverlay(c, win, o)
	}
	u.paintFileDrop(c, win)
	u.paintCopyDragHint(c, win)
	u.paintExplorerCopyNotice(c, win)
	if u.tooltip != "" {
		paintTooltip(x, c, u.tooltip, u.tooltipAt, win)
	}
	u.paintTipCard(x, c, win)
}

// paintOverlay draws o over what c holds already.
func (u *UI) paintOverlay(c Canvas, win Rect, o *Overlay) {
	x := &u.Ctx
	a := o.enter.Opacity()
	if off := o.enter.Offset(); off != o.shifted {
		// Draw (and hit-test) the opening overlay where it is in its
		// animation; the last frame puts it back in its place.
		b := o.Widget.Base().Bounds
		o.Widget.Layout(x, b.Offset(off.X-o.shifted.X, off.Y-o.shifted.Y))
		o.shifted = off
	}
	if o.Modal {
		c.FillRect(win, u.backdropOf(o).WithAlpha(a))
	}
	ox := x
	if !o.Stage {
		ox = x.Classic()
	}
	WithOpacity(c, a, func() { u.paintLayer(ox, c, o.Widget) })
}

// Open shows an overlay and returns a function that closes it.
func (u *UI) Open(o *Overlay) (close func()) {
	if o.Flyout {
		for _, other := range append([]*Overlay(nil), u.overlays...) {
			// One opened from inside another opens over it.
			if other.Flyout && (u.focus == nil || !contains(other.Widget, u.focus)) {
				u.shut(other)
			}
		}
	}
	o.restore = u.focus
	if parts := keyParts(u.focus); len(parts) > 0 {
		o.restoreAt, o.restorePart = parts[u.partAt(parts)], u.partName
	}
	u.overlays = append(u.overlays, o)
	u.hideTooltip()
	if u.hover != nil && !contains(o.Widget, u.hover) {
		u.setHover(nil, u.lastPos)
	}
	u.Layout()
	o.shifted = Point{}
	o.enter = StartTransition(u.Ctx.Host, o.Motion)
	u.started(o.enter)
	if o.Modal {
		u.SetFocus(firstFocusable(o.Widget))
	}
	u.Ctx.Invalidate()
	return func() { u.CloseOverlay(o) }
}

// CloseOverlay removes o and returns focus to where it was.
func (u *UI) CloseOverlay(o *Overlay) {
	for i, have := range u.overlays {
		if have == o {
			o.enter.Cancel() // closing never animates
			u.overlays = append(u.overlays[:i], u.overlays[i+1:]...)
			if u.hover != nil && contains(o.Widget, u.hover) {
				u.hideTooltip() // it goes with its control, though the mouse rests
			}
			if o.notice() && u.focus != nil && !contains(o.Widget, u.focus) {
				// A notice that goes by itself leaves the focus where the
				// work went on.
				o.restore = nil
			}
			if o.restore != nil {
				u.SetFocus(o.restore)
				u.setPart(nearestPart(keyParts(o.restore), o.restoreAt))
				if o.restorePart != "" {
					u.partName = o.restorePart
				}
			}
			u.Ctx.Invalidate()
			return
		}
	}
}

// Overlays returns the open overlays, bottom first.
func (u *UI) Overlays() []*Overlay { return u.overlays }

// CloseToolScoped closes the overlays that belong to the tool showing now
// (ToolScoped), through their own close so their owners stop polling.
func (u *UI) CloseToolScoped() {
	for _, o := range append([]*Overlay(nil), u.overlays...) {
		if o.ToolScoped {
			u.shut(o)
		}
	}
}

// shut closes o through its own close, so its owner hears of it.
func (u *UI) shut(o *Overlay) {
	if o.closeHook == nil || !o.closeHook() {
		u.CloseOverlay(o)
	}
}

// pressCloses closes the flyouts a press at p lands outside of, and
// reports whether that was all the press was for: one on the control that
// opened the flyout only closes it again.
func (u *UI) pressCloses(p Point) bool {
	for _, o := range u.above(p) {
		if !o.Flyout {
			continue
		}
		opener := o.restore != nil && contains(u.rootOf(o.restore), o.restore) && HitTest(o.restore, p) != nil
		if o.restoreAt != (Rect{}) {
			opener = opener && o.restoreAt.Contains(p)
		}
		if o.Stay && !opener {
			continue
		}
		u.shut(o)
		if opener {
			return true
		}
	}
	return false
}

// above lists the overlays over what a press at p hits, top first, down to
// a window or menu that keeps the press to itself.
func (u *UI) above(p Point) []*Overlay {
	var out []*Overlay
	for i := len(u.overlays) - 1; i >= 0; i-- {
		o := u.overlays[i]
		if o.Modal || !o.Flyout && o.Dismiss != nil || HitTest(o.Widget, p) != nil {
			break
		}
		out = append(out, o)
	}
	return out
}

// escapes is the overlay Escape closes: the top one, past pop-up notices.
func (u *UI) escapes() *Overlay {
	for i := len(u.overlays) - 1; i >= 0; i-- {
		if o := u.overlays[i]; o.Dismiss != nil {
			return o
		} else if o.Modal {
			break
		}
	}
	return nil
}

func (u *UI) top() *Overlay {
	if len(u.overlays) == 0 {
		return nil
	}
	return u.overlays[len(u.overlays)-1]
}

// SetFocus moves focus, sending FocusOut and FocusIn.
func (u *UI) SetFocus(w Widget) {
	if u.focus == w {
		return
	}
	x := &u.Ctx
	if u.focus != nil {
		u.focus.Event(x, &Event{Kind: FocusOut})
	}
	u.focus, u.partName = w, ""
	if w != nil {
		w.Event(x, &Event{Kind: FocusIn})
	}
	x.Invalidate()
}

// Focus returns the focused widget.
func (u *UI) Focus() Widget { return u.focus }

// rootOf is the layer w is in: an overlay's widget or the page.
func (u *UI) rootOf(w Widget) Widget {
	for i := len(u.overlays) - 1; i >= 0; i-- {
		if contains(u.overlays[i].Widget, w) {
			return u.overlays[i].Widget
		}
	}
	return u.Root
}

func (u *UI) layerRoot() Widget {
	// A menu or a notice may be open over the window.
	for i := len(u.overlays) - 1; i >= 0; i-- {
		if u.overlays[i].Modal {
			return u.overlays[i].Widget
		}
	}
	return u.Root
}

func (u *UI) hit(p Point) Widget {
	for i := len(u.overlays) - 1; i >= 0; i-- {
		o := u.overlays[i]
		if h := HitTest(o.Widget, p); h != nil {
			return h
		}
		if o.Modal {
			return nil
		}
	}
	return HitTest(u.Root, p)
}

// stayed is a pointer that did not move to speak of between press and release.
func stayed(a, b Point) bool {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx+dy*dy <= 16
}

// Dispatch handles one input event from the host.
func (u *UI) Dispatch(e *Event) {
	x := &u.Ctx
	if e.Kind == MouseMove || e.Kind == MouseDown || e.Kind == MouseUp {
		u.lastPos = e.Pos
	}
	switch e.Kind {
	case MouseMove, MouseLeave:
		if e.Kind == MouseLeave {
			u.clearCopyDragHint()
		}
		var target Widget
		if e.Kind == MouseMove {
			target = u.hit(e.Pos)
		}
		u.setHover(target, e.Pos)
		if u.capture != nil {
			u.capture.Event(x, e)
			x.Invalidate()
			return
		}
		if target != nil {
			u.bubble(target, e)
		}
		if x.Host != nil {
			u.showCursor(x)
		}
	case MouseDown:
		u.clearCopyDragHint()
		u.hideTooltip()
		// The press can come before the move that says what is under it.
		if w := u.hit(e.Pos); w != nil {
			u.tipPressed, _ = u.tipFor(w, e.Pos)
		} else {
			u.tipPressed = ""
		}
		u.tipHeld, u.tipHeldAt = true, e.Pos
		u.buttonDown = true
		u.keyboard = false
		if u.pressCloses(e.Pos) {
			x.Invalidate()
			return
		}
		if o := u.top(); o != nil && !o.Modal && !o.Flyout && HitTest(o.Widget, e.Pos) == nil {
			o.pressedOutside = true
		}
		target := u.hit(e.Pos)
		if target == nil {
			return
		}
		// Local read-only gestures (for example copying a console value) can
		// keep keyboard focus and avoid sending a focus report to a terminal.
		preserve, _ := target.(interface{ KeepFocusOnMouseDown(*Event) bool })
		if preserve == nil || !preserve.KeepFocusOnMouseDown(e) {
			if f, part := u.pressedPart(target, e.Pos); f != nil {
				u.SetFocus(f)
				u.setPart(part)
			} else if f := focusTarget(u, target); f != nil {
				u.SetFocus(f)
				u.setPart(0)
			}
		}
		u.capture, u.pressAt, u.pressBox = target, e.Pos, target.Base().Bounds
		u.bubble(target, e)
		x.Invalidate()
	case MouseUp:
		u.clearCopyDragHint()
		u.buttonDown = false
		cap := u.capture
		u.capture = nil
		if o := u.top(); o != nil && !o.Modal && o.pressedOutside {
			o.pressedOutside = false
			if HitTest(o.Widget, e.Pos) == nil && o.Dismiss != nil {
				o.Dismiss()
				x.Invalidate()
				return
			}
		}
		if cap != nil {
			// A poll can lay the window out anew while the button is down, such
			// as when a line above goes: the press still counts for what was
			// pressed, as long as the pointer stayed.
			if b := cap.Base().Bounds; (b.X != u.pressBox.X || b.Y != u.pressBox.Y) && stayed(e.Pos, u.pressAt) {
				moved := *e
				moved.Pos.X += b.X - u.pressBox.X
				moved.Pos.Y += b.Y - u.pressBox.Y
				e = &moved
			}
			u.bubble(cap, e)
		}
		x.Invalidate()
	case FileDrop:
		if t := u.hit(e.Pos); t != nil && len(e.Files) > 0 && u.bubble(t, e) {
			x.Invalidate()
		}
	case MouseWheel:
		taken := false
		u.hideTooltip()
		if t := u.hit(e.Pos); t != nil {
			taken = u.bubble(t, e)
			x.Invalidate()
		}
		if taken && u.capture == nil {
			// Another part may be under the resting pointer now.
			u.Dispatch(&Event{Kind: MouseMove, Pos: e.Pos, Mods: e.Mods, Time: e.Time})
		}
		if !taken && e.Ctrl() && u.CtrlWheel != nil {
			u.CtrlWheel(x, e)
			x.Invalidate()
		}
	case KeyDown, Char, KeyUp:
		// As Chromium: a key without Ctrl or Alt makes focus visible. Escape
		// that only closes a menu opened with the mouse leaves it as it was.
		keys := u.keyboard
		if e.Kind == KeyDown && !e.Ctrl() && !e.Alt() && !isModifierKey(e.Key) {
			u.keyboard = true
		}
		if e.Kind == KeyDown && e.Key == KeyEscape {
			if u.copyHint.owner != nil {
				u.CancelCopyDragHint()
				return
			}
			if o := u.escapes(); o != nil {
				if u.focus == nil || !u.focusShows() || !u.focus.Event(x, e) {
					o.Dismiss()
				}
				if !o.Modal {
					u.keyboard = keys
				}
				x.Invalidate()
				return
			}
		}
		if e.Kind == KeyDown && u.Shortcut != nil && u.allowWindowShortcuts() && u.Shortcut(x, e) {
			x.Invalidate()
			return
		}
		if u.focus != nil && !u.focusShows() {
			// Its control went away or belongs to a page that is not on
			// screen: as Chromium, the key goes to nothing there.
		} else if u.pressPart(e) {
			x.Invalidate()
			return
		} else if u.focus != nil && u.bubble(u.focus, e) {
			x.Invalidate()
			return
		}
		if dir, ok := zoomKey(e); ok && u.ZoomKey != nil {
			u.ZoomKey(dir)
			return
		}
		if e.Kind == KeyDown && e.Key == KeyTab && !e.Ctrl() {
			u.moveFocus(!e.Shift())
			x.Invalidate()
		}
	}
}

func (u *UI) allowWindowShortcuts() bool {
	for _, overlay := range u.overlays {
		if overlay.Modal || !overlay.PassShortcuts {
			return false
		}
	}
	return true
}

// bubble sends e to target, then its ancestors, until one handles it.
func (u *UI) bubble(target Widget, e *Event) bool {
	x := &u.Ctx
	root := u.rootOf(target)
	for w := target; w != nil; w = Parent(root, w) {
		if w.Base().Disabled {
			if e.Kind == MouseWheel {
				continue // the wheel scrolls what the control sits in
			}
			return false
		}
		if (e.Kind == MouseDown || e.Kind == MouseUp) && (e.Button == ButtonRight || e.Button == ButtonMiddle) {
			// Only the left button presses a control. A right-click on a link
			// in a row opens the row's menu, as in the page.
			if o, ok := w.(OtherButtons); !ok || !o.TakesOtherButtons() {
				continue
			}
		}
		if w.Event(x, e) {
			return true
		}
	}
	return false
}

// OtherButtons is a control that does something with the right or middle
// mouse button; every other one is passed over.
type OtherButtons interface{ TakesOtherButtons() bool }

func contains(root, target Widget) bool {
	found := false
	Walk(root, func(w Widget) bool {
		if w == target {
			found = true
			return false
		}
		return true
	})
	return found
}

// TipPlacer is a control whose tooltip opens at its own point, such as a
// left-bar entry's beside the bar rather than over the entry below it; a
// negative X keeps the usual place under the pointer.
type TipPlacer interface {
	TipPoint() Point
}

// TipAter is a control whose tooltip depends on where the pointer rests
// on it, such as a details pane's grip or a list's column edge.
type TipAter interface {
	TipAt(p Point) string
}

func (u *UI) setHover(w Widget, p Point) {
	u.syncTipCard(w, p)
	freed := u.tipHeld && math.Hypot(p.X-u.tipHeldAt.X, p.Y-u.tipHeldAt.Y) > 2
	if freed {
		u.tipHeld = false
	}
	if w == u.hover {
		if freed && w != nil {
			u.hideTooltip()
			u.armTooltip(w, p)
		} else if ta, ok := w.(TipAter); ok && ta.TipAt(p) != u.tipPart {
			u.hideTooltip()
			u.armTooltip(w, p)
		}
		return
	}
	// The widget the pointer left hears it, so its own hover look ends
	// even when a drawer or window now covers it.
	if old := u.hover; old != nil && u.capture == nil {
		old.Event(&u.Ctx, &Event{Kind: MouseLeave})
	}
	u.hover = w
	u.hoverChain = map[Widget]bool{}
	root := u.Root
	if o := u.top(); o != nil && contains(o.Widget, w) {
		root = o.Widget
	}
	for p := w; p != nil; p = Parent(root, p) {
		u.hoverChain[p] = true
	}
	u.hideTooltip()
	if w != nil {
		u.armTooltip(w, p)
	} else if u.tipOver = ""; !u.tipHeld {
		u.tipPressed = ""
	}
	u.Ctx.Invalidate()
}

// armTooltip starts the rest timer for w's tooltip at p: a TipAt part's
// text when it has one there, else the control's or a parent's Tooltip.
func (u *UI) armTooltip(w Widget, p Point) {
	if o := u.top(); o != nil && !contains(o.Widget, w) && o.Dismiss != nil && !o.PassShortcuts {
		// A menu is open: a tooltip of what is under it would cover it.
		return
	}
	tip, part := u.tipFor(w, p)
	u.tipPart, u.tipOver = part, tip
	if u.tipHeld {
		return
	}
	if tip != u.tipPressed {
		u.tipPressed = ""
	} else if tip != "" {
		return
	}
	if tip == "" || u.Ctx.Host == nil {
		return
	}
	at := Point{p.X, w.Base().Bounds.Bottom() + 6}
	if part != "" {
		at.Y = p.Y + 20
	}
	if tp, ok := w.(TipPlacer); ok {
		if pt := tp.TipPoint(); pt.X >= 0 {
			at = pt
		}
	}
	u.tooltipTimer = u.Ctx.Host.After(600*time.Millisecond, func() {
		u.tooltip, u.tooltipAt = tip, at
		u.Ctx.Invalidate()
	})
}

// tipFor is w's tooltip at p, and the part of it that TipAt gave.
func (u *UI) tipFor(w Widget, p Point) (tip, part string) {
	root := u.Root
	if o := u.top(); o != nil && contains(o.Widget, w) {
		root = o.Widget
	}
	if ta, ok := w.(TipAter); ok {
		if part = ta.TipAt(p); part != "" {
			return part, part
		}
	}
	return tooltipOf(root, w), ""
}

func tooltipOf(root, w Widget) string {
	if b, ok := w.(*Button); ok && b.Disabled {
		return offReason(root, b)
	}
	for p := w; p != nil; p = Parent(root, p) {
		if p.Base().Tooltip != "" {
			return p.Base().Tooltip
		}
	}
	return ""
}

func (u *UI) hideTooltip() {
	if u.tooltipTimer != nil {
		u.tooltipTimer()
		u.tooltipTimer = nil
	}
	if u.tooltip != "" {
		u.tooltip = ""
		u.Ctx.Invalidate()
	}
}

// showCursor gives the pointer the shape or picture of what it is over.
func (u *UI) showCursor(x *Ctx) {
	if u.hover != nil && !u.hover.Base().Disabled {
		if p := u.hover.Base().CursorPic; p != nil {
			if h, ok := x.Host.(CursorImageHost); ok && h.SetCursorImage(p) {
				return
			}
		}
	}
	x.Host.SetCursor(u.cursorAt(u.hover))
}

func (u *UI) cursorAt(w Widget) Cursor {
	if w == nil {
		return CursorArrow
	}
	root := u.rootOf(w)
	for p := w; p != nil; p = Parent(root, p) {
		if p.Base().Disabled {
			return CursorNotAllowed
		}
		if p.Base().Cursor != CursorArrow {
			return p.Base().Cursor
		}
	}
	return CursorArrow
}

func focusTarget(u *UI, w Widget) Widget {
	root := u.rootOf(w)
	for p := w; p != nil; p = Parent(root, p) {
		if p.Base().Focusable && !p.Base().Disabled {
			return p
		}
	}
	return nil
}

func firstFocusable(root Widget) Widget {
	var f Widget
	Walk(root, func(w Widget) bool {
		if w.Base().Focusable && !w.Base().Disabled {
			f = w
			return false
		}
		return true
	})
	return f
}

func focusables(root Widget) []Widget {
	var list []Widget
	Walk(root, func(w Widget) bool {
		if tabStop(w) {
			list = append(list, w)
		}
		return true
	})
	return list
}

// tabOrder is focusables without what a list with rows holds: Tab goes
// through its headings' controls between its rows' (List.tabKey).
func tabOrder(root Widget) []Widget {
	var list []Widget
	for _, w := range focusables(root) {
		if listOf(root, w) == w {
			list = append(list, w)
		}
	}
	return list
}

// listOf is the list with rows that w is in, else w itself.
func listOf(root, w Widget) Widget {
	if w == nil {
		return nil
	}
	for p := Parent(root, w); p != nil; p = Parent(root, p) {
		if l, ok := p.(*List); ok && len(l.order) > 0 && tabStop(l) {
			return l
		}
	}
	return w
}

// modalAbove reports a modal overlay above overlay i.
func (u *UI) modalAbove(i int) bool {
	for _, o := range u.overlays[i+1:] {
		if o.Modal {
			return true
		}
	}
	return false
}

func (u *UI) moveFocus(forward bool) {
	// Tab closes an open list and goes on from what opened it.
	if o := u.top(); o != nil && o.Dismiss != nil {
		if m, ok := o.Widget.(*Menu); ok {
			o.Dismiss()
			if m.atPointer {
				return // a row's menu gives the focus back to the row
			}
		}
	}
	u.keepFocus()
	defer u.showFocus()
	if u.focus != nil && contains(u.rootOf(u.focus), u.focus) && u.movePart(forward) {
		u.Ctx.Invalidate()
		return
	}
	list := tabOrder(u.layerRoot())
	for i, o := range u.overlays {
		if _, menu := o.Widget.(*Menu); menu || o.Modal || u.modalAbove(i) {
			continue
		}
		// What a drawer or panel holds follows the control that opened it,
		// which a bar may have made anew since; a notice comes last.
		at := len(list)
		if j := placeOf(list, listOf(u.Root, o.restore)); j >= 0 && !o.notice() {
			at = j + 1
		}
		list = append(list[:at:at], append(tabOrder(o.Widget), list[at:]...)...)
	}
	if len(list) == 0 {
		return
	}
	idx := -1
	from := listOf(u.rootOf(u.focus), u.focus)
	for i, w := range list {
		if w == from {
			idx = i
		}
	}
	if idx < 0 && u.focus != nil && u.focusIdx < len(list) {
		// The focused control is gone: go on from where it was.
		idx = u.focusIdx
	}
	if forward {
		idx = (idx + 1) % len(list)
	} else if idx <= 0 {
		idx = len(list) - 1
	} else {
		idx--
	}
	u.SetFocus(list[idx])
	if l, ok := list[idx].(*List); ok {
		l.tabInto(&u.Ctx, forward)
	}
	u.focusIdx = idx
	u.setPart(0)
	if !forward {
		u.setPart(math.MaxInt32)
	}
}

// tooltipMaxW is where a long tooltip wraps, as a browser's title tooltip
// does, so it never runs past a narrow window.
const tooltipMaxW = 420.0

func paintTooltip(x *Ctx, c Canvas, s string, at Point, win Rect) {
	f := x.Theme.SansFont(11, WeightNormal)
	maxW := math.Min(tooltipMaxW, win.W-24)
	var lines []string
	for _, s := range strings.Split(s, "\n") {
		if c.MeasureText(f, s).W > maxW {
			lines = append(lines, wrapText(x, f, s, maxW)...)
		} else {
			lines = append(lines, s)
		}
	}
	lh := c.MeasureText(f, "Ag").H
	w := 0.0
	for _, l := range lines {
		w = math.Max(w, c.MeasureText(f, l).W)
	}
	r := Rect{at.X, at.Y, w + 16, lh*float64(len(lines)) + 8}
	if r.Right() > win.W-4 {
		r.X = math.Max(4, win.W-4-r.W)
	}
	if r.Bottom() > win.H-4 {
		r.Y = math.Max(4, at.Y-r.H-30)
	}
	c.FillRoundRect(r, 6, x.Theme.Panel2)
	c.StrokeRoundRect(r, 6, 1, x.Theme.Border)
	for i, l := range lines {
		c.Text(f, x.Theme.Text, r.X+8, r.Y+4+float64(i)*lh, l)
	}
}

// pointer is the last pointer position in window coordinates.
func (u *UI) pointer() Point { return u.lastPos }

// Pointer is the last pointer position (for controls that paint per-part hover).
func (x *Ctx) Pointer() Point {
	if x.UI == nil {
		return Point{-1, -1}
	}
	return x.UI.lastPos
}

// isModifierKey is Shift, Ctrl, Alt and the Windows keys on their own.
func isModifierKey(k Key) bool {
	switch k {
	case 0x10, 0x11, 0x12, 0x5B, 0x5C, 0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5:
		return true
	}
	return false
}
