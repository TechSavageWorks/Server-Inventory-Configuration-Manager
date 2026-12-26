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

func (g *dxGrid) cellW(w float64, n int) float64 { return (w - float64(n-1)*g.Gap) / float64(n) }

func (g *dxGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = g.Min * 2
	}
	g.viewW = x.ViewW()
	n := g.colsFor(w)
	cw := g.cellW(w, n)
	h := 0.0
	for i := 0; i < len(g.Children); i += n {
		rh := 0.0
		for j := i; j < i+n && j < len(g.Children); j++ {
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
	cw := g.cellW(r.W, n)
	y := r.Y
	for i := 0; i < len(g.Children); i += n {
		rh := 0.0
		for j := i; j < i+n && j < len(g.Children); j++ {
			rh = math.Max(rh, ui.MeasureOf(x, g.Children[j], ui.Size{W: cw, H: math.Inf(1)}).H)
		}
		for j := i; j < i+n && j < len(g.Children); j++ {
			k := g.Children[j]
			h := ui.MeasureOf(x, k, ui.Size{W: cw, H: math.Inf(1)}).H
			ky := y
			if g.Stretch {
				h = rh
			} else if g.Bottom {
				ky = y + rh - h
			}
			k.Layout(x, ui.Rect{X: r.X + float64(j-i)*(cw+g.Gap), Y: ky, W: cw, H: h})
		}
		y += rh + g.RowGap
	}
}

func (g *dxGrid) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &g.Node) }
func (g *dxGrid) Event(*ui.Ctx, *ui.Event) bool { return false }

// dxCopyBtn is copyButton: a 20 px icon button that copies Text and turns
// green for a moment.
type dxCopyBtn struct {
	ui.Node
	Text   string
	copied time.Time
}

func newDxCopy(text, what string) *dxCopyBtn {
	b := &dxCopyBtn{Text: text}
	b.FixedW, b.FixedH = 20, 20
	b.Focusable, b.Cursor = true, ui.CursorHand
	if what == "" {
		what = "this"
	}
	b.Tooltip, b.Label = "Copy "+what, "Copy "+what
	return b
}

func (b *dxCopyBtn) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 20, H: 20} }
func (b *dxCopyBtn) Layout(_ *ui.Ctx, r ui.Rect)      { b.Bounds = r }

func (b *dxCopyBtn) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	r := b.Bounds
	ink := th.Themed(ui.Hex("#5b6b82"), ui.TwinText)
	switch {
	case time.Since(b.copied) < 1500*time.Millisecond:
		c.FillRoundRect(r, 4, th.Themed(ui.Hex("#eef8f1"), ui.TwinFill))
		c.StrokeRoundRect(r, 4, 1, th.Themed(ui.Hex("#b9dcc6"), ui.TwinFill))
		ink = th.Themed(ui.Hex("#1f7a44"), ui.TwinText)
	case x.Hovered(b) || x.FocusVisible(b):
		c.FillRoundRect(r, 4, th.Themed(ui.Hex("#eef3fa"), ui.TwinFill))
		c.StrokeRoundRect(r, 4, 1, th.Themed(ui.Hex("#c9d6e8"), ui.TwinFill))
		ink = th.Themed(ui.Hex("#1765c5"), ui.TwinText)
	}
	ui.Icon(c, "copy", ui.Rect{X: r.X + 3.5, Y: r.Y + 3.5, W: 13, H: 13}, ink)
}

func (b *dxCopyBtn) Event(x *ui.Ctx, e *ui.Event) bool {
	click := e.Kind == ui.MouseUp && e.Button == ui.ButtonLeft && b.Bounds.Contains(e.Pos) ||
		e.Kind == ui.KeyDown && (e.Key == ui.KeyEnter || e.Key == ui.KeySpace)
	if e.Kind == ui.MouseDown || e.Kind == ui.MouseMove || e.Kind == ui.MouseLeave {
		x.Invalidate()
		return e.Kind == ui.MouseDown
	}
	if !click {
		return false
	}
	discCopy(x, b.Text)
	b.copied = time.Now()
	x.Invalidate()
	return true
}

// dxFact is one dpFacts entry: a label and a value, plain text with an
// optional Copy, or a widget (a link).
type dxFact struct {
	Label, Value, Copy string
	W                  ui.Widget
}

// dxFacts is dpFacts: the facts that have a value, in an auto-fill grid
// of 150 px columns.
func dxFacts(list []dxFact) ui.Widget {
	var kids []ui.Widget
	for _, f := range list {
		if f.W == nil && f.Value == "" {
			continue
		}
		dt := ui.Text(f.Label, 11, ui.WeightNormal, ui.ToneMuted)
		dt.Wrap = true
		dt.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#52647c"), ui.TwinText) }
		var dd ui.Widget
		if f.W != nil {
			dd = f.W
		} else {
			v := ui.Text(f.Value, 12.5, ui.WeightNormal, ui.ToneText)
			v.Wrap, v.Shrink = true, true
			v.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1b2942"), ui.TwinText) }
			if f.Copy != "" {
				row := ui.HBox(4, v, newDxCopy(f.Value, f.Copy))
				row.Align = ui.AlignStart
				dd = row
			} else {
				dd = v
			}
		}
		kids = append(kids, ui.VBox(2, dt, dd))
	}
	if len(kids) == 0 {
		return nil
	}
	return newDxGrid(150, 12, 8, kids...)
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
	hover  int
}

type dxStripItem struct {
	ID, Label, Icon string
	Count           string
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
		return x.Theme.SansFont(x.FzSize(11.5, 10.5), w)
	}
	return x.Theme.SansFont(x.FzSize(13, 10.5), w)
}

func (s *dxStrip) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if s.Icons {
		return ui.Size{W: avail.W, H: 6 + 19 + 2 + 18 + 6 + 2}
	}
	return ui.Size{W: avail.W, H: 7 + 19 + 8 + 2}
}

func (s *dxStrip) Layout(x *ui.Ctx, r ui.Rect) {
	s.Bounds = r
	s.rects = s.rects[:0]
	if s.Icons {
		// flex:1 1 0 inside 6 px side padding, 2 px apart.
		in := ui.Rect{X: r.X + 6, Y: r.Y + 6, W: r.W - 12, H: r.H - 6}
		n := float64(len(s.Items))
		w := (in.W - 2*(n-1)) / math.Max(n, 1)
		for i := range s.Items {
			s.rects = append(s.rects, ui.Rect{X: in.X + float64(i)*(w+2), Y: in.Y, W: w, H: in.H})
		}
		return
	}
	px := r.X
	for _, it := range s.Items {
		f := s.font(x, it.ID == s.Active)
		w := 24 + x.Measure(f, it.Label).W
		if it.Count != "" {
			w += 6 + 12 + x.Measure(x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightSemibold), it.Count).W
		}
		s.rects = append(s.rects, ui.Rect{X: px, Y: r.Y, W: math.Ceil(w), H: r.H})
		px += math.Ceil(w) + 2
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
			if col, ok := ui.TreeIconColor[it.Icon]; ok && s.Tint {
				icol = th.Themed(col, ui.TwinText)
			}
			ui.Icon(c, name, ui.Rect{X: r.X + (r.W-19)/2, Y: r.Y + 6, W: 19, H: 19}, icol)
			lab := ui.TextFits(c, f, it.Label, r.W-4)
			w := c.MeasureText(f, lab).W
			ui.TextCentered(c, f, ink, r.X+(r.W-w)/2, ui.Rect{X: r.X, Y: r.Y + 27, W: r.W, H: 18}, lab)
			continue
		}
		ui.TextCentered(c, f, ink, r.X+12, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H - 1}, it.Label)
		if it.Count != "" {
			cf := th.SansFont(x.FzSize(11, 10.5), ui.WeightSemibold)
			px := r.X + 12 + c.MeasureText(f, it.Label).W + 6
			cw := c.MeasureText(cf, it.Count).W + 12
			pill := ui.Rect{X: px, Y: r.Y + (r.H-1-17)/2, W: cw, H: 17}
			c.FillRoundRect(pill, 8.5, th.Themed(ui.Hex("#eef2f7"), ui.TwinFill))
			ui.TextCentered(c, cf, th.Themed(ui.Hex("#52647c"), ui.TwinText), pill.X+6, pill, it.Count)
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
			f.(*dxGrid).Min = 140
		}
		card := ui.VBox(8, discKids(head, f, s.Extra)...)
		card.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill),
				Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), Padding: ui.Uniform(12)}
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
