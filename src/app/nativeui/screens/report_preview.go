package screens

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The Write reports preview is the page's srDrawDoc: a cover, facts,
// tiles and the first 12 sections with the first 25 rows of each table,
// drawn in the report's own colors (light, or night when its web page
// theme is dark), with a filter for the preview rows. In the dark theme a
// light report's preview takes the dark twins of its colors, as the page's
// does; a night report keeps its own colors (the page turns those light).

const reportMaxSections, reportMaxRows = 12, 25

type reportInk struct {
	ink, muted, line, bg, surface, accent ui.Color
	// mute is .sr-mute's color, white the cover title's.
	mute, white ui.Color
	// dark is on while the colors are twins.
	dark bool
}

// twin is a light color's twin while the preview is drawn in twins.
func (k reportInk) twin(col ui.Color, as ui.TwinKind) ui.Color {
	if k.dark {
		return ui.DarkTwin(col, as)
	}
	return col
}

func reportColors(doc *ReportDoc, dark bool) reportInk {
	k := reportInk{ui.Hex("#122c45"), ui.Hex("#486078"), ui.Hex("#d7e3eb"), ui.Hex("#f1f6fa"), ui.Hex("#ffffff"), ui.Hex("#08796f"), ui.Hex("#486078"), ui.Hex("#ffffff"), false}
	if doc.Look.Theme == "dark" {
		k.ink, k.muted, k.line, k.bg, k.surface = ui.Hex("#e3e9f2"), ui.Hex("#b1c4d7"), ui.Hex("#394c60"), ui.Hex("#0f1724"), ui.Hex("#162131")
		k.mute = k.muted
	} else if dark {
		k.dark = true
		for _, c := range []*ui.Color{&k.ink, &k.muted, &k.line, &k.bg, &k.surface, &k.accent} {
			*c = ui.DarkTwin(*c, ui.TwinFill)
		}
		k.mute, k.white = ui.DarkTwin(ui.Hex("#52647c"), ui.TwinText), ui.DarkTwin(k.white, ui.TwinText)
	}
	if h := doc.Look.AccentHex; doc.Look.Accent != "" && len(h) == 6 && strings.Trim(strings.ToLower(h), "0123456789abcdef") == "" {
		k.accent = ui.Hex("#" + h)
	}
	return k
}

// reportTone is .sr-chip's fill and ink.
var reportTone = map[string][2]ui.Color{
	"good": {ui.Hex("#e6f6ee"), ui.Hex("#1d6b43")},
	"warn": {ui.Hex("#fff4dc"), ui.Hex("#7a5410")},
	"bad":  {ui.Hex("#fde8e8"), ui.Hex("#8c2626")},
	"live": {ui.Hex("#e8f0fe"), ui.Hex("#245eae")},
}

var reportTileTop = map[string]string{"good": "#128261", "warn": "#e9ae38", "bad": "#bf3c4e"}

func inkLabel(s string, size float64, w int, col ui.Color) *ui.Label {
	l := ui.Text(s, size, w, ui.ToneText)
	l.ColorFn = func(*ui.Ctx) ui.Color { return col }
	l.Wrap = true
	return l
}

func colBox(axis ui.Axis, gap float64, st ui.Style, kids ...ui.Widget) *ui.Box {
	var b *ui.Box
	if axis == ui.AxisRow {
		b = ui.HBox(gap, kids...)
	} else {
		b = ui.VBox(gap, kids...)
	}
	b.Style = st
	b.Align = ui.AlignStretch
	return b
}

// ReportPreview is #srPreview.
type ReportPreview struct {
	ui.Node
	ctx    *ui.Ctx
	box    *ui.Box
	doc    *ReportDoc
	tables []*reportTableView
	owner  []int // the section each table is in
	count  *ui.Label
	// The tools (srPreviewTools) stay in view while the preview scrolls:
	// slot keeps their place among the parts, tools is drawn over it.
	scroll *ui.Scroll
	ink    reportInk
	slot   *ui.Box
	tools  *ui.Box
	jump   *ui.Select
	filter *ui.TextField
	clear  *ui.Button
	toggle *ui.Button
	secs   []*ui.Disclosure
	prior  []bool // which sections were open before the filter
	logo   bool
	dark   bool // the theme it was built for
}

// NewReportPreview draws doc.
func NewReportPreview(doc *ReportDoc, logo bool, scroll *ui.Scroll) *ReportPreview {
	p := &ReportPreview{doc: doc, logo: logo, scroll: scroll}
	p.build()
	return p
}

// retheme draws the preview again when the theme changed, with the same
// filter and the same sections open.
func (p *ReportPreview) retheme(dark bool) {
	if p.dark == dark {
		return
	}
	p.dark = dark
	q, open := "", []bool{}
	if p.filter != nil {
		q = p.filter.Value
	}
	for i, s := range p.secs {
		if q != "" && i < len(p.prior) {
			open = append(open, p.prior[i])
		} else {
			open = append(open, s.Open)
		}
	}
	p.build()
	for i, s := range p.secs {
		s.SetOpen(open[i])
	}
	if q != "" {
		p.filter.SetValue(q)
		p.Filter(q)
	}
	if p.toggle != nil {
		p.sync()
	}
}

func (p *ReportPreview) build() {
	doc, k := p.doc, reportColors(p.doc, p.dark)
	p.ink, p.tables, p.owner, p.secs, p.prior = k, nil, nil, nil, nil
	bar := &ui.Box{}
	bar.Style = ui.Style{Background: k.accent}
	bar.FixedW = 5
	cover := colBox(ui.AxisRow, 0, ui.Style{Background: ui.Hex("#122c45"), Radius: 9},
		bar, colBox(ui.AxisColumn, 2, ui.Style{Padding: ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}},
			inkLabel(doc.Title, 16, ui.WeightBold, k.white),
			inkLabel(doc.Subtitle, 12.5, ui.WeightNormal, ui.Hex("#d9e8f5"))))
	cover.Children[1].Base().Grow = 1
	kids := []ui.Widget{cover}
	if len(doc.Facts) > 0 {
		kids = append(kids, reportFacts(doc.Facts, k))
	}
	if len(doc.Tiles) > 0 {
		row := newAutoGrid(125, 8)
		for _, t := range doc.Tiles {
			top := k.accent
			if h, ok := reportTileTop[t.Tone]; ok {
				top = k.twin(ui.Hex(h), ui.TwinFill)
			}
			strip := &ui.Box{}
			strip.Style, strip.FixedH = ui.Style{Background: top}, 3
			body := colBox(ui.AxisColumn, 0, ui.Style{Padding: ui.Insets{Top: 8, Right: 8, Bottom: 8, Left: 8}},
				inkLabel(t.Value, 20, ui.WeightBold, k.ink), inkLabel(t.Label, 12.5, ui.WeightSemibold, k.ink))
			if t.Detail != "" {
				body.Children = append(body.Children, inkLabel(t.Detail, 12, ui.WeightNormal, k.mute))
			}
			tile := colBox(ui.AxisColumn, 0, ui.Style{Background: k.surface, Border: k.line, BorderW: 1, Radius: 9}, strip, body)
			row.Children = append(row.Children, tile)
		}
		kids = append(kids, row)
	}
	all := doc.Sections
	info := ""
	if len(all) > reportMaxSections {
		info = fmt.Sprintf("Preview shows the first %d of %d sections. ", reportMaxSections, len(all))
		all = all[:reportMaxSections]
	}
	if p.logo {
		info += "The selected logo is added when writing supported files. "
	}
	var secs []ui.Widget
	rows := 0
	for _, s := range all {
		title := s.Title
		if s.Group != "" {
			title = s.Group + " / " + s.Title
		}
		body := colBox(ui.AxisColumn, 8, ui.Style{Padding: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}, Border: k.line, BorderW: 1, BorderSides: &[4]bool{true, false, false, false}})
		if s.Lead != "" {
			body.Children = append(body.Children, inkLabel(s.Lead, 12, ui.WeightNormal, k.mute))
		}
		for _, b := range s.Blocks {
			switch b.Kind {
			case "para":
				body.Children = append(body.Children, inkLabel(b.Text, 12.5, ui.WeightNormal, k.ink))
			case "note":
				edge := &ui.Box{}
				edge.Style, edge.FixedW = ui.Style{Background: k.accent}, 4
				t := colBox(ui.AxisColumn, 0, ui.Style{Padding: ui.Insets{Top: 4, Right: 8, Bottom: 4, Left: 8}}, inkLabel(b.Text, 12.5, ui.WeightNormal, k.ink))
				t.Grow = 1
				body.Children = append(body.Children, colBox(ui.AxisRow, 0, ui.Style{Background: k.bg, Radius: 4}, edge, t))
			case "kv":
				body.Children = append(body.Children, reportFacts(b.Pairs, k))
			case "chart":
				if b.Chart != nil {
					body.Children = append(body.Children, reportChart(b, k))
				}
			case "table":
				if b.Table == nil {
					continue
				}
				if len(b.Table.Rows) == 0 {
					body.Children = append(body.Children, inkLabel(b.Table.Empty, 12, ui.WeightNormal, k.mute))
					continue
				}
				tv := &reportTableView{t: b.Table, k: k}
				tv.all = len(b.Table.Rows)
				if tv.all > reportMaxRows {
					tv.all = reportMaxRows
				}
				rows += tv.all
				tv.filter("")
				p.tables, p.owner = append(p.tables, tv), append(p.owner, len(p.secs))
				body.Children = append(body.Children, tv)
				if len(b.Table.Rows) > reportMaxRows {
					body.Children = append(body.Children, inkLabel(fmt.Sprintf("Preview includes the first %d of %s rows.", reportMaxRows, formatCount(len(b.Table.Rows))), 12, ui.WeightNormal, k.mute))
				}
			}
		}
		sec := ui.NewDisclosure(title, true, body)
		sec.SummarySize, sec.SummaryWeight, sec.SummaryPad, sec.SummaryColor = 12.5, 650, 8, &k.ink
		sec.NoMark, sec.Scaled = true, true
		sec.SummaryInset = 12
		sec.OnToggle = func(bool) { p.sync() }
		p.secs = append(p.secs, sec)
		secs = append(secs, colBox(ui.AxisColumn, 0, ui.Style{Background: k.surface, Border: k.line, BorderW: 1, Radius: 9}, sec))
	}
	if rows > 0 {
		info += fmt.Sprintf("Preview filters apply only to the first %d rows per table and do not change the exported files.", reportMaxRows)
	}
	if info != "" {
		kids = append(kids, inkLabel(strings.TrimSpace(info), 12, ui.WeightNormal, k.mute))
	}
	if len(p.secs) > 0 {
		kids = append(kids, p.buildTools(rows))
	}
	kids = append(kids, secs...)
	p.box = colBox(ui.AxisColumn, 8, ui.Style{Background: k.bg, Border: k.line, BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}}, kids...)
	p.Children = []ui.Widget{p.box}
	if p.tools != nil {
		p.Children = append(p.Children, p.tools)
	}
}

// buildTools is srPreviewTools: jump to a section, filter the rows, clear
// the filter, and fold or open every section. They change the preview only.
func (p *ReportPreview) buildTools(rows int) ui.Widget {
	p.tools = ui.HBox(8)
	p.tools.Style = ui.Style{Background: p.ink.bg, Padding: ui.Insets{Top: 4, Bottom: 4}}
	if len(p.secs) > 1 {
		opts := []ui.Option{{Value: "", Text: "Jump to section"}}
		for i, s := range p.secs {
			opts = append(opts, ui.Option{Value: strconv.Itoa(i), Text: s.Summary})
		}
		p.jump = ui.NewSelect(opts, "", func(v string) { p.jumpTo(v) })
		p.jump.PageLook, p.jump.Grow, p.jump.Shrink = true, 1, true
		p.jump.Label = "Jump to preview section"
		p.tools.Children = append(p.tools.Children, p.jump)
	}
	if rows > 0 {
		p.count = inkLabel(plural(rows, "preview row"), 12, ui.WeightSemibold, p.ink.mute)
		p.count.Wrap = false
		p.filter = ui.NewTextField("Filter preview rows", nil)
		p.filter.Height, p.filter.Grow, p.filter.Shrink = 28, 1, true
		p.filter.OnChange = func(q string) { p.Filter(q) }
		p.clear = ui.SecondaryButton("Clear", "", func() {
			p.filter.SetValue("")
			p.Filter("")
			if p.ctx != nil {
				p.ctx.Focus(p.filter)
			}
		})
		p.clear.Hidden = true
		p.tools.Children = append(p.tools.Children, p.filter, p.clear, p.count)
	}
	p.toggle = ui.SecondaryButton("Collapse all", "", func() {
		open := !p.anyOpen()
		for _, s := range p.secs {
			s.SetOpen(open)
		}
		p.sync()
	})
	p.tools.Children = append(p.tools.Children, p.toggle)
	p.slot = &ui.Box{}
	return p.slot
}

func (p *ReportPreview) anyOpen() bool {
	for _, s := range p.secs {
		if s.Open {
			return true
		}
	}
	return false
}

// sync names the last button after what it does now.
func (p *ReportPreview) sync() {
	p.toggle.Text = "Expand all"
	if p.anyOpen() {
		p.toggle.Text = "Collapse all"
	}
}

// jumpTo opens section v and brings its title to the middle of the view.
func (p *ReportPreview) jumpTo(v string) {
	p.jump.Value = ""
	i, err := strconv.Atoi(v)
	if err != nil || i < 0 || i >= len(p.secs) {
		return
	}
	s := p.secs[i]
	s.SetOpen(true)
	p.sync()
	if p.ctx == nil {
		return
	}
	if p.ctx.UI != nil {
		p.ctx.UI.Layout()
	}
	if p.scroll != nil {
		h := s.Head().Base().Bounds
		p.scroll.Offset += h.Y + h.H/2 - (p.scroll.Bounds.Y + p.scroll.Bounds.H/2)
		p.scroll.Layout(p.ctx, p.scroll.Bounds)
	}
	p.ctx.Focus(s.Head())
}

func (p *ReportPreview) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	p.ctx = x
	p.retheme(x.Theme.IsDark())
	if p.tools != nil {
		p.slot.FixedH = ui.MeasureOf(x, p.tools, ui.Size{W: avail.W - 26, H: avail.H}).H
	}
	return ui.MeasureOf(x, p.box, avail)
}

func (p *ReportPreview) Layout(x *ui.Ctx, r ui.Rect) {
	p.ctx, p.Bounds = x, r
	p.box.Layout(x, r)
	if p.tools == nil {
		return
	}
	at := p.slot.Bounds
	if p.scroll != nil {
		at.Y = math.Min(math.Max(at.Y, p.scroll.Bounds.Y), r.Bottom()-at.H-12)
	}
	p.tools.Layout(x, at)
}

func (p *ReportPreview) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &p.Node) }

func (p *ReportPreview) Event(*ui.Ctx, *ui.Event) bool { return false }

// Filter shows only the preview rows holding q, opening the sections that
// hold one; clearing it puts the sections back as they were.
func (p *ReportPreview) Filter(q string) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q != "" && p.prior == nil {
		for _, s := range p.secs {
			p.prior = append(p.prior, s.Open)
		}
	}
	n, all := 0, 0
	for i, t := range p.tables {
		found := t.filter(q)
		if q != "" && found > 0 {
			p.secs[p.owner[i]].SetOpen(true)
		}
		n += found
		all += t.all
	}
	if q == "" && p.prior != nil {
		for i, s := range p.secs {
			s.SetOpen(p.prior[i])
		}
		p.prior = nil
	}
	p.sync()
	p.clear.Hidden = p.filter.Value == ""
	switch {
	case q == "":
		p.count.Text = plural(all, "preview row")
	case n == 0:
		p.count.Text = "No matching rows"
	default:
		p.count.Text = fmt.Sprintf("%d of %s", n, plural(all, "row"))
	}
}

func reportFacts(pairs [][2]string, k reportInk) ui.Widget {
	grid := newAutoGrid(190, 8)
	for _, p := range pairs {
		c := ui.VBox(0, inkLabel(p[0], 11, ui.WeightSemibold, k.muted), inkLabel(p[1], 12.5, ui.WeightNormal, k.ink))
		grid.Children = append(grid.Children, c)
	}
	return grid
}

// reportChart is srChartEl: one bar per row, label 28%, value 22%.
type reportChartView struct {
	ui.Node
	b ReportBlock
	k reportInk
}

func reportChart(b ReportBlock, k reportInk) ui.Widget {
	v := &reportChartView{b: b, k: k}
	if b.Chart.Title != "" {
		return ui.VBox(2, inkLabel(b.Chart.Title, 12.5, ui.WeightBold, k.ink), v)
	}
	return v
}

// chartBar is one row laid out: its words wrap, as the preview's do.
type chartBar struct {
	label, value []string
	h            float64
}

func (v *reportChartView) fonts(x *ui.Ctx) (label, value ui.Font) {
	return x.Theme.SansFont(x.FzSize(12.5, 11), ui.WeightNormal), x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
}

func (v *reportChartView) rows(x *ui.Ctx, w float64) []chartBar {
	lf, vf := v.fonts(x)
	out := make([]chartBar, len(v.b.Chart.Bars))
	for i, b := range v.b.Chart.Bars {
		text := b.Text
		if text == "" {
			text = strings.TrimSpace(fmt.Sprintf("%v %s", b.Value, v.b.Chart.Unit))
		}
		o := chartBar{label: ui.WrapText(x, lf, b.Label, w*0.28+0.5), value: ui.WrapText(x, vf, text, w*0.22+0.5)}
		o.h = math.Max(math.Max(1, float64(len(o.label)))*lf.Size*1.45, float64(len(o.value))*vf.Size*1.45)
		out[i] = o
	}
	return out
}

const chartRowGap, chartColGap = 2.0, 8.0

func (v *reportChartView) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 0.0
	for i, r := range v.rows(x, avail.W) {
		if i > 0 {
			h += chartRowGap
		}
		h += r.h
	}
	return ui.Size{W: avail.W, H: h}
}
func (v *reportChartView) Layout(_ *ui.Ctx, r ui.Rect)   { v.Bounds = r }
func (v *reportChartView) Event(*ui.Ctx, *ui.Event) bool { return false }
func (v *reportChartView) Paint(x *ui.Ctx, c ui.Canvas) {
	ch := v.b.Chart
	max := 0.0
	for _, b := range ch.Bars {
		max = math.Max(max, b.Value)
	}
	lf, vf := v.fonts(x)
	r := v.Bounds
	lw, tw := r.W*0.28, r.W*0.22
	words := func(f ui.Font, col ui.Color, lines []string, x0, y, w, h float64) {
		lh := f.Size * 1.45
		y += (h - lh*float64(len(lines))) / 2
		for i, l := range lines {
			ui.TextCentered(c, f, col, x0, ui.Rect{X: x0, Y: y + float64(i)*lh, W: w, H: lh}, l)
		}
	}
	y := r.Y
	for i, row := range v.rows(x, r.W) {
		b := ch.Bars[i]
		words(lf, v.k.ink, row.label, r.X, y, lw, row.h)
		m := b.Max
		if m <= 0 {
			m = max
		}
		pct := 0.0
		if m > 0 {
			pct = math.Max(0, math.Min(1, b.Value/m))
		}
		track := ui.Rect{X: r.X + lw + chartColGap, Y: y + (row.h-8)/2, W: r.W - lw - tw - 2*chartColGap, H: 8}
		c.FillRoundRect(track, 4, v.k.twin(ui.Hex("#e6ebf2"), ui.TwinFill))
		fill, ok := chartTone[b.Tone]
		if !ok {
			fill = v.k.accent
		}
		if pct > 0 {
			// The track clips the bar: only its left end is round.
			bar := ui.Rect{X: track.X, Y: track.Y, W: track.W * pct, H: 8}
			c.FillRoundRect(bar, 4, fill)
			if pct < 1 && bar.W > 4 {
				c.FillRect(ui.Rect{X: bar.X + 4, Y: bar.Y, W: bar.W - 4, H: 8}, fill)
			}
		}
		words(vf, v.k.mute, row.value, track.X+track.W+chartColGap, y, tw, row.h)
		y += row.h + chartRowGap
	}
}

// chartTone is .sr-bar-fill's colors.
var chartTone = map[string]ui.Color{"good": ui.Hex("#2f9e63"), "warn": ui.Hex("#e0a526"), "bad": ui.Hex("#d64545")}

// reportTableView is one preview table: header, then rows in columns
// sized by the table's weights, alternate rows shaded.
type reportTableView struct {
	ui.Node
	t     *ReportTable
	k     reportInk
	all   int
	shown []int
	// ws, headH, hs and cells are the layout for placedW.
	placedW, placedFz float64
	ws                []float64
	headH             float64
	hs                []float64
	cells             [][][]reportLine
}

func (v *reportTableView) filter(q string) int {
	v.shown = v.shown[:0]
	for i := 0; i < v.all; i++ {
		if q != "" {
			var b strings.Builder
			for _, c := range v.t.Rows[i].Cells {
				b.WriteString(c.Text + " " + c.Sub + " " + strings.Join(c.Badges, " ") + " ")
			}
			if !strings.Contains(strings.ToLower(b.String()), q) {
				continue
			}
		}
		v.shown = append(v.shown, i)
	}
	return len(v.shown)
}

// The table lays itself out as the page's: columns share the width by what
// their words need, and long words take as many lines as they need.
const reportPadX, reportPadY = 9.0, 6.0

// reportLine is one line of a cell; chip is its tone when it is drawn as
// one, at x from the cell's left edge.
type reportLine struct {
	text string
	font ui.Font
	ink  ui.Color
	chip *[2]ui.Color
	x, w float64
	y, h float64
}

func (v *reportTableView) fonts(x *ui.Ctx) (head, plain, bold, small, chip ui.Font, lh, slh float64) {
	fs := x.FzSize(12.5, 11)
	small = x.Theme.SansFont(fs*0.83, ui.WeightNormal)
	return x.Theme.SansFont(fs, 650), x.Theme.SansFont(fs, ui.WeightNormal), x.Theme.SansFont(fs, ui.WeightBold), small, x.Theme.SansFont(fs, ui.WeightSemibold), fs * 1.45, fs * 0.83 * 1.45
}

func cellChips(cell ReportCell) (chips []string, tone string) {
	switch {
	case cell.Tone != "":
		return []string{cell.Text}, cell.Tone
	case len(cell.Badges) > 0:
		return cell.Badges, "live"
	}
	return nil, ""
}

// words are the least and the most a text asks for.
func reportWords(x *ui.Ctx, f ui.Font, s string) (least, most float64) {
	for _, line := range strings.Split(s, "\n") {
		most = math.Max(most, x.Measure(f, line).W)
	}
	for _, w := range strings.Fields(s) {
		least = math.Max(least, x.Measure(f, w).W)
	}
	return least, most
}

// place shares out w among the columns and breaks every cell into lines.
func (v *reportTableView) place(x *ui.Ctx, w float64) {
	if v.placedW == w && v.placedFz == x.Fz() && v.cells != nil {
		return
	}
	v.placedW, v.placedFz = w, x.Fz()
	head, plain, bold, small, chip, lh, slh := v.fonts(x)
	n := len(v.t.Columns)
	least, most := make([]float64, n), make([]float64, n)
	for i, c := range v.t.Columns {
		least[i] = x.Measure(head, c).W
		most[i] = least[i]
	}
	add := func(j int, lo, hi float64) {
		least[j], most[j] = math.Max(least[j], lo), math.Max(most[j], hi)
	}
	font := func(cell ReportCell) ui.Font {
		if cell.Bold {
			return bold
		}
		return plain
	}
	for i := 0; i < v.all; i++ {
		for j, cell := range v.t.Rows[i].Cells {
			if j >= n {
				break
			}
			if chips, _ := cellChips(cell); chips != nil {
				sum := 0.0
				for _, ch := range chips {
					lo, hi := reportWords(x, chip, ch)
					add(j, lo+14, 0)
					sum += hi + 14 + 4
				}
				add(j, 0, sum-4)
			} else {
				lo, hi := reportWords(x, font(cell), cell.Text)
				add(j, lo, hi)
			}
			lo, hi := reportWords(x, small, cell.Sub)
			add(j, lo, hi)
		}
	}
	var sumLeast, sumMost float64
	for i := range least {
		least[i], most[i] = math.Ceil(least[i])+2*reportPadX, math.Ceil(most[i])+2*reportPadX
		sumLeast, sumMost = sumLeast+least[i], sumMost+most[i]
	}
	v.ws = make([]float64, n)
	for i := range v.ws {
		switch room := w - 2; {
		case sumMost <= room:
			v.ws[i] = most[i] * room / sumMost
		case sumLeast < room:
			v.ws[i] = least[i] + (room-sumLeast)*(most[i]-least[i])/(sumMost-sumLeast)
		default:
			v.ws[i] = least[i] * room / sumLeast
		}
	}
	v.headH = lh + 2*reportPadY
	v.cells, v.hs = make([][][]reportLine, v.all), make([]float64, v.all)
	for i := range v.cells {
		v.cells[i] = make([][]reportLine, n)
		v.hs[i] = lh + 2*reportPadY
		for j, cell := range v.t.Rows[i].Cells {
			if j >= n {
				break
			}
			room, y := v.ws[j]-2*reportPadX+0.5, reportPadY
			var out []reportLine
			if chips, tone := cellChips(cell); chips != nil {
				col, ok := reportTone[tone]
				if !ok {
					col = [2]ui.Color{ui.Hex("#f4f6fa"), v.k.ink}
				} else {
					col[1] = v.k.twin(col[1], ui.TwinText)
				}
				col[0] = v.k.twin(col[0], ui.TwinFill)
				cx := 0.0
				for _, ch := range chips {
					lines := ui.WrapText(x, chip, ch, math.Max(10, room-14))
					cw := 0.0
					for _, l := range lines {
						cw = math.Max(cw, x.Measure(chip, l).W+14)
					}
					if cx > 0 && cx+cw > room {
						cx, y = 0, y+lh
					}
					for k, l := range lines {
						if k > 0 {
							y += lh
						}
						out = append(out, reportLine{text: l, font: chip, ink: col[1], chip: &col, x: cx, w: cw, y: y, h: lh})
					}
					cx += cw + 4
				}
				y += lh
			} else {
				for _, l := range ui.WrapText(x, font(cell), cell.Text, room) {
					out = append(out, reportLine{text: l, font: font(cell), ink: v.k.ink, y: y, h: lh})
					y += lh
				}
			}
			if cell.Sub != "" {
				for _, l := range ui.WrapText(x, small, cell.Sub, room) {
					out = append(out, reportLine{text: l, font: small, ink: v.k.mute, y: y, h: slh})
					y += slh
				}
			}
			v.cells[i][j] = out
			v.hs[i] = math.Max(v.hs[i], y+reportPadY)
		}
	}
}

func (v *reportTableView) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	v.place(x, avail.W)
	h := v.headH
	for _, i := range v.shown {
		h += v.hs[i]
	}
	return ui.Size{W: avail.W, H: h + 2}
}

func (v *reportTableView) Layout(x *ui.Ctx, r ui.Rect) {
	v.Bounds = r
	v.place(x, r.W)
}
func (v *reportTableView) Event(*ui.Ctx, *ui.Event) bool { return false }

func (v *reportTableView) Paint(x *ui.Ctx, c ui.Canvas) {
	r := v.Bounds
	v.place(x, r.W)
	c.FillRoundRect(r, 7, v.k.surface)
	c.PushClip(r)
	defer c.PopClip()
	head, _, _, _, _, _, _ := v.fonts(x)
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: v.headH}, v.k.bg)
	cx := r.X + 1
	for i, col := range v.t.Columns {
		ui.TextCentered(c, head, v.k.ink, cx+reportPadX, ui.Rect{X: cx, Y: r.Y, W: v.ws[i], H: v.headH}, ui.TextFits(c, head, col, v.ws[i]-2*reportPadX+1))
		cx += v.ws[i]
	}
	y := r.Y + v.headH
	for _, i := range v.shown {
		h := v.hs[i]
		if i%2 == 1 {
			c.FillRect(ui.Rect{X: r.X, Y: y, W: r.W, H: h}, v.k.bg)
		}
		cx = r.X + 1
		for j, lines := range v.cells[i] {
			for k, l := range lines {
				at := ui.Rect{X: cx + reportPadX + l.x, Y: y + l.y, W: v.ws[j] - 2*reportPadX, H: l.h}
				tx := at.X
				if l.chip != nil {
					tx += 7
					if k == 0 || lines[k-1].chip == nil || lines[k-1].x != l.x || lines[k-1].chip != l.chip {
						end := l.y + l.h
						for _, m := range lines[k+1:] {
							if m.chip != l.chip || m.x != l.x {
								break
							}
							end = m.y + m.h
						}
						c.FillRoundRect(ui.Rect{X: at.X, Y: at.Y, W: l.w, H: end - l.y}, math.Min(10, l.h/2), l.chip[0])
					}
				}
				ui.TextCentered(c, l.font, l.ink, tx, at, l.text)
			}
			cx += v.ws[j]
		}
		y += h
	}
	c.StrokeRoundRect(r, 7, 1, v.k.line)
}
