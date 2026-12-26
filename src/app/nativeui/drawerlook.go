package nativeui

import (
	"math"
	"strconv"
)

// DrawerLook is the look of one of the page's larger windows (Verification,
// Extend Windows drive, Native replication, Application recovery tests),
// which keep their own type sizes and spacing in place of .act-dialog's.
type DrawerLook struct {
	// Mark is the 24-unit icon in the colored square before the title.
	Mark string
	// Title is the title's size, scaled with the window down to TitleMin.
	Title, TitleMin float64
	// SubSize is the size of the line under the title.
	SubSize float64
	// PadX is clamp(min, vw%, max) at the left and right.
	PadX [3]float64
	// HeadTop, HeadBottom, BodyTop, BodyBottom and FootY are the paddings
	// above and below each part.
	HeadTop, HeadBottom, BodyTop, BodyBottom, FootY float64
	// NoLine leaves out the line under the head.
	NoLine bool
	// NoFootLine leaves out the line over the footer.
	NoFootLine bool
	// FootFill is the footer's own fill, when it has one.
	FootFill string
	// Plain is a window without a mark whose title keeps its spacing.
	Plain bool
	// Steps are shown in the head before Close.
	Steps *HeadSteps
}

// SetLook gives a center window l, with its buttons at the right of a
// footer under a line.
func (d *Drawer) SetLook(l DrawerLook) *Drawer {
	d.look = &l
	d.dynHead = true
	if l.Plain {
		d.head.Children = []Widget{d.text}
	} else {
		d.title.Spacing = -0.02 * l.Title * 0.82
		d.head.Children = []Widget{&headMark{path: l.Mark}, d.text}
	}
	if l.Steps != nil {
		d.head.Children = append(d.head.Children, l.Steps)
	}
	d.head.Children = append(d.head.Children, d.close)
	d.head.Gap, d.head.Align = 11, AlignCenter
	return d
}

// SetFootRows puts the message on its own line over the footer's buttons,
// with lead at the left of them (.grow-footer).
func (d *Drawer) SetFootRows(message, lead Widget) {
	row := HBox(10, lead, Spacer(), d.buttons)
	row.Align = AlignCenter
	col := VBox(8, message, row)
	col.Grow = 1
	d.foot.Children = []Widget{col}
}

// lookStyle applies the look's sizes for the window the drawer is in.
func (d *Drawer) lookStyle() {
	l := d.look
	win := 1366.0
	if d.ui != nil && d.ui.size.W > 0 {
		win = d.ui.size.W
	}
	px := clamp(win*l.PadX[1]/100, l.PadX[0], l.PadX[2])
	d.title.Size, d.title.FzMin, d.title.Weight = l.Title, l.TitleMin, WeightBold
	d.sub.Size, d.sub.FzMin = l.SubSize, 0
	d.title.LineHeight, d.sub.LineHeight = 1.25, 1.4
	d.head.Style.Padding = Insets{Top: l.HeadTop, Right: px, Bottom: l.HeadBottom, Left: px}
	d.body.Style.Padding = Insets{Top: l.BodyTop, Right: px, Bottom: l.BodyBottom, Left: px}
	d.foot.Style.Padding = Insets{Top: l.FootY, Right: px, Bottom: l.FootY, Left: px}
}

// headMark is .nrp-mark and .grow-mark: an icon in a soft blue square.
type headMark struct {
	Node
	path string
}

func (m *headMark) Measure(*Ctx, Size) Size { return Size{36, 36} }
func (m *headMark) Layout(_ *Ctx, r Rect)   { m.Bounds = r }
func (m *headMark) Event(*Ctx, *Event) bool { return false }

func (m *headMark) Paint(x *Ctx, c Canvas) {
	r := m.Bounds
	c.FillRoundRect(r, 11, x.Theme.Themed(Hex("#eff6ff"), TwinFill))
	DrawIcon24(c, m.path, Rect{r.X + 7, r.Y + 7, 22, 22}, x.Theme.Themed(Hex("#2563eb"), TwinText), 1.8)
}

// DrawIcon24 strokes an icon of the page's windows, whose drawings use a
// 24-unit box where the icon table's use 16.
func DrawIcon24(c Canvas, path string, r Rect, col Color, stroke float64) {
	k := IconViewBox / 24
	// DrawIcon scales a 16-unit box into the rectangle it is given.
	DrawIcon(c, path, Rect{r.X, r.Y, r.W * k, r.H * k}, col, stroke)
}

// HeadSteps are a window's steps in its head: numbered circles with a line
// between them (#growFlow, #nrpSteps).
type HeadSteps struct {
	Node
	Names []string
	// At is the current step; the ones before it are done.
	At int
	// Dot is the circle's diameter, Size the words' size and Line the
	// length of the line between two steps (0 leaves it out).
	Dot, Size, Line float64
}

// NewHeadSteps makes the steps, the first current.
func NewHeadSteps(names ...string) *HeadSteps {
	return &HeadSteps{Names: names, Dot: 22, Size: 12, Line: 16}
}

// Go makes step i the current one.
func (s *HeadSteps) Go(i int) { s.At = i }

func (s *HeadSteps) font(x *Ctx, i int) Font {
	w := WeightNormal
	if i == s.At {
		w = WeightSemibold
	}
	return x.Theme.SansFont(s.Size, w)
}

func (s *HeadSteps) stepW(x *Ctx, i int) float64 {
	w := s.Dot + 6 + x.Measure(s.font(x, i), s.Names[i]).W
	if i < len(s.Names)-1 && s.Line > 0 {
		w += 9 + s.Line
	}
	return w
}

func (s *HeadSteps) Measure(x *Ctx, _ Size) Size {
	w := 24.0
	for i := range s.Names {
		w += s.stepW(x, i)
	}
	return Size{math.Ceil(w + 9*float64(len(s.Names)-1)), s.Dot}
}

func (s *HeadSteps) Layout(_ *Ctx, r Rect)   { s.Bounds = r }
func (s *HeadSteps) Event(*Ctx, *Event) bool { return false }

func (s *HeadSteps) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	px := s.Bounds.X + 12
	y := s.Bounds.Y + (s.Bounds.H-s.Dot)/2
	line := t.Themed(Hex("#dbe3ed"), TwinFill)
	for i, n := range s.Names {
		dot := Rect{px, y, s.Dot, s.Dot}
		num, ink, word := strconv.Itoa(i+1), t.Themed(Hex("#596b80"), TwinText), t.Themed(Hex("#596b80"), TwinText)
		switch {
		case i == s.At:
			c.FillRoundRect(dot, s.Dot/2, Hex("#2563eb"))
			ink, word = Hex("#ffffff"), t.Themed(Hex("#1854ba"), TwinText)
		case i < s.At:
			c.FillRoundRect(dot, s.Dot/2, t.Themed(Hex("#dff7ee"), TwinFill))
			num, ink = "✓", t.Themed(Hex("#087561"), TwinText)
		default:
			c.FillRoundRect(dot, s.Dot/2, t.Themed(Hex("#f4f8fd"), TwinFill))
			c.StrokeRoundRect(dot, s.Dot/2, 1, line)
		}
		nf := x.Theme.SansFont(12, WeightSemibold)
		nw := c.MeasureText(nf, num).W
		TextCentered(c, nf, ink, dot.X+(dot.W-nw)/2, dot, num)
		TextCentered(c, s.font(x, i), word, dot.Right()+6, dot, n)
		w := s.stepW(x, i)
		if i < len(s.Names)-1 && s.Line > 0 {
			c.FillRect(Rect{px + w - s.Line, dot.Y + math.Floor(s.Dot/2), s.Line, 1}, line)
		}
		px += w + 9
	}
}
