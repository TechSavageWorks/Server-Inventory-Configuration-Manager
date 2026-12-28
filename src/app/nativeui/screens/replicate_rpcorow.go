package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// rpcoLine is .rpco-row: a step's name at the left and its badge at the
// right; when both don't fit on one line, the badge goes under the name,
// and each wraps when it is too long by itself.
type rpcoLine struct {
	ui.Node
	name  *ui.Label
	badge *ui.Box
	stack bool
}

// rpcoRowW is rpcoRow in the windows that show it at 13 px.
func rpcoRowW(title, label, tone string) ui.Widget {
	return rpcoRowSize(title, label, tone, 13, 13)
}

// rpcoRowSize is rpcoRow with the size its window's text has.
func rpcoRowSize(title, label, tone string, size, least float64) ui.Widget {
	b := rpcoBadge(label, tone)
	t := ui.Text(title, size, ui.WeightNormal, ui.ToneText)
	t.FzMin, t.Wrap = least, true
	r := &rpcoLine{name: t, badge: b}
	r.Children = []ui.Widget{t, b}
	return r
}

// rpcoBadge is .rpco-badge: a word on a soft fill with square-ish corners.
func rpcoBadge(label, tone string) *ui.Box {
	col := rpcoBadgeColors[tone]
	l := &ui.Label{Text: label, Size: 12, FzMin: 12, Weight: ui.WeightSemibold, Wrap: true, ColorFn: func(x *ui.Ctx) ui.Color { return x.Theme.Themed(col.Ink, ui.TwinText) }}
	b := ui.VBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(col.Fill, ui.TwinFill), Radius: 6, Padding: ui.Insets{Top: 3, Right: 8, Bottom: 3, Left: 8}}
	}
	return b
}

// parts are the two parts' sizes at width w and whether they stack.
func (r *rpcoLine) parts(x *ui.Ctx, w float64) (name, badge ui.Size, stack bool) {
	free := ui.Size{W: math.Inf(1), H: math.Inf(1)}
	name, badge = ui.MeasureOf(x, r.name, free), ui.MeasureOf(x, r.badge, free)
	// A hair of room keeps rounding from wrapping a text that fits.
	name.W, badge.W = math.Ceil(name.W)+1, math.Ceil(badge.W)+1
	if name.W+8+badge.W <= w+0.5 {
		return name, badge, false
	}
	at := ui.Size{W: w, H: math.Inf(1)}
	if name.W > w+1 {
		name = ui.MeasureOf(x, r.name, at)
	}
	if badge.W > w+1 {
		badge = ui.MeasureOf(x, r.badge, at)
	}
	return name, badge, true
}

func (r *rpcoLine) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	n, b, stack := r.parts(x, avail.W)
	if stack {
		return ui.Size{W: math.Min(avail.W, math.Max(n.W, b.W)), H: n.H + 8 + b.H + 13}
	}
	return ui.Size{W: n.W + 8 + b.W, H: math.Max(n.H, b.H) + 13}
}

func (r *rpcoLine) Layout(x *ui.Ctx, at ui.Rect) {
	r.Bounds = at
	n, b, stack := r.parts(x, at.W)
	top := at.Y + 6
	if stack {
		r.name.Layout(x, ui.Rect{X: at.X, Y: top, W: math.Min(at.W, n.W), H: n.H})
		r.badge.Layout(x, ui.Rect{X: at.X, Y: top + n.H + 8, W: math.Min(at.W, b.W), H: b.H})
		return
	}
	h := math.Max(n.H, b.H)
	r.name.Layout(x, ui.Rect{X: at.X, Y: top + (h-n.H)/2, W: n.W, H: n.H})
	r.badge.Layout(x, ui.Rect{X: at.Right() - b.W, Y: top + (h-b.H)/2, W: b.W, H: b.H})
}

func (r *rpcoLine) Event(*ui.Ctx, *ui.Event) bool { return false }

func (r *rpcoLine) Paint(x *ui.Ctx, c ui.Canvas) {
	b := r.Bounds
	c.FillRect(ui.Rect{X: b.X, Y: b.Bottom() - 1, W: b.W, H: 1}, ui.Color{R: 130, G: 145, B: 165, A: 56}) // rgba(130,145,165,.22)
	ui.PaintChildren(x, c, &r.Node)
}
