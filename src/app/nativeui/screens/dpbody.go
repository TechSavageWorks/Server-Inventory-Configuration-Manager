package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The parts of the page's details panes (.dp-split, .dp-facts, .vm-kv):
// their text follows the window's scale, and nothing is boxed.

func bodyText(s string, size float64, weight int, ink string) *ui.Label {
	l := ui.Text(s, size, weight, ui.ToneText)
	l.Wrap, l.FzMin = true, 10.5
	c := ui.Hex(ink)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
	return l
}

// inked is l in one of the page's own ink colors.
func inked(l *ui.Label, ink string) *ui.Label {
	c := ui.Hex(ink)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
	return l
}

// mutedVar is l in the page's own var(--muted): #596b80 in light, and in dark
// the darker #8092a7, since the page turns the variable over as a fill and
// not as text. A line that turns to a warning or an error keeps that color.
func mutedVar(l *ui.Label) *ui.Label {
	l.ColorFn = func(x *ui.Ctx) ui.Color {
		if l.Tone == ui.ToneMuted || l.Tone == ui.ToneText {
			return x.Theme.Themed(ui.Hex("#596b80"), ui.TwinFill)
		}
		return l.Tone.Color(x.Theme)
	}
	return l
}

// quietInk is a quiet label's color (#52647c).
func quietInk(x *ui.Ctx) ui.Color { return x.Theme.Themed(hintInk, ui.TwinText) }

// least is l scaled with the window down to min px (max(min, size*--fz)).
func least(l *ui.Label, min float64) *ui.Label {
	l.FzMin = min
	return l
}

// bodyCheck gives a tick box's words the size and color of the window's
// own text (a .vm-check outside a card).
func bodyCheck(ink string, boxes ...*ui.Checkbox) {
	c := ui.Hex(ink)
	for _, cb := range boxes {
		cb.FontSize, cb.FzMin, cb.Weight = 14, 10.5, ui.WeightNormal
		cb.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
	}
}

// quiet2 is l in var(--ink-2), the plan pages' quiet text.
func quiet2(l *ui.Label) *ui.Label {
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.QuietInk() }
	return l
}

// cardField is label.vm-field in a tool's card: a quiet name over its box.
func cardField(label string, w ui.Widget) ui.Widget {
	return ui.VBox(4, bodyText(label, 12, ui.WeightNormal, "#52647c"), w)
}

// smallField is cardField with its input kept to 520 px, as in Add a server.
func smallField(label string, w ui.Widget) ui.Widget { return cardField(label, capWide(520, w)) }

// listField is a list toolbar's .vm-field: its name in the page's own ink.
func listField(label string, w ui.Widget) ui.Widget {
	return ui.VBox(4, bodyText(label, 14, ui.WeightNormal, "#1b2333"), w)
}

func keepFacts(pairs [][2]string) [][2]string {
	var keep [][2]string
	for _, p := range pairs {
		if strings.TrimSpace(p[1]) != "" {
			keep = append(keep, p)
		}
	}
	return keep
}

// factGrid is .dp-facts: a small name over each value, in as many columns of
// at least 150 px as fit.
type factGrid struct {
	ui.Node
	cols int
	hs   []float64
	min  float64 // the narrowest column; 0 is 150
}

// discFacts is dpFacts: the facts that have a value, or nil when none has.
func discFacts(pairs [][2]string) ui.Widget { return discFactsCopy(pairs, "", "") }

// discFactsCopy is discFacts with a copy button behind the fact named label.
func discFactsCopy(pairs [][2]string, label, what string) ui.Widget {
	g := &factGrid{}
	for _, p := range keepFacts(pairs) {
		v := bodyText(p[1], 12.5, ui.WeightNormal, "#1b2942")
		dd := ui.Widget(v)
		if what != "" && p[0] == label {
			dd = copyAfter(v, p[1], what)
		}
		g.Children = append(g.Children, ui.VBox(2, bodyText(p[0], 11, ui.WeightNormal, "#52647c"), dd))
	}
	if len(g.Children) == 0 {
		return nil
	}
	return g
}

func s2(x *ui.Ctx) float64 { return math.Max(8, 8*x.Sp()) }
func s3(x *ui.Ctx) float64 { return math.Max(10, 12*x.Sp()) }

func (g *factGrid) place(x *ui.Ctx, w float64) float64 {
	least := g.min
	if least == 0 {
		least = 150
	}
	g.cols = int(math.Max(1, math.Floor((w+s3(x))/(least+s3(x)))))
	cw, h := g.colW(x, w), 0.0
	g.hs = g.hs[:0]
	for i := 0; i < len(g.Children); i += g.cols {
		rh := 0.0
		for j := i; j < i+g.cols && j < len(g.Children); j++ {
			rh = math.Max(rh, ui.MeasureOf(x, g.Children[j], ui.Size{W: cw, H: math.Inf(1)}).H)
		}
		if i > 0 {
			h += s2(x)
		}
		h += rh
		g.hs = append(g.hs, rh)
	}
	return h
}

func (g *factGrid) colW(x *ui.Ctx, w float64) float64 {
	return (w - s3(x)*float64(g.cols-1)) / float64(g.cols)
}

func (g *factGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 480
	}
	return ui.Size{W: w, H: g.place(x, w)}
}

func (g *factGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	g.place(x, r.W)
	cw, y := g.colW(x, r.W), r.Y
	for i, c := range g.Children {
		row, col := i/g.cols, i%g.cols
		if col == 0 && row > 0 {
			y += g.hs[row-1] + s2(x)
		}
		c.Layout(x, ui.Rect{X: r.X + float64(col)*(cw+s3(x)), Y: y, W: cw, H: g.hs[row]})
	}
}

func (g *factGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *factGrid) Event(*ui.Ctx, *ui.Event) bool { return false }

// kvRows is .vm-kv: a name and its value on one line, the names as wide as
// the longest.
type kvRows struct {
	ui.Node
	hs []float64
}

// discKV is vmKv: the pairs that have a value, or nil when none has.
func discKV(pairs [][2]string) ui.Widget {
	g := &kvRows{}
	for _, p := range keepFacts(pairs) {
		g.Children = append(g.Children, bodyText(p[0], 12, 650, "#596b80"), bodyText(p[1], 12, ui.WeightNormal, "#23334b"))
	}
	if len(g.Children) == 0 {
		return nil
	}
	return g
}

// bkFacts is .bk-facts: discKV with quiet names, close together.
func bkFacts(pairs [][2]string) ui.Widget {
	g := &kvRows{}
	for _, p := range pairs {
		g.Children = append(g.Children, bodyText(p[0], 12.5, ui.WeightNormal, "#52647c"), bodyText(p[1], 12.5, ui.WeightNormal, "#1b2333"))
	}
	return g
}

func (g *kvRows) place(x *ui.Ctx, w float64) (nameW, h float64) {
	for i := 0; i < len(g.Children); i += 2 {
		nameW = math.Max(nameW, ui.MeasureOf(x, g.Children[i], ui.Size{W: math.Inf(1), H: math.Inf(1)}).W)
	}
	nameW = math.Min(math.Ceil(nameW), w*0.45)
	g.hs = g.hs[:0]
	for i := 0; i+1 < len(g.Children); i += 2 {
		rh := ui.MeasureOf(x, g.Children[i], ui.Size{W: nameW, H: math.Inf(1)}).H
		rh = math.Max(rh, ui.MeasureOf(x, g.Children[i+1], ui.Size{W: w - nameW - 14*x.Sp(), H: math.Inf(1)}).H)
		if i > 0 {
			h += 3 * x.Sp()
		}
		g.hs = append(g.hs, rh)
		h += rh
	}
	return nameW, h
}

func (g *kvRows) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 480
	}
	_, h := g.place(x, w)
	return ui.Size{W: w, H: h}
}

func (g *kvRows) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	nw, _ := g.place(x, r.W)
	y, gap := r.Y, 14*x.Sp()
	for i, h := range g.hs {
		g.Children[2*i].Layout(x, ui.Rect{X: r.X, Y: y, W: nw, H: h})
		g.Children[2*i+1].Layout(x, ui.Rect{X: r.X + nw + gap, Y: y, W: r.W - nw - gap, H: h})
		y += h + 3*x.Sp()
	}
}

func (g *kvRows) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *kvRows) Event(*ui.Ctx, *ui.Event) bool { return false }

// paneSplit is .dp-split: what matters now, and the facts beside it (34% of
// the width, at least 240 px) on a window over 1100 px; under it otherwise.
type paneSplit struct{ ui.Node }

func dpSplit(main, side ui.Widget) ui.Widget {
	s := &paneSplit{}
	if side == nil {
		side = ui.Spacer()
	}
	s.Children = []ui.Widget{main, side}
	return s
}

func (s *paneSplit) place(x *ui.Ctx, r ui.Rect) (main, side ui.Rect) {
	if x.ViewW() < 1101 {
		mh := ui.MeasureOf(x, s.Children[0], ui.Size{W: r.W, H: math.Inf(1)}).H
		sh := ui.MeasureOf(x, s.Children[1], ui.Size{W: r.W, H: math.Inf(1)}).H
		return ui.Rect{X: r.X, Y: r.Y, W: r.W, H: mh}, ui.Rect{X: r.X, Y: r.Y + mh + s2(x), W: r.W, H: sh}
	}
	sw := math.Max(240, r.W*0.34)
	mw := math.Max(0, r.W-sw-s3(x))
	mh := ui.MeasureOf(x, s.Children[0], ui.Size{W: mw, H: math.Inf(1)}).H
	sh := ui.MeasureOf(x, s.Children[1], ui.Size{W: sw, H: math.Inf(1)}).H
	return ui.Rect{X: r.X, Y: r.Y, W: mw, H: mh}, ui.Rect{X: r.X + mw + s3(x), Y: r.Y, W: sw, H: sh}
}

func (s *paneSplit) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 800
	}
	a, b := s.place(x, ui.Rect{W: w})
	return ui.Size{W: w, H: math.Max(a.Bottom(), b.Bottom())}
}

func (s *paneSplit) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	a, b := s.place(x, r)
	s.Children[0].Layout(x, a)
	s.Children[1].Layout(x, b)
}

func (s *paneSplit) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &s.Node) }
func (s *paneSplit) Event(*ui.Ctx, *ui.Event) bool { return false }

// paneTable is a .vm-table-wrap in a details pane: it wraps its cells to fit
// and scrolls sideways when even that is too wide.
func paneTable(heads []string, rows [][]string, mono map[int]bool) ui.Widget {
	h := ui.NewHScroll(ui.NewMiniTable(heads, rows, mono))
	h.Fit = true
	return h
}

// barButtons gives a toolbar's buttons the icon their words call for
// (uiIconizeAll).
func barButtons(bs ...*ui.Button) {
	for _, b := range bs {
		b.WordIcon()
	}
}

// quietTick is a .vm-check in a tool's card.
func quietTick(cs ...*ui.Checkbox) {
	for _, c := range cs {
		c.Weight = ui.WeightNormal
		c.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText) }
	}
}

// dpEmpty is p.dp-empty: what an empty details pane says to do.
func dpEmpty(text string) ui.Widget {
	b := ui.VBox(0, bodyText(text, 12.5, ui.WeightNormal, "#52647c"))
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: x.FzSize(12.5, 10.5)}} }
	return b
}
