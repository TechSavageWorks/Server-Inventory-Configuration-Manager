package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The small pictures of Build Hyper-V hosts' step list: a step's number, a
// live run's host, bar and items, a result's marks and its round fold.

// hbNumber is .hb-step-number: a step's number in a blue circle.
type hbNumber struct {
	ui.Node
	text string
}

func (n *hbNumber) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 22, H: 22} }
func (n *hbNumber) Layout(_ *ui.Ctx, r ui.Rect)      { n.Bounds = r }
func (n *hbNumber) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (n *hbNumber) Paint(x *ui.Ctx, c ui.Canvas) {
	r := ui.Rect{X: n.Bounds.X, Y: n.Bounds.Y + (n.Bounds.H-22)/2, W: 22, H: 22}
	c.FillRoundRect(r, 11, x.Theme.Themed(ui.Hex("#e6eefb"), ui.TwinFill))
	f := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightBold)
	ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#1d4ed8"), ui.TwinText), r.X+(r.W-x.Measure(f, n.text).W)/2, r, n.text)
}

// hbHostIcon is .hb-live-host: a small server.
type hbHostIcon struct{ ui.Node }

func (n *hbHostIcon) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 16, H: 16} }
func (n *hbHostIcon) Layout(_ *ui.Ctx, r ui.Rect)      { n.Bounds = r }
func (n *hbHostIcon) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (n *hbHostIcon) Paint(x *ui.Ctx, c ui.Canvas) {
	r := ui.Rect{X: n.Bounds.X, Y: n.Bounds.Y + (n.Bounds.H-16)/2, W: 16, H: 16}
	ink := x.Theme.Themed(ui.Hex("#7b8aa0"), ui.TwinText)
	c.StrokeRoundRect(r, 3, 2, ink)
	c.FillRect(ui.Rect{X: r.X + 4, Y: r.Y + 5, W: 8, H: 2}, ink)
	c.FillRect(ui.Rect{X: r.X + 4, Y: r.Y + 9, W: 8, H: 2}, ink)
}

// hbLiveBar is .hb-live-bar: a thin bar, blue, green once done, red when
// the run failed.
type hbLiveBar struct {
	ui.Node
	pct   int
	state string
}

func (b *hbLiveBar) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 6} }
func (b *hbLiveBar) Layout(_ *ui.Ctx, r ui.Rect)          { b.Bounds = r }
func (b *hbLiveBar) Event(*ui.Ctx, *ui.Event) bool        { return false }
func (b *hbLiveBar) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(b.Bounds, 3, x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill))
	col := "#2563eb"
	switch b.state {
	case "done":
		col = "#1d8a52"
	case "failed":
		col = "#c2413a"
	}
	r := b.Bounds
	r.W *= math.Min(100, float64(b.pct)) / 100
	c.FillRoundRect(r, 3, x.Theme.Themed(ui.Hex(col), ui.TwinFill))
}

// hbLiveItem is .hb-live-item: a change's round mark, joined to the next
// one's by a line, its text and its time.
type hbLiveItem struct {
	ui.Node
	state string
	last  bool
}

func newHbLiveItem(state string, body, at ui.Widget) *hbLiveItem {
	i := &hbLiveItem{state: state}
	i.Children = []ui.Widget{body, at}
	return i
}

func (i *hbLiveItem) place(x *ui.Ctx, r ui.Rect, lay bool) float64 {
	pad := 5 * x.Sp()
	ts := ui.MeasureOf(x, i.Children[1], ui.Size{W: math.Inf(1), H: math.Inf(1)})
	w := math.Max(1, r.W-20-8-ts.W-8)
	bs := ui.MeasureOf(x, i.Children[0], ui.Size{W: w, H: math.Inf(1)})
	if lay {
		i.Children[0].Layout(x, ui.Rect{X: r.X + 28, Y: r.Y + pad, W: w, H: bs.H})
		i.Children[1].Layout(x, ui.Rect{X: r.Right() - ts.W, Y: r.Y + pad + 1, W: ts.W, H: ts.H})
	}
	return math.Max(20, math.Max(bs.H, ts.H+1)) + 2*pad
}

func (i *hbLiveItem) Measure(x *ui.Ctx, a ui.Size) ui.Size {
	return ui.Size{W: a.W, H: i.place(x, ui.Rect{W: a.W}, false)}
}
func (i *hbLiveItem) Layout(x *ui.Ctx, r ui.Rect)   { i.Bounds = r; i.place(x, r, true) }
func (i *hbLiveItem) Event(*ui.Ctx, *ui.Event) bool { return false }
func (i *hbLiveItem) Paint(x *ui.Ctx, c ui.Canvas) {
	pad := 5 * x.Sp()
	th := func(h string) ui.Color { return x.Theme.Themed(ui.Hex(h), ui.TwinFill) }
	if !i.last {
		col := "#e3e9f2"
		if i.state == "done" {
			col = "#b9dcc4"
		}
		c.FillRect(ui.Rect{X: i.Bounds.X + 9, Y: i.Bounds.Y + pad + 20, W: 2, H: i.Bounds.H - 20 - 2}, th(col))
	}
	r := ui.Rect{X: i.Bounds.X, Y: i.Bounds.Y + pad + 1, W: 18, H: 18}
	fill, line, ink, mark := "#ffffff", "#c3cddb", "#ffffff", ""
	switch i.state {
	case "done":
		fill, line, mark = "#1d8a52", "#1d8a52", "✓"
	case "failed":
		fill, line, mark = "#c2413a", "#c2413a", "✕"
	case "skipped":
		fill, ink, mark = "#eef2f7", "#7b8aa0", "–"
	case "running":
		line = "#cfdcf5"
	}
	c.FillRoundRect(r, 9, th(fill))
	c.StrokeRoundRect(r, 9, 2, th(line))
	if i.state == "running" {
		var arc []ui.Point
		for k := 0; k <= 10; k++ {
			a := (-135 + 9*float64(k)) * math.Pi / 180
			arc = append(arc, ui.Point{X: r.X + 9 + 8*math.Cos(a), Y: r.Y + 9 + 8*math.Sin(a)})
		}
		c.StrokePath([][]ui.Point{arc}, 2, th("#2563eb"))
	}
	if mark != "" {
		col := ui.Hex(ink)
		if ink != "#ffffff" {
			col = x.Theme.Themed(col, ui.TwinText)
		}
		f := x.Theme.SansFont(11, ui.WeightBold)
		ui.TextCentered(c, f, col, r.X+(r.W-x.Measure(f, mark).W)/2, r, mark)
	}
	ui.PaintChildren(x, c, &i.Node)
}

// hbMarkRow is a line of .hb-result's list: a round mark in the severity's
// colors, then the words.
type hbMarkRow struct {
	*ui.Box
	sev string
}

func hbMarked(sev, text string) *hbMarkRow {
	l := vmFinding(sev, text, "").msg
	b := ui.VBox(0, l)
	b.Style.Padding.Left = 26

	return &hbMarkRow{Box: b, sev: sev}
}

func (m *hbMarkRow) Paint(x *ui.Ctx, c ui.Canvas) {
	fill, ink, mark := "#e8f0fe", "#1d4ed8", "+"
	switch m.sev {
	case "blocker":
		fill, ink, mark = "#fceceb", "#a33b3b", "✕"
	case "good":
		fill, ink, mark = "#e8f7ef", "#1d6b43", "✓"
	case "warning":
		fill, ink, mark = "#fff1d8", "#8a5612", "!"
	case "note":
		fill, ink, mark = "#eef2f7", "#52647c", "i"
	}
	r := ui.Rect{X: m.Bounds.X, Y: m.Bounds.Y, W: 18, H: 18}
	c.FillRoundRect(r, 9, x.Theme.Themed(ui.Hex(fill), ui.TwinFill))
	f := x.Theme.SansFont(12, ui.WeightBold)
	ui.TextCentered(c, f, x.Theme.Themed(ui.Hex(ink), ui.TwinText), r.X+(r.W-x.Measure(f, mark).W)/2, r, mark)
	m.Box.Paint(x, c)
}

// hbResultBox is .hb-run: one computer's result in a white card.
func hbResultBox(who string, items ...ui.Widget) *ui.Box {
	b := ui.VBox(2.8, append([]ui.Widget{bodyText(who, 12, ui.WeightBold, "#1b2942")}, items...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e3e9f2"), ui.TwinFill), Radius: 10,
			Padding: ui.Insets{Top: 9, Bottom: 9, Left: 1 + 12*x.Sp(), Right: 1 + 12*x.Sp()}}
	}
	return b
}

// hbRoundFold is a fold's line as .hb-result and .hb-live-log draw it: an
// outlined pill.
func hbRoundFold(text string, open bool, fn func()) ui.Widget {
	l := foldText(text, 12, true, "#334156", fn)
	l.Opened = open
	b := ui.HBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#d8e0eb"), ui.TwinFill), Radius: 11,
			Padding: ui.Insets{Top: 3, Bottom: 3, Left: 1 + 8*x.Sp(), Right: 1 + 10*x.Sp()}}
	}
	return over(0, ui.HBox(0, b, ui.Spacer()))
}

// hbWhere is .vm-step-where.
func hbWhere(text string) ui.Widget {
	return &mvPill{text: text, bg: "#e6eefb", ink: "#1d4ed8", weight: ui.WeightBold}
}

// hbBold is a bold lead-in and the rest of its sentence.
func hbBold(lead, text, ink string, size float64) *mvRichW {
	r := mvRich(strings.TrimSpace(lead), ink, text, ink, nil)
	r.size = size
	return r
}

// hbInk is a label's ColorFn in one of the page's own ink colors.
func hbInk(ink string) func(*ui.Ctx) ui.Color {
	c := ui.Hex(ink)
	return func(x *ui.Ctx) ui.Color { return x.Theme.Themed(c, ui.TwinText) }
}
