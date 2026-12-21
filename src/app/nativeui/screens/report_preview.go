package screens

import (
	"fmt"
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// The Write reports preview is the page's srDrawDoc: a cover, facts,
// tiles and the first 12 sections with the first 25 rows of each table,
// drawn in the report's own colors (light, or night when its web page
// theme is dark), with a filter for the preview rows.

const reportMaxSections, reportMaxRows = 12, 25

type reportInk struct{ ink, muted, line, bg, surface, accent ui.Color }

func reportColors(doc *ReportDoc) reportInk {
	k := reportInk{ui.Hex("#122c45"), ui.Hex("#486078"), ui.Hex("#d7e3eb"), ui.Hex("#f1f6fa"), ui.Hex("#ffffff"), ui.Hex("#08796f")}
	if doc.Look.Theme == "dark" {
		k.ink, k.muted, k.line, k.bg, k.surface = ui.Hex("#e3e9f2"), ui.Hex("#b1c4d7"), ui.Hex("#394c60"), ui.Hex("#0f1724"), ui.Hex("#162131")
	}
	if h := doc.Look.AccentHex; len(h) == 6 && strings.Trim(strings.ToLower(h), "0123456789abcdef") == "" {
		k.accent = ui.Hex("#" + h)
	}
	return k
}

var reportTone = map[string][2]ui.Color{
	"good": {ui.Hex("#e7f6ee"), ui.Hex("#126b4f")},
	"warn": {ui.Hex("#fff4da"), ui.Hex("#7a5410")},
	"bad":  {ui.Hex("#fdecee"), ui.Hex("#9b2335")},
	"live": {ui.Hex("#e8f0fd"), ui.Hex("#1f4fa8")},
	"info": {ui.Hex("#e8f0fd"), ui.Hex("#1f4fa8")},
	"":     {ui.Hex("#eef2f6"), ui.Hex("#344054")},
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
	*ui.Box
	doc    *ReportDoc
	tables []*reportTableView
	count  *ui.Label
}

// NewReportPreview draws doc.
func NewReportPreview(doc *ReportDoc) *ReportPreview {
	k := reportColors(doc)
	p := &ReportPreview{doc: doc}
	bar := &ui.Box{}
	bar.Style = ui.Style{Background: k.accent}
	bar.FixedW = 5
	cover := colBox(ui.AxisRow, 0, ui.Style{Background: ui.Hex("#122c45"), Radius: 9},
		bar, colBox(ui.AxisColumn, 2, ui.Style{Padding: ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}},
			inkLabel(doc.Title, 16, ui.WeightBold, ui.Hex("#ffffff")),
			inkLabel(doc.Subtitle, 12.5, ui.WeightNormal, ui.Hex("#d9e8f5"))))
	cover.Children[1].Base().Grow = 1
	kids := []ui.Widget{cover}
	if len(doc.Facts) > 0 {
		kids = append(kids, reportFacts(doc.Facts, k))
	}
	if len(doc.Tiles) > 0 {
		row := ui.HBox(8)
		row.Align = ui.AlignStretch
		for _, t := range doc.Tiles {
			top := k.accent
			if h, ok := reportTileTop[t.Tone]; ok {
				top = ui.Hex(h)
			}
			strip := &ui.Box{}
			strip.Style, strip.FixedH = ui.Style{Background: top}, 3
			body := colBox(ui.AxisColumn, 0, ui.Style{Padding: ui.Insets{Top: 8, Right: 8, Bottom: 8, Left: 8}},
				inkLabel(t.Value, 20, ui.WeightBold, k.ink), inkLabel(t.Label, 12.5, ui.WeightSemibold, k.ink))
			if t.Detail != "" {
				body.Children = append(body.Children, inkLabel(t.Detail, 12, ui.WeightNormal, k.muted))
			}
			tile := colBox(ui.AxisColumn, 0, ui.Style{Background: k.surface, Border: k.line, BorderW: 1, Radius: 9}, strip, body)
			tile.Grow, tile.Shrink = 1, true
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
	var secs []ui.Widget
	rows := 0
	for _, s := range all {
		title := s.Title
		if s.Group != "" {
			title = s.Group + " / " + s.Title
		}
		size := 13.0
		if s.Level == 2 {
			size = 12.5
		}
		head := colBox(ui.AxisColumn, 0, ui.Style{Padding: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}}, inkLabel(title, size, 650, k.ink))
		body := colBox(ui.AxisColumn, 8, ui.Style{Padding: ui.Insets{Top: 8, Right: 12, Bottom: 8, Left: 12}, Border: k.line, BorderW: 1, BorderSides: &[4]bool{true, false, false, false}})
		if s.Lead != "" {
			body.Children = append(body.Children, inkLabel(s.Lead, 12, ui.WeightNormal, k.muted))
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
					body.Children = append(body.Children, inkLabel(b.Table.Empty, 12, ui.WeightNormal, k.muted))
					continue
				}
				tv := &reportTableView{t: b.Table, k: k}
				tv.all = len(b.Table.Rows)
				if tv.all > reportMaxRows {
					tv.all = reportMaxRows
				}
				rows += tv.all
				tv.filter("")
				p.tables = append(p.tables, tv)
				body.Children = append(body.Children, tv)
				if len(b.Table.Rows) > reportMaxRows {
					body.Children = append(body.Children, inkLabel(fmt.Sprintf("Preview includes the first %d of %s rows.", reportMaxRows, formatCount(len(b.Table.Rows))), 12, ui.WeightNormal, k.muted))
				}
			}
		}
		secs = append(secs, colBox(ui.AxisColumn, 0, ui.Style{Background: k.surface, Border: k.line, BorderW: 1, Radius: 9}, head, body))
	}
	if rows > 0 {
		info += fmt.Sprintf("Preview filters apply only to the first %d rows per table and do not change the exported files.", reportMaxRows)
	}
	if info != "" {
		kids = append(kids, inkLabel(info, 12, ui.WeightNormal, k.muted))
	}
	if rows > 0 {
		p.count = inkLabel(plural(rows, "preview row"), 12, ui.WeightSemibold, k.ink)
		p.count.Wrap = false
		f := ui.NewTextField("Filter preview rows", nil)
		f.Height, f.Grow = 28, 1
		f.OnChange = func(q string) { p.Filter(q) }
		kids = append(kids, ui.HBox(8, f, p.count))
	}
	kids = append(kids, secs...)
	p.Box = colBox(ui.AxisColumn, 8, ui.Style{Background: k.bg, Border: k.line, BorderW: 1, Radius: 12, Padding: ui.Insets{Top: 12, Right: 12, Bottom: 12, Left: 12}}, kids...)
	return p
}

// Filter shows only the preview rows holding q.
func (p *ReportPreview) Filter(q string) {
	q = strings.ToLower(strings.TrimSpace(q))
	n, all := 0, 0
	for _, t := range p.tables {
		n += t.filter(q)
		all += t.all
	}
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
	grid := ui.HBox(12)
	grid.Wrap, grid.RowGap = true, 8
	for _, p := range pairs {
		c := ui.VBox(0, inkLabel(p[0], 11, ui.WeightSemibold, k.muted), inkLabel(p[1], 12.5, ui.WeightNormal, k.ink))
		c.FixedW = 190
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
		return ui.VBox(4, inkLabel(b.Chart.Title, 12.5, ui.WeightBold, k.ink), v)
	}
	return v
}

func (v *reportChartView) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: float64(len(v.b.Chart.Bars)) * 22}
}
func (v *reportChartView) Layout(_ *ui.Ctx, r ui.Rect)   { v.Bounds = r }
func (v *reportChartView) Event(*ui.Ctx, *ui.Event) bool { return false }
func (v *reportChartView) Paint(x *ui.Ctx, c ui.Canvas) {
	ch := v.b.Chart
	max := 0.0
	for _, b := range ch.Bars {
		max = math.Max(max, b.Value)
	}
	f := x.Theme.SansFont(12, ui.WeightNormal)
	lw, tw := v.Bounds.W*0.28, v.Bounds.W*0.22
	for i, b := range ch.Bars {
		y := v.Bounds.Y + float64(i)*22
		ui.TextCentered(c, f, v.k.ink, v.Bounds.X, ui.Rect{X: v.Bounds.X, Y: y, W: lw, H: 22}, ui.TextFits(c, f, b.Label, lw-8))
		m := b.Max
		if m <= 0 {
			m = max
		}
		pct := 0.0
		if m > 0 {
			pct = math.Max(0, math.Min(1, b.Value/m))
		}
		track := ui.Rect{X: v.Bounds.X + lw, Y: y + 7, W: v.Bounds.W - lw - tw - 8, H: 8}
		c.FillRoundRect(track, 4, ui.Hex("#e6ebf2"))
		fill := v.k.accent
		if t, ok := reportTone[b.Tone]; ok && b.Tone != "" {
			fill = t[1]
		}
		if pct > 0 {
			c.FillRoundRect(ui.Rect{X: track.X, Y: track.Y, W: track.W * pct, H: 8}, 4, fill)
		}
		text := b.Text
		if text == "" {
			text = strings.TrimSpace(fmt.Sprintf("%v %s", b.Value, ch.Unit))
		}
		ui.TextCentered(c, f, v.k.muted, track.X+track.W+8, ui.Rect{X: track.X + track.W + 8, Y: y, W: tw, H: 22}, ui.TextFits(c, f, text, tw))
	}
}

// reportTableView is one preview table: header, then rows in columns
// sized by the table's weights, alternate rows shaded.
type reportTableView struct {
	ui.Node
	t     *ReportTable
	k     reportInk
	all   int
	shown []int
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

func (v *reportTableView) rowH(i int) float64 {
	for _, c := range v.t.Rows[i].Cells {
		if c.Sub != "" {
			return 44
		}
	}
	return 28
}

func (v *reportTableView) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	h := 30.0
	for _, i := range v.shown {
		h += v.rowH(i)
	}
	return ui.Size{W: avail.W, H: h + 2}
}
func (v *reportTableView) Layout(_ *ui.Ctx, r ui.Rect)   { v.Bounds = r }
func (v *reportTableView) Event(*ui.Ctx, *ui.Event) bool { return false }

func (v *reportTableView) widths() []float64 {
	n := len(v.t.Columns)
	ws := make([]float64, n)
	total := 0.0
	for i := range ws {
		w := 1.0
		if i < len(v.t.Weights) && v.t.Weights[i] > 0 {
			w = float64(v.t.Weights[i])
		}
		ws[i] = w
		total += w
	}
	for i := range ws {
		ws[i] = (v.Bounds.W - 2) * ws[i] / total
	}
	return ws
}

func (v *reportTableView) Paint(x *ui.Ctx, c ui.Canvas) {
	r := v.Bounds
	c.FillRoundRect(r, 7, v.k.surface)
	c.PushClip(r)
	defer c.PopClip()
	ws := v.widths()
	hf, f, sf := x.Theme.SansFont(12.5, 650), x.Theme.SansFont(12.5, ui.WeightNormal), x.Theme.SansFont(11, ui.WeightNormal)
	bf := x.Theme.SansFont(12.5, ui.WeightBold)
	c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 30}, v.k.bg)
	cx := r.X + 1
	for i, col := range v.t.Columns {
		ui.TextCentered(c, hf, v.k.ink, cx+9, ui.Rect{X: cx, Y: r.Y, W: ws[i], H: 30}, ui.TextFits(c, hf, col, ws[i]-18))
		cx += ws[i]
	}
	y := r.Y + 30
	for n, i := range v.shown {
		h := v.rowH(i)
		if n%2 == 1 {
			c.FillRect(ui.Rect{X: r.X, Y: y, W: r.W, H: h}, v.k.bg)
		}
		cx = r.X + 1
		for j, cell := range v.t.Rows[i].Cells {
			if j >= len(ws) {
				break
			}
			w := ws[j] - 18
			line := ui.Rect{X: cx, Y: y + 3, W: ws[j], H: 22}
			switch {
			case cell.Tone != "" || len(cell.Badges) > 0:
				chips := cell.Badges
				tone := "live"
				if cell.Tone != "" {
					chips, tone = []string{cell.Text}, cell.Tone
				}
				px := cx + 9
				for _, ch := range chips {
					col, ok := reportTone[tone]
					if !ok {
						col = reportTone[""]
					}
					cf := x.Theme.SansFont(11, ui.WeightSemibold)
					t := ui.TextFits(c, cf, ch, cx+ws[j]-9-px-12)
					cw := c.MeasureText(cf, t).W + 12
					c.FillRoundRect(ui.Rect{X: px, Y: y + 6, W: cw, H: 18}, 9, col[0])
					ui.TextCentered(c, cf, col[1], px+6, ui.Rect{X: px, Y: y + 6, W: cw, H: 18}, t)
					px += cw + 4
				}
			case cell.Bold:
				ui.TextCentered(c, bf, v.k.ink, cx+9, line, ui.TextFits(c, bf, cell.Text, w))
			default:
				ui.TextCentered(c, f, v.k.ink, cx+9, line, ui.TextFits(c, f, cell.Text, w))
			}
			if cell.Sub != "" {
				ui.TextCentered(c, sf, v.k.muted, cx+9, ui.Rect{X: cx, Y: y + 23, W: ws[j], H: 16}, ui.TextFits(c, sf, cell.Sub, w))
			}
			cx += ws[j]
		}
		y += h
	}
	c.StrokeRoundRect(r, 7, 1, v.k.line)
}
