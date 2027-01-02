package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// setWin is #settingsDialog's frame: a 12 px rounded white window with
// its 53 px head (Settings and a text Close), the 210 px category list on
// #f8f9fb and the scrolling pane; it is 460 px tall below the head unless
// a panel needs more, and at most the window's height less 90 px.
type setWin struct {
	ui.Node
	s     *Settings
	close *ui.Button
	nav   *setNav
	pane  *ui.Scroll
	body  *ui.Box
}

const setHeadH, setNavW, setShellMinH = 53.0, 210.0, 460.0

func newSetWin(s *Settings, tabs []setNavItem, panels []ui.Widget) *setWin {
	w := &setWin{s: s}
	w.close = setButton("Close", false, s.Close)
	w.nav = &setNav{s: s, items: tabs}
	w.nav.Focusable = true
	w.nav.Label = "Settings categories"
	w.body = ui.VBox(0, panels...)
	w.body.Style.Padding = ui.Insets{Top: 16, Right: 20, Bottom: 16, Left: 20}
	w.pane = ui.NewScroll(w.body)
	w.pane.BarW = 15
	w.Children = []ui.Widget{w.close, w.nav, w.pane}
	return w
}

func (w *setWin) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	width := math.Min(900, avail.W)
	ph := ui.MeasureOf(x, w.body, ui.Size{W: width - 2 - setNavW, H: math.Inf(1)}).H
	nh := w.nav.natural(x)
	h := math.Max(setShellMinH, math.Max(ph, nh))
	if !math.IsInf(avail.H, 1) {
		h = math.Min(h, avail.H-setHeadH-2)
	}
	return ui.Size{W: width, H: setHeadH + 2 + h}
}

func (w *setWin) Layout(x *ui.Ctx, r ui.Rect) {
	w.Bounds = r
	cs := ui.MeasureOf(x, w.close, ui.Size{W: r.W, H: math.Inf(1)})
	w.close.Layout(x, ui.Rect{X: r.Right() - 1 - 18 - cs.W, Y: r.Y + 1 + math.Round((setHeadH-1-cs.H)/2), W: cs.W, H: cs.H})
	in := ui.Rect{X: r.X + 1, Y: r.Y + 1 + setHeadH, W: r.W - 2, H: r.H - 2 - setHeadH}
	w.nav.Layout(x, ui.Rect{X: in.X, Y: in.Y, W: setNavW, H: in.H})
	w.pane.Layout(x, ui.Rect{X: in.X + setNavW, Y: in.Y, W: in.W - setNavW, H: in.H})
}

func (w *setWin) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	r := w.Bounds
	// The same drop shadow as the other native windows (ui.Dialog).
	ui.BoxShadow(c, r, 12, 18, 50, ui.Color{R: 15, G: 23, B: 42, A: 71})
	c.FillRoundRect(r, 12, t.Surface)
	// The category list's fill follows the window's rounded bottom-left corner.
	nav := t.Themed(ui.Hex("#f8f9fb"), ui.TwinFill)
	top := r.Y + 1 + setHeadH
	c.FillRoundRect(ui.Rect{X: r.X + 1, Y: top, W: setNavW + 12, H: r.Bottom() - 1 - top}, 11, nav)
	c.FillRect(ui.Rect{X: r.X + 1, Y: top, W: setNavW + 12, H: 12}, nav)
	c.FillRect(ui.Rect{X: r.X + 1 + setNavW, Y: top, W: 12, H: r.Bottom() - 1 - top}, t.Surface)
	c.StrokeRoundRect(r, 12, 1, t.Themed(ui.Hex("#d6dce5"), ui.TwinFill))
	c.FillRect(ui.Rect{X: r.X + 1, Y: r.Y + setHeadH, W: r.W - 2, H: 1}, t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
	f := t.SansFont(13.12, ui.WeightBold)
	ui.TextCentered(c, f, t.Ink, r.X+19, ui.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: setHeadH - 1}, "Settings")
	c.PushClip(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H})
	ui.PaintChildren(x, c, &w.Node)
	c.PopClip()
}

// A modal window keeps every press of the mouse for itself. A key its controls
// don't use goes on, so Tab moves and Ctrl+Plus zooms (ui.Dialog).
func (w *setWin) Event(_ *ui.Ctx, e *ui.Event) bool { return e.Kind != ui.KeyDown }

// setNavItem is one category of the list.
type setNavItem struct{ id, label, icon string }

// setNav is .set-nav: 35 px entries (7/10 px padding, a 16 px icon and
// 11 px text, 8 px radius) with the chosen one on #e3ebfb in #1d4ed8, and
// Open Alerts… at the foot under a line.
type setNav struct {
	ui.Node
	s     *Settings
	items []setNavItem
	rects []ui.Rect
	alert ui.Rect
	hover int
}

const setNavItemTextX = 36.0

func (n *setNav) itemH(x *ui.Ctx, label string) float64 {
	f := x.Theme.SansFont(11, 500)
	lines := ui.WrapText(x, f, label, 193-setNavItemTextX-10)
	return 14 + 15.5*float64(len(lines)) + 5.5
}

func (n *setNav) natural(x *ui.Ctx) float64 {
	h := 10.0
	for _, it := range n.items {
		h += n.itemH(x, it.label) + 1
	}
	return h + 20 + 35 + 10
}

func (n *setNav) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: setNavW, H: avail.H} }

func (n *setNav) Layout(x *ui.Ctx, r ui.Rect) {
	n.Bounds = r
	n.rects = n.rects[:0]
	y := r.Y + 10
	for _, it := range n.items {
		h := math.Round(n.itemH(x, it.label))
		n.rects = append(n.rects, ui.Rect{X: r.X + 8, Y: y, W: r.W - 17, H: h})
		y += h + 1
	}
	n.alert = ui.Rect{X: r.X + 8, Y: r.Bottom() - 10 - 35, W: r.W - 17, H: 35}
}

func (n *setNav) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	r := n.Bounds
	c.FillRect(ui.Rect{X: r.Right() - 1, Y: r.Y, W: 1, H: r.H}, t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
	hovered := x.Hovered(n)
	for i, it := range n.items {
		n.paintItem(x, c, n.rects[i], it.label, it.icon, it.id == n.s.tab, hovered && n.hover == i)
	}
	if n.s.o.OpenAlerts != nil {
		c.FillRect(ui.Rect{X: r.X + 8, Y: n.alert.Y - 9, W: r.W - 17, H: 1}, t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
		n.paintItem(x, c, n.alert, "Open Alerts…", "bell", false, hovered && n.hover == len(n.items))
	}
}

func (n *setNav) paintItem(x *ui.Ctx, c ui.Canvas, b ui.Rect, label, icon string, on, hover bool) {
	t := x.Theme
	text, ico := t.Themed(ui.Hex("#344054"), ui.TwinText), t.Themed(ui.Hex("#667085"), ui.TwinText)
	weight := 500
	switch {
	case on:
		c.FillRoundRect(b, 8, t.Themed(ui.Hex("#e3ebfb"), ui.TwinFill))
		c.StrokeRoundRect(b, 8, 1, t.Themed(ui.Hex("#d1dff8"), ui.TwinFill))
		text, ico, weight = t.Themed(ui.Hex("#1d4ed8"), ui.TwinText), t.Themed(ui.Hex("#2563eb"), ui.TwinText), ui.WeightSemibold
	case hover:
		c.FillRoundRect(b, 8, t.Themed(ui.Hex("#eef2f7"), ui.TwinFill))
	}
	ui.Icon(c, icon, ui.Rect{X: b.X + 11, Y: b.Y + (b.H-19)/2, W: 16, H: 16}, ico)
	f := t.SansFont(11, weight)
	lines := ui.WrapText(x, f, label, b.W-setNavItemTextX-10)
	y := b.Y + math.Round((b.H-15.5*float64(len(lines)))/2)
	for _, l := range lines {
		c.Text(f, text, b.X+setNavItemTextX, y+1, l)
		y += 15.5
	}
}

// KeyParts are the Tab stops: the open category, whose neighbors the arrow
// keys reach, and Open Alerts….
func (n *setNav) KeyParts() []ui.Rect {
	var parts []ui.Rect
	for i, r := range n.rects {
		if n.items[i].id == n.s.tab {
			parts = append(parts, r)
		}
	}
	if n.s.o.OpenAlerts != nil {
		parts = append(parts, n.alert)
	}
	return parts
}

func (n *setNav) at(p ui.Point) int {
	for i, r := range n.rects {
		if r.Contains(p) {
			return i
		}
	}
	if n.s.o.OpenAlerts != nil && n.alert.Contains(p) {
		return len(n.items)
	}
	return -1
}

func (n *setNav) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		i := n.at(e.Pos)
		if i != n.hover {
			n.hover = i
			x.Invalidate()
		}
		n.Cursor = ui.CursorArrow
		if i >= 0 {
			n.Cursor = ui.CursorHand
		}
		return true
	case ui.MouseLeave:
		n.hover = -1
		x.Invalidate()
		return true
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.MouseUp:
		if e.Button != ui.ButtonLeft {
			return true
		}
		i := n.at(e.Pos)
		switch {
		case i >= 0 && i < len(n.items):
			n.s.Show(n.items[i].id)
		case i == len(n.items):
			open := n.s.o.OpenAlerts
			n.s.Close()
			open()
		}
		return true
	case ui.KeyDown:
		if x.FocusedPart(n) > 0 {
			return false // Open Alerts… is no category
		}
		cur := 0
		for i, it := range n.items {
			if it.id == n.s.tab {
				cur = i
			}
		}
		switch e.Key {
		case ui.KeyArrowDown, ui.KeyArrowRight:
			cur = (cur + 1) % len(n.items)
		case ui.KeyArrowUp, ui.KeyArrowLeft:
			cur = (cur + len(n.items) - 1) % len(n.items)
		case ui.KeyHome:
			cur = 0
		case ui.KeyEnd:
			cur = len(n.items) - 1
		default:
			return false
		}
		n.s.Show(n.items[cur].id)
		return true
	}
	return false
}
