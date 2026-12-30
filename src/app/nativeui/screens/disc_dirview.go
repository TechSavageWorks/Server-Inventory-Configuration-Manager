package screens

import (
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// The pieces of the Directory view's object page that the toolkit has no
// widget for: the views strip (.vm-inv-views), the page tabs
// (.vm-obj-tab with .vm-tab-count), the copy button (.copy-btn), the
// auto-fill grid of facts and sections (.dp-facts, .dx-secs), the account
// options (.dx-opts) and the sign-in hours (.dx-hours). Virtualization
// Platforms uses the same pieces.

// dxGrid is CSS grid-template-columns:repeat(auto-fill,minmax(Min,1fr)).
type dxGrid struct {
	ui.Node
	Min, Gap, RowGap float64
	cols             int
	// Cols, when set, fixes the column count by the window's width (a
	// media-query grid such as .category-grid's repeat(3)).
	Cols  func(viewW float64) int
	viewW float64
	// Bottom lines each row's cells up at the bottom (a grid of labeled
	// inputs whose labels wrap), so the inputs in a row line up.
	Bottom bool
	// Stretch makes every cell as tall as its row (align-items:stretch).
	Stretch bool
	// SpGap, when set, makes both gaps calc(SpGap*var(--sp)).
	SpGap float64
	// Gaps, when set, works both gaps out from --sp.
	Gaps func(sp float64) (gap, row float64)
	// Lead is the first column's part of two (3fr 2fr is 0.6); 0 is equal.
	Lead float64
}

func newDxGrid(min, gap, rowGap float64, kids ...ui.Widget) *dxGrid {
	g := &dxGrid{Min: min, Gap: gap, RowGap: rowGap}
	g.Children = kids
	return g
}

func (g *dxGrid) colsFor(w float64) int {
	if g.Cols != nil {
		return g.Cols(g.viewW)
	}
	n := int(math.Floor((w + g.Gap) / (g.Min + g.Gap)))
	if n < 1 {
		n = 1
	}
	return n
}

// cell is column col's place in a row and its width.
func (g *dxGrid) cell(w float64, n, col int) (x, cw float64) {
	free := w - float64(n-1)*g.Gap
	if g.Lead > 0 && n == 2 {
		if col == 0 {
			return 0, free * g.Lead
		}
		return free*g.Lead + g.Gap, free * (1 - g.Lead)
	}
	cw = free / float64(n)
	return float64(col) * (cw + g.Gap), cw
}

func (g *dxGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = g.Min * 2
	}
	g.viewW = x.ViewW()
	if g.SpGap > 0 {
		g.Gap = g.SpGap * x.Sp()
		g.RowGap = g.Gap
	}
	if g.Gaps != nil {
		g.Gap, g.RowGap = g.Gaps(x.Sp())
	}
	n := g.colsFor(w)
	h := 0.0
	for i := 0; i < len(g.Children); i += n {
		rh := 0.0
		for j := i; j < i+n && j < len(g.Children); j++ {
			_, cw := g.cell(w, n, j-i)
			rh = math.Max(rh, ui.MeasureOf(x, g.Children[j], ui.Size{W: cw, H: math.Inf(1)}).H)
		}
		if i > 0 {
			h += g.RowGap
		}
		h += rh
	}
	return ui.Size{W: w, H: h}
}

func (g *dxGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	n := g.colsFor(r.W)
	y := r.Y
	for i := 0; i < len(g.Children); i += n {
		rh := 0.0
		for j := i; j < i+n && j < len(g.Children); j++ {
			_, cw := g.cell(r.W, n, j-i)
			rh = math.Max(rh, ui.MeasureOf(x, g.Children[j], ui.Size{W: cw, H: math.Inf(1)}).H)
		}
		for j := i; j < i+n && j < len(g.Children); j++ {
			k := g.Children[j]
			cx, cw := g.cell(r.W, n, j-i)
			h := ui.MeasureOf(x, k, ui.Size{W: cw, H: math.Inf(1)}).H
			ky := y
			if g.Stretch {
				h = rh
			} else if g.Bottom {
				ky = y + rh - h
			}
			k.Layout(x, ui.Rect{X: r.X + cx, Y: ky, W: cw, H: h})
		}
		y += rh + g.RowGap
	}
}

func (g *dxGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *dxGrid) Event(*ui.Ctx, *ui.Event) bool { return false }

// dxFact is one dpFacts entry: a label and a value, plain text with an
// optional Copy, or a widget (a link).
type dxFact struct {
	Label, Value, Copy string
	W                  ui.Widget
}

// dxFacts is dpFacts: the facts that have a value, in an auto-fill grid
// of 150 px columns.
func dxFacts(list []dxFact) ui.Widget {
	g := &factGrid{}
	for _, f := range list {
		if f.W == nil && f.Value == "" {
			continue
		}
		dd := f.W
		if dd == nil {
			v := bodyText(f.Value, 12.5, ui.WeightNormal, "#1b2942")
			dd = v
			if f.Copy != "" {
				dd = copyAfter(v, f.Value, f.Copy)
			}
		}
		g.Children = append(g.Children, ui.VBox(2, bodyText(f.Label, 11, ui.WeightNormal, "#52647c"), dd))
	}
	if len(g.Children) == 0 {
		return nil
	}
	return g
}

// dxStrip is a row of tabs: the inventory's views (.vm-inv-view, icon over
// the name, Icons set) or the object page's tabs (.vm-obj-tab with its
// count pill).
type dxStrip struct {
	ui.Node
	Items  []dxStripItem
	Active string
	Icons  bool
	// Tint draws each icon in its inventory kind's color (.vm-inv-views).
	Tint   bool
	OnPick func(id string)
	rects  []ui.Rect
	labels [][]string // each view's name, wrapped to its button
	hover  int
}

type dxStripItem struct {
	ID, Label, Icon string
	Count           string
	Tip             string
}

// TipAt is the title of the button under p.
func (s *dxStrip) TipAt(p ui.Point) string {
	if i := s.at(p); i >= 0 {
		return s.Items[i].Tip
	}
	return ""
}

func newDxStrip(icons bool, pick func(string)) *dxStrip {
	s := &dxStrip{Icons: icons, OnPick: pick, hover: -1}
	s.Focusable = true
	return s
}

func (s *dxStrip) font(x *ui.Ctx, bold bool) ui.Font {
	w := ui.WeightNormal
	if bold {
		w = ui.WeightBold
	}
	if s.Icons {
		return x.Theme.SansFont(x.FzSize(11, 10.5), w)
	}
	return x.Theme.SansFont(x.FzSize(13, 10.5), w)
}

// wrap breaks each view's name into the lines its button has room for and
// returns the tallest one's count.
func (s *dxStrip) wrap(x *ui.Ctx, ws []float64) int {
	s.labels = s.labels[:0]
	most := 1
	for i, it := range s.Items {
		ls := ui.WrapText(x, s.font(x, it.ID == s.Active), it.Label, math.Max(1, ws[i]-4))
		s.labels = append(s.labels, ls)
		if len(ls) > most {
			most = len(ls)
		}
	}
	return most
}

// viewWs is the view buttons' widths: equal shares with 2 px between them.
// A word too long for its share takes the room from the buttons with less.
func (s *dxStrip) viewWs(x *ui.Ctx, w float64) []float64 {
	n := math.Max(1, float64(len(s.Items)))
	w -= 12*x.Sp() + 2*(n-1)
	ws, held, rest := make([]float64, len(s.Items)), 0.0, n
	for i, it := range s.Items {
		need := 0.0
		for _, word := range strings.Fields(it.Label) {
			need = math.Max(need, math.Ceil(x.Measure(s.font(x, true), word).W)+5)
		}
		if need > w/n {
			ws[i], held, rest = need, held+need, rest-1
		}
	}
	share := w / n
	if rest > 0 {
		share = (w - held) / rest
	}
	for i := range ws {
		if ws[i] == 0 {
			ws[i] = share
		}
	}
	if rest == 0 || share < 30 {
		for i := range ws {
			ws[i] = w / n
		}
	}
	return ws
}

func (s *dxStrip) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if s.Icons {
		if len(s.Items) == 0 {
			return ui.Size{W: avail.W, H: 6*x.Sp() + 1}
		}
		lines := float64(s.wrap(x, s.viewWs(x, avail.W)))
		return ui.Size{W: avail.W, H: 6*x.Sp() + 12*x.Sp() + 19 + 2 + lines*x.FzSize(11, 10.5)*1.45 + 2 + 1}
	}
	if len(s.Items) == 0 {
		return ui.Size{W: avail.W}
	}
	return ui.Size{W: avail.W, H: 15*x.Sp() + x.FzSize(13, 10.5)*1.45 + 2}
}

func (s *dxStrip) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	s.rects = s.rects[:0]
	if s.Icons {
		pad, ws := 6*x.Sp(), s.viewWs(x, r.W)
		s.wrap(x, ws)
		px := r.X + pad
		for _, w := range ws {
			s.rects = append(s.rects, ui.Rect{X: px, Y: r.Y + pad, W: w, H: r.H - pad - 1})
			px += w + 2
		}
		return
	}
	px := r.X
	for _, it := range s.Items {
		f := s.font(x, it.ID == s.Active)
		w := 24*x.Sp() + x.Measure(f, it.Label).W
		if it.Count != "" {
			w += 18*x.Sp() + x.Measure(x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightSemibold), it.Count).W
		}
		s.rects = append(s.rects, ui.Rect{X: px, Y: r.Y, W: w, H: r.H})
		px += w + 2
	}
}

func (s *dxStrip) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	if s.Icons {
		c.FillRect(ui.Rect{X: s.Bounds.X, Y: s.Bounds.Bottom() - 1, W: s.Bounds.W, H: 1}, th.Themed(ui.Hex("#e0e6ee"), ui.TwinFill))
	}
	c.PushClip(s.Bounds)
	for i, it := range s.Items {
		r := s.rects[i]
		on := it.ID == s.Active
		ink := th.Themed(ui.Hex("#3d4f66"), ui.TwinText)
		if s.Icons {
			ink = th.Themed(ui.Hex("#52647c"), ui.TwinText)
		}
		switch {
		case on && s.Icons:
			c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H + 6}, 6, th.Themed(ui.Hex("#ffffff"), ui.TwinFill))
		case i == s.hover && s.Icons:
			c.FillRoundRect(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H + 6}, 6, th.Themed(ui.Hex("#eaf1fb"), ui.TwinFill))
		case i == s.hover:
			c.FillRect(r, th.Themed(ui.Hex("#f1f5fb"), ui.TwinFill))
		}
		if i == s.hover {
			ink = th.Themed(ui.Hex("#1b2942"), ui.TwinText)
		}
		if on {
			ink = th.Themed(ui.Hex("#1d4ed8"), ui.TwinText)
			c.FillRect(ui.Rect{X: r.X, Y: r.Bottom() - 2, W: r.W, H: 2}, th.Primary)
		}
		f := s.font(x, on)
		if s.Icons {
			name := "vm:" + it.Icon
			icol := ink
			if col, ok := ui.TreeIconColor[it.Icon]; ok && s.Tint && !on {
				icol = th.Themed(col, ui.TwinText)
			}
			pad, lh := 6*x.Sp(), f.Size*1.45
			ui.Icon(c, name, ui.Rect{X: r.X + (r.W-19)/2, Y: r.Y + pad, W: 19, H: 19}, icol)
			for k, lab := range s.labels[i] {
				w := c.MeasureText(f, lab).W
				ui.TextCentered(c, f, ink, r.X+(r.W-w)/2, ui.Rect{X: r.X, Y: r.Y + pad + 21 + float64(k)*lh, W: r.W, H: lh}, lab)
			}
			continue
		}
		line := ui.Rect{X: r.X, Y: r.Y + 7*x.Sp(), W: r.W, H: f.Size * 1.45}
		ui.TextCentered(c, f, ink, r.X+12*x.Sp(), line, it.Label)
		if it.Count != "" {
			cf := th.SansFont(x.FzSize(11, 10.5), ui.WeightSemibold)
			px := r.X + 18*x.Sp() + c.MeasureText(f, it.Label).W
			cw := c.MeasureText(cf, it.Count).W + 12*x.Sp()
			ph := cf.Size * 1.24
			pill := ui.Rect{X: px, Y: line.Y + (line.H-ph)/2, W: cw, H: ph}
			c.FillRoundRect(pill, ph/2, th.Themed(ui.Hex("#eef2f7"), ui.TwinFill))
			ui.TextCentered(c, cf, th.Themed(ui.Hex("#52647c"), ui.TwinText), pill.X+6*x.Sp(), pill, it.Count)
		}
	}
	c.PopClip()
}

func (s *dxStrip) at(p ui.Point) int {
	for i, r := range s.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

func (s *dxStrip) pick(x *ui.Ctx, i int) {
	if i < 0 || i >= len(s.Items) {
		return
	}
	s.Active = s.Items[i].ID
	if s.OnPick != nil {
		s.OnPick(s.Active)
	}
	x.Invalidate()
}

func (s *dxStrip) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if h := s.at(e.Pos); h != s.hover {
			s.hover = h
			x.Invalidate()
		}
	case ui.MouseLeave:
		s.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return s.at(e.Pos) >= 0
	case ui.MouseUp:
		if e.Button == ui.ButtonLeft {
			s.pick(x, s.at(e.Pos))
			return true
		}
	case ui.KeyDown:
		cur := -1
		for i, it := range s.Items {
			if it.ID == s.Active {
				cur = i
			}
		}
		switch e.Key {
		case ui.KeyArrowRight:
			s.pick(x, cur+1)
		case ui.KeyArrowLeft:
			s.pick(x, cur-1)
		default:
			return false
		}
		return true
	}
	return false
}

// dxSec is one .dx-sec of dxSecs: an uppercase title, its facts and an
// extra piece (the options, the hours grid, a note).
type dxSec struct {
	Title string
	Facts []dxFact
	Extra ui.Widget
}

// dxSecsW is dxSecs: the sections with something to show in an auto-fill
// grid of 320 px cards, or the none line.
func dxSecsW(list []dxSec, none string) ui.Widget {
	var cards []ui.Widget
	for _, s := range list {
		f := dxFacts(s.Facts)
		if f == nil && s.Extra == nil {
			continue
		}
		head := ui.Text(s.Title, 11.5, ui.WeightSemibold, ui.ToneMuted)
		head.Upper, head.Spacing = true, 0.46
		head.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText) }
		if f != nil {
			f.(*factGrid).min = 140
		}
		head.FzMin, head.LineHeight = 10.5, 1.45
		card := ui.VBox(8, discKids(head, f, s.Extra)...)
		card.GapFn = func(x *ui.Ctx, _ ui.Widget) float64 { return s2(x) }
		card.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill),
				Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Padding: ui.Uniform(s3(x))}
		}
		cards = append(cards, card)
	}
	if len(cards) == 0 {
		if none == "" {
			none = "Nothing is set here."
		}
		return discHelp(none)
	}
	return newDxGrid(320, 8, 8, cards...)
}

// dxOptsW is dxOpts: the account options with a ticked or empty box.
type dxOptsW struct {
	ui.Node
	Items []dxOpt
}

type dxOpt struct {
	Text string
	On   bool
}

func (o *dxOptsW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := float64(len(o.Items)) * 24
	if h > 0 {
		h -= 4
	}
	return ui.Size{W: avail.W, H: h}
}
func (o *dxOptsW) Layout(_ *ui.Ctx, r ui.Rect) { o.Bounds = r }
func (o *dxOptsW) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	f := th.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	for i, it := range o.Items {
		y := o.Bounds.Y + float64(i)*24
		box := ui.Rect{X: o.Bounds.X, Y: y + 2.5, W: 15, H: 15}
		ink := th.Themed(ui.Hex("#6a7b92"), ui.TwinText)
		if it.On {
			c.FillRoundRect(box, 3, th.Primary)
			// content:'\2713' in white.
			c.StrokePath([][]ui.Point{{{X: box.X + 3.5, Y: box.Y + 7.8}, {X: box.X + 6.3, Y: box.Y + 10.6}, {X: box.X + 11.5, Y: box.Y + 4.6}}}, 1.8, ui.Hex("#ffffff"))
			ink = th.Themed(ui.Hex("#1b2942"), ui.TwinText)
		} else {
			c.FillRoundRect(box, 3, th.Themed(ui.Hex("#ffffff"), ui.TwinFill))
			c.StrokeRoundRect(box, 3, 1, th.Themed(ui.Hex("#b8c4d6"), ui.TwinFill))
		}
		ui.TextCentered(c, f, ink, o.Bounds.X+22, ui.Rect{X: o.Bounds.X, Y: y, W: o.Bounds.W, H: 20}, ui.TextFits(c, f, it.Text, o.Bounds.W-22))
	}
}
func (o *dxOptsW) Event(*ui.Ctx, *ui.Event) bool { return false }

// dxHoursW is dxHoursGrid: seven rows of 24 hour cells, green where
// signing in is allowed.
type dxHoursW struct {
	ui.Node
	Bits []bool
}

func (h *dxHoursW) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: 7*14 + 6*2}
}
func (h *dxHoursW) Layout(_ *ui.Ctx, r ui.Rect) { h.Bounds = r }
func (h *dxHoursW) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	f := th.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	days := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	lw := 0.0
	for _, d := range days {
		lw = math.Max(lw, c.MeasureText(f, d).W)
	}
	lw += 4
	cw := (h.Bounds.W - lw - 24*2) / 24
	for i, d := range days {
		y := h.Bounds.Y + float64(i)*16
		ui.TextCentered(c, f, th.Themed(ui.Hex("#52647c"), ui.TwinText), h.Bounds.X, ui.Rect{X: h.Bounds.X, Y: y, W: lw, H: 14}, d)
		for hr := 0; hr < 24; hr++ {
			col := th.Themed(ui.Hex("#e6ebf2"), ui.TwinFill)
			if h.Bits[i*24+hr] {
				col = th.Themed(ui.Hex("#1d8a52"), ui.TwinText)
			}
			c.FillRoundRect(ui.Rect{X: h.Bounds.X + lw + 2 + float64(hr)*(cw+2), Y: y + 2, W: cw, H: 10}, 2, col)
		}
	}
}
func (h *dxHoursW) Event(*ui.Ctx, *ui.Event) bool { return false }

// dxHoursBits reads logonHours (21 bytes, one bit per hour from Sunday
// 00:00 UTC) into this computer's time.
func dxHoursBits(hex string, now time.Time) []bool {
	if len(hex) != 42 {
		return nil
	}
	bits := make([]bool, 0, 168)
	for i := 0; i < 21; i++ {
		var v int
		for _, ch := range strings.ToLower(hex[i*2 : i*2+2]) {
			switch {
			case ch >= '0' && ch <= '9':
				v = v*16 + int(ch-'0')
			case ch >= 'a' && ch <= 'f':
				v = v*16 + int(ch-'a') + 10
			default:
				return nil
			}
		}
		for j := 0; j < 8; j++ {
			bits = append(bits, v&(1<<j) != 0)
		}
	}
	_, off := now.Zone()
	sh := int(math.Round(float64(off) / 3600))
	out := make([]bool, 168)
	for h := 0; h < 168; h++ {
		out[h] = bits[((h-sh)%168+168)%168]
	}
	return out
}

func dxHoursText(hex string, now time.Time) string {
	b := dxHoursBits(hex, now)
	if b == nil {
		return "Any time"
	}
	on := 0
	for _, v := range b {
		if v {
			on++
		}
	}
	switch on {
	case 168:
		return "Any time"
	case 0:
		return "Never"
	}
	return itoa(on) + " of 168 hours a week"
}

func dxHoursGrid(hex string, now time.Time) ui.Widget {
	b := dxHoursBits(hex, now)
	if b == nil {
		return nil
	}
	on := 0
	for _, v := range b {
		if v {
			on++
		}
	}
	if on == 168 || on == 0 {
		return nil
	}
	h := &dxHoursW{Bits: b}
	h.Label = "Sign-in hours: " + itoa(on) + " of 168 hours a week, in this computer's time"
	return h
}
