package nativeui

import "math"

// The shared wizard parts (rule 124: every wizard uses the same step bar,
// choice cards and footer), measured from New migration at 1366x768. Sizes
// follow the page's --fz and --sp (scale.go); colors are the page's light
// ones and their dark twins (darktwin.go).

// StepState is a wizard step's state on the step bar.
type StepState int

const (
	StepTodo    StepState = iota // not reachable yet (disabled)
	StepOpen                     // reachable
	StepCurrent                  // shown now
	StepDone                     // finished
)

// WizardStep is one pill of the step bar; Sum is the short summary line
// shown under the name once the step has a choice.
type WizardStep struct {
	Name  string
	Sum   string
	State StepState
	Off   bool // it cannot be gone to now, whatever its state
}

type stepLook struct {
	pill, num ChipColors
	hover     *ChipColors
}

var stepLooks = map[StepState]stepLook{
	StepTodo:    {ChipColors{Hex("#8494a8"), Hex("#f6f8fb"), Hex("#d6dce5")}, ChipColors{Hex("#8494a8"), Hex("#e8edf4"), Transparent}, nil},
	StepOpen:    {ChipColors{Hex("#344054"), Hex("#f8f9fb"), Hex("#d6dce5")}, ChipColors{Hex("#344054"), Hex("#e8edf4"), Transparent}, &ChipColors{Hex("#101828"), Hex("#ffffff"), Hex("#b9cdf2")}},
	StepCurrent: {ChipColors{Hex("#1d4ed8"), Hex("#eff6ff"), Hex("#2563eb")}, ChipColors{Hex("#ffffff"), Hex("#2563eb"), Transparent}, nil},
	StepDone:    {ChipColors{Hex("#1d6b43"), Hex("#e9f6ee"), Hex("#a7d8b8")}, ChipColors{Hex("#ffffff"), Hex("#1d8a52"), Transparent}, nil},
}

// Stepper is the wizard's step bar (.wz-stepper): numbered pills that wrap.
type Stepper struct {
	Node
	Steps []*WizardStep
	// OnPick goes to a reachable step.
	OnPick func(i int)

	rects []Rect
	hover int
	press int
}

// NewStepper makes a step bar for the named steps, the first current.
func NewStepper(names ...string) *Stepper {
	s := &Stepper{hover: -1, press: -1}
	for i, n := range names {
		st := StepTodo
		if i == 0 {
			st = StepCurrent
		}
		s.Steps = append(s.Steps, &WizardStep{Name: n, State: st})
	}
	s.Focusable = true
	return s
}

// Go makes step i current: earlier steps done, later ones reachable only
// if they were reached before.
func (s *Stepper) Go(i int) {
	for j, st := range s.Steps {
		switch {
		case j < i:
			st.State = StepDone
		case j == i:
			st.State = StepCurrent
		case st.State == StepCurrent || st.State == StepDone:
			st.State = StepOpen
		}
	}
}

func (s *Stepper) fonts(x *Ctx) (name, sum, num Font) {
	name = Font{Family: "Segoe UI", Size: x.FzSize(12.5, 10.5), Weight: WeightSemibold}
	sum = Font{Family: "Segoe UI", Size: x.FzSize(11, 10.5), Weight: 500}
	num = Font{Family: "Segoe UI", Size: x.FzSize(11, 10.5), Weight: WeightSemibold}
	return
}

func (s *Stepper) pillW(x *Ctx, st *WizardStep) float64 {
	sp := x.Sp()
	name, sum, _ := s.fonts(x)
	w := x.Measure(name, st.Name).W
	if st.Sum != "" {
		w = math.Max(w, math.Min(220, x.Measure(sum, st.Sum).W))
	}
	return 1 + 7*sp + 20 + 7*sp + w + 12*sp + 1
}

func (s *Stepper) place(x *Ctx, width float64) float64 {
	gap := 6 * x.Sp()
	h := 40 * x.Fz()
	s.rects = s.rects[:0]
	px, py := s.Bounds.X, s.Bounds.Y
	for _, st := range s.Steps {
		w := s.pillW(x, st)
		if px > s.Bounds.X && px+w > s.Bounds.X+width {
			px, py = s.Bounds.X, py+h+gap
		}
		s.rects = append(s.rects, Rect{px, py, w, h})
		px += w + gap
	}
	return py + h - s.Bounds.Y
}

func (s *Stepper) Measure(x *Ctx, avail Size) Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 100000
	}
	save := s.Bounds
	s.Bounds = Rect{0, 0, w, 0}
	h := s.place(x, w)
	s.Bounds = save
	return Size{w, h}
}

func (s *Stepper) Layout(x *Ctx, r Rect) {
	s.Bounds = r
	s.place(x, r.W)
}

func (s *Stepper) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	sp := x.Sp()
	name, sum, num := s.fonts(x)
	for i, st := range s.Steps {
		if i >= len(s.rects) {
			break
		}
		r := s.rects[i]
		look := stepLooks[st.State]
		pill := look.pill
		if i == s.hover && look.hover != nil {
			pill = *look.hover
		}
		pill = pill.Themed(t)
		numC := look.num.Themed(t)
		c.FillRoundRect(r, r.H/2, pill.Fill)
		c.StrokeRoundRect(r, r.H/2, 1, pill.Border)
		n := Rect{r.X + 1 + 7*sp, r.Y + (r.H-20)/2, 20, 20}
		c.FillRoundRect(n, 10, numC.Fill)
		label := itoa(i + 1)
		c.Text(num, numC.Ink, n.X+(20-c.MeasureText(num, label).W)/2, n.Y+(20-c.MeasureText(num, label).H)/2, label)
		tx := n.Right() + 7*sp
		if st.Sum == "" {
			TextCentered(c, name, pill.Ink, tx, r, st.Name)
			continue
		}
		// Name and summary at line-height 1.15, centered together.
		lh1, lh2 := name.Size*1.15, sum.Size*1.15
		y := r.Y + (r.H-lh1-lh2)/2
		c.Text(name, pill.Ink, tx, y+(lh1-c.MeasureText(name, "Ag").H)/2, st.Name)
		sc := t.Themed(Hex("#1d6b43"), TwinText)
		c.Text(sum, sc, tx, y+lh1+(lh2-c.MeasureText(sum, "Ag").H)/2, TextFits(c, sum, st.Sum, 220))
	}

}

// TipAt is a step's title: its whole summary, which the pill may cut.
func (s *Stepper) TipAt(p Point) string {
	i := s.at(p)
	if i < 0 || s.Steps[i].Sum == "" {
		return ""
	}
	return s.Steps[i].Name + ": " + s.Steps[i].Sum + ". Go back to change it."
}

func (s *Stepper) at(p Point) int {
	for i, r := range s.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

func (s *Stepper) reachable(i int) bool {
	return s.OnPick != nil && i >= 0 && i < len(s.Steps) && !s.Steps[i].Off && s.Steps[i].State != StepTodo && s.Steps[i].State != StepCurrent
}

func (s *Stepper) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		h := s.at(e.Pos)
		if !s.reachable(h) {
			h = -1
		}
		if h != s.hover {
			s.hover = h
			x.Invalidate()
		}
		if h >= 0 {
			s.Cursor = CursorHand
		} else {
			s.Cursor = CursorArrow
		}
	case MouseLeave:
		s.hover = -1
		x.Invalidate()
	case MouseDown:
		s.press = s.at(e.Pos)
		return true
	case MouseUp:
		p := s.press
		s.press = -1
		if p >= 0 && p == s.at(e.Pos) && s.reachable(p) && s.OnPick != nil {
			s.OnPick(p)
			return true
		}
	}
	return false
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

// Choice is one choice card (.gd-choice): a bold title and a short line.
type Choice struct {
	Title    string
	Desc     string
	Disabled bool
	// Faded shows a radio card at 0.6 (.cv-format.unavailable,
	// .vm-scenario.off); it can still be clicked unless Disabled.
	Faded   bool
	Tooltip string
	// For is a muted line under the description (.sr-choice-for) and
	// Needs an amber one (.sr-needs), both 11.5 px.
	For, Needs string
}

// ChoiceGrid is a group of choice cards (.gd-choices): a grid of
// repeat(auto-fit, minmax(190px, 1fr)), so a few cards share the row and
// more wrap. One card is picked at a time; nothing is picked at first.
type ChoiceGrid struct {
	Node
	Choices  []*Choice
	Selected int
	OnPick   func(i int)
	// Multi lets several cards be picked (Write reports' reports and
	// formats): a click toggles the card in Picked.
	Multi  bool
	Picked map[int]bool
	// Radio draws a radio button before each title (.cv-format); Pair is
	// the two cards of .vm-role-pick, a little tighter. MinW is the least
	// width of a card (190).
	Radio, Pair bool
	// Role is the two role cards of Add a server (.rp-role-opt): smaller
	// type and colors of their own in both looks.
	Role bool
	// DescInk is the descriptions' color where it isn't the usual one.
	DescInk Color
	// DescVar says DescInk is a variable of the page, whose dark twin is the
	// one of a fill.
	DescVar bool
	// Soft is a picked radio card with a thin line and a blue fill, its
	// title 14 px (.vm-scenario); Cols fixes the number of columns, one
	// where the grid is narrow.
	Soft bool
	Cols int
	MinW float64
	// Bar is the room a scroll bar beside the cards takes in the page: a
	// card that would not fit next to it goes to the next row.
	Bar float64
	// LowTitles leaves only the titles, in tighter cards, in a window up to
	// 720 px high (.cv-format).
	LowTitles bool

	rects []Rect
	hover int
	press int
}

// NewChoiceGrid makes a grid with nothing picked.
func NewChoiceGrid(choices ...*Choice) *ChoiceGrid {
	g := &ChoiceGrid{Choices: choices, Selected: -1, hover: -1, press: -1}
	g.Focusable = true
	return g
}

func (g *ChoiceGrid) fonts(x *Ctx) (title, desc Font) {
	if g.Role {
		return Font{Family: "Segoe UI", Size: x.FzSize(12.5, 11.5), Weight: 650},
			Font{Family: "Segoe UI", Size: x.FzSize(11.5, 10.5), Weight: WeightNormal}
	}
	size := 13.0
	if g.Soft {
		size = 14
	}
	return Font{Family: "Segoe UI", Size: size * x.Fz(), Weight: 700},
		Font{Family: "Segoe UI", Size: x.FzSize(12, 10.5), Weight: WeightNormal}
}

// low reports whether the cards show only their titles now.
func (g *ChoiceGrid) low(x *Ctx) bool { return g.LowTitles && x.ViewH() <= 720 }

// gap is the room between two cards.
func (g *ChoiceGrid) gap(x *Ctx) float64 {
	if g.low(x) {
		return 6
	}
	return 8 * x.Sp()
}

func (g *ChoiceGrid) cols(x *Ctx, w float64) int {
	if g.Cols > 0 {
		if ww := x.WindowSize().W; ww > 0 && ww <= 900 {
			return 1
		}
		return g.Cols
	}
	gap := g.gap(x)
	least := 190.0
	if g.MinW > 0 && !g.low(x) {
		least = g.MinW
	}
	n := int(math.Floor((w - g.Bar + gap) / (least + gap)))
	if n < 1 {
		n = 1
	}
	if n > len(g.Choices) && !g.Radio {
		n = len(g.Choices)
	}
	return n
}

// pad is a card's padding inside its border: its sides, its top and
// bottom, the room its radio button takes and the gap under the title.
func (g *ChoiceGrid) pad(x *Ctx) (side, top, radio, under float64) {
	sp := x.Sp()
	switch {
	case g.Soft:
		return 8 * sp, 8 * sp, 13 + 3 + 8*sp, 2
	case g.low(x):
		return 8, 5, 13 + 3 + 9*sp, 2
	case g.Radio:
		return 10 * sp, 8 * sp, 13 + 3 + 9*sp, 2
	case g.Pair:
		return 12 * sp, 7 * sp, 0, 1
	case g.Role:
		return 12 * sp, 9 * sp, 0, 2
	}
	return 11 * sp, 9 * sp, 0, 3 * sp
}

func (g *ChoiceGrid) cardH(x *Ctx, ch *Choice, w float64) float64 {
	sp := x.Sp()
	title, desc := g.fonts(x)
	side, top, radio, under := g.pad(x)
	inner := w - 2 - 2*side - radio
	h := 2 + 2*top + float64(len(titleLines(x, title, ch.Title, inner)))*title.Size*1.45
	if ch.Desc != "" && !g.low(x) {
		lines := len(wrapText(x, desc, ch.Desc, inner))
		h += under + float64(lines)*desc.Size*1.35
	}
	small := g.smallFont(x)
	for k, s := range []string{ch.For, ch.Needs} {
		if s != "" {
			h += 3*sp + float64(len(wrapText(x, noteFont(small, ch, k), s, inner)))*small.Size*1.35
		}
	}
	return h
}

// titleLines is a card's title, wrapped; an empty one still takes a line.
func titleLines(x *Ctx, f Font, s string, w float64) []string {
	if lines := wrapText(x, f, s, w); len(lines) > 0 {
		return lines
	}
	return []string{s}
}

// noteFont is small for a card's k-th note; the reason a card can't be picked
// is semibold (.nw-choice-why).
func noteFont(small Font, ch *Choice, k int) Font {
	if k == 1 && ch.Disabled {
		small.Weight = WeightSemibold
	}
	return small
}

func (g *ChoiceGrid) smallFont(x *Ctx) Font {
	return Font{Family: "Segoe UI", Size: x.FzSize(11.5, 10.5), Weight: WeightNormal}
}

// IsPicked reports whether card i is picked.
func (g *ChoiceGrid) IsPicked(i int) bool {
	if g.Multi {
		return g.Picked[i]
	}
	return i == g.Selected
}

func (g *ChoiceGrid) place(x *Ctx, r Rect) float64 {
	g.rects = g.rects[:0]
	if len(g.Choices) == 0 {
		return 0
	}
	gap := g.gap(x)
	n := g.cols(x, r.W)
	cw := (r.W - float64(n-1)*gap) / float64(n)
	y := r.Y
	for row := 0; row*n < len(g.Choices); row++ {
		h := 0.0
		for i := row * n; i < len(g.Choices) && i < (row+1)*n; i++ {
			h = math.Max(h, g.cardH(x, g.Choices[i], cw))
		}
		for i := row * n; i < len(g.Choices) && i < (row+1)*n; i++ {
			col := i - row*n
			g.rects = append(g.rects, Rect{r.X + float64(col)*(cw+gap), y, cw, h})
		}
		y += h + gap
	}
	return y - gap - r.Y
}

func (g *ChoiceGrid) Measure(x *Ctx, avail Size) Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 1200
	}
	h := g.place(x, Rect{0, 0, w, 0})
	return Size{w, h}
}

func (g *ChoiceGrid) Layout(x *Ctx, r Rect) {
	g.Bounds = r
	g.place(x, r)
}

var (
	choiceLook     = ChipColors{Hex("#243249"), Hex("#ffffff"), Hex("#cfd8e4")}
	choiceHover    = ChipColors{Hex("#243249"), Hex("#ffffff"), Hex("#9db8e6")}
	choicePicked   = ChipColors{Hex("#1f4f9d"), Hex("#eef4ff"), Hex("#2563eb")}
	choiceTitleInk = Hex("#1f2a3a")
	choiceDescInk  = Hex("#52647c")
)

func (g *ChoiceGrid) Paint(x *Ctx, c Canvas) {
	title, desc := g.fonts(x)
	for i, ch := range g.Choices {
		if i >= len(g.rects) {
			break
		}
		r := g.rects[i]
		if g.Radio {
			// Only the radio button of a disabled card goes gray.
			if ch.Faded {
				WithOpacity(c, 0.6, func() { g.paintCard(x, c, i, ch, r, title, desc) })
			} else {
				g.paintCard(x, c, i, ch, r, title, desc)
			}
			continue
		}
		if ch.Disabled {
			// .nw-choice:disabled: the whole card at 0.7 on a gray fill.
			WithOpacity(c, 0.7, func() { g.paintCard(x, c, i, ch, r, title, desc) })
			continue
		}
		g.paintCard(x, c, i, ch, r, title, desc)
	}
}

func (g *ChoiceGrid) paintCard(x *Ctx, c Canvas, i int, ch *Choice, r Rect, title, desc Font) {
	t := x.Theme
	sp := x.Sp()
	{
		look := choiceLook
		titleInk := choiceTitleInk
		switch {
		case g.IsPicked(i):
			look, titleInk = choicePicked, choicePicked.Ink
		case i == g.hover && !ch.Disabled:
			look = choiceHover
		}
		if g.Radio {
			// .cv-format and .vm-scenario
			if g.IsPicked(i) && !g.Soft {
				look.Fill = Hex("#f7faff")
			} else if !g.IsPicked(i) {
				look.Border = Hex("#dbe3ed")
			}
		}
		if ch.Disabled && !g.Radio {
			look.Fill = Hex("#f6f8fb")
		}
		col := look.Themed(t)
		if g.Role {
			col = roleLook(t, g.IsPicked(i), i == g.hover)
		}
		c.FillRoundRect(r, 9, col.Fill)
		w := 1.0
		if g.IsPicked(i) && !g.Soft {
			w = 2 // border plus the 1 px inset ring
		}
		c.StrokeRoundRect(r, 9, w, col.Border)
		side, top, radio, under := g.pad(x)
		in := r.Inset(Insets{Top: 1 + top, Right: 1 + side, Bottom: 1 + top, Left: 1 + side + radio})
		if g.Radio {
			dot := Rect{r.X + 4 + side, r.Y + 1 + top + 2, 13, 13}
			PaintRadio(x, c, dot, g.IsPicked(i), ch.Disabled)
			titleInk = Hex("#1b2942")
		}
		ti, di := t.Themed(titleInk, TwinText), t.Themed(choiceDescInk, TwinText)
		if g.DescInk.A > 0 {
			di = t.Themed(g.DescInk, TwinText)
			if g.DescVar {
				di = t.Themed(g.DescInk, TwinFill)
			}
		}
		if g.Pair {
			ti = t.Themed(Hex("#1b2942"), TwinText) // the same when picked
		}
		if g.Role {
			ti, di = col.Ink, roleDescInk(t, g.IsPicked(i))
		}
		lh := title.Size * 1.45
		y := in.Y
		for _, line := range titleLines(x, title, ch.Title, in.W) {
			c.Text(title, ti, in.X, y+(lh-c.MeasureText(title, "Ag").H)/2, TextFits(c, title, line, in.W))
			y += lh
		}
		y += under
		dl := desc.Size * 1.35
		about := ch.Desc
		if g.low(x) {
			about = ""
		}
		for _, line := range wrapText(x, desc, about, in.W) {
			c.Text(desc, di, in.X, y+(dl-c.MeasureText(desc, "Ag").H)/2, line)
			y += dl
		}
		small := g.smallFont(x)
		sl := small.Size * 1.35
		for k, s := range []string{ch.For, ch.Needs} {
			if s == "" {
				continue
			}
			ink := t.Themed(choiceDescInk, TwinText)
			if k == 1 {
				ink = t.Themed(Hex("#7a5410"), TwinText)
				if ch.Disabled {
					ink = t.Themed(Hex("#8a5610"), TwinText)
				}
			}
			f := noteFont(small, ch, k)
			y += 3 * sp
			for _, line := range wrapText(x, f, s, in.W) {
				c.Text(f, ink, in.X, y+(sl-c.MeasureText(small, "Ag").H)/2, line)
				y += sl
			}
		}
		if g.radios() && i == g.keyed() && x.FocusVisible(g) {
			focusRing(c, x, r, 9)
		}
	}
}

// roleLook is a role card's colors (.rp-role-opt).
func roleLook(t Theme, picked, hover bool) ChipColors {
	ink, fill, line := "#1b2942", "#f8f9fb", "#d5dde8"
	switch {
	case picked:
		ink, fill, line = "#1e4273", "#eff6ff", "#2b78c5"
	case hover:
		fill, line = "#eef3fb", "#b7cbef"
	}
	return ChipColors{Hex(ink), Hex(fill), Hex(line)}.Themed(t)
}

func roleDescInk(t Theme, picked bool) Color {
	if picked {
		return t.Themed(Hex("#2b528a"), TwinText)
	}
	return t.Themed(Hex("#52647c"), TwinText)
}

// radios is a grid of radio buttons: one Tab stop, its arrow keys pick. The
// cards of any other are buttons or tick boxes of their own, as the page's
// are: Tab goes through them, and only Enter or Space presses one.
func (g *ChoiceGrid) radios() bool { return g.Radio && !g.Multi }

// keyed is the radio card the keyboard is on: the picked one, else the first.
func (g *ChoiceGrid) keyed() int { return int(math.Max(0, float64(g.Selected))) }

// KeyParts are the cards that can be pressed.
func (g *ChoiceGrid) KeyParts() []Rect {
	var out []Rect
	for i, r := range g.rects {
		if i < len(g.Choices) && !g.Choices[i].Disabled {
			out = append(out, r)
		}
	}
	return out
}

// PartName is the title of the part-th card that can be pressed.
func (g *ChoiceGrid) PartName(part int) string {
	for _, ch := range g.Choices {
		if ch.Disabled {
			continue
		}
		if part == 0 {
			return ch.Title
		}
		part--
	}
	return ""
}

func (g *ChoiceGrid) at(p Point) int {
	for i, r := range g.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

// Pick selects card i (as a click does) and reports it.
func (g *ChoiceGrid) Pick(i int) {
	if i < 0 || i >= len(g.Choices) || g.Choices[i].Disabled {
		return
	}
	g.Selected = i
	if g.Multi {
		if g.Picked == nil {
			g.Picked = map[int]bool{}
		}
		g.Picked[i] = !g.Picked[i]
	}
	if g.OnPick != nil {
		g.OnPick(i)
	}
}

func (g *ChoiceGrid) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		h := g.at(e.Pos)
		if h != g.hover {
			g.hover = h
			x.Invalidate()
		}
		g.Tooltip = ""
		if h >= 0 {
			g.Tooltip = g.Choices[h].Tooltip
		}
		if h >= 0 && !g.Choices[h].Disabled {
			g.Cursor = CursorHand
		} else {
			g.Cursor = CursorArrow
		}
	case MouseLeave:
		g.hover = -1
		x.Invalidate()
	case MouseDown:
		g.press = g.at(e.Pos)
		return true
	case MouseUp:
		p := g.press
		g.press = -1
		if p >= 0 && p == g.at(e.Pos) {
			g.Pick(p)
			x.Invalidate()
			return true
		}
	case KeyDown:
		n := len(g.Choices)
		if n == 0 || !g.radios() {
			return false
		}
		cur, d := g.keyed(), 0
		switch e.Key {
		case KeySpace:
		case KeyArrowRight, KeyArrowDown:
			d = 1
		case KeyArrowLeft, KeyArrowUp:
			d = n - 1
		default:
			return false
		}
		// An arrow goes past cards that can't be picked.
		for k := 0; k < n && (k == 0 || g.Choices[cur].Disabled); k++ {
			cur = (cur + d) % n
		}
		g.Pick(cur)
		x.Invalidate()
		return true
	}
	return false
}

// PrimaryButton is the page's .primary-button at its usual size: 28 px,
// 0 11 px padding, 600 12 px, primary fill (surface-3 with ink-2 text when
// it can't be pressed yet).
func PrimaryButton(text string, onClick func()) *Button {
	b := NewButton(text, "", BtnPrimary, onClick)
	b.Small, b.Height, b.ExactHeight, b.PadX, b.FontSize, b.Weight, b.PageLook = true, 28, true, 11, 12, WeightSemibold, true
	return b
}

// WizardFooter is the wizard's bottom bar (.wz-nav): a top line, the
// reason the next step can't start yet at the left, and the buttons at the
// right. It never scrolls away.
type WizardFooter struct {
	Box
	Why *Label
}

// NewWizardFooter makes the footer with its buttons.
func NewWizardFooter(buttons ...Widget) *WizardFooter {
	f := &WizardFooter{}
	f.Why = &Label{Size: 10.5}
	f.Why.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(Hex("#596b80"), TwinText) }
	f.Why.Grow, f.Why.Shrink, f.Why.Wrap = 1, true, true
	f.Axis, f.Align, f.Gap = AxisRow, AlignCenter, 8.4
	f.Children = append([]Widget{f.Why}, buttons...)
	f.Style.Padding = Insets{Top: 7}
	return f
}

// Say is wzWhy: the footer's reason, red and heavier for an error.
func (f *WizardFooter) Say(text string, bad bool) {
	ink, w := "#596b80", WeightNormal
	if bad {
		ink, w = "#a33b3b", WeightSemibold
	}
	f.Why.Text, f.Why.Weight = text, w
	f.Why.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(Hex(ink), TwinText) }
}

func (f *WizardFooter) Measure(x *Ctx, avail Size) Size {
	f.Gap = 12 * x.Sp()
	f.Style.Padding.Top = 10 * x.Sp()
	f.Why.Size = x.FzSize(12.5, 10.5)
	s := f.Box.Measure(x, avail)
	s.H += 1
	return s
}

func (f *WizardFooter) Layout(x *Ctx, r Rect) {
	f.Box.Layout(x, Rect{r.X, r.Y + 1, r.W, r.H - 1})
	f.Bounds = r
}

func (f *WizardFooter) Paint(x *Ctx, c Canvas) {
	c.FillRect(f.Bounds, x.Theme.Themed(Hex("#ffffff"), TwinFill))
	c.FillRect(Rect{f.Bounds.X, f.Bounds.Y, f.Bounds.W, 1}, x.Theme.Themed(Hex("#e4e8ef"), TwinFill))
	PaintChildren(x, c, &f.Node)
}

// KeyParts are the steps that can be opened.
func (s *Stepper) KeyParts() []Rect {
	var out []Rect
	for i, r := range s.rects {
		if s.reachable(i) && s.OnPick != nil {
			out = append(out, r)
		}
	}
	return out
}
