package screens

import (
	"math"
	"sort"
	"strconv"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// CmdItem is one Ctrl+K palette entry (cmdCatalog's push).
type CmdItem struct {
	Group, Title, Sub, Hint, Icon, Keywords string
	Run                                     func()
}

func (it CmdItem) kw() string {
	return strings.ToLower(it.Title + " " + it.Sub + " " + it.Keywords)
}

// Command palette groups, in the page's order for a query and for the
// curated list shown before anything is typed.
const (
	CmdTools   = "Tools"
	CmdPlans   = "Plans & Jobs"
	CmdFound   = "Discovered Servers & VMs"
	CmdReports = "Saved Reports"
	CmdActions = "Actions"
)

var (
	cmdGroupOrder = []string{CmdPlans, CmdFound, CmdReports, CmdTools, CmdActions}
	cmdEmptyOrder = []string{CmdActions, CmdReports, CmdPlans, CmdFound, CmdTools}
	cmdEmptyLimit = map[string]int{CmdActions: 5, CmdReports: 5, CmdPlans: 6, CmdFound: 6, CmdTools: 8}
)

// CmdScore is cmdScore: every term must appear in the title, sub or
// keywords; an exact title scores 100, a title that starts with the query
// 80, one that holds it 60, anything else 30.
func CmdScore(it CmdItem, q string, terms []string) int {
	if q == "" {
		return 1
	}
	kw := it.kw()
	for _, t := range terms {
		if !strings.Contains(kw, t) {
			return 0
		}
	}
	title := strings.ToLower(it.Title)
	switch i := strings.Index(title, q); {
	case title == q:
		return 100
	case i == 0:
		return 80
	case i > 0:
		return 60
	}
	return 30
}

// CmdResults is renderCmdResults' choice and order: with no query a few of
// each group (Actions first), otherwise the 40 best matches, best first,
// then grouped in the page's group order.
func CmdResults(all []CmdItem, raw string) []CmdItem {
	q := strings.ToLower(strings.TrimSpace(raw))
	var matched []CmdItem
	order := cmdGroupOrder
	if q == "" {
		order = cmdEmptyOrder
		for _, g := range order {
			n := 0
			for _, it := range all {
				if it.Group == g && n < cmdEmptyLimit[g] {
					matched = append(matched, it)
					n++
				}
			}
		}
	} else {
		terms := strings.Fields(q)
		type scored struct {
			it CmdItem
			s  int
		}
		var sc []scored
		for _, it := range all {
			if s := CmdScore(it, q, terms); s > 0 {
				sc = append(sc, scored{it, s})
			}
		}
		sort.SliceStable(sc, func(i, j int) bool { return sc[i].s > sc[j].s })
		if len(sc) > 40 {
			sc = sc[:40]
		}
		for _, s := range sc {
			matched = append(matched, s.it)
		}
	}
	var out []CmdItem
	for _, g := range order {
		for _, it := range matched {
			if it.Group == g {
				out = append(out, it)
			}
		}
	}
	return out
}

// CmdPalette is #cmdDialog: a search field over a grouped list of tools,
// plans, jobs, discovered servers, saved reports and actions. Up and Down
// move, Enter opens, Escape or Ctrl+K closes.
type CmdPalette struct {
	ui.Node
	// Catalog is cmdCatalog, read again as the query changes.
	Catalog func() []CmdItem

	field  *ui.TextField
	all    []CmdItem
	items  []CmdItem
	active int
	scroll float64
	// rows are the list's lines in content coordinates: a group title
	// (item -1) or an item.
	rows   []cmdRow
	listR  ui.Rect
	ov     *ui.Overlay
	u      *ui.UI
	closed bool
}

type cmdRow struct {
	y, h  float64
	item  int
	group string
}

// OpenCmdPalette is openCmdPalette.
func OpenCmdPalette(x *ui.Ctx, catalog func() []CmdItem) *CmdPalette {
	p := &CmdPalette{Catalog: catalog}
	p.field = ui.NewTextField("Jump to server, VM, plan, report, tool, or action…", func(s string) { p.query(s) })
	p.field.Bare = true
	p.field.OnEnter = func() { p.Run(p.active) }
	p.Children = []ui.Widget{p.field}
	p.query("")
	p.ov = &ui.Overlay{Widget: p, Modal: true, Motion: ui.MotionWindow, Dismiss: p.Close}
	p.ov.Place = func(x *ui.Ctx, win ui.Rect) ui.Rect {
		// width:min(580px,94vw); max-height:min(520px,80vh);
		// margin:min(12vh,96px) auto auto.
		w := math.Min(580, win.W*0.94)
		top := math.Round(math.Min(win.H*0.12, 96))
		h := math.Min(p.Measure(x, ui.Size{W: w, H: math.Inf(1)}).H, math.Min(520, win.H*0.8))
		return ui.Rect{X: math.Round((win.W - w) / 2), Y: top, W: w, H: h}
	}
	p.u = x.UI
	x.UI.Open(p.ov)
	x.Focus(p.field)
	return p
}

// Open reports whether the palette is still showing.
func (p *CmdPalette) Open() bool { return !p.closed }

// Items are the entries shown now, in order.
func (p *CmdPalette) Items() []CmdItem { return p.items }

// Active is the highlighted entry.
func (p *CmdPalette) Active() int { return p.active }

// Close is closeCmdPalette.
func (p *CmdPalette) Close() {
	if p.closed {
		return
	}
	p.closed = true
	if p.u != nil && p.ov != nil {
		p.u.CloseOverlay(p.ov)
	}
}

// Run is cmdRun: close, then open the entry.
func (p *CmdPalette) Run(i int) {
	if i < 0 || i >= len(p.items) {
		return
	}
	it := p.items[i]
	p.Close()
	if it.Run != nil {
		it.Run()
	}
}

// SetQuery types q into the search field.
func (p *CmdPalette) SetQuery(q string) {
	p.field.SetValue(q)
	p.query(q)
}

func (p *CmdPalette) query(q string) {
	if p.Catalog != nil {
		p.all = p.Catalog()
	}
	p.items = CmdResults(p.all, q)
	p.active = -1
	if len(p.items) > 0 {
		p.active = 0
	}
	p.scroll = 0
	p.rows = nil
	if p.u != nil {
		p.u.Layout()
		p.u.Ctx.Invalidate()
	}
}

// Look, from .cmd-* in the page.
const (
	cmdSearchPadY = 11.0
	cmdSearchPadX = 14.0
	cmdListPad    = 8.0
	cmdGap        = 2.0
	cmdFootPadY   = 7.0
)

// lh is the font's normal line height (Segoe UI's is about 1.33 em).
func cmdLH(size float64) float64 { return math.Round(size * 1.33) }

func (p *CmdPalette) sizes(x *ui.Ctx) (title, sub, group, input, foot float64) {
	return x.FzSize(13, 12), x.FzSize(11.5, 10.5), x.FzSize(11, 10.5), x.FzSize(14, 13), x.FzSize(11, 10.5)
}

func (p *CmdPalette) searchH(x *ui.Ctx) float64 {
	_, _, _, in, foot := p.sizes(x)
	inner := math.Max(math.Max(math.Round(in*1.4), 18), cmdLH(foot)+6)
	return cmdSearchPadY*2 + inner + 1
}

func (p *CmdPalette) footH(x *ui.Ctx) float64 {
	_, _, _, _, foot := p.sizes(x)
	return 1 + cmdFootPadY*2 + cmdLH(foot)
}

// lines lays the list out from the top of its content.
func (p *CmdPalette) lines(x *ui.Ctx) []cmdRow {
	title, sub, group, _, _ := p.sizes(x)
	var rows []cmdRow
	y := cmdListPad
	add := func(r cmdRow) {
		if len(rows) > 0 {
			y += cmdGap
		}
		r.y = y
		rows = append(rows, r)
		y += r.h
	}
	if len(p.items) == 0 {
		add(cmdRow{h: 28*2 + cmdLH(title), item: -2})
		return rows
	}
	last := ""
	for i, it := range p.items {
		if it.Group != last {
			last = it.Group
			add(cmdRow{h: 7 + cmdLH(group) + 3, item: -1, group: it.Group})
		}
		h := 8*2 + 2 + cmdLH(title)
		if it.Sub != "" {
			h += cmdLH(sub)
		}
		add(cmdRow{h: h, item: i})
	}
	return rows
}

func (p *CmdPalette) contentH() float64 {
	if len(p.rows) == 0 {
		return 0
	}
	r := p.rows[len(p.rows)-1]
	return r.y + r.h + cmdListPad
}

func (p *CmdPalette) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	p.rows = p.lines(x)
	w := 580.0
	if !math.IsInf(avail.W, 1) {
		w = math.Min(w, avail.W)
	}
	return ui.Size{W: w, H: 2 + p.searchH(x) + p.contentH() + p.footH(x)}
}

func (p *CmdPalette) Layout(x *ui.Ctx, r ui.Rect) {
	p.Bounds = r
	if p.rows == nil {
		p.rows = p.lines(x)
	}
	_, _, _, in, foot := p.sizes(x)
	sh := p.searchH(x)
	fh := math.Round(in * 1.4)
	escW := x.Measure(p.theme(x).MonoFont(foot, ui.WeightNormal), "ESC").W + 14
	left := r.X + 1 + cmdSearchPadX + 18 + 10
	right := r.Right() - 1 - cmdSearchPadX - escW - 10
	p.field.Height = fh
	p.field.FontSize = in
	p.field.Layout(x, ui.Rect{X: left, Y: r.Y + 1 + (sh-1-fh)/2, W: math.Max(0, right-left), H: fh})
	top := r.Y + 1 + sh
	p.listR = ui.Rect{X: r.X + 1, Y: top, W: r.W - 2, H: math.Max(0, r.Bottom()-1-p.footH(x)-top)}
	p.clampScroll()
}

func (p *CmdPalette) theme(x *ui.Ctx) ui.Theme { return x.Theme }

func (p *CmdPalette) clampScroll() {
	max := math.Max(0, p.contentH()-p.listR.H)
	p.scroll = math.Max(0, math.Min(p.scroll, max))
}

// reveal scrolls the active entry into view (scrollIntoView nearest).
func (p *CmdPalette) reveal() {
	for _, r := range p.rows {
		if r.item != p.active {
			continue
		}
		if r.y-p.scroll < 0 {
			p.scroll = r.y - cmdListPad
		}
		if r.y+r.h-p.scroll > p.listR.H {
			p.scroll = r.y + r.h - p.listR.H + cmdListPad
		}
	}
	p.clampScroll()
}

func (p *CmdPalette) setActive(i int, scroll bool) {
	if len(p.items) == 0 {
		p.active = -1
		return
	}
	if i < 0 {
		i = len(p.items) - 1
	}
	if i >= len(p.items) {
		i = 0
	}
	p.active = i
	if scroll {
		p.reveal()
	}
}

func (p *CmdPalette) itemAt(pt ui.Point) int {
	if !p.listR.Contains(pt) {
		return -1
	}
	y := pt.Y - p.listR.Y + p.scroll
	for _, r := range p.rows {
		if r.item >= 0 && y >= r.y && y < r.y+r.h {
			return r.item
		}
	}
	return -1
}

func (p *CmdPalette) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.KeyDown:
		switch {
		case e.Key == ui.KeyArrowDown:
			p.setActive(p.active+1, true)
		case e.Key == ui.KeyArrowUp:
			p.setActive(p.active-1, true)
		case e.Key == ui.KeyHome && e.Ctrl():
			p.setActive(0, true)
		case e.Key == ui.KeyEnd && e.Ctrl():
			p.setActive(len(p.items)-1, true)
		case e.Key == ui.KeyEnter:
			p.Run(p.active)
		case e.Ctrl() && !e.Alt() && e.Key == ui.Key('K'):
			p.Close()
		default:
			return false // Ctrl+Plus zooms the window
		}
		x.Invalidate()
		return true
	case ui.MouseMove:
		p.Cursor = ui.CursorArrow
		if p.itemAt(e.Pos) >= 0 {
			p.Cursor = ui.CursorHand
		}
		if i := p.itemAt(e.Pos); i >= 0 && i != p.active {
			p.setActive(i, false)
			x.Invalidate()
		}
		return true
	case ui.MouseUp:
		if i := p.itemAt(e.Pos); i >= 0 && p.listR.Contains(e.Pos) {
			p.Run(i)
		}
		return true
	case ui.MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		p.scroll -= e.Wheel * ui.WheelLine
		p.clampScroll()
		x.Invalidate()
		return true
	}
	return true
}

func (p *CmdPalette) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	r := p.Bounds
	tw := func(h string) ui.Color { return t.Themed(ui.Hex(h), ui.TwinText) }
	fw := func(h string) ui.Color { return t.Themed(ui.Hex(h), ui.TwinFill) }
	titleS, subS, groupS, _, footS := p.sizes(x)
	// box-shadow:0 20px 50px rgba(16,24,40,.22); border #d6dce5; radius 12.
	ui.BoxShadow(c, r, 12, 20, 50, ui.Color{R: 16, G: 24, B: 40, A: 56})
	c.FillRoundRect(r, 12, fw("#ffffff"))
	sh := p.searchH(x)
	// Search row.
	ui.Icon(c, "cmdPalette", ui.Rect{X: r.X + 1 + cmdSearchPadX, Y: r.Y + 1 + (sh-1-18)/2, W: 18, H: 18}, tw("#2563eb"))
	p.field.Paint(x, c)
	mono := t.MonoFont(footS, ui.WeightNormal)
	escW := x.Measure(mono, "ESC").W + 14
	escH := cmdLH(footS) + 6
	er := ui.Rect{X: r.Right() - 1 - cmdSearchPadX - escW, Y: r.Y + 1 + (sh-1-escH)/2, W: escW, H: escH}
	c.FillRoundRect(er, 4, fw("#f8f9fb"))
	c.StrokeRoundRect(er, 4, 1, fw("#e4e8ef"))
	c.Text(mono, tw("#52647c"), er.X+7, er.Y+3, "ESC")
	c.FillRect(ui.Rect{X: r.X + 1, Y: r.Y + sh, W: r.W - 2, H: 1}, fw("#e4e8ef"))
	// List.
	lr := p.listR
	c.PushClip(lr)
	titleF := t.SansFont(titleS, 600)
	subF := t.MonoFont(subS, ui.WeightNormal)
	groupF := t.SansFont(groupS, 650)
	hintF := t.SansFont(subS, ui.WeightMedium)
	hintOn := t.SansFont(subS, 600)
	for _, row := range p.rows {
		y := lr.Y + row.y - p.scroll
		if y+row.h < lr.Y || y > lr.Bottom() {
			continue
		}
		x0 := lr.X + cmdListPad
		w := lr.W - cmdListPad*2
		switch {
		case row.item == -2:
			msg := "No matching servers, VMs, plans, reports, or tools."
			f := t.SansFont(titleS, ui.WeightNormal)
			mw := x.Measure(f, msg).W
			c.Text(f, tw("#52647c"), x0+math.Max(0, (w-mw)/2), y+28, ui.TextFits(c, f, msg, w-32))
		case row.item == -1:
			// letter-spacing .06em, uppercase.
			ui.TextSpaced(c, groupF, tw("#8a95a6"), x0+10, y+7, strings.ToUpper(row.group), groupS*0.06)
		default:
			it := p.items[row.item]
			on := row.item == p.active
			box := ui.Rect{X: x0, Y: y, W: w, H: row.h}
			if on {
				c.FillRoundRect(box, 8, fw("#e6efff"))
				c.StrokeRoundRect(box, 8, 1, fw("#b9cdf2"))
				c.PushClip(box)
				c.FillRoundRect(ui.Rect{X: box.X, Y: box.Y, W: 11, H: box.H}, 8, fw("#2563eb"))
				c.FillRoundRect(ui.Rect{X: box.X + 3, Y: box.Y + 1, W: 10, H: box.H - 2}, 7, fw("#e6efff"))
				c.FillRect(ui.Rect{X: box.X + 3, Y: box.Y + 1, W: 1, H: box.H - 2}, fw("#e6efff"))
				c.PopClip()
			}
			// .cmd-item-lead: the 16 px .ctx-ico slot, then the text.
			icoCol := tw("#52647c")
			if on {
				icoCol = tw("#2563eb")
			}
			ui.Icon(c, it.Icon, ui.Rect{X: box.X + 11, Y: box.Y + (box.H-17)/2, W: 17, H: 17}, icoCol)
			hint, hf, hc := it.Hint, hintF, tw("#52647c")
			if on {
				hf, hc = hintOn, tw("#1d4ed8")
			}
			hw := 0.0
			if hint != "" {
				hw = x.Measure(hf, hint).W
				c.Text(hf, hc, box.Right()-11-hw, box.Y+(box.H-cmdLH(subS))/2, hint)
				hw += 10
			}
			tx := box.X + 11 + 16 + 10
			tWidth := box.Right() - 11 - hw - tx
			ty := box.Y + 9
			c.Text(titleF, tw("#101828"), tx, ty, ui.TextFits(c, titleF, it.Title, tWidth))
			if it.Sub != "" {
				c.Text(subF, tw("#52647c"), tx, ty+cmdLH(titleS), ui.TextFits(c, subF, it.Sub, tWidth))
			}
		}
	}
	c.PopClip()
	// Footer.
	fh := p.footH(x)
	fy := r.Bottom() - fh
	c.FillRect(ui.Rect{X: r.X + 1, Y: fy, W: r.W - 2, H: 1}, fw("#eef1f5"))
	c.PushClip(ui.Rect{X: r.X, Y: fy + 1, W: r.W, H: fh - 1})
	c.FillRoundRect(ui.Rect{X: r.X + 1, Y: fy - 12, W: r.W - 2, H: fh + 11}, 11, fw("#f8f9fb"))
	c.PopClip()
	c.FillRect(ui.Rect{X: r.X + 1, Y: fy, W: r.W - 2, H: 1}, fw("#eef1f5"))
	ff := t.SansFont(footS, ui.WeightNormal)
	c.Text(ff, tw("#8a95a6"), r.X+1+14, fy+1+cmdFootPadY, "↑↓ Navigate · Enter Open · Esc Close")
	count := CmdCountText(len(p.items))
	cw := x.Measure(ff, count).W
	c.Text(ff, tw("#8a95a6"), r.Right()-1-14-cw, fy+1+cmdFootPadY, count)
	c.StrokeRoundRect(r, 12, 1, fw("#d6dce5"))
}

// CmdCountText is #cmdCount.
func CmdCountText(n int) string {
	if n == 1 {
		return "1 match"
	}
	return strconv.Itoa(n) + " matches"
}
