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
	Width float64 // 520, 640 (default) or 680
	Title string
	// Sub is an optional second head line.
	Sub     string
	OnClose func()

	head    *Box
	title   *Label
	sub     *Label
	close   *Button
	body    *Box
	scroll  *Scroll
	foot    *Box
	status  *Label
	buttons *Box
}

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
	text := VBox(2, d.title, d.sub)
	text.Grow, text.Shrink = 1, true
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

// SetStatus sets the footer's status line (.drawer-foot-status).
func (d *Drawer) SetStatus(s string) { d.status.Text = s }

// SetSub sets the head's second line.
func (d *Drawer) SetSub(s string) { d.sub.Text, d.sub.Hidden = s, s == "" }

// SetButtons replaces the footer buttons.
func (d *Drawer) SetButtons(b ...Widget) {
	d.buttons.Children = b
	d.foot.Hidden = len(b) == 0
}

// Place puts the drawer at the window's right edge.
func (d *Drawer) Place(_ *Ctx, win Rect) Rect {
	w := math.Min(d.Width, math.Floor(win.W*0.94))
	return Rect{win.Right() - w, win.Y, w, win.H}
}

// Overlay returns the modal overlay that shows the drawer; Escape and a
// click on the backdrop close it.
func (d *Drawer) Overlay() *Overlay {
	o := &Overlay{Widget: d, Modal: true, Place: d.Place, Motion: MotionDrawer, Backdrop: drawerBackdrop}
	o.Dismiss = func() {
		if d.OnClose != nil {
			d.OnClose()
		}
	}
	return o
}

func (d *Drawer) Measure(_ *Ctx, avail Size) Size { return Size{d.Width, avail.H} }

func (d *Drawer) Layout(x *Ctx, r Rect) {
	d.title.Text = d.Title
	d.Bounds = r
	in := Rect{r.X + 1, r.Y, r.W - 1, r.H}
	d.head.Layout(x, Rect{in.X, in.Y, in.W, drawerHeadH - 1})
	y := in.Y + drawerHeadH
	bottom := in.Bottom()
	if !d.foot.Hidden {
		fh := math.Max(49, MeasureOf(x, d.foot, Size{in.W, math.Inf(1)}).H)
		d.foot.Layout(x, Rect{in.X, bottom - fh + 1, in.W, fh - 1})
		bottom -= fh
	}
	d.scroll.Layout(x, Rect{in.X, y, in.W, math.Max(0, bottom-y)})
}

func (d *Drawer) Paint(x *Ctx, c Canvas) {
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

func (d *Drawer) Event(*Ctx, *Event) bool { return false }

// SecondaryButton is the page's .secondary-button: 28 px high, 0 9 px
// padding, 500 12 px text, surface fill and line-strong edge.
func SecondaryButton(text, icon string, onClick func()) *Button {
	b := NewButton(text, icon, BtnSecondary, onClick)
	b.Small, b.Height, b.ExactHeight, b.PadX, b.FontSize, b.Weight = true, 28, true, 9, 12, 500
	b.IconSize, b.Gap = 14, 6
	return b
}
