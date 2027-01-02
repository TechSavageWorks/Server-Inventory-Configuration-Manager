package screens

import (
	"fmt"
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The building blocks of Virtualization Platforms' object pages, ported
// from the page's vmCards, vmCard, vmKv, vmUsage, vmStats, vmStat,
// vmDrawerSection, vmTreeTable, vmFindingsList and vmTreeNode.

func vmLine(s string) *ui.Label {
	l := vmText(s, 12, ui.WeightNormal, ui.ToneText)
	l.Wrap, l.Shrink = true, true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText) }
	return l
}

// vmFactsLine is .vm-tree-facts: a muted line of text.
func vmFactsLine(s string) *ui.Label {
	l := vmText(s, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap, l.Shrink = true, true
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText) }
	return l
}

// vmCardsW is .vm-cards: an auto-fill grid of 270 px columns,
// whose cards stretch to their row's height; a wide card takes a row.
type vmCardsW struct {
	ui.Node
	wide map[ui.Widget]bool
	rows [][]ui.Widget
	gap  float64
}

// vmCardGap is .vm-cards' gap.
func vmCardGap(x *ui.Ctx) float64 { return 12 * x.Sp() }

func newVmCards() *vmCardsW { return &vmCardsW{wide: map[ui.Widget]bool{}} }

func (g *vmCardsW) cols(w float64) int {
	n := int((w + g.gap) / (270 + g.gap))
	if n < 1 {
		n = 1
	}
	return n
}

func (g *vmCardsW) plan(w float64) [][]ui.Widget {
	n := g.cols(w)
	var rows [][]ui.Widget
	var cur []ui.Widget
	for _, k := range g.Children {
		if k.Base().Hidden {
			continue
		}
		if g.wide[k] {
			if len(cur) > 0 {
				rows = append(rows, cur)
				cur = nil
			}
			rows = append(rows, []ui.Widget{k})
			continue
		}
		cur = append(cur, k)
		if len(cur) == n {
			rows = append(rows, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	return rows
}

func (g *vmCardsW) cellW(w float64, wide bool) float64 {
	if wide {
		return w
	}
	n := float64(g.cols(w))
	return (w - (n-1)*g.gap) / n
}

func (g *vmCardsW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	g.gap = vmCardGap(x)
	h := 0.0
	for i, row := range g.plan(avail.W) {
		if i > 0 {
			h += g.gap
		}
		rh := 0.0
		for _, k := range row {
			s := k.Measure(x, ui.Size{W: g.cellW(avail.W, g.wide[k]), H: math.Inf(1)})
			rh = math.Max(rh, s.H)
		}
		h += rh
	}
	return ui.Size{W: avail.W, H: h}
}

func (g *vmCardsW) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds, g.gap = r, vmCardGap(x)
	y := r.Y
	for _, row := range g.plan(r.W) {
		rh := 0.0
		for _, k := range row {
			s := k.Measure(x, ui.Size{W: g.cellW(r.W, g.wide[k]), H: math.Inf(1)})
			rh = math.Max(rh, s.H)
		}
		cx := r.X
		for _, k := range row {
			w := g.cellW(r.W, g.wide[k])
			k.Layout(x, ui.Rect{X: cx, Y: y, W: w, H: rh})
			cx += w + g.gap
		}
		y += rh + g.gap
	}
}

func (g *vmCardsW) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *vmCardsW) Event(*ui.Ctx, *ui.Event) bool { return false }

// vmCardW is .vm-card: a white rounded box with its heading row.
type vmCardW struct {
	*ui.Box
	head *ui.Box
	body *ui.Box
}

func (g *vmCardsW) card(title string, wide bool) *vmCardW {
	t := vmText(title, 14, ui.WeightBold, ui.ToneText)
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText) }
	head := ui.HBox(8, t)
	head.Align = ui.AlignCenter
	body := ui.VBox(0)
	body.GapFn = vmCardTop
	k := &vmCardW{head: head, body: body}
	k.Box = ui.VBox(0, head, body)
	k.Box.GapFn = func(x *ui.Ctx, _ ui.Widget) float64 {
		for _, w := range body.Children {
			if ui.Visible(w) {
				return vmCardTop(x, w)
			}
		}
		return 0
	}
	k.Box.Align = ui.AlignStretch
	k.Box.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		return ui.Style{BorderW: 1, Radius: 10, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Padding: ui.Insets{Top: 1 + 10*sp, Right: 1 + 14*sp, Bottom: 1 + 12*sp, Left: 1 + 14*sp}}
	}
	g.Children = append(g.Children, k)
	if wide {
		g.wide[k] = true
	}
	return k
}

// vmCardTop is the margin above a part of a card: .vm-kv and .vm-usage 8,
// .vm-stats and .vm-findings 4, .vm-tree-facts 2 px.
func vmCardTop(x *ui.Ctx, w ui.Widget) float64 {
	switch w.(type) {
	case *vmKvW, *vmUsageW:
		return 8 * x.Sp()
	case *ui.Label:
		return 2
	}
	return 4 * x.Sp()
}

func (k *vmCardW) add(w ui.Widget) {
	if w != nil {
		k.body.Children = append(k.body.Children, w)
	}
}

// headAdd puts a widget (a chip) after the title.
func (k *vmCardW) headAdd(w ui.Widget) { k.head.Children = append(k.head.Children, w) }

// link is vmCardLink: a link at the heading's right.
func (k *vmCardW) link(text string, fn func()) {
	k.head.Children = append(k.head.Children, ui.Spacer(), vmLinkInk(ui.NewLinkButton(text, fn)))
}

// vmLinkInk gives a link .vm-link's blue.
func vmLinkInk(l *ui.LinkButton) *ui.LinkButton {
	l.Inline = true
	l.Quiet = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1d4ed8"), ui.TwinText) }
	return l
}

// vmKV is one dt/dd pair of vmKv; an empty pair is left out.
type vmKV struct {
	label string
	text  string
	w     ui.Widget
}

// vmKvW is .vm-kv: labels in a max-content column, values beside them.
type vmKvW struct {
	ui.Node
	labs []*ui.Label
	vals []ui.Widget
	labW float64
}

func vmKv(pairs []vmKV) ui.Widget {
	k := &vmKvW{}
	for _, p := range pairs {
		if p.w == nil && p.text == "" {
			continue
		}
		l := vmText(p.label, 12, ui.WeightBold, ui.ToneMuted)
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText) }
		v := p.w
		if v == nil {
			v = vmLine(p.text)
		}
		k.labs = append(k.labs, l)
		k.vals = append(k.vals, v)
		k.Children = append(k.Children, l, v)
	}
	if len(k.labs) == 0 {
		return nil
	}
	return k
}

func (k *vmKvW) lw(x *ui.Ctx, w float64) float64 {
	m := 0.0
	for _, l := range k.labs {
		m = math.Max(m, l.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W)
	}
	return math.Min(m, w*0.45)
}

func (k *vmKvW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	lw := k.lw(x, avail.W)
	sp := x.Sp()
	vw := math.Max(20, avail.W-lw-14*sp)
	h := 0.0
	for i := range k.labs {
		if i > 0 {
			h += 3 * sp
		}
		a := k.labs[i].Measure(x, ui.Size{W: lw, H: math.Inf(1)}).H
		b := k.vals[i].Measure(x, ui.Size{W: vw, H: math.Inf(1)}).H
		h += math.Max(a, b)
	}
	return ui.Size{W: avail.W, H: h}
}

func (k *vmKvW) Layout(x *ui.Ctx, r ui.Rect) {
	k.Bounds = r
	lw := k.lw(x, r.W)
	sp := x.Sp()
	vw := math.Max(20, r.W-lw-14*sp)
	y := r.Y
	for i := range k.labs {
		a := k.labs[i].Measure(x, ui.Size{W: lw, H: math.Inf(1)}).H
		vs := k.vals[i].Measure(x, ui.Size{W: vw, H: math.Inf(1)})
		h := math.Max(a, vs.H)
		k.labs[i].Layout(x, ui.Rect{X: r.X, Y: y, W: lw, H: a})
		k.vals[i].Layout(x, ui.Rect{X: r.X + lw + 14*sp, Y: y, W: math.Min(vw, math.Max(vs.W, 1)), H: vs.H})
		if _, ok := k.vals[i].(*ui.Label); ok {
			k.vals[i].Layout(x, ui.Rect{X: r.X + lw + 14*sp, Y: y, W: vw, H: vs.H})
		}
		y += h + 3*sp
	}
}

func (k *vmKvW) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &k.Node) }
func (k *vmKvW) Event(*ui.Ctx, *ui.Event) bool { return false }

// vmLinks is vmNodes: links (or text) joined by commas, or empty when none.
func vmLinks(ws []ui.Widget, empty string) ui.Widget {
	if len(ws) == 0 {
		if empty == "" {
			return nil
		}
		return vmLine(empty)
	}
	var kids []ui.Widget
	for i, w := range ws {
		if i > 0 {
			kids[len(kids)-1] = ui.HBox(0, kids[len(kids)-1], vmLine(","))
		}
		kids = append(kids, w)
	}
	row := ui.HBox(3, kids...)
	row.Wrap, row.RowGap = true, 0.1
	row.Align = ui.AlignCenter
	return row
}

// vmLinesW is vmLines: one widget per line.
func vmLinesW(ws []ui.Widget) ui.Widget {
	if len(ws) == 0 {
		return nil
	}
	return ui.VBox(2, ws...)
}

// vmUsageW is .vm-usage: the label and detail over an 8 px meter.
type vmUsageW struct {
	ui.Node
	Label, Detail string
	Pct           int
	Title         string
	// BarOnly draws the 8 px meter alone (.hvu-bar, .hvu-progress).
	BarOnly bool
}

func vmUsage(label, detail string, pct int) *vmUsageW {
	u := &vmUsageW{Label: label, Detail: detail, Pct: pct}
	u.Tooltip = ""
	return u
}

func (u *vmUsageW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if u.BarOnly {
		return ui.Size{W: u.FixedW, H: 14}
	}
	return ui.Size{W: avail.W, H: vmUsageLine(x) + 3*x.Sp() + 8}
}

// vmUsageLine is .vm-usage-label's line.
func vmUsageLine(x *ui.Ctx) float64 { return x.FzSize(11.5, 10.5) * 1.45 }

func (u *vmUsageW) Layout(_ *ui.Ctx, r ui.Rect) { u.Bounds = r }
func (u *vmUsageW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := u.Bounds
	bar := ui.Rect{X: r.X, Y: r.Bottom() - 8, W: r.W, H: 8}
	if u.BarOnly {
		bar.Y = r.Y + (r.H-8)/2
	} else {
		f := x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightNormal)
		row := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: vmUsageLine(x)}
		col := x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText)
		ui.TextCentered(c, f, col, r.X, row, u.Label)
		dw := x.Measure(f, u.Detail).W
		ui.TextCentered(c, f, col, r.X+r.W-dw, row, ui.TextFits(c, f, u.Detail, r.W-x.Measure(f, u.Label).W-8))
	}
	c.FillRoundRect(bar, 4, x.Theme.Themed(ui.Hex("#e6ebf2"), ui.TwinFill))
	p := math.Max(0, math.Min(100, float64(u.Pct)))
	if p > 0 {
		fill := ui.Hex("#2f6fd6")
		if p >= 90 {
			fill = ui.Hex("#d14343")
		} else if p >= 75 {
			fill = ui.Hex("#d9a33b")
		}
		fr := bar
		fr.W = bar.W * p / 100
		c.PushClip(bar)
		c.FillRoundRect(ui.Rect{X: fr.X, Y: fr.Y, W: math.Max(fr.W, 8), H: fr.H}, 4, fill)
		c.PopClip()
	}
}
func (u *vmUsageW) Event(*ui.Ctx, *ui.Event) bool { return false }

// vmStatW is .vm-stat: a count that opens the tab holding what it counts.
type vmStatW struct {
	ui.Node
	Count     int
	Text, Sub string
	OnClick   func()
}

func (s *vmStatW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 2 + 18*x.Sp() + x.FzSize(20, 10.5)*1.15 + x.FzSize(12, 10.5)*1.45
	if s.Sub != "" {
		h += x.FzSize(11, 10.5) * 1.45
	}
	return ui.Size{W: avail.W, H: h}
}
func (s *vmStatW) Layout(_ *ui.Ctx, r ui.Rect) { s.Bounds = r }
func (s *vmStatW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := s.Bounds
	fill, edge := ui.Hex("#ffffff"), ui.Hex("#e6eaf0")
	if x.Hovered(s) && s.OnClick != nil {
		fill, edge = ui.Hex("#f8faff"), ui.Hex("#b9c9e6")
	}
	c.FillRoundRect(r, 10, x.Theme.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, 10, 1, x.Theme.Themed(edge, ui.TwinFill))
	tx := x.Theme.Themed(ui.Hex("#101828"), ui.TwinText)
	px, y := r.X+1+12*x.Sp(), r.Y+1+9*x.Sp()
	line := func(f ui.Font, col ui.Color, h float64, text string) {
		ui.TextCentered(c, f, col, px, ui.Rect{X: px, Y: y, W: r.W, H: h}, text)
		y += h
	}
	line(x.Theme.SansFont(x.FzSize(20, 10.5), ui.WeightSemibold), tx, x.FzSize(20, 10.5)*1.15, formatCount(s.Count))
	mut := x.Theme.Themed(ui.Hex("#5b677a"), ui.TwinText)
	line(x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal), mut, x.FzSize(12, 10.5)*1.45, s.Text)
	if s.Sub != "" {
		line(x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal), x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText), x.FzSize(11, 10.5)*1.45, s.Sub)
	}
	if x.FocusVisible(s) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 9, 2, ui.Hex("#2563eb"))
	}
}
func (s *vmStatW) Event(x *ui.Ctx, e *ui.Event) bool {
	if s.OnClick == nil {
		return false
	}
	if e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && s.Bounds.Contains(e.Pos) {
		s.OnClick()
		return true
	}
	if e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace) {
		s.OnClick()
		return true
	}
	return false
}

// vmStats is .vm-stats: an auto-fill grid of 112 px stat tiles.
func vmStats(list []*vmStatW) ui.Widget {
	var kids []ui.Widget
	for _, s := range list {
		s.Focusable = s.OnClick != nil
		if s.OnClick != nil {
			s.Cursor = ui.CursorHand
			s.Tooltip = "Open " + s.Text
		}
		kids = append(kids, s)
	}
	g := newDxGrid(112, 8, 8, kids...)
	g.Stretch = true
	return g
}

// vmSection is vmDrawerSection: a heading with its short count.
func vmSection(title, sub string, body ...ui.Widget) ui.Widget {
	t := vmText(title, 13, ui.WeightBold, ui.ToneText)
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText) }
	head := ui.HBox(8, t)
	head.Align = ui.AlignEnd
	if sub != "" {
		s := vmText(sub, 11, ui.WeightNormal, ui.ToneMuted)
		head.Children = append(head.Children, s)
	}
	kids := []ui.Widget{head}
	for _, b := range body {
		if b != nil {
			kids = append(kids, b)
		}
	}
	box := ui.VBox(4, kids...)
	box.Style.Padding = ui.Insets{Top: 14}
	return box
}

// vmTableW is .vm-table inside .vm-table-wrap: column titles over rows of
// cells (text, links or several lines), each column as wide as it needs
// and the rest shared out, as an auto-layout HTML table.
type vmTableW struct {
	ui.Node
	// Cols sorts and resizes the columns, as every table of the page does.
	Cols ui.TableCols
	// MaxH is the height past which the rows scroll under the headings
	// (.vm-table-wrap: 360, 230 in a window up to 720 high); 0 shows all.
	MaxH float64
	// MaxVH caps the table at a share of the window's height instead.
	MaxVH float64
	cells [][]ui.Widget
	ids   []int // each row's place in the order it was given
	by    string
	empty *ui.Label
	colW  []float64
	rowH  []float64
	headH float64
	// OnRow makes rows selectable (the VM list); Selected and Picked
	// shade them.
	OnRow    func(i int)
	RowFill  func(i int) ui.Color
	hoverRow int
	// HeadInk is the headings' color where it isn't the usual one.
	HeadInk string
	// HeadBox is the tick box in the first column's heading, which ticks
	// every row; that column stays as wide as its tick boxes
	// (.vm-pick-col). Set it with pickHead.
	HeadBox *ui.Checkbox
	// PickCol keeps the first column as wide as its tick boxes with no box
	// in its heading.
	PickCol bool
	// OnHead makes the head row's cells buttons (hvuSortHead); HeadTip
	// is each one's tooltip.
	OnHead  func(i int)
	HeadTip func(i int) string
	// NoWrap keeps every cell on its own lines (.hvu-vc td): columns
	// stay as wide as they need and the table scrolls sideways inside
	// its frame (.vm-table-wrap's overflow:auto) when they don't fit.
	NoWrap bool
	// Fixed are the columns' widths where the page fixes them
	// (table-layout:fixed); the columns at 0 share what is left.
	Fixed []float64
	// MinCol is every column's least width; past it the table scrolls
	// sideways.
	MinCol float64
	// FitSelects lets a column of choice lists get narrower than their
	// longest choice (select{width:100%;min-width:0}, as in the job editor).
	FitSelects bool
	// Plain leaves out the frame, for a table in no .vm-table-wrap.
	Plain bool
	// HeadPlain is bold 12 px headings with no color behind them (.rc-table).
	HeadPlain bool
	// Bare is a table with the page's own text and nothing round it, as
	// wide as its cells (.mp-table).
	Bare bool
	// Snug is .pf-table: 12.5 px headings and tighter cells.
	Snug bool
	// Middle centers each cell in its row (vertical-align:middle).
	Middle bool
	// CellFill colors cells, by their widget.
	CellFill map[ui.Widget]string
	sx       float64
	contentW float64
	barH     float64
	drag     bool
	grab     float64
	sy       float64
	contentH float64 // the rows
	barW     float64
	dragV    bool
}

const vmTBarH = 10.0

// tall lets the table scroll its own rows once it is higher than the
// page's box around it.
func (t *vmTableW) tall() *vmTableW { t.MaxH = 360; return t }

// pickHead puts the tick box for every row in the first column's heading.
func (t *vmTableW) pickHead(b *ui.Checkbox) *vmTableW {
	t.HeadBox, t.Children = b, append(t.Children, b)
	return t
}

// shownText is what a cell shows, for sorting by it (tsCellText).
func shownText(w ui.Widget) string {
	if w == nil || !ui.Visible(w) {
		return ""
	}
	switch c := w.(type) {
	case *ui.Label:
		return c.Text
	case *ui.TextField:
		return c.Value
	case *ui.Select:
		for _, o := range c.Options {
			if o.Value == c.Value {
				return o.Text
			}
		}
		return ""
	case *ui.LinkButton:
		return c.Text
	case *ui.Button:
		return c.Text
	case *vmPillW:
		return c.text
	case *ui.Chip:
		return c.Text
	}
	var parts []string
	for _, k := range w.Base().Children {
		if s := shownText(k); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// arrange puts the rows in the order the table is sorted in now.
func (t *vmTableW) arrange() {
	if t.empty != nil {
		return
	}
	col, desc := t.Cols.Sorted()
	by := fmt.Sprint(col, desc)
	if by == t.by {
		return
	}
	t.by = by
	n := len(t.cells)
	given, texts := make([][]ui.Widget, n), make([][]string, n)
	for i, id := range t.ids {
		given[id] = t.cells[i]
	}
	for i, r := range given {
		for _, c := range r {
			texts[i] = append(texts[i], shownText(c))
		}
	}
	t.ids, t.Children = t.Cols.Order(texts), t.Children[:0]
	for i, id := range t.ids {
		t.cells[i] = given[id]
		t.Children = append(t.Children, given[id]...)
	}
	if t.HeadBox != nil {
		t.Children = append(t.Children, t.HeadBox)
	}
}

// vmCell turns a cell value into a widget: a string, a widget or nil.
func vmCellW(v any) ui.Widget {
	switch c := v.(type) {
	case nil:
		return vmLine("")
	case string:
		return vmLine(c)
	case ui.Widget:
		if c == nil {
			return vmLine("")
		}
		return c
	}
	return vmLine("")
}

// vmSpan is a row that is one cell across every column: more on the row
// above it, or, where the table starts with one, its group's title.
type vmSpan struct{ ui.Widget }

// spans is whether row r is a vmSpan.
func (t *vmTableW) spans(r []ui.Widget) bool { return len(r) == 1 && len(t.Cols.Heads) > 1 }

func vmTable(heads []string, rows [][]any) *vmTableW {
	t := &vmTableW{hoverRow: -1, by: "-1 false", Cols: ui.TableCols{Heads: heads}}
	for _, r := range rows {
		var line []ui.Widget
		if len(r) == 1 {
			if sp, ok := r[0].(vmSpan); ok {
				t.Children = append(t.Children, sp.Widget)
				t.ids = append(t.ids, len(t.cells))
				t.cells = append(t.cells, []ui.Widget{sp.Widget})
				continue
			}
		}
		for i := range heads {
			var v any
			if i < len(r) {
				v = r[i]
			}
			w := vmCellW(v)
			line = append(line, w)
			t.Children = append(t.Children, w)
		}
		t.ids = append(t.ids, len(t.cells))
		t.cells = append(t.cells, line)
	}
	if len(rows) == 0 {
		t.empty = vmLine("Nothing here.")
		t.Children = append(t.Children, t.empty)
	}
	return t
}

// pads are the cells' padding (6 and 5 x 8, times --sp).
func (t *vmTableW) pads(x *ui.Ctx) (px, headY, cellY float64) {
	if t.Bare {
		return 2, 1, 1
	}
	sp := x.Sp()
	if t.Snug {
		return 6 * sp, 4 * sp, 4 * sp
	}
	if t.Middle {
		return 8 * sp, 6 * sp, 4 * sp
	}
	return 8 * sp, 6 * sp, 5 * sp
}

func (t *vmTableW) headFont(x *ui.Ctx) ui.Font {
	if t.Bare {
		return x.Theme.SansFont(x.FzSize(14, 10.5), ui.WeightBold)
	}
	if t.HeadPlain {
		return x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightBold)
	}
	if t.Snug {
		return x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold)
	}
	return x.Theme.SansFont(x.FzSize(11.5, 10.5), ui.WeightSemibold)
}

const vmTSortW = 14.0

// widths are the columns' own widths, padding and all, in w.
func (t *vmTableW) widths(x *ui.Ctx, w float64) []float64 {
	n := len(t.Cols.Heads)
	if len(t.Fixed) == n {
		out, left, flex := append([]float64(nil), t.Fixed...), w, 0
		for _, v := range out {
			if left -= v; v == 0 {
				flex++
			}
		}
		for i, v := range out {
			if v == 0 {
				out[i] = math.Max(60, left/float64(flex))
			}
		}
		return out
	}
	px, _, _ := t.pads(x)
	f := t.headFont(x)
	nat, minW := make([]float64, n), make([]float64, n)
	for i, h := range t.Cols.Heads {
		hw := x.Measure(f, h).W + 2*px
		if t.OnHead == nil && t.Cols.CanSort(i) {
			hw += vmTSortW
		}
		// Headings never wrap, so no column is narrower than its own.
		hw = math.Max(hw, t.MinCol)
		nat[i], minW[i] = hw, hw
	}
	for _, r := range t.cells {
		if t.spans(r) {
			continue
		}
		for i, c := range r {
			cw := ui.MeasureOf(x, c, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W + 2*px
			nat[i] = math.Max(nat[i], cw)
			switch c := c.(type) {
			case *ui.Button, *ui.Select: // as wide as they are
			case *pfCell:
				cw = c.min + 2*px
			default:
				// A choice list keeps the chip beside it whole.
				if t.FitSelects && hasSelect(c) {
					cw = math.Min(cw, selectCellMin+2*px)
				} else if !hasSelect(c) {
					cw = math.Min(cw, 60+2*px)
				}
			}
			minW[i] = math.Max(minW[i], cw)
		}
	}
	total := 0.0
	for _, v := range nat {
		total += v
	}
	out := make([]float64, n)
	if t.NoWrap && total > w {
		// Whole pixels, so a cell's last letter is never clipped.
		for i := range nat {
			out[i] = math.Ceil(nat[i]) + 1
		}
		return out
	}
	if total <= w && t.Bare {
		return nat
	}
	if total <= w {
		// Room to spare goes to the columns in proportion, as in a browser.
		fixed := 0.0
		if t.HeadBox != nil || t.PickCol {
			fixed = nat[0]
		}
		for i := range nat {
			if out[i] = nat[i]; i > 0 || fixed == 0 {
				out[i] *= (w - fixed) / (total - fixed)
			}
		}
		return out
	}
	// Shrink the widest columns first, never below their minimum.
	copy(out, nat)
	for iter := 0; iter < 40; iter++ {
		over, flex := -w, 0.0
		for i, v := range out {
			over += v
			flex += math.Max(0, v-minW[i])
		}
		if over <= 0.5 || flex <= 0 {
			break
		}
		// What doesn't fit at every least width scrolls sideways.
		over = math.Min(over, flex)
		for i := range out {
			out[i] -= over * math.Max(0, out[i]-minW[i]) / flex
		}
	}
	return out
}

// selectCellMin is how narrow a choice list gets with FitSelects: its words
// are cut and the open list shows them whole.
const selectCellMin = 140.0

// hasSelect says that a cell holds a choice list with something beside it.
func hasSelect(w ui.Widget) bool {
	for _, k := range w.Base().Children {
		if _, ok := k.(*ui.Select); ok {
			return true
		}
	}
	return false
}

func (t *vmTableW) measureRows(x *ui.Ctx, w float64) float64 {
	px, hy, cy := t.pads(x)
	t.arrange()
	place := func(w float64) {
		if t.colW = t.Cols.Lay(t.widths(x, w), w); t.empty != nil {
			t.contentH = ui.MeasureOf(x, t.empty, ui.Size{W: w - 2*px, H: math.Inf(1)}).H + 2*cy
			return
		}
		t.contentH, t.rowH = 0, t.rowH[:0]
		for i, r := range t.cells {
			h := 0.0
			for i, c := range r {
				cw := t.colW[i]
				if t.spans(r) {
					cw = w
				}
				h = math.Max(h, ui.MeasureOf(x, c, ui.Size{W: math.Max(1, cw-2*px), H: math.Inf(1)}).H)
			}
			if h += 2 * cy; i > 0 {
				h++ // the line between rows
			}
			t.rowH = append(t.rowH, h)
			t.contentH += h
		}
	}
	t.headH = ui.LineHeight(t.headFont(x)) + 2*hy + 1
	t.barW, t.barH = 0, 0
	place(w)
	max := t.MaxH
	if max > 0 && x.ViewH() <= 720 {
		max = math.Min(max, 230)
	}
	if t.MaxVH > 0 {
		max = t.MaxVH * x.ViewH()
	}
	if max > 0 && t.headH+t.contentH+2 > max {
		t.barW = vmTBarH
		place(w - t.barW)
	}
	t.contentW = 0
	for _, cw := range t.colW {
		t.contentW += cw
	}
	if t.contentW > w-t.barW+0.5 {
		t.barH = vmTBarH
	}
	h := t.headH + t.contentH + 2 + t.barH
	if t.barW > 0 {
		h = max
	}
	return h
}

// ViewRect is the rows' view, under the headings and beside the bars.
func (t *vmTableW) ViewRect() ui.Rect {
	r := t.Bounds
	return ui.Rect{X: r.X + 1, Y: r.Y + 1 + t.headH, W: r.W - 2 - t.barW, H: math.Max(0, r.H-2-t.headH-t.barH)}
}

func (t *vmTableW) maxX() float64 { return math.Max(0, t.contentW-t.ViewRect().W) }
func (t *vmTableW) maxY() float64 {
	if t.barW == 0 {
		return 0
	}
	return math.Max(0, t.contentH-t.ViewRect().H)
}

// bar is the sideways scroll bar's thumb, or an empty rect.
func (t *vmTableW) bar() ui.Rect {
	if t.barH == 0 {
		return ui.Rect{}
	}
	r := t.ViewRect()
	w := math.Max(24, r.W*r.W/t.contentW)
	pos := 0.0
	if m := t.maxX(); m > 0 {
		pos = (r.W - w) * t.sx / m
	}
	return ui.Rect{X: r.X + pos, Y: t.Bounds.Bottom() - vmTBarH, W: w, H: vmTBarH - 2}
}

// barV is the rows' scroll bar's thumb, or an empty rect.
func (t *vmTableW) barV() ui.Rect {
	m := t.maxY()
	if m == 0 {
		return ui.Rect{}
	}
	r := t.ViewRect()
	h := math.Max(24, r.H*r.H/t.contentH)
	return ui.Rect{X: r.Right() + 1, Y: r.Y + (r.H-h)*t.sy/m, W: vmTBarH - 2, H: h}
}

func (t *vmTableW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: t.measureRows(x, avail.W-2)}
}

func (t *vmTableW) Layout(x *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	px, _, cy := t.pads(x)
	t.measureRows(x, r.W-2)
	t.sx = math.Max(0, math.Min(t.sx, t.maxX()))
	t.sy = math.Max(0, math.Min(t.sy, t.maxY()))
	y := r.Y + 1 + t.headH - t.sy
	for ri, row := range t.cells {
		cx, ty := r.X+1-t.sx, y+cy
		if ri > 0 {
			ty++
		}
		for i, c := range row {
			w := math.Max(1, t.colW[i]-2*px)
			if t.spans(row) {
				w = math.Max(1, t.ViewRect().W-2*px)
			}
			cs := ui.MeasureOf(x, c, ui.Size{W: w, H: math.Inf(1)})
			cw := w
			if _, ok := c.(*ui.Label); !ok {
				cw = math.Min(cs.W, w)
			}
			cyy := ty
			if t.Middle {
				in := t.rowH[ri] - 2*cy
				if ri > 0 {
					in--
				}
				cyy += math.Max(0, (in-cs.H)/2)
			}
			c.Layout(x, ui.Rect{X: cx + px, Y: cyy, W: cw, H: cs.H})
			cx += t.colW[i]
		}
		y += t.rowH[ri]
	}
	if t.HeadBox != nil {
		bs := ui.MeasureOf(x, t.HeadBox, ui.Size{W: t.colW[0], H: t.headH})
		t.HeadBox.Layout(x, ui.Rect{X: r.X + 1 + px - t.sx, Y: r.Y + 1 + (t.headH-1-bs.H)/2, W: bs.W, H: bs.H})
	}
	if t.empty != nil {
		es := ui.MeasureOf(x, t.empty, ui.Size{W: r.W - 2*px, H: math.Inf(1)})
		t.empty.Layout(x, ui.Rect{X: r.X + 1 + px, Y: y + cy, W: r.W - 2*px, H: es.H})
	}
}

func (t *vmTableW) rowAt(p ui.Point) int {
	if !t.ViewRect().Contains(p) {
		return -1
	}
	y := t.Bounds.Y + 1 + t.headH - t.sy
	for i, h := range t.rowH {
		if p.Y >= y && p.Y < y+h {
			return i
		}
		y += h
	}
	return -1
}

func (t *vmTableW) Paint(x *ui.Ctx, c ui.Canvas) {
	r, view := t.Bounds, t.ViewRect()
	px, _, _ := t.pads(x)
	line := x.Theme.Themed(ui.Hex("#e6eaf0"), ui.TwinFill)
	head := x.Theme.Themed(ui.Hex("#f8f9fb"), ui.TwinFill)
	if t.Bare {
		head, line = ui.Color{}, ui.Color{}
	} else if t.HeadPlain {
		head = ui.Color{}
	}
	if !t.Plain && !t.Bare {
		c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: t.headH + 1}, 9, head)
	} else {
		c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: t.headH + 1}, head)
	}
	if !t.Bare {
		c.FillRect(ui.Rect{X: r.X, Y: r.Y + t.headH - 9, W: r.W, H: 9}, head)
		c.FillRect(ui.Rect{X: r.X, Y: r.Y + t.headH, W: r.W, H: 1}, x.Theme.Themed(ui.Hex("#e9edf2"), ui.TwinFill))
	}
	c.PushClip(view)
	y := view.Y - t.sy
	for i, h := range t.rowH {
		row := ui.Rect{X: view.X, Y: y, W: view.W, H: h}
		if t.RowFill != nil {
			if col := t.RowFill(t.ids[i]); col.A > 0 {
				c.FillRect(row, x.Theme.Themed(col, ui.TwinFill))
			}
		}
		if t.OnRow != nil && i == t.hoverRow {
			c.FillRect(row, x.Theme.Themed(ui.Hex("#f7faff"), ui.TwinFill))
		}
		if t.CellFill != nil {
			cx := view.X - t.sx
			for ci, w := range t.cells[i] {
				cw := t.colW[ci]
				if t.spans(t.cells[i]) {
					cx, cw = view.X, view.W
				}
				if col := t.CellFill[w]; col != "" {
					c.FillRect(ui.Rect{X: cx, Y: y, W: cw, H: h}, x.Theme.Themed(ui.Hex(col), ui.TwinFill))
				}
				cx += cw
			}
		}
		if i > 0 && !t.Bare {
			c.FillRect(ui.Rect{X: view.X, Y: y, W: view.W, H: 1}, x.Theme.Themed(ui.Hex("#f0f2f6"), ui.TwinFill))
		}
		y += h
	}
	ui.PaintChildren(x, c, &t.Node)
	c.PopClip()
	c.PushClip(ui.Rect{X: view.X, Y: r.Y + 1, W: view.W, H: t.headH})
	hx, f, ink := view.X-t.sx, t.headFont(x), x.Theme.Themed(ui.Hex("#5b677a"), ui.TwinText)
	if t.Bare {
		ink = x.Theme.Themed(ui.Hex("#101828"), ui.TwinText)
	}
	if t.HeadInk != "" {
		ink = x.Theme.Themed(ui.Hex(t.HeadInk), ui.TwinText)
	}
	for i, w := range t.colW {
		t.Cols.PaintHead(x, c, i, ui.Rect{X: hx, Y: r.Y + 1, W: w, H: t.headH - 1}, f, ink, px)
		hx += w
	}
	if t.HeadBox != nil {
		t.HeadBox.Paint(x, c)
	}
	c.PopClip()
	if !t.Plain && !t.Bare {
		c.StrokeRoundRect(r, 9, 1, line)
	}
	for _, b := range []struct {
		ui.Rect
		on bool
	}{{t.bar(), t.drag}, {t.barV(), t.dragV}} {
		if !b.Empty() {
			c.FillRoundRect(b.Rect, 3, x.Theme.ScrollThumb(b.on || x.Hovered(t) && b.Contains(x.Pointer())))
		}
	}
}

// inHead is whether p is over the headings.
func (t *vmTableW) inHead(p ui.Point) bool {
	return t.Bounds.Contains(p) && p.Y < t.Bounds.Y+1+t.headH
}

func (t *vmTableW) scrollX(x *ui.Ctx, v float64) {
	t.sx = math.Max(0, math.Min(v, t.maxX()))
	t.Layout(x, t.Bounds)
	x.Invalidate()
}

func (t *vmTableW) scrollY(x *ui.Ctx, v float64) {
	t.sy = math.Max(0, math.Min(v, t.maxY()))
	t.Layout(x, t.Bounds)
	x.Invalidate()
}

// ShowPart scrolls the table so that r, one of its rows or cells, shows.
func (t *vmTableW) ShowPart(x *ui.Ctx, r ui.Rect) {
	v := t.ViewRect()
	if r.Y != t.Bounds.Y { // a heading is always in view
		if r.Y < v.Y {
			t.scrollY(x, t.sy+r.Y-v.Y-4)
		} else if r.Bottom() > v.Bottom() {
			t.scrollY(x, t.sy+r.Bottom()-v.Bottom()+4)
		}
	}
	if r.X < v.X {
		t.scrollX(x, t.sx+r.X-v.X-4)
	} else if r.Right() > v.Right() && r.W < v.W {
		t.scrollX(x, t.sx+r.Right()-v.Right()+4)
	}
}

func (t *vmTableW) TakesOtherButtons() bool { return true }

// rowMenu is a row's right-click menu: its buttons, then Copy row (ctxPlainRow).
func (t *vmTableW) rowMenu(x *ui.Ctx, row int, at ui.Point) {
	plainRowMenu(x, at, t.cells[row]...)
}

func (t *vmTableW) Event(x *ui.Ctx, e *ui.Event) bool {
	view := t.ViewRect()
	if (e.Kind == ui.MouseDown || e.Kind == ui.MouseUp) && e.Button != ui.ButtonLeft {
		if i := t.rowAt(e.Pos); e.Kind == ui.MouseDown && e.Button == ui.ButtonRight && i >= 0 {
			t.rowMenu(x, i, e.Pos)
			return true
		}
		return false
	}
	// The rows' view takes the pointer from the heading's tick box.
	if t.HeadBox != nil && (e.Kind == ui.MouseDown || e.Kind == ui.MouseUp) && t.HeadBox.Bounds.Contains(e.Pos) {
		return t.HeadBox.Event(x, e)
	}
	switch e.Kind {
	case ui.MouseWheel:
		switch {
		case e.Ctrl():
			return false // Ctrl+wheel is the Interface size
		case e.Shift() && t.barH > 0:
			t.scrollX(x, t.sx-e.Wheel*ui.WheelLine)
			return true
		case !e.Shift() && t.maxY() > 0:
			// At either end the page under the table scrolls on.
			was := t.sy
			t.scrollY(x, t.sy-e.Wheel*ui.WheelLine)
			return t.sy != was
		}
		return false
	case ui.MouseDown:
		if b := t.bar(); !b.Empty() && e.Pos.Y >= b.Y-1 {
			switch {
			case b.Contains(e.Pos):
				t.drag, t.grab = true, e.Pos.X-b.X
			case e.Pos.X < b.X:
				t.scrollX(x, t.sx-view.W*0.9)
			default:
				t.scrollX(x, t.sx+view.W*0.9)
			}
			x.Capture(t)
			return true
		}
		if b := t.barV(); !b.Empty() && e.Pos.X >= view.Right() && e.Pos.Y >= view.Y {
			switch {
			case b.Contains(e.Pos):
				t.dragV, t.grab = true, e.Pos.Y-b.Y
			case e.Pos.Y < b.Y:
				t.scrollY(x, t.sy-view.H*0.9)
			default:
				t.scrollY(x, t.sy+view.H*0.9)
			}
			x.Capture(t)
			return true
		}
	case ui.MouseMove:
		if t.drag {
			if track := view.W - t.bar().W; track > 0 {
				t.scrollX(x, (e.Pos.X-t.grab-view.X)/track*t.maxX())
			}
			return true
		}
		if t.dragV {
			if track := view.H - t.barV().H; track > 0 {
				t.scrollY(x, (e.Pos.Y-t.grab-view.Y)/track*t.maxY())
			}
			return true
		}
	case ui.MouseUp:
		if t.drag || t.dragV {
			t.drag, t.dragV = false, false
			return true
		}
	}
	if t.Cols.Event(x, t, e, view.X-t.sx, t.inHead(e.Pos), func() {
		t.Layout(x, t.Bounds)
		x.Invalidate()
	}) {
		return true
	}
	if i := t.Cols.HeadAt(e.Pos.X - view.X + t.sx); t.OnHead != nil && i >= 0 && t.inHead(e.Pos) && t.Cols.GripAt(e.Pos.X-view.X+t.sx) < 0 {
		switch {
		case e.Kind == ui.MouseMove && t.HeadTip != nil:
			t.Cursor, t.Tooltip = ui.CursorHand, t.HeadTip(i)
		case e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft:
			t.OnHead(i)
			return true
		}
	}
	if t.OnRow == nil {
		return false
	}
	switch e.Kind {
	case ui.MouseMove:
		if i := t.rowAt(e.Pos); i != t.hoverRow {
			t.hoverRow = i
			x.Invalidate()
		}
	case ui.MouseUp:
		if i := t.rowAt(e.Pos); e.Button == ui.ButtonLeft && i >= 0 {
			t.OnRow(t.ids[i])
			return true
		}
	}
	return false
}

// vmFindW is one finding of vmFindingsList: the round mark and its text.
type vmFindW struct {
	*ui.Box
	sev string
	col ui.Color
	msg *ui.Label
}

var vmFindColor = map[string]string{"blocker": "#8c2626", "warning": "#74551f", "good": "#1d6b43", "note": "#5b6b80"}

// vmFinding is one li of .vm-findings: a disc bullet in the item's color
// (padding-left 18*sp), the message (blockers 600) and its action under
// it (.vm-finding-action).
func vmFinding(sev, msg, action string, extra ...ui.Widget) *vmFindW {
	l := vmText(msg, 12, ui.WeightNormal, ui.ToneText)
	if sev == "blocker" {
		l.Weight = ui.WeightSemibold
	}
	l.Wrap, l.Shrink, l.LineHeight = true, true, 1.45
	col := vmFindColor[sev]
	if col == "" {
		col = "#334156"
	}
	cc := ui.Hex(col)
	l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(cc, ui.TwinText) }
	kids := []ui.Widget{l}
	if action != "" {
		a := vmLine(action)
		a.LineHeight = 1.45
		a.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText) }
		kids = append(kids, a)
	}
	kids = append(kids, extra...)
	b := ui.VBox(0, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Left: 18 * x.Sp()}} }
	return &vmFindW{Box: b, sev: sev, col: cc, msg: l}
}

func (f *vmFindW) Paint(x *ui.Ctx, c ui.Canvas) {
	ft := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	lh := x.FzSize(12, 10.5) * 1.45
	bw := x.Measure(ft, "•").W
	ui.TextCentered(c, ft, x.Theme.Themed(f.col, ui.TwinText), f.Bounds.X+18*x.Sp()-bw-6, ui.Rect{X: f.Bounds.X, Y: f.msg.Bounds.Y, W: 18 * x.Sp(), H: lh}, "•")
	f.Box.Paint(x, c)
}

// vmFindings is the .vm-findings list.
func vmFindings(items ...ui.Widget) ui.Widget {
	var kids []ui.Widget
	for _, it := range items {
		if it != nil {
			kids = append(kids, it)
		}
	}
	b := ui.VBox(0, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Top: 4 * x.Sp()}} }
	b.Gap = 2.8 // li margin 4*sp
	return b
}

// vmFoldRow is vmTreeNode as a fold that opens in a right-side drawer
// (owner rule: no collapsed dropdowns): the title, its short line and ›.
type vmFoldRow struct {
	ui.Node
	Title, Sub string
	OnOpen     func()
}

func (f *vmFoldRow) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 25} }
func (f *vmFoldRow) Layout(_ *ui.Ctx, r ui.Rect)              { f.Bounds = r }
func (f *vmFoldRow) Paint(x *ui.Ctx, c ui.Canvas) {
	r := f.Bounds
	fill := ui.Hex("#ffffff")
	if x.Hovered(f) {
		fill = ui.Hex("#f5f8fd")
	}
	c.FillRoundRect(r, 6, x.Theme.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, 6, 1, x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill))
	bf := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightBold)
	tx := x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText)
	y := r.Y + (r.H-16)/2
	c.Text(bf, tx, r.X+7, y, f.Title)
	cx := r.X + 7 + x.Measure(bf, f.Title).W + 4
	sf := x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	c.Text(sf, x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText), cx, y+1, f.Sub)
	cx += x.Measure(sf, f.Sub).W + 6
	c.Text(bf, x.Theme.Themed(ui.Hex("#2f6fd6"), ui.TwinText), cx, y, "›")
	if x.FocusVisible(f) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 7, 2, ui.Hex("#2563eb"))
	}
}
func (f *vmFoldRow) Event(x *ui.Ctx, e *ui.Event) bool {
	if (e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && f.Bounds.Contains(e.Pos)) || (e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace)) {
		if f.OnOpen != nil {
			f.OnOpen()
		}
		return true
	}
	return false
}

// vmPill is .vm-pill (Power on, Connected).
// vmPillW is .vm-pill and .run-chip: a filled pill, no border,
// 11*fz text, line-height 18*fz, padding 0 8*sp.
type vmPillW struct {
	ui.Node
	text   string
	bg, fg ui.Color
	weight int
	minW   float64
}

func (p *vmPillW) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(x.FzSize(11, 10.5), p.weight) }
func (p *vmPillW) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	return ui.Size{W: math.Max(p.minW, x.Measure(p.font(x), p.text).W+16*x.Sp()), H: 18 * x.Fz()}
}
func (p *vmPillW) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }
func (p *vmPillW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := p.Bounds
	c.FillRoundRect(r, r.H/2, x.Theme.Themed(p.bg, ui.TwinFill))
	ui.TextCentered(c, p.font(x), x.Theme.Themed(p.fg, ui.TwinText), r.X+(r.W-x.Measure(p.font(x), p.text).W)/2, r, p.text)
}
func (p *vmPillW) Event(*ui.Ctx, *ui.Event) bool { return false }

// vmPill is .vm-pill (the power state and other plain facts).
func vmPill(s string) ui.Widget {
	return &vmPillW{text: s, bg: ui.Hex("#edf1f7"), fg: ui.Hex("#334156"), weight: 650}
}

// vmChip is vmChip: a readiness status .run-chip.
func vmChip(status string) *vmPillW {
	p := &vmPillW{minW: 96, text: vmStatusLabel(status), bg: ui.Hex("#edf1f7"), fg: ui.Hex("#52647c"), weight: ui.WeightBold}
	switch status {
	case "ready":
		p.bg, p.fg = ui.Hex("#e8f7ef"), ui.Hex("#1d6b43")
	case "review":
		p.bg, p.fg = ui.Hex("#fff1d8"), ui.Hex("#8a5612")
	case "blocked":
		p.bg, p.fg = ui.Hex("#fceceb"), ui.Hex("#a33b3b")
	}
	return p
}

func vmLower(s string) string { return strings.ToLower(s) }

// vmText is a label sized as the page sizes this tool's text:
// max(10.5px, calc(size*var(--fz))).
func vmText(s string, size float64, weight int, tone ui.Tone) *ui.Label {
	l := ui.Text(s, size, weight, tone)
	l.FzMin, l.LineHeight = 10.5, 1.45
	return l
}

// vmHvuTile is .hvu-tile: a label, a large value, a short line and the
// sparkline of its history; a tile with go_ is a button.
type vmHvuTile struct {
	ui.Node
	label, value, sub, title string
	series                   []float64
	max                      float64
	go_                      func()
	wait                     bool
	press                    bool
}

func (t *vmHvuTile) fonts(x *ui.Ctx) (lab, val, sub ui.Font) {
	th := x.Theme
	return th.SansFont(x.FzSize(12, 10.5), ui.WeightNormal), th.SansFont(math.Max(14, 22*x.Fz()), ui.WeightSemibold), th.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
}

func (t *vmHvuTile) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	sp := x.Sp()
	h := 2 + 20*sp + x.FzSize(12, 10.5)*1.45 + math.Max(14, 22*x.Fz())*1.2 + x.FzSize(11, 10.5)*1.45 + 6*sp + 28
	return ui.Size{W: avail.W, H: h}
}
func (t *vmHvuTile) Layout(_ *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	t.Focusable = t.go_ != nil
	t.Tooltip = t.title
	if t.go_ != nil {
		t.Cursor = ui.CursorHand
	}
}
func (t *vmHvuTile) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	r := t.Bounds
	fill, line := ui.Hex("#ffffff"), ui.Hex("#d5dde8")
	if t.go_ != nil && x.Hovered(t) {
		fill, line = ui.Hex("#f7faff"), ui.Hex("#7aa0cf")
	}
	c.FillRoundRect(r, 10, th.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, 10, 1, th.Themed(line, ui.TwinFill))
	lab, val, sub := t.fonts(x)
	sp := x.Sp()
	in := ui.Rect{X: r.X + 1 + 12*sp, Y: r.Y + 1 + 10*sp, W: r.W - 2 - 24*sp}
	alpha := func(col ui.Color) ui.Color {
		if t.wait {
			col.A = uint8(float64(col.A) * 0.7)
		}
		return col
	}
	y := in.Y
	lh := x.FzSize(12, 10.5) * 1.45
	ui.TextCentered(c, lab, alpha(th.Themed(ui.Hex("#5d6d82"), ui.TwinText)), in.X, ui.Rect{X: in.X, Y: y, W: in.W, H: lh}, ui.TextFits(c, lab, t.label, in.W))
	y += lh
	vh := math.Max(14, 22*x.Fz()) * 1.2
	ui.TextCentered(c, val, alpha(th.Themed(ui.Hex("#273449"), ui.TwinText)), in.X, ui.Rect{X: in.X, Y: y, W: in.W, H: vh}, ui.TextFits(c, val, t.value, in.W))
	y += vh
	sh := x.FzSize(11, 10.5) * 1.45
	ui.TextCentered(c, sub, alpha(th.Themed(ui.Hex("#6b7c91"), ui.TwinText)), in.X, ui.Rect{X: in.X, Y: y, W: in.W, H: sh}, ui.TextFits(c, sub, t.sub, in.W))
	y += sh + 6*sp
	if t.series != nil {
		vmPaintSpark(x, c, ui.Rect{X: in.X, Y: y, W: in.W, H: 28}, t.series, t.max)
	}
	if x.FocusVisible(t) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 12, 2, th.Primary)
	}
}
func (t *vmHvuTile) Event(x *ui.Ctx, e *ui.Event) bool {
	if t.go_ == nil {
		return false
	}
	switch e.Kind {
	case ui.MouseMove:
		x.Invalidate()
		return true
	case ui.MouseDown:
		t.press = true
		return true
	case ui.MouseUp:
		if t.press && t.Bounds.Contains(e.Pos) {
			t.go_()
		}
		t.press = false
		return true
	case ui.KeyDown:
		if e.Key == ui.KeyEnter || e.Key == ui.KeySpace {
			t.go_()
			return true
		}
	}
	return false
}

// vmHvuTiles is .hvu-tiles: repeat(auto-fill, minmax(160px, 1fr)).
func vmHvuTiles(tiles []ui.Widget) ui.Widget {
	g := newDxGrid(160, 7, 7, tiles...)
	b := ui.VBox(0, g)
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Bottom: 12 * x.Sp()}} }
	return b
}

// vmSpark is .hvu-spark in a table cell.
type vmSpark struct {
	ui.Node
	series []float64
	max    float64
}

func (s *vmSpark) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: s.FixedW, H: s.FixedH} }
func (s *vmSpark) Layout(_ *ui.Ctx, r ui.Rect)      { s.Bounds = r }
func (s *vmSpark) Paint(x *ui.Ctx, c ui.Canvas)     { vmPaintSpark(x, c, s.Bounds, s.series, s.max) }
func (s *vmSpark) Event(*ui.Ctx, *ui.Event) bool    { return false }

// vmPaintSpark is hvuSpark: one series in a 120x28 view box stretched to
// r; -1 is a missing reading and breaks the line; no readings draw a
// dashed base line.
func vmPaintSpark(x *ui.Ctx, c ui.Canvas, r ui.Rect, pts []float64, max float64) {
	top := max
	if top == 0 {
		for _, p := range pts {
			if p > top {
				top = p
			}
		}
	}
	if top == 0 {
		top = 1
	}
	const w, h = 120.0, 28.0
	n := math.Max(float64(len(pts)), 2)
	sx, sy := r.W/w, r.H/h
	var lines [][]ui.Point
	var cur []ui.Point
	for i, p := range pts {
		if p < 0 {
			if len(cur) > 0 {
				lines = append(lines, cur)
			}
			cur = nil
			continue
		}
		px := float64(i)*(w-2)/(n-1) + 1
		py := h - 2 - math.Min(p, top)*(h-4)/top
		cur = append(cur, ui.Point{X: r.X + px*sx, Y: r.Y + py*sy})
	}
	if len(cur) > 0 {
		lines = append(lines, cur)
	}
	if len(lines) == 0 {
		col := x.Theme.Themed(ui.Hex("#c9d3df"), ui.TwinFill)
		y := r.Y + (h-2)*sy
		for dx := r.X + sx; dx < r.Right()-sx; dx += 6 {
			c.Line(ui.Point{X: dx, Y: y}, ui.Point{X: math.Min(dx+3, r.Right()-sx), Y: y}, 1, col)
		}
		return
	}
	c.StrokePath(lines, 1.6, x.Theme.Themed(ui.Hex("#2f6fb7"), ui.TwinText))
}

// KeyParts are the headings and rows that can be pressed.
func (t *vmTableW) KeyParts() []ui.Rect {
	var out []ui.Rect
	view := t.ViewRect()
	px := view.X - t.sx
	for i, w := range t.colW {
		if t.OnHead != nil || t.Cols.CanSort(i) {
			out = append(out, ui.Rect{X: px, Y: t.Bounds.Y, W: w, H: t.headH})
		}
		px += w
	}
	if t.OnRow != nil {
		y := view.Y - t.sy
		for _, h := range t.rowH {
			if y+h > view.Y && y < view.Bottom() {
				out = append(out, ui.Rect{X: t.Bounds.X, Y: y, W: t.Bounds.W, H: h})
			}
			y += h
		}
	}
	return out
}
