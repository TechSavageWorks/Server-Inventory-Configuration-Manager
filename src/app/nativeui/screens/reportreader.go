package screens

import (
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// ReportReader draws a read report (RDoc) in the report's own look
// (reporting/report.css): the navy cover band, the section nav with its
// filter and subsection links, and one section at a time with the pager,
// kicker, title, intro, facts, metrics, notices, datasets and tables. Long
// tables paint only the rows in view. The report's colors stay light in
// the app's dark theme, as the page's iframe does.

// The report's tokens (reporting/report.css :root).
var (
	rpInk       = ui.Hex("#122c45")
	rpInk2      = ui.Hex("#304d67")
	rpMuted     = ui.Hex("#486078")
	rpFaint     = ui.Hex("#526b7e")
	rpLine      = ui.Hex("#dce6ec")
	rpLine2     = ui.Hex("#c6d5df")
	rpBg        = ui.Hex("#f1f6fa")
	rpSurface   = ui.Hex("#ffffff")
	rpSurface2  = ui.Hex("#f6f9fb")
	rpAccent    = ui.Hex("#08796f")
	rpAccentInk = ui.Hex("#08655e")
	rpAccentSft = ui.Hex("#e3f5f1")
	rpWarn      = ui.Hex("#8a500a")
	rpWarnSoft  = ui.Hex("#fdf2df")
	rpBad       = ui.Hex("#ae322c")
	rpBadSoft   = ui.Hex("#fbe9e8")
	rpNavy      = ui.Hex("#122c45")
	rpNavy2     = ui.Hex("#16465a")
	rpHit       = ui.Hex("#fff6d6")
	rpHitEdge   = ui.Hex("#d0952a")
)

const (
	rrCoverH = 78.0
	rrNavW   = 264.0
)

// ReportReader is the viewer.
type ReportReader struct {
	ui.Node
	Doc    *RDoc
	Active int

	filter *ui.TextField
	nav    *readerNav
	pager  *ui.Box
	label  *ui.Label
	prev   *ui.Button
	next   *ui.Button
	scroll *ui.Scroll
	page   *readerPage

	// Matches is the last search's places; Current the one shown.
	Matches []RMatch
	Current int
	query   string
	ctx     *ui.Ctx
}

// NewReportReader shows doc from its first section.
func NewReportReader(doc *RDoc) *ReportReader {
	r := &ReportReader{Doc: doc, Current: -1}
	r.filter = ui.NewTextField("Filter sections and datasets", func(string) { r.nav.dirty = true })
	r.filter.Height = 32
	r.nav = &readerNav{r: r}
	r.label = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	r.label.ColorFn = func(*ui.Ctx) ui.Color { return rpFaint }
	r.label.Grow, r.label.Shrink = 1, true
	r.prev = r.pagerButton("Previous section", func() { r.Show(r.Active - 1) })
	r.next = r.pagerButton("Next section", func() { r.Show(r.Active + 1) })
	r.pager = ui.HBox(8, r.label, r.prev, r.next)
	r.pager.Align = ui.AlignCenter
	r.page = &readerPage{r: r}
	r.scroll = ui.NewScroll(r.page)
	r.Children = []ui.Widget{r.filter, r.nav, r.pager, r.scroll}
	r.Grow = 1
	r.Show(0)
	return r
}

func (r *ReportReader) pagerButton(text string, fn func()) *ui.Button {
	b := ui.SecondaryButton(text, "", fn)
	b.Small, b.FontSize = true, 12
	return b
}

// Show opens section i (the nav and the pager).
func (r *ReportReader) Show(i int) {
	if r.Doc == nil || len(r.Doc.Sections) == 0 {
		return
	}
	i = int(math.Max(0, math.Min(float64(len(r.Doc.Sections)-1), float64(i))))
	if i != r.Active {
		r.scroll.Offset = 0
	}
	r.Active = i
	s := r.Doc.Sections[i]
	r.label.Text = s.Title + " / " + itoa(i+1) + " of " + itoa(len(r.Doc.Sections))
	r.prev.Disabled = i == 0
	r.next.Disabled = i == len(r.Doc.Sections)-1
	r.page.hoff = map[int]float64{}
	r.nav.dirty = true
	if r.ctx != nil {
		r.Layout(r.ctx, r.Bounds)
		r.ctx.Invalidate()
	}
}

// Search marks every place q appears and shows the first (viewerSearch).
func (r *ReportReader) Search(q string) int {
	r.query = strings.TrimSpace(q)
	r.Matches = r.Doc.Search(r.query)
	r.Current = -1
	if len(r.Matches) > 0 {
		r.Reveal(0)
	} else if r.ctx != nil {
		r.ctx.Invalidate()
	}
	return len(r.Matches)
}

// ClearSearch takes the marks off (clearViewerSearch).
func (r *ReportReader) ClearSearch() {
	r.query, r.Matches, r.Current = "", nil, -1
	if r.ctx != nil {
		r.ctx.Invalidate()
	}
}

// Reveal shows match i, wrapping at either end (revealViewerMatch).
func (r *ReportReader) Reveal(i int) {
	if len(r.Matches) == 0 {
		return
	}
	n := len(r.Matches)
	i = ((i % n) + n) % n
	r.Current = i
	m := r.Matches[i]
	if m.Section != r.Active {
		r.Show(m.Section)
	}
	if r.ctx == nil {
		return
	}
	r.Layout(r.ctx, r.Bounds)
	top, bottom := r.page.placeOf(m)
	r.scroll.ScrollTo(r.ctx, math.Max(0, top-40), bottom+40)
	r.ctx.Invalidate()
}

func (r *ReportReader) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (r *ReportReader) navW() float64 {
	if r.Bounds.W < 760 {
		return 200
	}
	return rrNavW
}

func (r *ReportReader) Layout(x *ui.Ctx, b ui.Rect) {
	r.ctx = x
	r.Bounds = b
	nw := r.navW()
	body := ui.Rect{X: b.X, Y: b.Y + rrCoverH, W: b.W, H: math.Max(0, b.H-rrCoverH)}
	r.filter.Layout(x, ui.Rect{X: body.X + 12, Y: body.Y + 12, W: nw - 24, H: 32})
	r.nav.Layout(x, ui.Rect{X: body.X, Y: body.Y + 56, W: nw, H: math.Max(0, body.H-56)})
	cx := body.X + nw + 1
	cw := math.Max(0, body.Right()-cx)
	pad := 32.0
	if cw < 640 {
		pad = 16
	}
	r.page.pad = pad
	ph := ui.MeasureOf(x, r.pager, ui.Size{W: cw - 2*pad, H: 40}).H
	r.pager.Layout(x, ui.Rect{X: cx + pad, Y: body.Y + 16, W: cw - 2*pad, H: ph})
	r.scroll.Layout(x, ui.Rect{X: cx, Y: body.Y + 16 + ph + 10, W: cw, H: math.Max(0, body.Bottom()-(body.Y+16+ph+10))})
}

func (r *ReportReader) Paint(x *ui.Ctx, c ui.Canvas) {
	b := r.Bounds
	c.PushClip(b)
	defer c.PopClip()
	c.FillRect(b, rpBg)
	// Cover band: navy to navy-2, a 3 px teal edge, the mark, title, subtitle.
	cover := ui.Rect{X: b.X, Y: b.Y, W: b.W, H: rrCoverH - 3}
	c.FillRect(cover, rpNavy)
	c.FillRect(ui.Rect{X: b.X + b.W*0.55, Y: b.Y, W: b.W * 0.45, H: rrCoverH - 3}, rpNavy2)
	c.FillRect(ui.Rect{X: b.X + b.W*0.35, Y: b.Y, W: b.W * 0.2, H: rrCoverH - 3}, ui.Hex("#143956"))
	c.FillRect(ui.Rect{X: b.X, Y: b.Y + rrCoverH - 3, W: b.W, H: 3}, ui.Hex("#34bdad"))
	mark := ui.Rect{X: b.X + 24, Y: b.Y + (rrCoverH-3-44)/2, W: 44, H: 44}
	c.FillRoundRect(mark, 11, ui.Hex("#2a4157"))
	c.StrokeRoundRect(mark, 11, 1, ui.Hex("#3e5468"))
	for i, h := range []float64{7, 7, 5} {
		y := mark.Y + 9 + []float64{0, 8.5, 17}[i]
		c.FillRoundRect(ui.Rect{X: mark.X + 11, Y: y, W: 22, H: h * 0.8}, 2, ui.Hex("#d9e6fb"))
	}
	c.FillRoundRect(ui.Rect{X: mark.X + 13.5, Y: mark.Y + 11, W: 2.4, H: 2.4}, 1.2, ui.Hex("#52d39a"))
	tf := x.Theme.SansFont(25, 650)
	sf := x.Theme.SansFont(12, ui.WeightNormal)
	tx, tw := mark.Right()+16, b.Right()-mark.Right()-40
	title := ""
	sub := ""
	if r.Doc != nil {
		title, sub = r.Doc.Title, r.Doc.Subtitle
	}
	th := c.MeasureText(tf, "Ag").H
	sh := c.MeasureText(sf, "Ag").H
	ty := b.Y + (rrCoverH-3-th-sh-4)/2
	c.Text(tf, ui.Hex("#ffffff"), tx, ty, ui.TextFits(c, tf, title, tw))
	c.Text(sf, ui.Hex("#c3d1e5"), tx, ty+th+4, ui.TextFits(c, sf, sub, tw))
	// Nav column.
	nw := r.navW()
	nav := ui.Rect{X: b.X, Y: b.Y + rrCoverH, W: nw, H: b.H - rrCoverH}
	c.FillRect(nav, rpSurface)
	c.FillRect(ui.Rect{X: nav.Right(), Y: nav.Y, W: 1, H: nav.H}, rpLine)
	ui.PaintChildren(x, c, &r.Node)
}

func (r *ReportReader) Event(x *ui.Ctx, e *ui.Event) bool { return false }

// ---- Nav (.report-nav) ----

type navRow struct {
	kind    string // head, sec, sub
	text    string
	num     string
	count   string
	section int
	block   int
	y, h    float64
	heading bool
}

type readerNav struct {
	ui.Node
	r      *ReportReader
	rows   []navRow
	total  float64
	offset float64
	dirty  bool
	lastW  float64
	hover  int
}

func (n *readerNav) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (n *readerNav) build(x *ui.Ctx) {
	n.rows = n.rows[:0]
	d := n.r.Doc
	if d == nil {
		return
	}
	q := strings.ToLower(strings.TrimSpace(n.r.filter.Value))
	y := 0.0
	headText := d.NavHeading
	if headText == "" {
		headText = "Report sections"
	}
	add := func(row navRow) {
		row.y = y
		n.rows = append(n.rows, row)
		y += row.h
	}
	add(navRow{kind: "head", text: headText, h: 26})
	tw := n.Bounds.W - 24 - 20 - 27
	sf := x.Theme.SansFont(13, ui.WeightNormal)
	subF := x.Theme.SansFont(12, ui.WeightNormal)
	refStarted := false
	for i, s := range d.Sections {
		subs := s.Subs()
		secMatch := q == "" || strings.Contains(strings.ToLower(s.Title), q)
		var shown []RSub
		for _, sb := range subs {
			if sb.Empty && q == "" {
				continue
			}
			if q == "" || strings.Contains(strings.ToLower(sb.Title), q) {
				shown = append(shown, sb)
			}
		}
		if q != "" && !secMatch && len(shown) == 0 {
			continue
		}
		if s.Reference && !refStarted && q == "" {
			refStarted = true
			y += 14
			add(navRow{kind: "head", text: "Reference", h: 38})
		}
		lines := ui.WrapText(x, sf, s.Title, tw)
		add(navRow{kind: "sec", text: s.Title, num: s.Number, section: i, h: float64(len(lines))*17.5 + 16})
		if i == n.r.Active || q != "" {
			if len(shown) > 0 {
				y += 4
			}
			for _, sb := range shown {
				sl := ui.WrapText(x, subF, sb.Title, tw-30)
				add(navRow{kind: "sub", text: sb.Title, count: sb.Count, section: i, block: sb.Block, heading: sb.Heading, h: float64(len(sl))*16.2 + 8})
			}
			if len(shown) > 0 {
				y += 10
			}
		}
	}
	n.total = y + 24
	n.dirty = false
}

func (n *readerNav) Layout(x *ui.Ctx, r ui.Rect) {
	n.Bounds = r
	if n.dirty || r.W != n.lastW || n.rows == nil {
		n.lastW = r.W
		n.build(x)
	}
	n.offset = math.Max(0, math.Min(n.offset, math.Max(0, n.total-r.H)))
}

func (n *readerNav) rowRect(row navRow) ui.Rect {
	return ui.Rect{X: n.Bounds.X + 12, Y: n.Bounds.Y + row.y - n.offset, W: n.Bounds.W - 24, H: row.h}
}

func (n *readerNav) Paint(x *ui.Ctx, c ui.Canvas) {
	c.PushClip(n.Bounds)
	defer c.PopClip()
	hf := x.Theme.SansFont(11, ui.WeightBold)
	sf := x.Theme.SansFont(13, ui.WeightNormal)
	af := x.Theme.SansFont(13, 650)
	nf := x.Theme.SansFont(11, ui.WeightNormal)
	subF := x.Theme.SansFont(12, ui.WeightNormal)
	subH := x.Theme.SansFont(12, ui.WeightSemibold)
	pt := x.Pointer()
	tw := n.Bounds.W - 24 - 20 - 27
	for i, row := range n.rows {
		rr := n.rowRect(row)
		if rr.Bottom() < n.Bounds.Y || rr.Y > n.Bounds.Bottom() {
			continue
		}
		hover := x.Hovered(n) && rr.Contains(pt)
		switch row.kind {
		case "head":
			if row.text == "Reference" {
				c.FillRect(ui.Rect{X: rr.X, Y: rr.Y, W: rr.W, H: 1}, rpLine)
			}
			ui.TextSpaced(c, hf, rpFaint, rr.X+10, rr.Bottom()-8-c.MeasureText(hf, "A").H, strings.ToUpper(row.text), 1.32)
		case "sec":
			active := row.section == n.r.Active
			f := sf
			col := rpInk2
			if active {
				c.FillRoundRect(rr, 7, rpAccentSft)
				c.FillRoundRect(ui.Rect{X: rr.X, Y: rr.Y + 7, W: 3, H: rr.H - 14}, 1.5, rpAccent)
				f, col = af, rpAccentInk
			} else if hover {
				c.FillRoundRect(rr, 7, ui.Hex("#f1f4f8"))
				col = rpInk
			}
			ncol := rpFaint
			if active {
				ncol = rpAccent
			}
			c.Text(nf, ncol, rr.X+10, rr.Y+8+2, row.num)
			for li, line := range ui.WrapText(x, f, row.text, tw) {
				c.Text(f, col, rr.X+10+27, rr.Y+8+float64(li)*17.5, line)
			}
			_ = i
		case "sub":
			col := rpMuted
			f := subF
			if row.heading {
				col, f = rpInk2, subH
			}
			sr := ui.Rect{X: rr.X + 30, Y: rr.Y, W: rr.W - 30, H: rr.H}
			c.FillRect(ui.Rect{X: rr.X + 24, Y: rr.Y, W: 1, H: rr.H}, rpLine2)
			if hover {
				c.FillRoundRect(sr, 5, rpAccentSft)
				col = rpAccentInk
			}
			cw := 0.0
			if row.count != "" {
				cw = c.MeasureText(nf, row.count).W + 6
				c.Text(nf, rpFaint, sr.Right()-8-cw+6, sr.Y+5, row.count)
			}
			for li, line := range ui.WrapText(x, f, row.text, sr.W-16-cw) {
				c.Text(f, col, sr.X+8, sr.Y+4+float64(li)*16.2, line)
			}
		}
	}
	if n.total > n.Bounds.H {
		h := math.Max(24, n.Bounds.H*n.Bounds.H/n.total)
		y := n.Bounds.Y + (n.Bounds.H-h)*n.offset/(n.total-n.Bounds.H)
		c.FillRoundRect(ui.Rect{X: n.Bounds.Right() - 7, Y: y, W: 5, H: h}, 2.5, ui.Hex("#c8d3dd"))
	}
}

func (n *readerNav) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseWheel:
		if n.total <= n.Bounds.H {
			return false
		}
		n.offset = math.Max(0, math.Min(n.total-n.Bounds.H, n.offset-e.Wheel*40))
		x.Invalidate()
		return true
	case ui.MouseMove, ui.MouseLeave:
		x.Invalidate()
	case ui.MouseUp:
		if e.Button != ui.ButtonLeft {
			return false
		}
		for _, row := range n.rows {
			if !n.rowRect(row).Contains(e.Pos) {
				continue
			}
			switch row.kind {
			case "sec":
				n.r.Show(row.section)
			case "sub":
				if row.section != n.r.Active {
					n.r.Show(row.section)
				}
				n.r.Layout(x, n.r.Bounds)
				top, _ := n.r.page.placeOf(RMatch{Section: row.section, Block: row.block, Row: -1})
				n.r.scroll.Offset = math.Max(0, top-8)
				n.r.scroll.Layout(x, n.r.scroll.Bounds)
				x.Invalidate()
			}
			return true
		}
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	}
	return false
}

// ---- Section page ----

// pitem is one laid-out piece of the page, in page coordinates.
type pitem struct {
	block int
	kind  string
	y, h  float64
	lines []string
	// table geometry
	widths []float64
	head   float64
	rowY   []float64
	rowH   float64
}

type readerPage struct {
	ui.Node
	r     *ReportReader
	pad   float64
	items []pitem
	h     float64
	w     float64
	sec   int
	hoff  map[int]float64
	drag  int
	grab  float64
	menuB int
	menuR int
}

func (p *readerPage) section() *RSection {
	if p.r.Doc == nil || p.r.Active >= len(p.r.Doc.Sections) {
		return nil
	}
	return &p.r.Doc.Sections[p.r.Active]
}

func (p *readerPage) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	p.build(x, avail.W)
	return ui.Size{W: avail.W, H: p.h}
}

func (p *readerPage) Layout(x *ui.Ctx, r ui.Rect) {
	if r.W != p.w || p.sec != p.r.Active || p.items == nil {
		p.build(x, r.W)
	}
	p.Bounds = r
}

const (
	rpTableRowH  = 28.0
	rpTableHeadH = 31.0
)

func (p *readerPage) build(x *ui.Ctx, w float64) {
	p.w, p.sec = w, p.r.Active
	p.items = p.items[:0]
	s := p.section()
	if s == nil {
		p.h = 0
		return
	}
	inner := math.Max(80, w-2*p.pad)
	y := 0.0
	add := func(it pitem) {
		it.y = y
		p.items = append(p.items, it)
		y += it.h
	}
	if s.Kicker != "" {
		add(pitem{block: -1, kind: "kicker", h: 18})
	}
	tf := x.Theme.SansFont(26, 650)
	tl := ui.WrapText(x, tf, s.Title, inner)
	add(pitem{block: -1, kind: "title", lines: tl, h: float64(len(tl)) * 32.5})
	if s.Intro != "" {
		f := x.Theme.SansFont(13, ui.WeightNormal)
		il := ui.WrapText(x, f, s.Intro, math.Min(inner, 780))
		y += 4
		add(pitem{block: -1, kind: "intro", lines: il, h: float64(len(il)) * 19.5})
	}
	y += 16
	bodyF := x.Theme.SansFont(13, ui.WeightNormal)
	for bi, b := range s.Blocks {
		switch b.Kind {
		case "head":
			size, gapT, gapB := 17.0, 26.0, 10.0
			if b.Level >= 4 {
				size, gapT, gapB = 14, 18, 8
			}
			if b.Level == 2 {
				size = 19
			}
			f := x.Theme.SansFont(size, 650)
			if len(p.items) > 0 && y > 0 {
				y += gapT
			}
			ls := ui.WrapText(x, f, b.Text, inner)
			add(pitem{block: bi, kind: "head", lines: ls, h: float64(len(ls)) * size * 1.35})
			y += gapB
		case "para":
			f := bodyF
			wrapW := inner
			if b.Tone == "warn" || b.Tone == "info" || b.Tone == "bad" {
				wrapW -= 31
			}
			ls := ui.WrapText(x, f, b.Text, wrapW)
			h := float64(len(ls)) * 19.5
			if b.Tone == "warn" || b.Tone == "info" || b.Tone == "bad" {
				h += 20
			}
			y += 6
			add(pitem{block: bi, kind: "para", lines: ls, h: h})
			y += 6
		case "list":
			var all []string
			var rowY []float64
			yy := 0.0
			for _, it := range b.Items {
				ls := ui.WrapText(x, bodyF, it, inner-22)
				rowY = append(rowY, yy)
				all = append(all, strings.Join(ls, "\n"))
				yy += float64(len(ls))*19.5 + 6
			}
			add(pitem{block: bi, kind: "list", lines: all, rowY: rowY, h: yy})
			y += 6
		case "kv":
			cols := int(math.Max(1, math.Floor((inner-36+20)/(180+20))))
			cw := (inner - 36 - float64(cols-1)*20) / float64(cols)
			vf := x.Theme.SansFont(13, ui.WeightSemibold)
			var rowY []float64
			yy, rowMax := 16.0, 0.0
			for i, pr := range b.Pairs {
				if i%cols == 0 && i > 0 {
					yy += rowMax + 12
					rowMax = 0
				}
				rowY = append(rowY, yy)
				vl := ui.WrapText(x, vf, pr[1], cw)
				rowMax = math.Max(rowMax, 16+float64(len(vl))*19.5)
			}
			add(pitem{block: bi, kind: "kv", rowY: rowY, widths: []float64{cw, float64(cols)}, h: yy + rowMax + 16})
			y += 14
		case "tiles":
			cols := int(math.Min(4, float64(len(b.Pairs))))
			if inner < 560 {
				cols = 2
			}
			rows := (len(b.Pairs) + cols - 1) / cols
			tw := (inner - float64(cols-1)*12) / float64(cols)
			// Labels wrap as .metric's do; every tile takes the tallest.
			lf := x.Theme.SansFont(12, ui.WeightNormal)
			lines := 1
			for _, pr := range b.Pairs {
				if n := len(ui.WrapText(x, lf, pr[1], tw-32)); n > lines {
					lines = n
				}
			}
			th := 66 + 16*float64(lines)
			add(pitem{block: bi, kind: "tiles", widths: []float64{tw, float64(cols), th}, h: float64(rows)*th + float64(rows-1)*12})
			y += 14
		case "pre":
			mf := x.Theme.MonoFont(12, ui.WeightNormal)
			ls := strings.Split(b.Text, "\n")
			head := 0.0
			if b.Title != "" {
				head = 44
			}
			y += 8
			_ = mf
			add(pitem{block: bi, kind: "pre", lines: ls, head: head, h: head + float64(len(ls))*17 + 24})
			y += 8
		case "table":
			it := pitem{block: bi, kind: "table"}
			if b.Title != "" || b.Count != "" {
				it.head = 44
			}
			it.widths = p.colWidths(x, &b)
			it.rowH = rpTableRowH
			body := rpTableHeadH + float64(len(b.Rows))*rpTableRowH
			if len(b.Rows) == 0 {
				body = 36
			}
			tw := 0.0
			for _, cw := range it.widths {
				tw += cw
			}
			if tw > inner-2 {
				body += 8 // the thin bar
			}
			y += 8
			it.h = it.head + body
			add(it)
			y += 8
		}
	}
	p.h = y + 36
}

func (p *readerPage) colWidths(x *ui.Ctx, b *RBlock) []float64 {
	hf := x.Theme.SansFont(12, 650)
	cf := x.Theme.SansFont(12.5, ui.WeightNormal)
	ws := make([]float64, len(b.Columns))
	for i, c := range b.Columns {
		ws[i] = math.Max(80, x.Measure(hf, c).W) + 24
	}
	n := len(b.Rows)
	if n > 300 {
		n = 300
	}
	for _, row := range b.Rows[:n] {
		for i, c := range row {
			if i >= len(ws) {
				break
			}
			w := math.Min(420, x.Measure(cf, c).W) + 24
			if w > ws[i] {
				ws[i] = w
			}
		}
	}
	inner := math.Max(80, p.w-2*p.pad) - 2
	total := 0.0
	for _, w := range ws {
		total += w
	}
	if total < inner && total > 0 {
		// width:100%: spread the room over the columns.
		extra := (inner - total) / float64(len(ws))
		for i := range ws {
			ws[i] += extra
		}
	}
	return ws
}

// placeOf is the page position of a match (its block, or its row).
func (p *readerPage) placeOf(m RMatch) (top, bottom float64) {
	if m.Block < 0 {
		return 0, 60
	}
	for _, it := range p.items {
		if it.block != m.Block {
			continue
		}
		switch {
		case it.kind == "table" && m.Row >= 0:
			y := it.y + it.head + rpTableHeadH + float64(m.Row)*rpTableRowH
			return y, y + rpTableRowH
		case (it.kind == "list" || it.kind == "kv") && m.Row >= 0 && m.Row < len(it.rowY):
			return it.y + it.rowY[m.Row], it.y + it.rowY[m.Row] + 36
		}
		return it.y, it.y + math.Min(it.h, 200)
	}
	return 0, 60
}

func (p *readerPage) isHit(block, row int) (hit, current bool) {
	r := p.r
	for i, m := range r.Matches {
		if m.Section == r.Active && m.Block == block && m.Row == row {
			return true, i == r.Current
		}
	}
	return false, false
}

func (p *readerPage) Paint(x *ui.Ctx, c ui.Canvas) {
	s := p.section()
	if s == nil {
		return
	}
	view := p.r.scroll.Bounds
	ox := p.Bounds.X + p.pad
	inner := math.Max(80, p.w-2*p.pad)
	for _, it := range p.items {
		top := p.Bounds.Y + it.y
		if top > view.Bottom() || top+it.h < view.Y {
			continue
		}
		switch it.kind {
		case "kicker":
			f := x.Theme.SansFont(11, ui.WeightBold)
			ui.TextSpaced(c, f, rpAccent, ox, top, strings.ToUpper(s.Kicker), 1.32)
		case "title":
			f := x.Theme.SansFont(26, 650)
			for i, l := range it.lines {
				c.Text(f, rpInk, ox, top+float64(i)*32.5, l)
			}
			if hit, cur := p.isHit(-1, -1); hit {
				p.mark(c, ui.Rect{X: ox - 8, Y: top, W: 4, H: it.h}, cur)
			}
		case "intro":
			f := x.Theme.SansFont(13, ui.WeightNormal)
			for i, l := range it.lines {
				c.Text(f, rpMuted, ox, top+float64(i)*19.5, l)
			}
		default:
			p.paintBlock(x, c, it, s.Blocks[it.block], ui.Rect{X: ox, Y: top, W: inner, H: it.h}, view)
		}
	}
}

func (p *readerPage) mark(c ui.Canvas, r ui.Rect, cur bool) {
	col := ui.Hex("#f5c84b")
	if !cur {
		col = ui.Hex("#fff0a6")
	}
	c.FillRoundRect(r, 2, col)
}

func (p *readerPage) paintBlock(x *ui.Ctx, c ui.Canvas, it pitem, b RBlock, r ui.Rect, view ui.Rect) {
	bodyF := x.Theme.SansFont(13, ui.WeightNormal)
	switch it.kind {
	case "head":
		size := 17.0
		col := rpInk
		if b.Level >= 4 {
			size, col = 14, rpInk2
		}
		if b.Level == 2 {
			size = 19
		}
		f := x.Theme.SansFont(size, 650)
		for i, l := range it.lines {
			c.Text(f, col, r.X, r.Y+float64(i)*size*1.35, l)
		}
		if b.Level == 3 && len(it.lines) == 1 {
			lw := c.MeasureText(f, it.lines[0]).W
			c.FillRect(ui.Rect{X: r.X + lw + 10, Y: r.Y + size*0.7, W: math.Max(0, r.W-lw-10), H: 1}, rpLine2)
		}
		if hit, cur := p.isHit(it.block, -1); hit {
			p.mark(c, ui.Rect{X: r.X - 8, Y: r.Y, W: 4, H: r.H}, cur)
		}
	case "para":
		tx, ty := r.X, r.Y
		col := rpInk
		switch b.Tone {
		case "warn", "info", "bad":
			bg, edge := rpWarnSoft, ui.Hex("#d69d43")
			if b.Tone == "info" {
				bg, edge = rpAccentSft, rpAccent
			}
			if b.Tone == "bad" {
				bg, edge = rpBadSoft, rpBad
			}
			c.FillRoundRect(r, 8, bg)
			c.FillRect(ui.Rect{X: r.X, Y: r.Y, W: 3, H: r.H}, edge)
			tx, ty = r.X+17, r.Y+10
		case "muted":
			col = rpMuted
		}
		for i, l := range it.lines {
			c.Text(bodyF, col, tx, ty+float64(i)*19.5, l)
		}
		if hit, cur := p.isHit(it.block, -1); hit {
			p.mark(c, ui.Rect{X: r.X - 8, Y: r.Y, W: 4, H: r.H}, cur)
		}
	case "list":
		for i, item := range it.lines {
			y := r.Y + it.rowY[i]
			if hit, cur := p.isHit(it.block, i); hit {
				p.mark(c, ui.Rect{X: r.X - 8, Y: y, W: 4, H: 19.5}, cur)
			}
			c.FillRoundRect(ui.Rect{X: r.X + 8, Y: y + 8, W: 5, H: 5}, 2.5, rpInk2)
			for li, l := range strings.Split(item, "\n") {
				c.Text(bodyF, rpInk, r.X+22, y+float64(li)*19.5, l)
			}
		}
	case "kv":
		c.FillRoundRect(r, 12, rpSurface)
		c.StrokeRoundRect(r, 12, 1, rpLine)
		cw, cols := it.widths[0], int(it.widths[1])
		lf := x.Theme.SansFont(11, ui.WeightSemibold)
		vf := x.Theme.SansFont(13, ui.WeightSemibold)
		for i, pr := range b.Pairs {
			col := i % cols
			px := r.X + 18 + float64(col)*(cw+20)
			py := r.Y + it.rowY[i]
			if hit, cur := p.isHit(it.block, i); hit {
				c.FillRoundRect(ui.Rect{X: px - 6, Y: py - 3, W: cw + 12, H: 40}, 5, map[bool]ui.Color{true: ui.Hex("#f5c84b"), false: ui.Hex("#fff0a6")}[cur])
			}
			c.Text(lf, rpFaint, px, py, ui.TextFits(c, lf, pr[0], cw))
			for li, l := range ui.WrapText(x, vf, pr[1], cw) {
				c.Text(vf, rpInk, px, py+16+float64(li)*19.5, l)
			}
		}
	case "tiles":
		cw, cols, th := it.widths[0], int(it.widths[1]), it.widths[2]
		vf := x.Theme.SansFont(26, 650)
		lf := x.Theme.SansFont(12, ui.WeightNormal)
		for i, pr := range b.Pairs {
			tr := ui.Rect{X: r.X + float64(i%cols)*(cw+12), Y: r.Y + float64(i/cols)*(th+12), W: cw, H: th}
			c.FillRoundRect(tr, 12, rpSurface)
			edge := rpLine
			if hit, cur := p.isHit(it.block, i); hit {
				edge = rpHitEdge
				_ = cur
			}
			c.StrokeRoundRect(tr, 12, 1, edge)
			c.Text(vf, rpAccentInk, tr.X+16, tr.Y+12, ui.TextFits(c, vf, pr[0], cw-32))
			for li, l := range ui.WrapText(x, lf, pr[1], cw-32) {
				c.Text(lf, rpMuted, tr.X+16, tr.Y+46+float64(li)*16, l)
			}
		}
	case "pre":
		c.FillRoundRect(r, 10, rpSurface)
		c.StrokeRoundRect(r, 10, 1, rpLine)
		y := r.Y
		if it.head > 0 {
			p.datasetHead(x, c, b, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: it.head})
			y += it.head
		}
		mf := x.Theme.MonoFont(12, ui.WeightNormal)
		c.PushClip(ui.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: r.Bottom() - y})
		for i, l := range it.lines {
			ly := y + 12 + float64(i)*17
			if ly > view.Bottom() || ly+17 < view.Y {
				continue
			}
			c.Text(mf, rpInk, r.X+16, ly, l)
		}
		c.PopClip()
		if hit, cur := p.isHit(it.block, -1); hit {
			p.mark(c, ui.Rect{X: r.X - 8, Y: r.Y, W: 4, H: r.H}, cur)
		}
	case "table":
		p.paintTable(x, c, it, b, r, view)
	}
}

func (p *readerPage) datasetHead(x *ui.Ctx, c ui.Canvas, b RBlock, r ui.Rect) {
	f := x.Theme.SansFont(14, ui.WeightSemibold)
	cf := x.Theme.SansFont(11, ui.WeightSemibold)
	count := b.Count
	if count == "" && b.Kind == "table" {
		count = plural(len(b.Rows), "row")
		if len(b.Rows) == 0 {
			count = "No data"
		}
	}
	cw := 0.0
	if count != "" {
		cw = c.MeasureText(cf, count).W + 18
		chip := ui.Rect{X: r.Right() - 16 - cw, Y: r.Y + (r.H-19)/2, W: cw, H: 19}
		c.FillRoundRect(chip, 9.5, ui.Hex("#eef1f5"))
		ui.TextCentered(c, cf, rpMuted, chip.X+9, chip, count)
	}
	col := rpInk
	if b.Kind == "table" && len(b.Rows) == 0 {
		col = rpMuted
	}
	ui.TextCentered(c, f, col, r.X+16, r, ui.TextFits(c, f, b.Title, r.W-32-cw-10))
	c.FillRect(ui.Rect{X: r.X, Y: r.Bottom() - 1, W: r.W, H: 1}, rpLine)
}

func (p *readerPage) tableArea(it pitem, r ui.Rect) (area ui.Rect, total float64) {
	for _, w := range it.widths {
		total += w
	}
	return ui.Rect{X: r.X + 1, Y: r.Y + it.head, W: r.W - 2, H: r.H - it.head}, total
}

func (p *readerPage) paintTable(x *ui.Ctx, c ui.Canvas, it pitem, b RBlock, r ui.Rect, view ui.Rect) {
	c.FillRoundRect(r, 10, rpSurface)
	if it.head > 0 {
		p.datasetHead(x, c, b, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: it.head})
	}
	area, total := p.tableArea(it, r)
	if len(b.Rows) == 0 {
		ef := x.Theme.SansFont(12, ui.WeightNormal)
		c.Text(ef, rpMuted, r.X+16, area.Y+10, "No data was collected or the component is not present.")
		c.StrokeRoundRect(r, 10, 1, rpLine)
		return
	}
	off := p.hoff[it.block]
	c.PushClip(area)
	hf := x.Theme.SansFont(12, 650)
	cf := x.Theme.SansFont(12.5, ui.WeightNormal)
	// Rows in view only.
	first := int(math.Max(0, math.Floor((view.Y-(area.Y+rpTableHeadH))/rpTableRowH)))
	last := int(math.Min(float64(len(b.Rows)-1), math.Ceil((view.Bottom()-(area.Y+rpTableHeadH))/rpTableRowH)))
	for i := first; i <= last; i++ {
		y := area.Y + rpTableHeadH + float64(i)*rpTableRowH
		row := ui.Rect{X: area.X, Y: y, W: area.W, H: rpTableRowH}
		if hit, cur := p.isHit(it.block, i); hit {
			c.FillRect(row, rpHit)
			if cur {
				c.FillRect(ui.Rect{X: row.X, Y: row.Y, W: row.W, H: 2}, rpHitEdge)
				c.FillRect(ui.Rect{X: row.X, Y: row.Bottom() - 2, W: row.W, H: 2}, rpHitEdge)
			}
		} else if x.Hovered(p) && row.Contains(x.Pointer()) {
			c.FillRect(row, rpAccentSft)
		} else if i%2 == 1 {
			c.FillRect(row, ui.Hex("#f8fafc"))
		}
		c.FillRect(ui.Rect{X: row.X, Y: row.Bottom() - 1, W: row.W, H: 1}, ui.Hex("#edf0f4"))
		cx := area.X - off
		for j, w := range it.widths {
			if cx+w >= area.X && cx <= area.Right() && j < len(b.Rows[i]) {
				ui.TextCentered(c, cf, rpInk, cx+12, ui.Rect{X: cx, Y: y, W: w, H: rpTableRowH}, ui.TextFits(c, cf, b.Rows[i][j], w-24))
			}
			cx += w
		}
	}
	// Header row stays at the table's top (sticky th inside the page).
	hr := ui.Rect{X: area.X, Y: area.Y, W: area.W, H: rpTableHeadH}
	c.FillRect(hr, ui.Hex("#e9f1f5"))
	c.FillRect(ui.Rect{X: hr.X, Y: hr.Bottom() - 1, W: hr.W, H: 1}, rpLine2)
	cx := area.X - off
	for j, w := range it.widths {
		if cx+w >= area.X && cx <= area.Right() {
			ui.TextCentered(c, hf, rpInk, cx+12, ui.Rect{X: cx, Y: hr.Y, W: w, H: hr.H}, ui.TextFits(c, hf, b.Columns[j], w-24))
		}
		cx += w
	}
	if total > area.W {
		bar := p.barRect(it, r)
		c.FillRoundRect(ui.Rect{X: area.X, Y: bar.Y, W: area.W, H: bar.H}, 3, ui.Hex("#eef2f6"))
		c.FillRoundRect(bar, 3, ui.Hex("#b9c6d3"))
	}
	c.PopClip()
	c.StrokeRoundRect(r, 10, 1, rpLine)
}

func (p *readerPage) barRect(it pitem, r ui.Rect) ui.Rect {
	area, total := p.tableArea(it, r)
	if total <= area.W {
		return ui.Rect{}
	}
	w := math.Max(30, area.W*area.W/total)
	x := area.X + (area.W-w)*p.hoff[it.block]/(total-area.W)
	return ui.Rect{X: x, Y: r.Bottom() - 8, W: w, H: 6}
}

func (p *readerPage) itemAt(pt ui.Point) (pitem, ui.Rect, bool) {
	ox := p.Bounds.X + p.pad
	inner := math.Max(80, p.w-2*p.pad)
	for _, it := range p.items {
		r := ui.Rect{X: ox, Y: p.Bounds.Y + it.y, W: inner, H: it.h}
		if r.Contains(pt) {
			return it, r, true
		}
	}
	return pitem{}, ui.Rect{}, false
}

func (p *readerPage) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseWheel:
		if !e.Shift() {
			return false
		}
		it, r, ok := p.itemAt(e.Pos)
		if !ok || it.kind != "table" {
			return false
		}
		area, total := p.tableArea(it, r)
		if total <= area.W {
			return false
		}
		p.hoff[it.block] = math.Max(0, math.Min(total-area.W, p.hoff[it.block]-e.Wheel*40))
		x.Invalidate()
		return true
	case ui.MouseDown:
		it, r, ok := p.itemAt(e.Pos)
		if !ok || it.kind != "table" {
			return false
		}
		if e.Button == ui.ButtonRight {
			p.rowMenu(x, it, r, e.Pos)
			return true
		}
		bar := p.barRect(it, r)
		if !bar.Empty() && e.Pos.Y >= bar.Y-2 {
			p.drag, p.grab = it.block+1, e.Pos.X-bar.X
			x.Capture(p)
			return true
		}
	case ui.MouseMove:
		if p.drag > 0 {
			for _, it := range p.items {
				if it.block != p.drag-1 || it.kind != "table" {
					continue
				}
				r := ui.Rect{X: p.Bounds.X + p.pad, Y: p.Bounds.Y + it.y, W: math.Max(80, p.w-2*p.pad), H: it.h}
				area, total := p.tableArea(it, r)
				bw := math.Max(30, area.W*area.W/total)
				frac := (e.Pos.X - p.grab - area.X) / math.Max(1, area.W-bw)
				p.hoff[it.block] = math.Max(0, math.Min(total-area.W, frac*(total-area.W)))
			}
		}
		x.Invalidate()
	case ui.MouseUp:
		if p.drag > 0 {
			p.drag = 0
			return true
		}
	case ui.MouseLeave:
		x.Invalidate()
	}
	return false
}

// rowMenu is the report's Copy table and the row's copy.
func (p *readerPage) rowMenu(x *ui.Ctx, it pitem, r ui.Rect, at ui.Point) {
	s := p.section()
	b := s.Blocks[it.block]
	row := int(math.Floor((at.Y - (r.Y + it.head + rpTableHeadH)) / rpTableRowH))
	items := []ui.MenuItem{}
	if row >= 0 && row < len(b.Rows) {
		line := strings.Join(b.Rows[row], "\t")
		items = append(items, ui.MenuItem{Text: "Copy row", Icon: "copy", Action: func() { x.Host.SetClipboardText(line) }})
	}
	all := strings.Join(b.Columns, "\t")
	for _, rw := range b.Rows {
		all += "\r\n" + strings.Join(rw, "\t")
	}
	items = append(items, ui.MenuItem{Text: "Copy table", Icon: "copy", Action: func() { x.Host.SetClipboardText(all) }})
	ui.OpenMenuAt(x, at, items, 180)
}

// KeyParts are the sections and their headings.
func (n *readerNav) KeyParts() []ui.Rect {
	var out []ui.Rect
	for _, row := range n.rows {
		if row.kind == "sec" || row.kind == "sub" {
			out = append(out, n.rowRect(row))
		}
	}
	return out
}

// ShowPart scrolls the list to a section.
func (n *readerNav) ShowPart(_ *ui.Ctx, r ui.Rect) {
	if r.Y < n.Bounds.Y {
		n.offset -= n.Bounds.Y - r.Y
	} else if r.Bottom() > n.Bounds.Bottom() {
		n.offset += r.Bottom() - n.Bounds.Bottom()
	}
	n.offset = math.Max(0, math.Min(math.Max(0, n.total-n.Bounds.H), n.offset))
}
