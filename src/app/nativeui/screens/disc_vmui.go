package screens

import (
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

// vmCardsW is .vm-cards: an auto-fill grid of 270 px columns, 12 px apart,
// whose cards stretch to their row's height; a wide card takes a row.
type vmCardsW struct {
	ui.Node
	wide map[ui.Widget]bool
	rows [][]ui.Widget
}

func newVmCards() *vmCardsW { return &vmCardsW{wide: map[ui.Widget]bool{}} }

func (g *vmCardsW) cols(w float64) int {
	n := int((w + 12) / (270 + 12))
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
	return (w - (n-1)*12) / n
}

func (g *vmCardsW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 0.0
	for i, row := range g.plan(avail.W) {
		if i > 0 {
			h += 12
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
	g.Bounds = r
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
			cx += w + 12
		}
		y += rh + 12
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
	t := vmText(title, 14, ui.WeightSemibold, ui.ToneText)
	t.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText) }
	head := ui.HBox(8, t)
	head.Align = ui.AlignCenter
	body := ui.VBox(4)
	k := &vmCardW{head: head, body: body}
	k.Box = ui.VBox(4, head, body)
	k.Box.Align = ui.AlignStretch
	k.Box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 10, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Padding: ui.Insets{Top: 10, Right: 14, Bottom: 12, Left: 14}}
	}
	g.Children = append(g.Children, k)
	if wide {
		g.wide[k] = true
	}
	return k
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
	k.head.Children = append(k.head.Children, ui.Spacer(), ui.NewLinkButton(text, fn))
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
		l := vmText(p.label, 12, ui.WeightSemibold, ui.ToneMuted)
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
	vw := math.Max(20, avail.W-lw-14)
	h := 0.0
	for i := range k.labs {
		if i > 0 {
			h += 3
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
	vw := math.Max(20, r.W-lw-14)
	y := r.Y
	for i := range k.labs {
		a := k.labs[i].Measure(x, ui.Size{W: lw, H: math.Inf(1)}).H
		vs := k.vals[i].Measure(x, ui.Size{W: vw, H: math.Inf(1)})
		h := math.Max(a, vs.H)
		k.labs[i].Layout(x, ui.Rect{X: r.X, Y: y, W: lw, H: a})
		k.vals[i].Layout(x, ui.Rect{X: r.X + lw + 14, Y: y, W: math.Min(vw, math.Max(vs.W, 1)), H: vs.H})
		if _, ok := k.vals[i].(*ui.Label); ok {
			k.vals[i].Layout(x, ui.Rect{X: r.X + lw + 14, Y: y, W: vw, H: vs.H})
		}
		y += h + 3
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
	row := ui.HBox(6, kids...)
	row.Wrap, row.RowGap = true, 2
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
}

func vmUsage(label, detail string, pct int) *vmUsageW {
	u := &vmUsageW{Label: label, Detail: detail, Pct: pct}
	u.Tooltip = ""
	return u
}

func (u *vmUsageW) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 31} }
func (u *vmUsageW) Layout(_ *ui.Ctx, r ui.Rect)              { u.Bounds = r }
func (u *vmUsageW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := u.Bounds
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	col := x.Theme.Themed(ui.Hex("#334156"), ui.TwinText)
	c.Text(f, col, r.X, r.Y+1, u.Label)
	dw := x.Measure(f, u.Detail).W
	c.Text(f, col, r.X+r.W-dw, r.Y+1, u.Detail)
	bar := ui.Rect{X: r.X, Y: r.Y + 20, W: r.W, H: 8}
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
	h := 18.0 + 24 + 16
	if s.Sub != "" {
		h += 15
	}
	return ui.Size{W: avail.W, H: h}
}
func (s *vmStatW) Layout(_ *ui.Ctx, r ui.Rect) { s.Bounds = r }
func (s *vmStatW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := s.Bounds
	fill, line := ui.Hex("#f7f9fc"), ui.Hex("#d5dde8")
	if x.Hovered(s) && s.OnClick != nil {
		fill, line = ui.Hex("#eef4fe"), ui.Hex("#2f6fd6")
	}
	c.FillRoundRect(r, 8, x.Theme.Themed(fill, ui.TwinFill))
	c.StrokeRoundRect(r, 8, 1, x.Theme.Themed(line, ui.TwinFill))
	tx := x.Theme.Themed(ui.Hex("#101828"), ui.TwinText)
	c.Text(x.Theme.SansFont(x.FzSize(20, 10.5), ui.WeightSemibold), tx, r.X+10, r.Y+8, formatCount(s.Count))
	mut := x.Theme.Themed(ui.Hex("#334156"), ui.TwinText)
	c.Text(x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal), mut, r.X+10, r.Y+33, s.Text)
	if s.Sub != "" {
		c.Text(x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal), x.Theme.Themed(ui.Hex("#596b80"), ui.TwinText), r.X+10, r.Y+49, s.Sub)
	}
	if x.FocusVisible(s) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 9, 2, ui.Hex("#2563eb"))
	}
}
func (s *vmStatW) Event(x *ui.Ctx, e *ui.Event) bool {
	if s.OnClick == nil {
		return false
	}
	if e.Kind == ui.MouseUp && e.Button == 0 && s.Bounds.Contains(e.Pos) {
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
	return newDxGrid(112, 8, 8, kids...)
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
	heads []*ui.Label
	cells [][]ui.Widget
	empty *ui.Label
	colW  []float64
	rowH  []float64
	headH float64
	// OnRow makes rows selectable (the VM list); Selected and Picked
	// shade them.
	OnRow    func(i int)
	RowFill  func(i int) ui.Color
	hoverRow int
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

func vmTable(heads []string, rows [][]any) *vmTableW {
	t := &vmTableW{hoverRow: -1}
	for _, h := range heads {
		l := vmText(h, 12, ui.WeightSemibold, ui.ToneText)
		l.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#334156"), ui.TwinText) }
		t.heads = append(t.heads, l)
		t.Children = append(t.Children, l)
	}
	for _, r := range rows {
		var line []ui.Widget
		for i := range heads {
			var v any
			if i < len(r) {
				v = r[i]
			}
			w := vmCellW(v)
			line = append(line, w)
			t.Children = append(t.Children, w)
		}
		t.cells = append(t.cells, line)
	}
	if len(rows) == 0 {
		t.empty = vmLine("Nothing here.")
		t.Children = append(t.Children, t.empty)
	}
	return t
}

const vmTPadX, vmTPadY = 8.0, 5.0

func (t *vmTableW) widths(x *ui.Ctx, w float64) []float64 {
	n := len(t.heads)
	nat := make([]float64, n)
	minW := make([]float64, n)
	for i, h := range t.heads {
		hw := h.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W
		nat[i], minW[i] = hw, math.Min(hw, 90)
	}
	for _, r := range t.cells {
		for i, c := range r {
			nat[i] = math.Max(nat[i], c.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).W)
		}
	}
	inner := w - float64(n)*2*vmTPadX
	total := 0.0
	for i := range nat {
		minW[i] = math.Max(minW[i], math.Min(nat[i], 60))
		total += nat[i]
	}
	out := make([]float64, n)
	if total <= inner {
		extra := (inner - total) / float64(n)
		for i := range nat {
			out[i] = nat[i] + extra
		}
		return out
	}
	// Shrink the widest columns first, never below their minimum.
	copy(out, nat)
	for iter := 0; iter < 40; iter++ {
		sum := 0.0
		for _, v := range out {
			sum += v
		}
		over := sum - inner
		if over <= 0.5 {
			break
		}
		flex := 0.0
		for i := range out {
			flex += math.Max(0, out[i]-minW[i])
		}
		if flex <= 0 {
			break
		}
		for i := range out {
			out[i] -= over * math.Max(0, out[i]-minW[i]) / flex
		}
	}
	return out
}

func (t *vmTableW) measureRows(x *ui.Ctx, w float64) float64 {
	if t.empty != nil {
		t.colW = []float64{w}
	} else {
		t.colW = t.widths(x, w)
	}
	t.headH = 0
	for i, h := range t.heads {
		if i < len(t.colW) {
			t.headH = math.Max(t.headH, h.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)}).H)
		}
	}
	t.headH += 2 * 6
	total := t.headH
	t.rowH = t.rowH[:0]
	for _, r := range t.cells {
		h := 0.0
		for i, c := range r {
			h = math.Max(h, c.Measure(x, ui.Size{W: t.colW[i], H: math.Inf(1)}).H)
		}
		h += 2 * vmTPadY
		t.rowH = append(t.rowH, h)
		total += h
	}
	if t.empty != nil {
		total += t.empty.Measure(x, ui.Size{W: w, H: math.Inf(1)}).H + 2*vmTPadY
	}
	return total + 2
}

func (t *vmTableW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: t.measureRows(x, avail.W-2)}
}

func (t *vmTableW) Layout(x *ui.Ctx, r ui.Rect) {
	t.Bounds = r
	t.measureRows(x, r.W-2)
	cx := r.X + 1
	for i, h := range t.heads {
		w := 60.0
		if t.empty == nil {
			w = t.colW[i]
		}
		hs := h.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)})
		h.Layout(x, ui.Rect{X: cx + vmTPadX, Y: r.Y + 1 + 6, W: math.Min(hs.W, w), H: hs.H})
		cx += w + 2*vmTPadX
	}
	y := r.Y + 1 + t.headH
	for ri, row := range t.cells {
		cx := r.X + 1
		for i, c := range row {
			cs := c.Measure(x, ui.Size{W: t.colW[i], H: math.Inf(1)})
			w := t.colW[i]
			if _, ok := c.(*ui.Label); !ok {
				w = math.Min(cs.W, t.colW[i])
			}
			c.Layout(x, ui.Rect{X: cx + vmTPadX, Y: y + vmTPadY, W: w, H: cs.H})
			cx += t.colW[i] + 2*vmTPadX
		}
		y += t.rowH[ri]
	}
	if t.empty != nil {
		es := t.empty.Measure(x, ui.Size{W: r.W - 2*vmTPadX, H: math.Inf(1)})
		t.empty.Layout(x, ui.Rect{X: r.X + 1 + vmTPadX, Y: y + vmTPadY, W: r.W - 2*vmTPadX, H: es.H})
	}
}

func (t *vmTableW) rowAt(p ui.Point) int {
	y := t.Bounds.Y + 1 + t.headH
	for i, h := range t.rowH {
		if p.Y >= y && p.Y < y+h {
			return i
		}
		y += h
	}
	return -1
}

func (t *vmTableW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := t.Bounds
	line := x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill)
	c.FillRoundRect(r, 8, x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill))
	c.PushClip(r)
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: t.headH + 1}, x.Theme.Themed(ui.Hex("#f5f7fa"), ui.TwinFill))
	c.FillRect(ui.Rect{X: r.X, Y: r.Y + t.headH, W: r.W, H: 1}, x.Theme.Themed(ui.Hex("#e9edf2"), ui.TwinFill))
	y := r.Y + 1 + t.headH
	for i, h := range t.rowH {
		if t.RowFill != nil {
			if col := t.RowFill(i); col.A > 0 {
				c.FillRect(ui.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: h}, x.Theme.Themed(col, ui.TwinFill))
			}
		}
		if t.OnRow != nil && i == t.hoverRow {
			c.FillRect(ui.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: h}, x.Theme.Themed(ui.Hex("#f7faff"), ui.TwinFill))
		}
		if i > 0 {
			c.FillRect(ui.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1}, x.Theme.Themed(ui.Hex("#edf1f6"), ui.TwinFill))
		}
		y += h
	}
	c.PopClip()
	c.StrokeRoundRect(r, 8, 1, line)
	ui.PaintChildren(x, c, &t.Node)
}

func (t *vmTableW) Event(x *ui.Ctx, e *ui.Event) bool {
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
		if e.Button == 0 && t.Bounds.Contains(e.Pos) {
			if i := t.rowAt(e.Pos); i >= 0 {
				t.OnRow(i)
				return true
			}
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
	if (e.Kind == ui.MouseUp && e.Button == 0 && f.Bounds.Contains(e.Pos)) || (e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace)) {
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
}

func (p *vmPillW) font(x *ui.Ctx) ui.Font { return x.Theme.SansFont(x.FzSize(11, 10.5), p.weight) }
func (p *vmPillW) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	return ui.Size{W: x.Measure(p.font(x), p.text).W + 16*x.Sp(), H: 18 * x.Fz()}
}
func (p *vmPillW) Layout(_ *ui.Ctx, r ui.Rect) { p.Bounds = r }
func (p *vmPillW) Paint(x *ui.Ctx, c ui.Canvas) {
	r := p.Bounds
	c.FillRoundRect(r, r.H/2, x.Theme.Themed(p.bg, ui.TwinFill))
	ui.TextCentered(c, p.font(x), x.Theme.Themed(p.fg, ui.TwinText), r.X+8*x.Sp(), r, p.text)
}
func (p *vmPillW) Event(*ui.Ctx, *ui.Event) bool { return false }

// vmPill is .vm-pill (the power state and other plain facts).
func vmPill(s string) ui.Widget {
	return &vmPillW{text: s, bg: ui.Hex("#edf1f7"), fg: ui.Hex("#334156"), weight: 650}
}

// vmChip is vmChip: a readiness status .run-chip.
func vmChip(status string) ui.Widget {
	p := &vmPillW{text: vmStatusLabel(status), bg: ui.Hex("#edf1f7"), fg: ui.Hex("#52647c"), weight: ui.WeightBold}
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
	l.FzMin = 10.5
	return l
}
