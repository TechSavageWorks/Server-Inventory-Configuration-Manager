package nativeui

import (
	"math"
	"strings"
)

// The pinned details pane (.dp-pane, as #tabServers #asPane draws it at
// 1366x768): an 8 px resize grip, a 36 px head with the item's name, a
// short description, its chips and tools, then the scrolling body on the
// left and the 220 px Tasks column on the right. The pane sits under its
// list and never covers it; the grip changes its height.
const (
	PaneGripH  = 8
	PaneHeadH  = 36
	PaneTasksW = 220
	paneMinH   = 120
)

// DetailsPane is the pinned pane for a list's selected item.
type DetailsPane struct {
	Node
	// Height is the pane's height, changed by dragging the grip.
	Height float64
	// OnHeight reports a finished grip drag, so the height is remembered.
	OnHeight func(h float64)

	title, meta *Label
	badges      *Box
	tools       *Box
	head        *Box
	strip       Widget
	content     *Box
	scroll      *Scroll
	Tasks       *TaskList

	drag      bool
	dragY     float64
	dragH     float64
	gripHover bool
}

// NewDetailsPane makes the pane around body. tasks may be nil (no column).
func NewDetailsPane(body Widget, tasks *TaskList) *DetailsPane {
	p := &DetailsPane{Height: 283, Tasks: tasks}
	// On a short window the pane gives way after the list (box.go), so
	// the lines under it stay whole.
	p.Shrink = true
	p.title = &Label{Text: "", Size: 15, Weight: WeightHeavy, Mono: true}
	p.title.ColorFn = func(x *Ctx) Color { return x.Theme.Ink }
	p.meta = &Label{Size: 13}
	p.meta.ColorFn = func(x *Ctx) Color { return x.Theme.Ink2 }
	p.badges = HBox(8)
	p.tools = HBox(8)
	p.head = HBox(10, p.title, p.meta, p.badges, Spacer(), p.tools)
	p.head.Style.Padding = Insets{Top: 6, Right: 12, Bottom: 8, Left: 12}
	padded := VBox(0, body)
	padded.Style.Padding = Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}
	p.content = VBox(0, padded)
	p.scroll = NewScroll(p.content)
	p.Children = []Widget{p.head, p.scroll}
	if tasks != nil {
		p.Children = append(p.Children, tasks)
	}
	p.Focusable = false
	return p
}

// SetHead sets the name, the short description beside it and its chips.
func (p *DetailsPane) SetHead(title, meta string, chips ...Widget) {
	p.title.Text, p.meta.Text = title, meta
	p.meta.Hidden = meta == ""
	p.badges.Children = chips
}

// SansTitle shows the title in the page's sans .dp-title style
// (Replicate servers' pane: 650 weight, about 11 px CSS, so 12 here).
func (p *DetailsPane) SansTitle() {
	p.title.Mono, p.title.Size, p.title.Weight = false, 12.5, WeightSemibold
}

// SetTools sets the head's right-hand controls.
func (p *DetailsPane) SetTools(tools ...Widget) { p.tools.Children = tools }

// SetStrip puts a full-width strip (the stage path) at the top of the body;
// it scrolls with the body, as the page's negative-margin strip does.
func (p *DetailsPane) SetStrip(w Widget) {
	p.strip = w
	kids := p.content.Children[len(p.content.Children)-1:]
	if w != nil {
		kids = append([]Widget{w}, kids...)
	}
	p.content.Children = kids
}

func (p *DetailsPane) Measure(_ *Ctx, avail Size) Size {
	w := avail.W
	if math.IsInf(w, 1) {
		w = 800
	}
	return Size{w, p.Height}
}

// ShrinkFloor is how far a short window may squeeze the pane: its head and
// the first task or two lines stay visible (least: the head alone).
func (p *DetailsPane) ShrinkFloor(least bool) float64 {
	h := 2.0 + PaneGripH + PaneHeadH
	if !least {
		h += 84
	}
	return h
}

func (p *DetailsPane) inner() Rect { return p.Bounds.Inset(Uniform(1)) }

func (p *DetailsPane) grip() Rect {
	in := p.inner()
	return Rect{in.X, in.Y, in.W, PaneGripH}
}

func (p *DetailsPane) Layout(x *Ctx, r Rect) {
	p.Bounds = r
	in := p.inner()
	p.head.Layout(x, Rect{in.X, in.Y + PaneGripH, in.W, PaneHeadH - 1})
	wrap := Rect{in.X, in.Y + PaneGripH + PaneHeadH, in.W, math.Max(0, in.H-PaneGripH-PaneHeadH)}
	main := wrap
	if p.Tasks != nil && !p.Tasks.Hidden {
		main.W -= PaneTasksW
		p.Tasks.Layout(x, Rect{main.Right(), wrap.Y, PaneTasksW, wrap.H})
	}
	p.scroll.Layout(x, main)
}

func (p *DetailsPane) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := p.Bounds
	c.FillRoundRect(r, 8, t.Surface)
	c.PushClip(r)
	PaintChildren(x, c, &p.Node)
	in := p.inner()
	// Head's bottom line.
	c.FillRect(Rect{in.X, in.Y + PaneGripH + PaneHeadH - 1, in.W, 1}, t.LineToken)
	// Grip handle: 32x3, line-strong (primary while hovered or dragged).
	g := p.grip()
	hc := t.LineStrong
	if p.gripHover || p.drag {
		hc = t.Primary
	}
	c.FillRoundRect(Rect{g.X + (g.W-32)/2, g.Y + (g.H-3)/2, 32, 3}, 1.5, hc)
	c.PopClip()
	c.StrokeRoundRect(r, 8, 1, t.LineToken)
}

func (p *DetailsPane) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		if p.drag {
			p.Height = math.Max(paneMinH, p.dragH-(e.Pos.Y-p.dragY))
			x.Invalidate()
			return true
		}
		over := p.grip().Contains(e.Pos)
		if over != p.gripHover {
			p.gripHover = over
			x.Invalidate()
		}
		if over {
			p.Cursor = CursorResizeNS
		} else {
			p.Cursor = CursorArrow
		}
	case MouseLeave:
		if p.gripHover {
			p.gripHover = false
			x.Invalidate()
		}
	case MouseDown:
		if e.Button == ButtonLeft && p.grip().Contains(e.Pos) {
			p.drag, p.dragY, p.dragH = true, e.Pos.Y, p.Height
			x.Capture(p)
			return true
		}
	case MouseUp:
		if p.drag {
			p.drag = false
			if p.OnHeight != nil {
				p.OnHeight(p.Height)
			}
			x.Invalidate()
			return true
		}
	}
	return false
}

// Task is one entry of the Tasks column (.dp-task).
type Task struct {
	Text     string
	Icon     string
	Disabled bool
	Tooltip  string
	OnClick  func()
}

// TaskGroup is a named group of tasks (.dp-task-group).
type TaskGroup struct {
	Name  string
	Tasks []*Task
}

// TaskList is the details pane's Tasks column: the next step as a primary
// button under its heading, then the named groups, then the destructive
// tasks set apart at the bottom (.dp-task-danger-group).
type TaskList struct {
	Node
	Head    string
	Primary *Task
	Groups  []TaskGroup
	Danger  []*Task

	offset float64
	hover  *Task
	press  *Task
	spots  []taskSpot
}

type taskSpot struct {
	task    *Task
	r       Rect
	primary bool
	danger  bool
}

type taskText struct {
	text string
	y    float64
}

const (
	taskH   = 28
	taskGap = 6
	tasksGp = 8
	taskHdH = 14.3 // 11 px at line-height 1.3
)

func (l *TaskList) headFont() Font {
	return Font{Family: "Segoe UI", Size: 11, Weight: WeightSemibold}
}

// place lays the tasks out from the top (offset applied) and returns the
// headings and the content height.
func (l *TaskList) place() ([]taskText, float64) {
	r := l.Bounds
	x := r.X + 1 + 12
	w := r.W - 1 - 24
	y := r.Y + 10 - l.offset
	top := y
	var heads []taskText
	l.spots = l.spots[:0]
	first := true
	gap := func() {
		if !first {
			y += tasksGp
		}
		first = false
	}
	if l.Head != "" || l.Primary != nil {
		if l.Head != "" {
			gap()
			heads = append(heads, taskText{l.Head, y})
			y += taskHdH
		}
		if l.Primary != nil {
			gap()
			l.spots = append(l.spots, taskSpot{task: l.Primary, r: Rect{x, math.Round(y), w, taskH}, primary: true})
			y += taskH + 4
		}
	}
	for _, g := range l.Groups {
		gap()
		if g.Name != "" {
			heads = append(heads, taskText{g.Name, y})
			y += taskHdH + taskGap
		}
		for i, t := range g.Tasks {
			if i > 0 {
				y += taskGap
			}
			l.spots = append(l.spots, taskSpot{task: t, r: Rect{x, math.Round(y), w, taskH}})
			y += taskH
		}
	}
	if len(l.Danger) > 0 {
		gap()
		need := 9 + float64(len(l.Danger))*taskH + float64(len(l.Danger)-1)*taskGap
		// margin-top:auto: pinned to the bottom when there is room.
		if bottom := r.Bottom() - 10 - need; bottom > y {
			y = bottom
		}
		heads = append(heads, taskText{"\x00line", math.Round(y)})
		y += 9
		for i, t := range l.Danger {
			if i > 0 {
				y += taskGap
			}
			l.spots = append(l.spots, taskSpot{task: t, r: Rect{x, math.Round(y), w, taskH}, danger: true})
			y += taskH
		}
	}
	return heads, y - top + 20
}

func (l *TaskList) Measure(_ *Ctx, avail Size) Size { return Size{PaneTasksW, avail.H} }

func (l *TaskList) Layout(_ *Ctx, r Rect) {
	l.Bounds = r
	l.clamp()
}

func (l *TaskList) clamp() {
	_, h := l.place()
	max := math.Max(0, h-l.Bounds.H)
	l.offset = math.Max(0, math.Min(l.offset, max))
}

func (l *TaskList) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := l.Bounds
	c.FillRect(r, t.Surface2)
	c.FillRect(Rect{r.X, r.Y, 1, r.H}, t.LineToken)
	heads, total := l.place()
	c.PushClip(r)
	hf := l.headFont()
	for _, h := range heads {
		if h.text == "\x00line" {
			c.FillRect(Rect{r.X + 13, h.y, r.W - 25, 1}, t.LineToken)
			continue
		}
		TextSpaced(c, hf, t.Ink2, r.X+13, h.y+(taskHdH-c.MeasureText(hf, "Ag").H)/2, strings.ToUpper(h.text), 0.44)
	}
	for _, s := range l.spots {
		l.paintTask(x, c, s)
	}
	// The page's column scrolls (overflow:auto) and shows its scroll bar
	// when the tasks do not fit; the same thumb as the list's.
	if mo := total - r.H; mo > 0 {
		h := math.Max(24, r.H*r.H/total)
		y := r.Y + (r.H-h)*l.offset/mo
		c.FillRoundRect(Rect{r.Right() - listScrollW + 1.5, y + 2, listScrollW - 3, h - 4}, 2.5, t.LineStrong)
	}
	c.PopClip()
}

func (l *TaskList) paintTask(x *Ctx, c Canvas, s taskSpot) {
	t := x.Theme
	task, r := s.task, s.r
	hover := l.hover == task && !task.Disabled
	bg, border, ink, icon := t.Surface, t.LineStrong, t.Ink, t.Ink2
	f := Font{Family: "Segoe UI", Size: 12, Weight: 500}
	ix, gap := r.X+10, 4.0
	if s.primary {
		bg, border, ink, icon = t.Primary, t.Primary, t.OnPrimary, t.OnPrimary
		if hover {
			bg, border = t.PrimaryHover, t.PrimaryHover
		}
		f.Weight = WeightSemibold
		ix, gap = r.X+12, 6
	} else if hover {
		bg = t.Surface2
	}
	switch {
	case task.Disabled && s.primary:
		// A disabled primary task takes the page's disabled primary button
		// look (gray, not a faded blue that still looks clickable).
		bg, border, ink, icon = t.Surface3, t.LineStrong, t.Ink2, t.Ink2
	case task.Disabled:
		ink, icon = Mix(ink, 0.45, bg), Mix(icon, 0.45, bg)
	}
	c.FillRoundRect(r, 6, bg)
	c.StrokeRoundRect(r, 6, 1, border)
	tx := ix
	if HasIcon(task.Icon) {
		DrawIcon(c, Icons[task.Icon], Rect{X: ix, Y: r.Y + 7, W: 14, H: 14}, icon, IconStroke)
		tx += 14 + gap
	}
	TextCentered(c, f, ink, tx, r, TextFits(c, f, task.Text, r.Right()-9-tx))
}

func (l *TaskList) at(p Point) *Task {
	l.place()
	for _, s := range l.spots {
		if s.r.Contains(p) {
			return s.task
		}
	}
	return nil
}

func (l *TaskList) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		h := l.at(e.Pos)
		if h != l.hover {
			l.hover = h
			x.Invalidate()
		}
		if h != nil && !h.Disabled {
			l.Cursor = CursorHand
			l.Tooltip = h.Tooltip
		} else {
			l.Cursor = CursorArrow
			l.Tooltip = ""
		}
	case MouseLeave:
		l.hover = nil
		x.Invalidate()
	case MouseWheel:
		if _, h := l.place(); h <= l.Bounds.H {
			return false
		}
		l.offset -= e.Wheel * 20
		l.clamp()
		x.Invalidate()
		return true
	case MouseDown:
		if e.Button == ButtonLeft {
			l.press = l.at(e.Pos)
			return l.press != nil
		}
	case MouseUp:
		p := l.press
		l.press = nil
		if p != nil && p == l.at(e.Pos) && !p.Disabled && p.OnClick != nil {
			p.OnClick()
			return true
		}
	}
	return false
}

// StageState is a step's state on the stage path.
type StageState int

const (
	StageTodo StageState = iota
	StageDone
	StageNow
	StageNeed // waiting on the operator
)

// StagePath is the details pane's strip of stages (#tabServers
// .as-stagepath): a 29 px surface-2 band of steps, each a 7 px dot and its
// name; the current step is on the surface with a 2 px primary underline.
type StagePath struct {
	Node
	Steps  []string
	States []StageState
}

func (s *StagePath) font(st StageState) Font {
	w := 500
	if st == StageNow || st == StageNeed {
		w = WeightSemibold
	}
	return Font{Family: "Segoe UI", Size: 12, Weight: w}
}

func (s *StagePath) state(i int) StageState {
	if i < len(s.States) {
		return s.States[i]
	}
	return StageTodo
}

func (s *StagePath) Measure(_ *Ctx, avail Size) Size { return Size{avail.W, 29} }
func (s *StagePath) Layout(_ *Ctx, r Rect)           { s.Bounds = r }

func (s *StagePath) Paint(x *Ctx, c Canvas) {
	t := x.Theme
	r := s.Bounds
	c.FillRect(r, t.Surface2)
	c.FillRect(Rect{r.X, r.Bottom() - 1, r.W, 1}, t.LineToken)
	px := r.X + 12
	c.PushClip(r)
	for i, name := range s.Steps {
		st := s.state(i)
		f := s.font(st)
		w := 10 + 7 + 6 + c.MeasureText(f, name).W + 10
		step := Rect{px, r.Y, w, r.H - 1}
		ink, dot := t.Ink2, Hex("#98A2B3")
		switch st {
		case StageDone:
			dot = t.Success
		case StageNow, StageNeed:
			ink = t.Ink
			dot = t.Primary
			if st == StageNeed {
				dot = t.Warning
			}
			c.FillRect(step, t.Surface)
			c.FillRect(Rect{step.X, step.Bottom() - 2, step.W, 2}, t.Primary)
		}
		c.FillRoundRect(Rect{step.X + 10, step.Y + (step.H-2-7)/2, 7, 7}, 3.5, dot)
		TextCentered(c, f, ink, step.X+10+7+6, Rect{step.X, step.Y, step.W, step.H - 2}, name)
		px += w + 2
	}
	c.PopClip()
}

func (s *StagePath) Event(*Ctx, *Event) bool { return false }

// Reveal scrolls the pane's body so w shows (the page's scrollIntoView).
func (p *DetailsPane) Reveal(x *Ctx, w Widget) {
	if w == nil || !Visible(w) {
		return
	}
	b := w.Base().Bounds
	view := p.scroll.Bounds
	top := b.Y - view.Y + p.scroll.Offset
	p.scroll.ScrollTo(x, math.Max(0, top), math.Max(0, top)+view.H)
}

// TipAt is the page's .dp-grip title on the grip.
func (p *DetailsPane) TipAt(at Point) string {
	if p.grip().Contains(at) {
		return "Drag to make the details taller or shorter"
	}
	return ""
}
