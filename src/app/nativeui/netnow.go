package nativeui

import (
	"math"
	"strconv"
)

// NetSample is one point of the Network now chart, in Mbit/s.
type NetSample struct{ In, Out float64 }

// NetRow is one line of the open panel's list: what moves data and its rate
// ("Idle" when nothing moves).
type NetRow struct{ Name, Rate string }

// NetNow is the "Network now" widget of the status bar and toolbars
// (.bw-host.as-bw-inline): a summary pill with the totals, an 88x14 trend,
// a 48x8 share-of-link bar and the link text; a click opens the panel
// (.bw-body) with the chart, its scale, the keys and the list of transfers.
//
// The page opens the panel 6 px below the pill, right-aligned, which at the
// bottom of the window puts it off screen; the native panel opens above the
// pill when there is no room below.
type NetNow struct {
	Node
	Total   string // "In 603 Mbit/s · Out 7.1 Mbit/s"
	Link    string // "6% of 10.0 Gbit/s"
	Percent float64
	Samples []NetSample
	// Max is the chart's top in Mbit/s (0: the largest sample).
	Max float64
	// Single is the one-series chart (key "Active" instead of In and Out).
	Single bool
	Scale  string
	Rows   []NetRow
	// More is how many less busy rows are left out of Rows.
	More int
	Note string
	// Empty is the list's text when nothing moves (default "Nothing is
	// moving data right now.").
	Empty string
	// ScopeTag is the pill's .bw-scope-tag ("2 targets", "This PC").
	ScopeTag string
	// Scopes and Scope fill the panel's .bw-scope-sel (Replicate servers);
	// OnScope runs when the user picks another source.
	Scopes  []Option
	Scope   string
	OnScope func(string)
	// Targets are the .bw-target-btn rows under the keys; OnTarget runs
	// when one is clicked.
	Targets  []NetTarget
	OnTarget func(id string)
	// Off keeps the widget hidden where its host lays it out (the status
	// bar), until its screen has figures to show.
	Off bool
	// Bar is the status bar's pill, whose panel opens upward: its corner
	// points up while closed (.sd-status-bw).
	Bar bool
	// Toolbar leaves out the 48 px bar too in a window up to 820 wide
	// (.rp-toolbar .bw-mini).
	Toolbar bool
	open    *Overlay
	panel   *netPanel
}

// NetTarget is one paired target's button in the open panel.
type NetTarget struct {
	ID, Name, Value string
	// Warn shows the value in the warning red (Not answering, Update target
	// service, No NIC speed).
	Warn bool
}

// NewNetNow makes the widget, reading until the first figures arrive.
func NewNetNow() *NetNow {
	n := &NetNow{Total: "Reading…"}
	n.Focusable, n.Cursor, n.Label = true, CursorHand, "Network now"
	return n
}

// Network now's fixed colors (light; the dark theme uses their twins).
var (
	netInk      = Hex("#52647c")
	netLink     = Hex("#5b6b7f")
	netIn       = Hex("#2563eb")
	netOut      = Hex("#1d8a52")
	netInArea   = Color{37, 99, 235, 36} // rgba(37,99,235,.14)
	netOutArea  = Color{29, 138, 82, 31} // rgba(29,138,82,.12)
	netHoverBd  = Hex("#9db8e6")
	netTrack    = Hex("#e6ebf2")
	netChartBg  = Hex("#f7f9fc")
	netChartBd  = Hex("#dbe3ed")
	netGrid     = Hex("#d6dce5")
	netRowLine  = Hex("#eef2f7")
	netKeyIn    = Hex("#1f6fd1")
	netKeyOut   = Hex("#2a9d6f")
	netPanelBd  = Hex("#d6dce5")
	netPanelSh  = Color{16, 24, 40, 41} // rgba(16,24,40,.16)
	netTagBg    = Hex("#e9eff8")
	netTagBd    = Hex("#c5d6f5")
	netTagInk   = Hex("#1d4ed8")
	netBtnBg    = Hex("#f8f9fb")
	netBtnBd    = Hex("#e4e8ef")
	netBtnHotBg = Hex("#eff6ff")
	netWarn     = Hex("#9b2c22")
	netSmallMin = 10.5
)

func (n *NetNow) fonts(x *Ctx) (title, total, link Font) {
	fz := x.Fz()
	sz := math.Max(netSmallMin, 11.5*fz)
	return x.Theme.SansFont(sz, WeightSemibold), x.Theme.MonoFont(sz, WeightNormal), x.Theme.SansFont(math.Max(netSmallMin, 11*fz), WeightNormal)
}

// the summary's parts, left to right, after 7*sp padding with 8 px gaps.
func (n *NetNow) parts(x *Ctx) (tw, totw, lw float64) {
	tf, sf, lf := n.fonts(x)
	return math.Ceil(x.Measure(tf, "Network now").W), math.Ceil(x.Measure(sf, n.Total).W), math.Ceil(x.Measure(lf, n.Link).W)
}

// tagFont and tagW are the scope tag's 600 max(10.5, 11*fz) text and its
// width with 6 px padding and a 1 px border (0 without a tag).
func (n *NetNow) tagFont(x *Ctx) Font {
	return x.Theme.SansFont(math.Max(netSmallMin, 11*x.Fz()), WeightSemibold)
}

func (n *NetNow) tagW(x *Ctx) float64 {
	if n.ScopeTag == "" {
		return 0
	}
	return math.Ceil(x.Measure(n.tagFont(x), n.ScopeTag).W) + 14
}

func (n *NetNow) Measure(x *Ctx, _ Size) Size {
	tw, totw, lw := n.parts(x)
	pad := 10 * x.Sp()
	w := 2 + 2*pad + tw + 8 + totw + 8 + n.miniW(x)
	if !n.small(x) {
		w += 88 + 8
	}
	if tg := n.tagW(x); tg > 0 {
		w += tg + 8
	}
	if n.Link != "" && !n.small(x) {
		w += lw + 8
	}
	w += 6 + 2 // the chevron and its margin
	return Size{math.Ceil(w), math.Max(30*x.Fz(), 0) + 2}
}

// small leaves out the little chart and the share of the line's speed in a
// window up to 1100 wide (.bw-summary-spark, .bw-link).
func (n *NetNow) small(x *Ctx) bool { return x.ViewW() <= 1100 }

// miniW is the room of the 48 px bar (.bw-mini) with its gap.
func (n *NetNow) miniW(x *Ctx) float64 {
	if n.Toolbar && x.ViewW() <= 820 {
		return 0
	}
	return 48 + 8
}

func (n *NetNow) Layout(_ *Ctx, r Rect) { n.Bounds = r }

func (n *NetNow) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := n.Bounds
	bg, bd := t.Surface2, t.LineToken
	if n.open != nil {
		bg, bd = t.Surface, t.Primary
	} else if x.Hovered(n) {
		bg, bd = t.Surface, t.Themed(netHoverBd, TwinFill)
	}
	c.FillRoundRect(r, 8, bg)
	c.StrokeRoundRect(r, 8, 1, bd)
	tf, sf, lf := n.fonts(x)
	tw, totw, lw := n.parts(x)
	px := r.X + 1 + 10*x.Sp()
	end := r.Right() - 1 - 10*x.Sp() - 8 // the chevron's room
	TextCentered(c, tf, t.Themed(netInk, TwinText), px, r, "Network now")
	px += tw + 8
	if tg := n.tagW(x); tg > 0 {
		f := n.tagFont(x)
		h := math.Round(f.Size*1.45) + 2
		tr := Rect{px, r.Y + (r.H-h)/2, tg, h}
		c.FillRoundRect(tr, h/2, t.Themed(netTagBg, TwinFill))
		c.StrokeRoundRect(tr, h/2, 1, t.Themed(netTagBd, TwinFill))
		TextCentered(c, f, t.Themed(netTagInk, TwinText), tr.X+7, tr, n.ScopeTag)
		px += tg + 8
	}
	// The totals give way first (text-overflow: ellipsis).
	small, fixed := n.small(x), 8.0+n.miniW(x)
	if !small {
		fixed += 88 + 8
	}
	if n.Link != "" && !small {
		fixed += lw + 8
	}
	room := math.Max(0, end-px-fixed)
	TextCentered(c, sf, t.Themed(Hex("#101828"), TwinText), px, r, TextFits(c, sf, n.Total, math.Min(totw, room)))
	px += math.Min(totw, room) + 8
	if !small {
		paintNetSpark(c, t, Rect{px, r.Y + (r.H-14)/2, 88, 14}, n.Samples, n.Max, true, n.Single)
		px += 88 + 8
	}
	if n.miniW(x) > 0 {
		bar := Rect{px, r.Y + (r.H-8)/2, 48, 8}
		c.FillRoundRect(bar, 4, t.Themed(netTrack, TwinFill))
		if p := math.Max(0, math.Min(100, n.Percent)); p > 0 {
			// overflow:hidden on the round track: a short fill keeps its own width.
			c.PushClip(Rect{bar.X, bar.Y, bar.W * p / 100, bar.H})
			c.FillRoundRect(bar, 4, t.Primary)
			c.PopClip()
		}
	}
	px += n.miniW(x)
	if n.Link != "" && !small {
		TextCentered(c, lf, t.Themed(netLink, TwinText), px, r, n.Link)
	}
	// summary::after: a 6 px corner turned 45° (down) or -135° (up when open).
	cx, cy := r.Right()-1-10*x.Sp()-4, r.Y+r.H/2
	col := t.Themed(netInk, TwinText)
	if (n.open != nil) != n.Bar {
		c.StrokePath([][]Point{{{cx - 4, cy + 2}, {cx, cy - 2}, {cx + 4, cy + 2}}}, 1.5, col)
	} else {
		c.StrokePath([][]Point{{{cx - 4, cy - 2}, {cx, cy + 2}, {cx + 4, cy - 2}}}, 1.5, col)
	}
	if x.FocusVisible(n) {
		focusRing(c, x, r, 8)
	}
}

// paintNetSpark draws renderBwSparkline: the in series (and out unless
// single) as an area and a line, scaled to the larger of max and the peak.
func paintNetSpark(c Canvas, t Theme, r Rect, s []NetSample, max float64, compact, single bool) {
	padTop, padBot := 4.0, 2.0
	if compact {
		padTop, padBot = 2, 1
	}
	usable := math.Max(4, r.H-padTop-padBot)
	peak := max
	for _, p := range s {
		peak = math.Max(peak, math.Max(p.In, p.Out))
	}
	if peak <= 0 {
		peak = 1
	}
	if !compact {
		gy := r.Y + math.Round(padTop+usable*0.5)
		for gx := r.X; gx < r.Right(); gx += 6 {
			c.Line(Point{gx, gy + 0.5}, Point{math.Min(gx+3, r.Right()), gy + 0.5}, 1, t.Themed(netGrid, TwinFill))
		}
	}
	series := func(get func(NetSample) float64, line, area Color, w float64) {
		base := r.Y + r.H - padBot
		var pts []Point
		switch len(s) {
		case 0:
			pts = []Point{{r.X, base}, {r.Right(), base}}
		case 1:
			y := base - math.Round(get(s[0])/peak*usable)
			pts = []Point{{r.X, y}, {r.Right(), y}}
		default:
			for k, p := range s {
				pts = append(pts, Point{r.X + math.Round(r.W*float64(k)/float64(len(s)-1)), base - math.Round(get(p)/peak*usable)})
			}
		}
		if len(s) > 0 {
			poly := append([]Point{{r.X, base}}, pts...)
			poly = append(poly, Point{r.Right(), base})
			c.FillPath([][]Point{poly}, area)
		}
		c.StrokePath([][]Point{pts}, w, line)
	}
	w := 1.75
	if compact {
		w = 1.5
	}
	series(func(p NetSample) float64 { return p.In }, t.Themed(netIn, TwinText), netInArea, w)
	if !single && !compact {
		series(func(p NetSample) float64 { return p.Out }, t.Themed(netOut, TwinText), netOutArea, w)
	}
}

// IsOpen reports whether the panel is showing.
func (n *NetNow) IsOpen() bool { return n.open != nil }

// Toggle opens or closes the panel.
func (n *NetNow) Toggle(x *Ctx) {
	if n.open != nil {
		n.close(x)
		return
	}
	n.panel = &netPanel{n: n}
	o := &Overlay{Widget: n.panel, Motion: MotionMenu, PassShortcuts: true}
	o.Dismiss = func() { n.close(x) }
	o.Place = func(x *Ctx, win Rect) Rect { return n.panelRect(x, win) }
	n.open = o
	x.UI.Open(o)
	x.Invalidate()
}

func (n *NetNow) close(x *Ctx) {
	if n.open == nil {
		return
	}
	o := n.open
	n.open = nil
	x.UI.CloseOverlay(o)
	x.Invalidate()
}

// panelRect is .bw-body: min(380, 88vw) wide, right-aligned with the pill,
// 6 px below it, or above it when the window has no room below.
func (n *NetNow) panelRect(x *Ctx, win Rect) Rect {
	w := math.Min(380, 0.88*win.W)
	h := math.Min(n.panel.height(x, w), math.Min(420, 0.64*win.H))
	px := math.Max(8, n.Bounds.Right()-w)
	y := n.Bounds.Bottom() + 6
	if y+h > win.H-4 {
		y = n.Bounds.Y - 6 - h
	}
	return Rect{px, math.Max(4, y), w, h}
}

func (n *NetNow) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove, MouseLeave:
		x.Invalidate()
	case MouseDown:
		return e.Button == ButtonLeft
	case MouseUp:
		if n.Bounds.Contains(e.Pos) {
			n.Toggle(x)
			return true
		}
	case KeyDown:
		if e.Key == KeyEnter || e.Key == KeySpace {
			n.Toggle(x)
			return true
		}
	}
	return false
}

// netPanel is the open .bw-body.
type netPanel struct {
	Node
	n      *NetNow
	sel    *Select
	offset float64
	tgt    []Rect // the target buttons as last laid out
}

const (
	netChartH = 46.0
	netRowH   = 16.0
)

// fonts: the scale and keys are max(10.5, 11*fz) on a 1.0 line; the list
// rows 11 px with 2 px padding (16 px rows).
func (p *netPanel) fonts(x *Ctx) (small, row Font) {
	return x.Theme.SansFont(math.Max(netSmallMin, 11*x.Fz()), WeightNormal), x.Theme.SansFont(11, WeightNormal)
}

// btnFont and btnH: .bw-target-btn, max(10.5, 11.5*fz) text, 5 px padding
// and a 1 px border; the buttons sit 4 px apart.
func (p *netPanel) btnFont(x *Ctx) Font {
	return x.Theme.SansFont(math.Max(netSmallMin, 11.5*x.Fz()), WeightNormal)
}

func (p *netPanel) btnH(x *Ctx) float64 { return math.Ceil(p.btnFont(x).Size*1.2) + 12 }

func (p *netPanel) selH(x *Ctx) float64 { return math.Round(28 * x.Fz()) }

// sync copies the widget's scopes into the select.
func (p *netPanel) sync() {
	n := p.n
	if len(n.Scopes) == 0 {
		p.Children = nil
		return
	}
	if p.sel == nil {
		p.sel = NewSelect(nil, "", func(v string) {
			n.Scope = v
			if n.OnScope != nil {
				n.OnScope(v)
			}
		})
		p.sel.PageLook = true
		p.sel.Label = "Network source"
	}
	p.sel.Options, p.sel.Value = n.Scopes, n.Scope
	p.Children = []Widget{p.sel}
}

// content height: padding 10, scope bar (28 + 8), chart (4 + 46 + 2),
// scale (line + 6), keys (2 + line + 2), targets (6 + buttons), list
// (4 + rows), note, padding 10, border 2.
func (p *netPanel) contentH(x *Ctx) float64 {
	sf, _ := p.fonts(x)
	lh := sf.Size
	h := 2 + 10 + 4 + netChartH + 2
	if len(p.n.Scopes) > 0 {
		h += p.selH(x) + 8
	}
	if p.n.Scale != "" {
		h += p.textH(x, p.n.Scale) + 6
	}
	h += 2 + lh + 2
	if k := len(p.n.Targets); k > 0 {
		h += 6 + float64(k)*p.btnH(x) + float64(k-1)*4
	}
	rows := len(p.n.Rows)
	if rows == 0 {
		rows = 1
	}
	if p.n.More > 0 {
		rows++
	}
	h += 4 + float64(rows)*netRowH
	if p.n.Note != "" {
		h += 6 + p.textH(x, p.n.Note)
	}
	return h + 10
}

// the scale and note wrap inside the panel (the page's divs wrap), 2 px
// between lines.
func (p *netPanel) lines(x *Ctx, s string) []string {
	sf, _ := p.fonts(x)
	return WrapText(x, sf, s, 380-26)
}

func (p *netPanel) textH(x *Ctx, s string) float64 {
	sf, _ := p.fonts(x)
	k := float64(len(p.lines(x, s)))
	return k*sf.Size + (k-1)*2
}

func (p *netPanel) paintLines(x *Ctx, c Canvas, f Font, col Color, in Rect, y float64, s string) float64 {
	for i, l := range p.lines(x, s) {
		if i > 0 {
			y += 2
		}
		TextCentered(c, f, col, in.X, Rect{in.X, y, in.W, f.Size}, l)
		y += f.Size
	}
	return y
}

func (p *netPanel) height(x *Ctx, _ float64) float64 {
	p.sync()
	return p.contentH(x)
}

func (p *netPanel) Measure(x *Ctx, _ Size) Size { return Size{380, p.contentH(x)} }

func (p *netPanel) inner() Rect {
	return p.Bounds.Inset(Insets{Top: 11, Right: 13, Bottom: 11, Left: 13})
}

func (p *netPanel) Layout(x *Ctx, r Rect) {
	p.Bounds = r
	p.sync()
	p.offset = math.Max(0, math.Min(p.offset, p.contentH(x)-r.H))
	in := p.inner()
	y := in.Y - p.offset
	if p.sel != nil && len(p.n.Scopes) > 0 {
		p.sel.Layout(x, Rect{in.X, y, in.W, p.selH(x)})
		p.sel.Hidden = y < in.Y-1 || y+p.selH(x) > in.Bottom()+1
	}
}

func (p *netPanel) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := p.Bounds
	p.sync()
	// box-shadow: 0 10px 28px rgba(16,24,40,.16), as soft rings.
	for i := 14; i >= 1; i-- {
		g := float64(i)
		c.FillRoundRect(Rect{r.X - g, r.Y + 10 - g, r.W + 2*g, r.H + 2*g}, 10+g, netPanelSh.WithAlpha(0.09*(1-g/15)))
	}
	c.FillRoundRect(r, 10, t.Surface)
	c.StrokeRoundRect(r, 10, 1, t.Themed(netPanelBd, TwinFill))
	in := p.inner()
	c.PushClip(in)
	defer c.PopClip()
	sf, rf := p.fonts(x)
	lh := sf.Size
	y := in.Y - p.offset
	if len(p.n.Scopes) > 0 {
		if p.sel != nil && !p.sel.Hidden {
			p.sel.Paint(x, c)
		}
		y += p.selH(x) + 8
	}
	y += 4
	chart := Rect{in.X, y, math.Min(in.W, 520), netChartH}
	c.FillRoundRect(chart, 6, t.Themed(netChartBg, TwinFill))
	c.StrokeRoundRect(chart, 6, 1, t.Themed(netChartBd, TwinFill))
	paintNetSpark(c, t, chart.Inset(Uniform(1)), p.n.Samples, p.n.Max, false, p.n.Single)
	y += netChartH + 2
	link := t.Themed(netLink, TwinText)
	if p.n.Scale != "" {
		y = p.paintLines(x, c, sf, link, in, y, p.n.Scale) + 6
	}
	y += 2
	kx := in.X
	key := func(col Color, s string) {
		if col.A != 0 {
			c.FillRect(Rect{kx, y + lh/2 - 1, 10, 2}, col)
			kx += 14
		}
		TextCentered(c, sf, link, kx, Rect{kx, y, 0, lh}, s)
		kx += x.Measure(sf, s).W + 8
	}
	if p.n.Single {
		key(t.Themed(netKeyIn, TwinText), "Active")
	} else {
		key(t.Themed(netKeyIn, TwinText), "In")
		key(t.Themed(netKeyOut, TwinText), "Out")
	}
	key(Transparent, "last few minutes")
	y += lh + 2
	p.tgt = p.tgt[:0]
	if len(p.n.Targets) > 0 {
		y += 6
		bf, bh := p.btnFont(x), p.btnH(x)
		bold := x.Theme.SansFont(bf.Size, WeightSemibold)
		for i, tg := range p.n.Targets {
			br := Rect{in.X, y, in.W, bh}
			p.tgt = append(p.tgt, br)
			hot := x.UI != nil && x.UI.hover == p && br.Contains(x.Pointer())
			bg, bd := t.Themed(netBtnBg, TwinFill), t.Themed(netBtnBd, TwinFill)
			if hot {
				bg, bd = t.Themed(netBtnHotBg, TwinFill), t.Primary
			}
			c.FillRoundRect(br, 7, bg)
			c.StrokeRoundRect(br, 7, 1, bd)
			body := br.Inset(Insets{Left: 9, Right: 9})
			vw := math.Ceil(x.Measure(bf, tg.Value).W)
			vc := t.Themed(netInk, TwinText)
			if tg.Warn {
				vc = t.Themed(netWarn, TwinText)
			}
			TextCentered(c, bf, vc, body.Right()-vw, body, tg.Value)
			TextCentered(c, bold, t.Ink, body.X, body, TextFits(c, bold, tg.Name, body.W-vw-8))
			y += bh
			if i < len(p.n.Targets)-1 {
				y += 4
			}
		}
	}
	y += 4
	rows := p.n.Rows
	if len(rows) == 0 {
		empty := p.n.Empty
		if empty == "" {
			empty = "Nothing is moving data right now."
		}
		rows = []NetRow{{Name: empty}}
	}
	if p.n.More > 0 {
		rows = append(rows[:len(rows):len(rows)], NetRow{Name: strconv.Itoa(p.n.More) + " more, each moving less than the ones above"})
	}
	for _, row := range rows {
		rr := Rect{in.X, y, math.Min(in.W, 520), netRowH}
		c.FillRect(Rect{rr.X, rr.Y, rr.W, 1}, t.Themed(netRowLine, TwinFill))
		body := Rect{rr.X, rr.Y + 1, rr.W, rr.H - 1}
		rw := 0.0
		if row.Rate != "" {
			rw = x.Measure(rf, row.Rate).W
			TextCentered(c, rf, t.Ink2, body.Right()-rw, body, row.Rate)
		}
		TextCentered(c, rf, t.Ink2, body.X, body, TextFits(c, rf, row.Name, body.W-rw-8))
		y += netRowH
	}
	if p.n.Note != "" {
		y += 6
		p.paintLines(x, c, sf, link, in, y, p.n.Note)
	}
}

func (p *netPanel) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		p.offset -= e.Wheel * WheelLine
		p.Layout(x, p.Bounds)
		x.Invalidate()
		return true
	case MouseMove:
		x.Invalidate()
	case MouseUp:
		for i, br := range p.tgt {
			if i < len(p.n.Targets) && br.Contains(e.Pos) {
				id := p.n.Targets[i].ID
				if p.n.OnTarget != nil {
					p.n.OnTarget(id)
				}
				x.Invalidate()
				return true
			}
		}
	}
	return e.Kind == MouseDown || e.Kind == MouseUp
}

// KeyParts are the target buttons.
func (p *netPanel) KeyParts() []Rect {
	if p.n.OnTarget == nil {
		return nil
	}
	return p.tgt
}
