package screens

import (
	"math"

	ui "serverinventory/src/app/nativeui"
)

// The calculator's own parts (.ds-switch, #dsFields, .ds-input, #dsResult,
// .ds-action) and its two drawers.

func dsDark(x *ui.Ctx) bool { return x.Theme.Name == "dark" }

// dsBlue is the calculator's accent text (#1854bb).
func dsBlue(x *ui.Ctx) ui.Color {
	if dsDark(x) {
		return ui.Hex("#9cc2ff")
	}
	return ui.Hex("#1854bb")
}

// dsSwitch is .ds-switch: a track with equal-width buttons; each has a
// long and a short label (the short one shows when the long one won't fit).
type dsSwitch struct {
	ui.Node
	Items  [][2]string
	Active int
	H, Pad float64
	OnPick func(int)
	hover  int
	press  int
}

func newDsSwitch(items [][2]string, pick func(int)) *dsSwitch {
	s := &dsSwitch{Items: items, OnPick: pick, hover: -1, press: -1}
	s.Focusable, s.Cursor = true, ui.CursorHand
	return s
}

func (s *dsSwitch) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: s.H} }
func (s *dsSwitch) Layout(_ *ui.Ctx, r ui.Rect)              { s.Bounds = r }

func (s *dsSwitch) item(i int) ui.Rect {
	in := s.Bounds.Inset(ui.Uniform(s.Pad))
	w := in.W / float64(len(s.Items))
	return ui.Rect{X: in.X + float64(i)*w, Y: in.Y, W: w, H: in.H}
}

func (s *dsSwitch) Paint(x *ui.Ctx, c ui.Canvas) {
	track := ui.Hex("#edf2f8")
	if dsDark(x) {
		track = x.Theme.Surface3
	}
	c.FillRoundRect(s.Bounds, 11, track)
	f := x.Theme.SansFont(13, ui.WeightSemibold)
	for i, it := range s.Items {
		r := s.item(i)
		fg := x.Theme.Muted
		if i == s.Active {
			c.FillRoundRect(r, 8, x.Theme.Surface)
			c.StrokeRoundRect(r, 8, 1, x.Theme.LineToken)
			fg = dsBlue(x)
		} else if i == s.hover {
			fg = x.Theme.Ink
		}
		label := it[0]
		if c.MeasureText(f, label).W > r.W-10 && it[1] != "" {
			label = it[1]
		}
		label = ui.TextFits(c, f, label, r.W-10)
		w := c.MeasureText(f, label).W
		ui.TextCentered(c, f, fg, r.X+(r.W-w)/2, r, label)
	}
	if x.FocusVisible(s) {
		c.StrokeRoundRect(s.item(s.Active).Inset(ui.Uniform(-2)), 9, 2, x.Theme.Primary)
	}
}

func (s *dsSwitch) at(p ui.Point) int {
	for i := range s.Items {
		if s.item(i).Contains(p) {
			return i
		}
	}
	return -1
}

func (s *dsSwitch) pick(x *ui.Ctx, i int) {
	n := len(s.Items)
	i = (i + n) % n
	if i == s.Active {
		return
	}
	s.Active = i
	if s.OnPick != nil {
		s.OnPick(i)
	}
	x.Invalidate()
}

func (s *dsSwitch) Event(x *ui.Ctx, e *ui.Event) bool {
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
		if e.Button == ui.ButtonLeft {
			s.press = s.at(e.Pos)
			return s.press >= 0
		}
	case ui.MouseUp:
		p := s.press
		s.press = -1
		if p >= 0 && p == s.at(e.Pos) {
			s.pick(x, p)
			return true
		}
	case ui.KeyDown:
		// The page's arrows wrap round (dsInit).
		switch e.Key {
		case ui.KeyArrowRight:
			s.pick(x, s.Active+1)
		case ui.KeyArrowLeft:
			s.pick(x, s.Active-1)
		default:
			return false
		}
		return true
	}
	return false
}

// dsGrid is #dsFields: three columns (.83fr 1.13fr 1.04fr, 13 px apart),
// or four for a live move (1fr .9fr .84fr 1.33fr, 10 px apart).
type dsGrid struct {
	ui.Node
	live bool
}

func (g *dsGrid) shown() []ui.Widget {
	var out []ui.Widget
	for _, c := range g.Children {
		if !c.Base().Hidden {
			out = append(out, c)
		}
	}
	return out
}

func (g *dsGrid) cols() ([]float64, float64) {
	if g.live {
		return []float64{1, .9, .84, 1.33}, 10
	}
	return []float64{.83, 1.13, 1.04}, 13
}

func (g *dsGrid) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 0.0
	for _, c := range g.shown() {
		h = math.Max(h, c.Measure(x, avail).H)
	}
	return ui.Size{W: avail.W, H: h}
}

func (g *dsGrid) Layout(x *ui.Ctx, r ui.Rect) {
	g.Bounds = r
	fr, gap := g.cols()
	kids := g.shown()
	total := 0.0
	for _, f := range fr {
		total += f
	}
	free := r.W - gap*float64(len(fr)-1)
	cx := r.X
	for i, c := range kids {
		if i >= len(fr) {
			break
		}
		w := free * fr[i] / total
		h := c.Measure(x, ui.Size{W: w, H: r.H}).H
		// align-items:end.
		c.Layout(x, ui.Rect{X: cx, Y: r.Bottom() - h, W: w, H: h})
		cx += w + gap
	}
}

func (g *dsGrid) Paint(x *ui.Ctx, c ui.Canvas) {
	for _, k := range g.shown() {
		k.Paint(x, c)
	}
}

func (g *dsGrid) Event(*ui.Ctx, *ui.Event) bool { return false }

// dsInput is .ds-input: a 40 px field with its unit inside at the right.
type dsInput struct {
	ui.Node
	f    *ui.TextField
	unit string
}

func newDsInput(unit string, onChange func(string)) *dsInput {
	in := &dsInput{f: ui.NewTextField("", onChange), unit: unit}
	in.f.Height, in.f.FontSize, in.f.Trailing = 40, 15, 40
	in.Children = []ui.Widget{in.f}
	return in
}

func (i *dsInput) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: 40}
}

func (i *dsInput) Layout(x *ui.Ctx, r ui.Rect) {
	i.Bounds = r
	i.f.Layout(x, r)
}

func (i *dsInput) Paint(x *ui.Ctx, c ui.Canvas) {
	i.f.Paint(x, c)
	f := x.Theme.SansFont(12, ui.WeightMedium)
	w := c.MeasureText(f, i.unit).W
	ui.TextCentered(c, f, x.Theme.Muted, i.Bounds.Right()-11-w, i.Bounds, i.unit)
}

func (i *dsInput) Event(*ui.Ctx, *ui.Event) bool { return false }

// dsRun is a run of #dsNote's text; bold runs are its <b>.
type dsRun struct {
	text string
	bold bool
}

// dsResult is #dsResult: the label, the big number and its unit, the note,
// and Copy size at the right; or the prompt when there is no answer.
type dsResult struct {
	ui.Node
	copy      *ui.Button
	label     string
	number    string
	unit      string
	note      []dsRun
	copyValue string
	message   string
	invalid   bool
}

func (r *dsResult) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if r.message != "" {
		lines := ui.WrapText(x, x.Theme.SansFont(14, ui.WeightMedium), r.message, avail.W-40)
		return ui.Size{W: avail.W, H: math.Max(134, 34+float64(len(lines))*20)}
	}
	return ui.Size{W: avail.W, H: 134}
}

func (r *dsResult) Layout(x *ui.Ctx, b ui.Rect) {
	r.Bounds = b
	s := r.copy.Measure(x, ui.Size{W: b.W, H: 40})
	r.copy.Layout(x, ui.Rect{X: b.Right() - 21 - s.W, Y: b.Y + (b.H-40)/2, W: s.W, H: 40})
}

func (r *dsResult) Paint(x *ui.Ctx, c ui.Canvas) {
	b := r.Bounds
	fill, edge := ui.Hex("#f2f8ff"), ui.Hex("#c8ddf6")
	if dsDark(x) {
		fill, edge = ui.Hex("#15243a"), ui.Hex("#2d4c78")
	}
	c.FillRoundRect(b, 14, fill)
	c.StrokeRoundRect(b, 14, 1, edge)
	in := b.Inset(ui.Insets{Top: 17, Right: 20, Bottom: 17, Left: 21})
	if r.message != "" {
		f := x.Theme.SansFont(14, ui.WeightMedium)
		col := x.Theme.Muted
		if r.invalid {
			col = x.Theme.Bad
		}
		lines := ui.WrapText(x, f, r.message, in.W)
		y := b.Y + (b.H-float64(len(lines))*20)/2
		for _, l := range lines {
			c.Text(f, col, in.X, y, l)
			y += 20
		}
		return
	}
	ink, blue, muted := x.Theme.Ink, dsBlue(x), x.Theme.Muted
	lf := x.Theme.SansFont(14, ui.WeightSemibold)
	c.Text(lf, ink, in.X, in.Y, r.label)
	size := 42.0
	if len([]rune(r.number)) > 9 {
		size = 32
	}
	nf := x.Theme.SansFont(size, 680)
	c.Text(nf, blue, in.X, in.Y+23-(size-42)/-4, r.number)
	nw := c.MeasureText(nf, r.number).W
	uf := x.Theme.SansFont(20, ui.WeightSemibold)
	c.Text(uf, blue, in.X+nw+6, in.Y+45, r.unit)
	px := in.X
	for _, run := range r.note {
		f := x.Theme.SansFont(13, ui.WeightNormal)
		col := muted
		if run.bold {
			f.Weight, col = 700, ink
		}
		c.Text(f, col, px, in.Y+79, run.text)
		px += c.MeasureText(f, run.text).W
	}
	r.copy.Paint(x, c)
}

func (r *dsResult) Event(*ui.Ctx, *ui.Event) bool { return false }

// dsAction is .ds-action: an icon and blue words, a soft fill on hover.
type dsAction struct {
	ui.Node
	text, icon string
	click      func()
	Disabled   bool
}

func newDsAction(text, icon string, click func()) *dsAction {
	a := &dsAction{text: text, icon: icon, click: click}
	a.Focusable, a.Cursor = true, ui.CursorHand
	return a
}

func (a *dsAction) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	w := x.Measure(x.Theme.SansFont(13, ui.WeightSemibold), a.text).W
	return ui.Size{W: math.Ceil(w) + 14 + 16 + 7 + 14, H: 33}
}

func (a *dsAction) Layout(_ *ui.Ctx, r ui.Rect) { a.Bounds = r }

func (a *dsAction) Paint(x *ui.Ctx, c ui.Canvas) {
	col := dsBlue(x)
	if a.Disabled {
		col = x.Theme.Faint
	} else if x.Hovered(a) {
		soft := ui.Hex("#eff6ff")
		if dsDark(x) {
			soft = x.Theme.PrimarySoft
		}
		c.FillRoundRect(a.Bounds, 8, soft)
	}
	ui.Icon(c, a.icon, ui.Rect{X: a.Bounds.X + 7, Y: a.Bounds.Y + 8.5, W: 16, H: 16}, col)
	f := x.Theme.SansFont(13, ui.WeightSemibold)
	ui.TextCentered(c, f, col, a.Bounds.X+7+16+7, a.Bounds, a.text)
	if x.FocusVisible(a) {
		c.StrokeRoundRect(a.Bounds.Inset(ui.Uniform(-2)), 9, 2, x.Theme.Primary)
	}
}

func (a *dsAction) Event(x *ui.Ctx, e *ui.Event) bool {
	if a.Disabled {
		return false
	}
	switch e.Kind {
	case ui.MouseUp:
		if e.Button == ui.ButtonLeft && a.Bounds.Contains(e.Pos) && a.click != nil {
			a.click()
			return true
		}
	case ui.MouseDown:
		return e.Button == ui.ButtonLeft
	case ui.KeyDown:
		if (e.Key == ui.KeyEnter || e.Key == ui.KeySpace) && a.click != nil {
			a.click()
			return true
		}
	}
	return false
}

// --- Drawers (Compare platforms, How it works) ---

func (d *DiskSize) openCompare() { d.openDrawer(true) }
func (d *DiskSize) openHow()     { d.openDrawer(false) }

func (d *DiskSize) openDrawer(compare bool) {
	if d.closeDrawer != nil {
		d.closeDrawer()
		d.closeDrawer = nil
	}
	d.compareOpen = compare
	d.drawerBody = ui.VBox(0)
	d.fillDrawer()
	title := "How it works"
	if compare {
		title = "Compare platforms"
	}
	dr := ui.NewDrawer(title, d.drawerBody)
	dr.Width = 460
	closeFn := dr.Open(d.x)
	d.closeDrawer = func() {
		closeFn()
		d.drawerBody = nil
	}
	dr.OnClose = func() {
		if d.closeDrawer != nil {
			d.closeDrawer()
			d.closeDrawer = nil
		}
	}
	d.x.Invalidate()
}

// fillDrawer is dsRows or dsDetails for the open drawer.
func (d *DiskSize) fillDrawer() {
	b := d.drawerBody
	if b == nil {
		return
	}
	b.Children = nil
	d.rowCopies = nil
	ds := d.ds
	p := dsPlatform(ds.Plat)
	if p == nil {
		p = &dsPlatforms[0]
	}
	system := ds.Mode == "move" || ds.System == "1"
	if d.compareOpen {
		if d.message != "" {
			b.Children = append(b.Children, formHelp(d.message))
			return
		}
		head := ui.HBox(8, dsCell("Platform", 150, true), dsCell("Disk size", 130, true), dsCell("Windows shows", 0, true))
		head.Style = ui.Style{Padding: ui.Sym(10, 9)}
		b.Children = append(b.Children, head)
		for _, q := range dsPlatforms {
			q := q
			n := dsToType(d.win, system, q)
			if q.ID == p.ID && ds.Mode == "plat" {
				n = d.source
			}
			nTxt := dsNum(n)
			raw := formatPlain(n)
			var copyB *ui.Button
			copyB = ui.NewButton(nTxt+" "+dsUnit(q), "copy", ui.BtnGhost, func() { d.copySize(raw, copyB) })
			copyB.Small = true
			copyB.Tooltip = "Copy " + raw + " for " + q.Name
			d.rowCopies = append(d.rowCopies, copyB)
			name := dsCell(q.Name, 150, false)
			size := ui.HBox(0, copyB, ui.Spacer())
			size.FixedW = 130
			shows := dsCell(dsNum(dsWindowsShows(n, system, q))+" GiB", 0, false)
			row := ui.HBox(8, name, size, shows)
			row.Align = ui.AlignCenter
			pick := q.ID == p.ID
			row.StyleFn = func(x *ui.Ctx) ui.Style {
				st := ui.Style{Padding: ui.Sym(6, 9), Border: x.Theme.LineToken, BorderW: 1, BorderSides: ui.Sides(true, false, false, false)}
				if pick {
					st.Background = x.Theme.PrimarySoft
				}
				return st
			}
			b.Children = append(b.Children, row)
		}
		return
	}
	line := func(k, v string) {
		kl := ui.Text(k, 13, ui.WeightSemibold, ui.ToneText)
		vl := ui.Text(v, 13, ui.WeightNormal, ui.ToneMuted)
		vl.Wrap = true
		box := ui.VBox(3, kl, vl)
		box.Style = ui.Style{Padding: ui.Insets{Bottom: 12}}
		b.Children = append(b.Children, box)
	}
	if ds.Mode == "move" && d.message == "" {
		used := d.source
		line("Live migration", dsNum(used)+" GiB used + 5% copy allowance + "+dsNum(zeroNaN(dsNumber(orZero(ds.OS))))+" GiB for Windows and apps + "+dsNum(math.Max(10, used*.1))+" GiB for growth + "+dsNum(zeroNaN(dsNumber(orZero(ds.RAM))))+" GiB of memory + 2 GiB. Round up to "+dsNum(d.win)+" GiB for C:.")
	}
	line("Windows", "Windows labels each GiB as GB. One GiB is 1,073,741,824 bytes.")
	if p.ID == "scale" {
		line(p.Name, "Scale uses decimal GB. Each GB is 1,000,000,000 bytes.")
	} else {
		line(p.Name, "Each "+p.Unit+" on this platform equals one GiB in Windows.")
	}
	if system {
		line("Reserved space", "Allow "+dsNum(dsSysMiB)+" MiB for boot and recovery partitions.")
	} else {
		line("Reserved space", "Allow "+dsNum(dsDataMiB)+" MiB for the data disk’s reserved partition.")
	}
	line("Estimate", "Recommended disk sizes round up to the next whole platform unit. Your partition layout can change the space available in Windows.")
}

func zeroNaN(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return v
}

func formatPlain(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return itoa64(uint64(v))
	}
	return dsNum(v)
}

// dsCell is a .ds-table cell: fixed width, or the rest when w is 0.
func dsCell(text string, w float64, head bool) *ui.Label {
	l := ui.Text(text, 13, ui.WeightNormal, ui.ToneText)
	if head {
		l = ui.Text(text, 12, ui.WeightSemibold, ui.ToneMuted)
	}
	if w > 0 {
		l.FixedW = w
	} else {
		l.Grow = 1
	}
	return l
}
