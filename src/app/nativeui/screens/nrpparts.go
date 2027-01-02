package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// The parts of the Native replication window (#nativeCopy) that only it
// has: its drawings, the Source to Destination card and the method cards.

const (
	nrpServerMark = "M3 4h18v6H3zM3 14h18v6H3zM6 7h2m-2 10h2"
	nrpArrowMark  = "M3 12h17m-6-6 6 6-6 6"
)

var nrpMarks = map[string]string{
	"storage-replica": "M3 14l3-9h12l3 9v5H3zM3 14h18m-4 2.6h1m-5 0h1",
	"sql":             "M4 6a8 3 0 0 1 16 0v12a8 3 0 0 1-16 0zM4 6a8 3 0 0 0 16 0M4 12a8 3 0 0 0 16 0",
	"exchange":        "M3 5h18v14H3zM3 6l9 7 9-7M3 18l6-7m12 7-6-7",
}

func nrpAccent(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#2563eb"), ui.TwinText) }

// drawMark draws a 24-unit drawing scaled into r.
func drawMark(c ui.Canvas, path string, r ui.Rect, col ui.Color, stroke float64) {
	k := 16.0 / 24
	ui.DrawIcon(c, path, ui.Rect{X: r.X, Y: r.Y, W: r.W * k, H: r.H * k}, col, stroke)
}

// nrpMark is one drawing, 21 px in the accent color.
type nrpMark struct {
	ui.Node
	path string
}

func (m *nrpMark) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 21, H: 21} }
func (m *nrpMark) Layout(_ *ui.Ctx, r ui.Rect)      { m.Bounds = r }
func (m *nrpMark) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (m *nrpMark) Paint(x *ui.Ctx, c ui.Canvas) {
	b := m.Bounds
	drawMark(c, m.path, ui.Rect{X: b.X, Y: b.Y + (b.H-21)/2, W: 21, H: 21}, nrpAccent(x), 1.53)
}

// nrpSmall is the window's small gray text over or under a name.
func nrpSmall(text string) *ui.Label {
	l := mutedVar(ui.Text(text, 11.83, ui.WeightNormal, ui.ToneMuted))
	l.LineHeight, l.Wrap = 1.4, true
	return l
}

func nrpStrong(text string, size float64) *ui.Label {
	l := ui.Text(text, size, ui.WeightSemibold, ui.ToneText)
	l.LineHeight, l.Wrap = 1.4, true
	return l
}

// nrpRoute is .nrp-route: the two servers with an arrow between them.
func nrpRoute(src, dst string) []ui.Widget {
	side := func(cap, name string) ui.Widget {
		row := ui.HBox(11, &nrpMark{path: nrpServerMark}, grow(ui.VBox(0, nrpSmall(cap), nrpStrong(name, 13))))
		row.Align = ui.AlignCenter
		row.Grow = 1
		row.Base().MinW = 0
		return row
	}
	return []ui.Widget{side("Source", src), &nrpMark{path: nrpArrowMark}, side("Destination", dst)}
}

func nrpRouteStyle(x *ui.Ctx) ui.Style {
	return ui.Style{Background: softBlue(x), GradTo: x.Theme.Panel, Deg: 100, Border: x.Theme.Border, BorderW: 1, Radius: 12,
		Padding: ui.Insets{Top: 13, Right: 16, Bottom: 13, Left: 16}}
}

// nrpChoice is .nrp-choice: a method with its drawing, a round mark at the
// right and a line about what was found.
type nrpChoice struct {
	ui.Node
	path, title, desc string
	on                bool
	onPick            func()
}

func (b *nrpChoice) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: 83}
}
func (b *nrpChoice) Layout(_ *ui.Ctx, r ui.Rect) { b.Bounds = r }

// KeyParts is the card itself.
func (b *nrpChoice) KeyParts() []ui.Rect { return []ui.Rect{b.Bounds} }

func (b *nrpChoice) Event(_ *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.MouseDown && b.onPick != nil {
		b.onPick()
		return true
	}
	return false
}

func (b *nrpChoice) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r, blue := x.Theme, b.Bounds, nrpAccent(x)
	fill, line, ink, w := t.Panel, t.Border, t.Text, 1.0
	if x.Hovered(b) {
		line = blue
	}
	if b.on {
		fill, line, ink, w = softBlue(x), blue, blue, 2
	}
	c.FillRoundRect(r, 11, fill)
	c.StrokeRoundRect(r, 11, w, line)
	name, small := t.SansFont(13, ui.WeightBold), t.SansFont(11.83, ui.WeightNormal)
	left, right := r.X+13, r.Right()-13
	top := r.Y + (r.H-43.5)/2
	drawMark(c, b.path, ui.Rect{X: left, Y: top, W: 21, H: 21}, blue, 1.53)
	dot := ui.Rect{X: right - 13, Y: top + 4, W: 13, H: 13}
	if b.on {
		c.FillRoundRect(dot, 6.5, blue)
		c.FillRoundRect(dot.Inset(ui.Uniform(4)), 2.5, ui.Hex("#ffffff"))
	} else {
		c.StrokeRoundRect(dot, 6.5, 1, t.Border)
	}
	c.PushClip(r)
	textW := math.Max(0, dot.X-7-(left+28))
	ui.TextCentered(c, name, ink, left+28, ui.Rect{X: left + 28, Y: top, W: textW, H: 21}, b.title)
	ui.TextCentered(c, small, t.Muted, left, ui.Rect{X: left, Y: top + 27, W: math.Max(0, right-left), H: 16.5}, b.desc)
	c.PopClip()
}

// nrpField is a field of this window: its name in semibold over the input.
func nrpField(label string, w ui.Widget) ui.Widget {
	l := ui.Text(label, 12.48, ui.WeightSemibold, ui.ToneText)
	l.Wrap = true
	return ui.VBox(5, l, w)
}

// nrpFold is a fold of this window: it opens as a right-side drawer.
func nrpFold(text string, open func()) ui.Widget {
	l := foldText(text, 13, true, "#2563eb", open)
	l.Size = 13
	return ui.HBox(0, l, ui.Spacer())
}
