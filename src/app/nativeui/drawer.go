package nativeui

import "math"

// Drawer is the page's right-side drawer (dialog.drawer-dialog): the one
// pattern for everything that opens (rule 330, owner 2026-12-18). It is
// the window's full height, min(640px, 94vw) wide (520 Narrow, 680 Wide),
// with a 12 px rounded left edge, a shadow, a 53 px head with the title
// and Close, a scrolling body and an optional footer whose buttons sit at
// the right with a status line at the left. It opens with the drawer
// motion (motion.go) and closes at once.
type Drawer struct {
	Node
	// Kind picks one of the page's three drawers (see DrawerKind).
	Kind  DrawerKind
	Width float64 // 520, 640 (default) or 680
	Title string
	// Sub is an optional second head line.
	Sub     string
	OnClose func()
	// Hold, when set, runs on Close, Escape or a backdrop click before the
	// drawer closes; returning true keeps it open, and Hold calls close
	// itself once it may (unsaved entries asked about first).
	Hold func(close func()) bool
	// TitleSize, when set, is the title's size at weight 650 and the
	// Close button's 28 px look (the alerts drawer's 13.12 px head).
	TitleSize float64
	// Fill gives the body the drawer's whole height (a scroll bar only under MinScreenH),
	// for a tool pane whose own list scrolls (History).
	Fill bool
	// Stay keeps a fold open on a press back on the page (the logs).
	Stay bool
	// PaneW is a pane drawer's widest, in place of 1180 px.
	PaneW float64

	ui      *UI
	head    *Box
	text    *Box
	tRow    *Box
	dynHead bool
	title   *Label
	sub     *Label
	close   *Button
	body    *Box
	scroll  *Scroll
	foot    *Box
	status  *Label
	buttons *Box
}

// DrawerKind is which of the page's drawers this is.
type DrawerKind int

const (
	// DrawerDialog is dialog.drawer-dialog: modal, the window's full
	// height, over a backdrop.
	DrawerDialog DrawerKind = iota
	// DrawerFold is a fold opened as a drawer (details.sd-fold-drawer, rule
	// 330): between the top and status bars, min(600px, 92vw) wide, no
	// backdrop, a 40 px head with the fold's name and a small Close.
	DrawerFold
	// DrawerPane is a tool pane over its list (.sd-pane-drawer, Plan
	// settings and History): min(1180px, 100vw - 48px) wide on the page
	// background, with a 44 px head.
	DrawerPane
)

// Drawer widths from the page.
const (
	DrawerNarrow  = 520
	DrawerDefault = 640
	DrawerWide    = 680
	drawerHeadH   = 53
)

// The drawer's colors are the page's light ones; dark uses their twins.
var (
	drawerEdge     = Hex("#cbd5e3")
	drawerFill     = Hex("#ffffff")
	drawerInk      = Hex("#1b2333")
	drawerHeadFill = Hex("#f8fafc")
	drawerLine     = Hex("#e4e8ef")
	drawerTitle    = Hex("#101828")
	drawerFootFill = Hex("#f8f9fb")
	drawerStatus   = Hex("#52647c")
	drawerBackdrop = Color{16, 24, 40, 87} // rgba(16,24,40,.34)
	drawerShadow   = Color{16, 24, 40, 41} // rgba(16,24,40,.16)
)

// NewDrawer makes a drawer around body; footer buttons are optional.
func NewDrawer(title string, body Widget, buttons ...Widget) *Drawer {
	d := &Drawer{Width: DrawerDefault, Title: title}
	d.title = &Label{Text: title, Size: 15, Weight: WeightBold}
	d.title.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(drawerTitle, TwinText) }
	d.sub = &Label{Size: 12}
	d.sub.Hidden = true
	d.sub.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(drawerStatus, TwinText) }
	d.close = SecondaryButton("Close", "", func() {
		if d.OnClose != nil {
			d.OnClose()
		}
	})
	d.tRow = HBox(8, d.title)
	d.tRow.Align = AlignCenter
	text := VBox(2, d.tRow, d.sub)
	text.Grow, text.Shrink = 1, true
	d.text = text
	d.head = HBox(12, text, d.close)
	d.head.Style.Padding = Insets{Top: 12, Right: 16, Bottom: 12, Left: 16}
	d.body = VBox(12, body)
	d.body.Style.Padding = Insets{Top: 14, Right: 16, Bottom: 14, Left: 16}
	d.scroll = NewScroll(d.body)
	d.status = &Label{Size: 12}
	d.status.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(drawerStatus, TwinText) }
	d.status.Grow, d.status.Shrink = 1, true
	d.buttons = HBox(8, buttons...)
	d.foot = HBox(8, d.status, d.buttons)
	d.foot.Style.Padding = Insets{Top: 10, Right: 16, Bottom: 10, Left: 16}
	d.foot.Hidden = len(buttons) == 0
	d.Children = []Widget{d.head, d.scroll, d.foot}
	return d
}

// SetBodyPadding changes the body's padding (a drawer whose own parts
// reach its edges, as the alerts drawer's fixes and pinned pane do).
func (d *Drawer) SetBodyPadding(p Insets) { d.body.Style.Padding = p }

// SetStatus sets the footer's status line (.drawer-foot-status).
func (d *Drawer) SetStatus(s string) { d.status.Text = s }

// SetSub sets the head's second line.
func (d *Drawer) SetSub(s string) {
	d.sub.Text, d.sub.Hidden = s, s == ""
	if s != "" {
		d.dynHead = true
	}
}

// SetHead adds a widget beside the title (a badge) and one under the
// head's lines (the Drive Inspector's drive switch); the head then grows
// to fit them, as .drive-insp-head does.
func (d *Drawer) SetHead(side, below Widget) {
	d.tRow.Children = []Widget{d.title}
	if side != nil {
		d.tRow.Children = append(d.tRow.Children, side)
	}
	d.text.Children = []Widget{d.tRow, d.sub}
	if below != nil {
		d.text.Children = append(d.text.Children, below)
		d.text.Gap = 4
	}
	d.dynHead = true
	d.sub.Wrap = true
	d.head.Align = AlignStart
}

// SetFootLead puts lead at the footer's left (the page's margin-right:auto
// button, Set up this computer…) and, when status is not nil, uses it as
// the footer's status line in place of SetStatus's.
func (d *Drawer) SetFootLead(lead Widget, status *Label) {
	st := Widget(d.status)
	if status != nil {
		status.Grow, status.Shrink = 1, true
		st = status
	}
	d.foot.Children = []Widget{lead, st, d.buttons}
	d.foot.Align = AlignCenter
}

// Reveal scrolls the body so w shows (rpCheckFocus's scrollIntoView with
// block center) and gives it focus when it takes focus.
func (d *Drawer) Reveal(x *Ctx, w Widget) {
	if w == nil || !Visible(w) {
		return
	}
	b := w.Base().Bounds
	view := d.scroll.Bounds
	top := b.Y - view.Y + d.scroll.Offset
	mid := top + b.H/2 - view.H/2
	d.scroll.ScrollTo(x, math.Max(0, mid), math.Max(0, mid)+view.H)
	if w.Base().Focusable {
		x.Focus(w)
	}
}

// SetTitle changes the drawer's title.
func (d *Drawer) SetTitle(s string) { d.Title, d.title.Text = s, s }

// SetButtons replaces the footer buttons.
func (d *Drawer) SetButtons(b ...Widget) {
	d.buttons.Children = b
	d.foot.Hidden = len(b) == 0
}

// Place puts the drawer at the window's right edge.
func (d *Drawer) Place(x *Ctx, win Rect) Rect {
	top := 40.0
	if x != nil && x.UI != nil {
		top += x.UI.TopInset
	}
	switch d.Kind {
	case DrawerFold:
		w := math.Min(600, win.W*0.92)
		return Rect{win.Right() - w, win.Y + top, w, win.H - top - 24}
	case DrawerPane:
		w := 1180.0
		if d.PaneW > 0 {
			w = d.PaneW
		}
		w = math.Min(w, win.W-48)
		return Rect{win.Right() - w, win.Y + top, w, win.H - top - 24}
	}
	w := math.Min(d.Width, math.Floor(win.W*0.94))
	return Rect{win.Right() - w, win.Y, w, win.H}
}

// Overlay returns the modal overlay that shows the drawer; Escape and a
// click on the backdrop close it.
func (d *Drawer) Overlay() *Overlay {
	o := &Overlay{Widget: d, Modal: d.Kind == DrawerDialog, Place: d.Place, Motion: MotionDrawer, Backdrop: drawerBackdrop}
	if d.Kind != DrawerDialog {
		// Folds and tool panes (Plan settings) belong to the tool under
		// them: the window's keys still work over them, and Escape, a press
		// back on the page and a change of tool or tab close them.
		o.PassShortcuts, o.ToolScoped, o.Flyout, o.Stay = true, true, true, d.Stay
		o.closeHook = func() bool {
			if d.OnClose == nil {
				return false
			}
			d.OnClose()
			return true
		}
		o.Dismiss = func() {
			if x := d.ui; x != nil {
				x.shut(o)
			} else if d.OnClose != nil {
				d.OnClose()
			}
		}
	}
	if d.Kind == DrawerDialog {
		o.Dismiss = func() {
			if d.OnClose != nil {
				d.OnClose()
			}
		}
	}
	return o
}

// Open shows the drawer in x's window and returns how to close it; Close
// and (for dialog drawers) Escape or the backdrop close it.
func (d *Drawer) Open(x *Ctx) (close func()) {
	if x == nil || x.UI == nil {
		return func() {}
	}
	o := d.Overlay()
	prev := d.OnClose
	done := false
	shut := func() {
		if done {
			return
		}
		done = true
		x.UI.CloseOverlay(o)
		if prev != nil {
			prev()
		}
		d.OnClose = prev
	}
	d.OnClose = func() {
		if d.Hold != nil && !done && d.Hold(shut) {
			return
		}
		shut()
	}
	x.UI.Open(o)
	return d.OnClose
}

func (d *Drawer) Measure(_ *Ctx, avail Size) Size { return Size{d.Width, avail.H} }

func (d *Drawer) headH() float64 {
	switch d.Kind {
	case DrawerFold:
		return 40
	case DrawerPane:
		return 44
	}
	return drawerHeadH
}

func (d *Drawer) style() {
	if d.TitleSize > 0 {
		d.title.Size, d.title.Weight = d.TitleSize, WeightSemibold
		d.sub.Size = 10.5
		d.close.Height, d.close.ExactHeight, d.close.FontSize = 28, true, 12
	}
	switch d.Kind {
	case DrawerFold:
		d.title.Size, d.title.Weight = 13, WeightSemibold
		d.head.Style.Padding = Insets{Top: 6, Right: 14, Bottom: 6, Left: 14}
		d.body.Style.Padding = Insets{Top: 10, Right: 14, Bottom: 14, Left: 14}
		d.close.Height = 24
	case DrawerPane:
		d.title.Size, d.title.Weight = 14, WeightSemibold
		d.head.Style.Padding = Insets{Top: 0, Right: 12, Bottom: 0, Left: 12}
		d.body.Style.Padding = Insets{Top: 8, Right: 12, Bottom: 12, Left: 12}
	}
}

func (d *Drawer) Layout(x *Ctx, r Rect) {
	d.title.Text = d.Title
	d.style()
	d.Bounds, d.ui = r, x.UI
	in := Rect{r.X + 1, r.Y, r.W - 1, r.H}
	hh := d.headH()
	if d.dynHead {
		hh = math.Max(hh, MeasureOf(x, d.head, Size{in.W, math.Inf(1)}).H+1)
	}
	d.head.Layout(x, Rect{in.X, in.Y, in.W, hh - 1})
	y := in.Y + hh
	bottom := in.Bottom()
	if !d.foot.Hidden {
		fh := math.Max(49, MeasureOf(x, d.foot, Size{in.W, math.Inf(1)}).H)
		d.foot.Layout(x, Rect{in.X, bottom - fh + 1, in.W, fh - 1})
		bottom -= fh
	}
	area := Rect{in.X, y, in.W, math.Max(0, bottom-y)}
	d.scroll.MinH = 0
	if d.Fill {
		// The tool fills the drawer; only a very short window scrolls it.
		d.scroll.MinH = MinScreenH
	}
	d.scroll.Layout(x, area)
}

func (d *Drawer) Paint(x *Ctx, c Canvas) {
	if d.Kind != DrawerDialog {
		d.paintFlat(x, c)
		return
	}
	t := x.Theme
	r := d.Bounds
	// box-shadow: -12px 0 36px: the edge's blur, strip by strip.
	for i := 1; i <= 60; i++ {
		edge := r.X - 12
		px := r.X - float64(i)
		a := 0.5 * math.Erfc((edge-px)/(18*math.Sqrt2))
		if px > edge {
			a = 1 - 0.5*math.Erfc((px-edge)/(18*math.Sqrt2))
		}
		if a > 0.004 {
			c.FillRect(Rect{px, r.Y, 1, r.H}, drawerShadow.WithAlpha(a))
		}
	}
	fill := t.Themed(drawerFill, TwinFill)
	c.FillRoundRect(Rect{r.X, r.Y, r.W + 12, r.H}, 12, fill)
	c.PushClip(r)
	hb := d.head.Bounds
	c.FillRect(Rect{hb.X, hb.Y, hb.W, hb.H}, t.Themed(drawerHeadFill, TwinFill))
	c.FillRect(Rect{hb.X, hb.Bottom(), hb.W, 1}, t.Themed(drawerLine, TwinFill))
	if !d.foot.Hidden {
		fb := d.foot.Bounds
		c.FillRect(Rect{fb.X, fb.Y - 1, fb.W, 1}, t.Themed(drawerLine, TwinFill))
		c.FillRect(fb, t.Themed(drawerFootFill, TwinFill))
	}
	PaintChildren(x, c, &d.Node)
	c.PopClip()
	// The left border follows the rounded corners.
	c.PushClip(Rect{r.X, r.Y, 13, r.H})
	c.StrokeRoundRect(Rect{r.X, r.Y, r.W + 12, r.H}, 12, 1, t.Themed(drawerEdge, TwinFill))
	c.PopClip()
}

func (d *Drawer) Event(_ *Ctx, e *Event) bool {
	// Escape inside a fold or pane drawer closes it (dialog drawers close
	// through their overlay's Dismiss).
	if e.Kind == KeyDown && e.Key == KeyEscape && d.Kind != DrawerDialog && d.OnClose != nil {
		d.OnClose()
		return true
	}
	return false
}

// SecondaryButton is the page's .secondary-button: 28 px high, 0 9 px
// padding, 500 12 px text, surface fill and line-strong edge.
func SecondaryButton(text, icon string, onClick func()) *Button {
	b := NewButton(text, icon, BtnSecondary, onClick)
	b.Small, b.Height, b.ExactHeight, b.PadX, b.FontSize, b.Weight = true, 28, true, 9, 12, 500
	b.IconSize, b.Gap = 14, 6
	return b
}

// paintFlat draws the fold and pane drawers: square, a 1 px line at the
// left and a -8px 0 24px shadow, in the Stage tokens.
func (d *Drawer) paintFlat(x *Ctx, c Canvas) {
	t := x.Theme // the page's drawer frame is in the Stage tokens
	if x.UI != nil {
		t = x.UI.Ctx.Theme
	}
	r := d.Bounds
	shadow := Color{16, 24, 40, 36} // rgba(16,24,40,.14)
	for i := 1; i <= 40; i++ {
		edge := r.X - 8
		px := r.X - float64(i)
		a := 0.5 * math.Erfc((edge-px)/(12*math.Sqrt2))
		if px > edge {
			a = 1 - 0.5*math.Erfc((px-edge)/(12*math.Sqrt2))
		}
		if a > 0.004 {
			c.FillRect(Rect{px, r.Y, 1, r.H}, shadow.WithAlpha(a))
		}
	}
	fill := t.Surface
	if d.Kind == DrawerPane {
		fill = t.BgToken
	}
	c.FillRect(r, fill)
	hb := d.head.Bounds
	c.FillRect(hb, t.Surface)
	c.FillRect(Rect{hb.X, hb.Bottom(), hb.W, 1}, t.LineToken)
	c.PushClip(r)
	PaintChildren(x, c, &d.Node)
	c.PopClip()
	c.FillRect(Rect{r.X, r.Y, 1, r.H}, t.LineToken)
}
