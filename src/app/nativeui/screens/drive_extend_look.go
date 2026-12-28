package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// The parts of #growDialog that only it has: its fields, its drawing of the
// disk and its footer.

// growText is the window's text: size with the window, never under the
// page's max(12px, …) for 13 px text and max(13px, …) for 14.
func growText(s string, size float64, weight int, ink string) *ui.Label {
	l := bodyText(s, size, weight, ink)
	l.FzMin = size - 1
	return l
}

// growGap is --g-gap: 1.5% of the window's height, 9 px in a short one.
func growGap(x *ui.Ctx) float64 {
	h := x.WindowSize().H
	if h <= 760 {
		return 9
	}
	return math.Min(15, math.Max(10, h*0.015))
}

// growField is #growDialog .vm-field: a bold name over a 35 px box.
func growField(label string, w ui.Widget) ui.Widget {
	switch f := w.(type) {
	case *ui.TextField:
		f.Height, f.FontSize, f.Pad = 35, 13, 10
	case *ui.Select:
		f.Height, f.FontSize, f.SolidOff = 35, 13, true
	}
	l := ui.Text(label, 13, ui.WeightSemibold, ui.ToneText)
	l.Wrap, l.FzMin = true, 12
	return ui.VBox(5, l, w)
}

// growBtn gives a button the window's 35 px height.
func growBtn(b *ui.Button) *ui.Button {
	b.Height, b.ExactHeight, b.PadX = 35, true, 11
	return b
}

// growPreset is #growPresets button.
func growPreset(b *ui.Button) {
	b.Height, b.ExactHeight, b.PadX, b.Weight, b.Ink = 25, true, 9, ui.WeightSemibold, ui.Hex("#345073")
	b.Pressed = &growPressed
}

// growPressed is the Extend window's chosen size (aria-pressed).
var growPressed = ui.ChipColors{Ink: ui.Hex("#144da5"), Fill: ui.Hex("#e9f2ff"), Border: ui.Hex("#7ca8f0")}

func growRow(kids ...ui.Widget) *ui.Box {
	b := endRow(kids...)
	b.Gap = 10
	return b
}

// growSizes is #growSettings: the size, one part, beside the buttons and
// the slider, two parts, and Use available space.
type growSizes struct{ ui.Node }

func (g *growSizes) cols(x *ui.Ctx, w float64) (a, b, c float64) {
	c = math.Max(158, ui.MeasureOf(x, g.Children[2], ui.Size{W: w, H: 100}).W)
	free := w - c - 34
	a = math.Max(168, free/3)
	return a, math.Max(0, free-a), c
}

func (g *growSizes) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	a, b, c := g.cols(x, avail.W)
	h := 0.0
	for i, w := range []float64{a, b, c} {
		h = math.Max(h, ui.MeasureOf(x, g.Children[i], ui.Size{W: w, H: avail.H}).H)
	}
	return ui.Size{W: avail.W, H: h}
}

func (g *growSizes) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	a, b, c := g.cols(x, r.W)
	left := r.X
	for i, w := range []float64{a, b, c} {
		h := ui.MeasureOf(x, g.Children[i], ui.Size{W: w, H: r.H}).H
		g.Children[i].Layout(x, ui.Rect{X: left, Y: r.Bottom() - h, W: w, H: h})
		left += w + 17
	}
}
func (g *growSizes) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *growSizes) Event(*ui.Ctx, *ui.Event) bool { return false }

// growPanel is .grow-layout and #growSignIn: a softly tinted card.
func growPanel() *ui.Box {
	b := ui.VBox(0)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		side := math.Min(18, math.Max(11, x.WindowSize().W*0.016))
		return ui.Style{Padding: ui.Sym(growGap(x), side), Radius: 13, BorderW: 1, Border: x.Theme.Themed(ui.Hex("#cbddf5"), ui.TwinFill),
			Background: x.Theme.Themed(ui.Hex("#f8fbff"), ui.TwinFill), GradTo: x.Theme.Themed(ui.Hex("#ebf4ff"), ui.TwinFill), Deg: 115}
	}
	return b
}

// growSpace keeps --g-gap above and below w while it shows.
func growSpace(w ui.Widget) ui.Widget { return &growMargin{Node: kid(w), below: true} }

// growAbove keeps --g-gap above w while it shows.
func growAbove(w ui.Widget) ui.Widget { return &growMargin{Node: kid(w)} }

func kid(w ui.Widget) ui.Node { return ui.Node{Children: []ui.Widget{w}} }

type growMargin struct {
	ui.Node
	below bool
}

func (m *growMargin) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	g := growGap(x)
	if !ui.Visible(m.Children[0]) {
		return ui.Size{W: avail.W}
	}
	s := ui.MeasureOf(x, m.Children[0], avail)
	s.H += g
	if m.below {
		s.H += g
	}
	return s
}

func (m *growMargin) Layout(x *ui.Ctx, r ui.Rect) {
	m.Bounds = r
	g := growGap(x)
	r.Y, r.H = r.Y+g, math.Max(0, r.H-g)
	if m.below {
		r.H = math.Max(0, r.H-g)
	}
	m.Children[0].Layout(x, r)
}
func (m *growMargin) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &m.Node) }
func (m *growMargin) Event(*ui.Ctx, *ui.Event) bool { return false }

// growAfterRow is the drawing's second row, 5 px under the first.
func growAfterRow(row *ui.Box) ui.Widget {
	row.Style.Padding.Top = 5
	return row
}

// growWarn is #growWarning and #growBackupRow.
func growWarn(w ui.Widget) ui.Widget { return &growWarnBox{Node: kid(w)} }

type growWarnBox struct{ ui.Node }

func (g *growWarnBox) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if !ui.Visible(g.Children[0]) {
		return ui.Size{}
	}
	s := ui.MeasureOf(x, g.Children[0], ui.Size{W: avail.W - 24, H: avail.H})
	return ui.Size{W: avail.W, H: s.H + 18}
}

func (g *growWarnBox) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.Children[0].Layout(x, r.Inset(ui.Sym(9, 12)))
}

func (g *growWarnBox) Paint(x *ui.Ctx, c ui.Canvas) {
	if ui.Visible(g.Children[0]) {
		c.FillRoundRect(g.Bounds, 8, x.Theme.Themed(ui.Hex("#fff7e8"), ui.TwinFill))
		ui.PaintChildren(x, c, &g.Node)
	}
}
func (g *growWarnBox) Event(*ui.Ctx, *ui.Event) bool { return false }

// growLine is a 1 px var(--border) line.
type growLine struct{ ui.Node }

func (l *growLine) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 1} }
func (l *growLine) Layout(_ *ui.Ctx, r ui.Rect)              { l.Bounds = r }
func (l *growLine) Event(*ui.Ctx, *ui.Event) bool            { return false }
func (l *growLine) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRect(l.Bounds, x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill))
}

// growStatus is #growStatus: nothing while empty, a red box for an error.
func (w *growWin) growStatus() ui.Widget {
	b := ui.VBox(0, w.status)
	w.statusBox = b
	b.Hidden = true
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		if w.status.Tone != ui.ToneBad {
			return ui.Style{}
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fff2f0"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#f5cac4"), ui.TwinFill), BorderW: 1, Radius: 7, Padding: ui.Sym(8, 10)}
	}
	return b
}

// growNum is .grow-now and .grow-new: a large number and its small unit on
// one line.
type growNum struct {
	ui.Node
	text, color string
}

func (g *growNum) fonts(x *ui.Ctx) (big, unit ui.Font) {
	size := math.Min(27, math.Max(20, x.WindowSize().W*0.0225))
	return x.Theme.SansFont(size, ui.WeightSemibold), x.Theme.SansFont(12, ui.WeightMedium)
}

func (g *growNum) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	big, unit := g.fonts(x)
	return ui.Size{W: math.Ceil(x.Measure(big, g.text).W + 4 + x.Measure(unit, "GiB").W), H: math.Ceil(big.Size * 1.25)}
}
func (g *growNum) Layout(_ *ui.Ctx, r ui.Rect)   { g.Bounds = r }
func (g *growNum) Event(*ui.Ctx, *ui.Event) bool { return false }
func (g *growNum) Paint(x *ui.Ctx, c ui.Canvas) {
	big, unit := g.fonts(x)
	r := g.Bounds
	ui.TextCentered(c, big, x.Theme.Themed(ui.Hex(g.color), ui.TwinText), r.X, r, g.text)
	// The unit's line sits as much lower as its letters are smaller.
	low := r
	low.Y += (big.Size - unit.Size) * 0.36
	ui.TextCentered(c, unit, x.Theme.Themed(ui.Hex("#455c79"), ui.TwinText), r.X+c.MeasureText(big, g.text).W+4, low, "GiB")
}

// growSteps is #growSteps and .grow-progress: numbered circles joined by a
// line. With last the last step is bold (what happened last).
type growSteps struct {
	ui.Node
	tops []float64
}

func newGrowSteps(steps []string, last bool) *growSteps {
	g := &growSteps{}
	for i, t := range steps {
		w := ui.WeightNormal
		if last && i == len(steps)-1 {
			w = ui.WeightSemibold
		}
		l := ui.Text(t, 14, w, ui.ToneText)
		l.Wrap, l.FzMin = true, 13
		g.Children = append(g.Children, l)
	}
	return g
}

func (g *growSteps) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	g.tops = g.tops[:0]
	y := 0.0
	for i, k := range g.Children {
		g.tops = append(g.tops, y)
		h := ui.MeasureOf(x, k, ui.Size{W: avail.W - 33, H: avail.H}).H + 1
		if i < len(g.Children)-1 {
			h += 12
		}
		y += math.Max(24, h)
	}
	return ui.Size{W: avail.W, H: y}
}

func (g *growSteps) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.Measure(x, ui.Size{W: r.W, H: r.H})
	for i, k := range g.Children {
		s := ui.MeasureOf(x, k, ui.Size{W: r.W - 33, H: r.H})
		k.Layout(x, ui.Rect{X: r.X + 33, Y: r.Y + g.tops[i] + 1, W: r.W - 33, H: s.H})
	}
}
func (g *growSteps) Event(*ui.Ctx, *ui.Event) bool { return false }
func (g *growSteps) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	f := t.SansFont(12, ui.WeightSemibold)
	for i := range g.Children {
		dot := ui.Rect{X: g.Bounds.X, Y: g.Bounds.Y + g.tops[i], W: 22, H: 22}
		if i < len(g.Children)-1 {
			c.FillRect(ui.Rect{X: dot.X + 11, Y: dot.Bottom(), W: 1, H: g.tops[i+1] - g.tops[i] - 22}, t.Themed(ui.Hex("#c6d7f3"), ui.TwinFill))
		}
		c.FillRoundRect(dot, 11, t.Themed(ui.Hex("#e9f2ff"), ui.TwinFill))
		n := itoa(i + 1)
		ui.TextCentered(c, f, t.Themed(ui.Hex("#1e54aa"), ui.TwinText), dot.X+(22-c.MeasureText(f, n).W)/2, dot, n)
	}
	ui.PaintChildren(x, c, &g.Node)
}

// growTitle is .grow-result-title: what came of it, on a soft card.
func growTitle(icon, text, ink string) ui.Widget {
	l := bodyText(text, 15, ui.WeightNormal, ink)
	l.FzMin = 15
	b := ui.HBox(10, &growIconW{name: icon, size: 22, color: ink}, grow(l))
	b.Align = ui.AlignCenter
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f4f8fd"), ui.TwinFill), Radius: 10, Padding: ui.Sym(12, 14)}
	}
	return b
}

// growRing is .grow-ring: how full the volume is.
type growRing struct {
	ui.Node
	used float64
}

func (g *growRing) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 34, H: 34} }
func (g *growRing) Layout(_ *ui.Ctx, r ui.Rect)      { g.Bounds = r }
func (g *growRing) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (g *growRing) Paint(x *ui.Ctx, c ui.Canvas) {
	k := 34.0 / 36
	arc := func(share float64, col string) {
		var line []ui.Point
		for i := 0; i <= 64; i++ {
			sin, cos := math.Sincos(2 * math.Pi * share * float64(i) / 64)
			line = append(line, ui.Point{X: g.Bounds.X + 17 + 15*k*sin, Y: g.Bounds.Y + 17 - 15*k*cos})
		}
		c.StrokePath([][]ui.Point{line}, 4.2*k, x.Theme.Themed(ui.Hex(col), ui.TwinFill))
	}
	arc(1, "#d4e1f2")
	if g.used > 0 {
		arc(g.used/100, "#3879dc")
	}
}

// growKey is .grow-key: a region's color, name and size, pressed to see
// its facts.
type growKey struct {
	ui.Node
	kind, label, amount string
	on                  bool
	click               func()
}

func newGrowKey(kind, label, amount string, click func()) *growKey {
	k := &growKey{kind: kind, label: label, amount: amount, click: click}
	k.Focusable, k.Cursor, k.Tooltip, k.Label = true, ui.CursorHand, "Inspect "+label, label
	return k
}

func (k *growKey) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	w := x.Measure(x.Theme.SansFont(12, ui.WeightSemibold), k.label).W + x.Measure(x.Theme.SansFont(12, ui.WeightNormal), k.amount).W
	return ui.Size{W: math.Ceil(w + 10 + 12 + 10), H: 25}
}
func (k *growKey) Layout(_ *ui.Ctx, r ui.Rect) { k.Bounds = r }
func (k *growKey) Event(_ *ui.Ctx, e *ui.Event) bool {
	switch {
	case e.Kind == ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case e.Kind == ui.MouseUp:
		if e.Button == ui.ButtonLeft && k.Bounds.Contains(e.Pos) {
			k.click()
		}
		return true
	case e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace && e.Mods == 0):
		k.click()
		return true
	}
	return false
}
func (k *growKey) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r, ink := x.Theme, k.Bounds, "#344966"
	if k.on || x.Hovered(k) {
		c.FillRoundRect(r, 6, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
		c.StrokeRoundRect(r, 6, 1, t.Themed(ui.Hex("#bbd2ed"), ui.TwinFill))
		ink = "#194c9c"
	}
	col := t.Themed(ui.Hex(ink), ui.TwinText)
	dot := ui.Rect{X: r.X + 5, Y: r.Y + (r.H-10)/2, W: 10, H: 10}
	growFill(x, c, dot, k.kind, 3, 3, 1)
	bold, plain := t.SansFont(12, ui.WeightSemibold), t.SansFont(12, ui.WeightNormal)
	px := dot.Right() + 6
	ui.TextCentered(c, bold, col, px, r, k.label)
	ui.TextCentered(c, plain, col, px+c.MeasureText(bold, k.label).W+6, r, k.amount)
	if x.FocusVisible(k) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-3)), 9, 2, t.Accent)
	}
}

// growFill draws a region's color with its left and right corners rounded.
func growFill(x *ui.Ctx, c ui.Canvas, r ui.Rect, kind string, left, right, alpha float64) {
	t := x.Theme
	fade := func(h string) ui.Color { return ui.Hex(h).WithAlpha(alpha) }
	switch kind {
	case "data":
		ui.FillGradient(c, r, left, right, right, left, 102, ui.Hex("#2663cf"), ui.Hex("#438bfb"))
	case "extra":
		ui.FillGradient(c, r, left, right, right, left, 105, ui.Hex("#0c9886"), ui.Hex("#0eb899"))
	case "other":
		ui.FillGradient(c, r, left, right, right, left, 90, fade("#7184a2"), fade("#7184a2"))
	case "recovery":
		ui.FillGradient(c, r, left, right, right, left, 90, fade("#e89d29"), fade("#e89d29"))
	default:
		base, line := t.Themed(ui.Hex("#eef3fa"), ui.TwinFill), t.Themed(ui.Hex("#cbd7e8"), ui.TwinFill)
		ui.FillGradient(c, r, left, right, right, left, 90, base, base)
		c.PushClip(r)
		// repeating-linear-gradient(125deg, 4 px, 2 px): stripes 6 px apart
		// across, leaning as the page's do.
		slope := math.Tan(35 * math.Pi / 180)
		step := 6 / math.Cos(35*math.Pi/180)
		for hx := r.X - r.H; hx < r.Right()+r.H; hx += step {
			c.Line(ui.Point{X: hx, Y: r.Bottom()}, ui.Point{X: hx + r.H*slope, Y: r.Y}, 2, line)
		}
		c.PopClip()
		c.StrokeRoundRect(r, math.Max(left, right), 1, t.Themed(ui.Hex("#bccfe6"), ui.TwinFill))
	}
}

// growStrip is .grow-strip: the regions of one row to the disk's scale.
type growStrip struct {
	ui.Node
	pieces   []growPiece
	total    int64
	selected *string
	onPick   func(string)
}

type growPiece struct {
	id, kind string
	start, n int64
	label    string
}

func (s *growStrip) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if x.WindowSize().H <= 760 {
		return ui.Size{W: avail.W, H: 15}
	}
	return ui.Size{W: avail.W, H: 18}
}
func (s *growStrip) Layout(_ *ui.Ctx, r ui.Rect) { s.Bounds = r }

// box is a piece's place: at least 4 px wide and inside the strip.
func (s *growStrip) box(p growPiece) ui.Rect {
	r := s.Bounds
	w := math.Max(4, r.W*float64(p.n)/float64(s.total))
	x := math.Min(r.X+r.W*float64(p.start)/float64(s.total), r.Right()-w)
	return ui.Rect{X: x, Y: r.Y, W: w, H: r.H}
}

// order draws free space first, the drive over it and small partitions on
// top, as the page's z-index does.
func (s *growStrip) order() []growPiece {
	var out []growPiece
	for _, kinds := range [][2]string{{"space", "space"}, {"data", "extra"}, {"other", "recovery"}} {
		for _, p := range s.pieces {
			if p.kind == kinds[0] || p.kind == kinds[1] {
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *growStrip) at(p ui.Point) string {
	if s.total <= 0 || !s.Bounds.Contains(p) {
		return ""
	}
	pick := ""
	for _, pc := range s.order() {
		if s.box(pc).Contains(p) {
			pick = pc.id
		}
	}
	return pick
}

func (s *growStrip) Event(_ *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.MouseDown && e.Button == ui.ButtonLeft {
		if id := s.at(e.Pos); id != "" && s.onPick != nil {
			s.onPick(id)
			return true
		}
	}
	return false
}

func (s *growStrip) Paint(x *ui.Ctx, c ui.Canvas) {
	r := s.Bounds
	c.FillRoundRect(r, 6, ui.Color{R: 130, G: 156, B: 196, A: 36})
	c.StrokeRoundRect(r, 6, 1, ui.Color{R: 136, G: 164, B: 204, A: 31})
	if s.total <= 0 {
		return
	}
	sel := ""
	if s.selected != nil {
		sel = *s.selected
	}
	for _, pc := range s.order() {
		seg := s.box(pc)
		left, right := 0.0, 0.0
		if seg.X < r.X+1 {
			left = math.Min(6, seg.W/2)
		}
		if seg.Right() > r.Right()-1 {
			right = math.Min(6, seg.W/2)
		}
		if pc.kind == "other" || pc.kind == "recovery" {
			// The page's 1 px panel-colored line around the small ones.
			c.FillRect(ui.Rect{X: seg.X - 1, Y: seg.Y, W: seg.W + 2, H: seg.H}.Intersect(r), x.Theme.Panel)
		}
		growFill(x, c, seg, pc.kind, left, right, 1)
		if sel != "" && sel != pc.id {
			// opacity:.48 over the strip.
			c.FillRect(seg, x.Theme.Themed(ui.Hex("#f0f7ff"), ui.TwinFill).WithAlpha(0.52))
		}
		if sel == pc.id {
			c.StrokeRoundRect(seg.Inset(ui.Uniform(1)), math.Max(left, right), 2, x.Theme.Themed(ui.Hex("#173d7e"), ui.TwinText))
		}
	}
}
