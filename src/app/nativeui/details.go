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
	act         *Box // a button after the description
	tools       *Box
	where       *Box
	head        *Box
	strip       Widget
	content     *Box
	scroll      *Scroll
	Tasks       *TaskList

	// BodyLeast is the least default height of the page look's body (the
	// page's 255 px while it shows drive cards).
	BodyLeast float64
	// Low keeps the page look's body at its least height until it is dragged:
	// Replicate servers opens that way and grows with its first drive cards.
	Low bool
	// Fill gives the pane the room its tool leaves.
	Fill bool
	// InDialog is a pane in a drawer, which never docks right.
	InDialog bool
	page     *pagePane
	// MetaOver leaves the line beside the title out in a window this wide or
	// narrower, so the name stays readable (.rp-head-msg up to 960 px).
	MetaOver float64

	drag      bool
	dragY     float64
	dragH     float64
	dragNow   float64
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
	p.act, p.where = HBox(0), HBox(0)
	p.where.Grow = 1
	p.head = HBox(10, p.title, p.meta, p.badges, p.act, p.where, p.tools)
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
	p.act.Children = nil
}

// SetHeadAction puts a button after the head's description. SetHead takes
// it away again.
func (p *DetailsPane) SetHeadAction(b Widget) { p.act.Children = []Widget{b} }

// SansTitle shows the title in the page's sans .dp-title style
// (Replicate servers' pane: 650 weight, about 11 px CSS, so 12 here).
func (p *DetailsPane) SansTitle() {
	p.title.Mono, p.title.Size, p.title.Weight = false, 12.5, WeightSemibold
}

// MetaLook gives the line beside the title a size and a color of its own
// (Replicate servers' .rp-head-msg).
func (p *DetailsPane) MetaLook(size float64, ink Color) {
	p.meta.Size, p.meta.FzMin = size, -1
	p.meta.ColorFn = func(x *Ctx) Color { return x.Theme.Themed(ink, TwinText) }
}

// Title is the name in the head; Body and Tools are what the pane shows.
func (p *DetailsPane) Title() string   { return p.title.Text }
func (p *DetailsPane) Body() Widget    { return p.content }
func (p *DetailsPane) Tools() []Widget { return p.tools.Children }

// SetWhere puts a note in the middle of the head's free space, such as the
// row's wave and plan (.sd-pane-where); nil takes it away.
func (p *DetailsPane) SetWhere(w Widget) {
	p.where.Children = nil
	if w != nil {
		p.where.Children = []Widget{Spacer(), w, Spacer()}
	}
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
	if p.Fill {
		p.Grow = 1
		if p.Hides() {
			p.Grow = 0
		}
	}
	if p.paged() {
		return Size{w, p.pageHeight()}
	}
	if p.Hides() {
		return Size{w, 2 + PaneHeadH}
	}
	if p.page != nil {
		return Size{w, 2 + PaneGripH + PaneHeadH + p.bodyH()}
	}
	return Size{w, p.Height}
}

// ShrinkFloor is how far a short window may squeeze the pane: its head and
// the first task or two lines stay visible (least: the head alone).
func (p *DetailsPane) ShrinkFloor(least bool) float64 {
	if p.Hides() {
		return p.Measure(nil, Size{}).H
	}
	h := 2.0 + PaneGripH + PaneHeadH
	if !least {
		h += 84
	}
	return h
}

func (p *DetailsPane) inner() Rect { return p.Bounds.Inset(Uniform(1)) }

func (p *DetailsPane) grip() Rect {
	in := p.inner()
	if p.Hides() {
		return Rect{}
	}
	if p.paged() {
		if p.page.right {
			return Rect{in.X, in.Y, pageGrip, in.H}
		}
		return Rect{in.X, in.Y, in.W, pageGrip}
	}
	return Rect{in.X, in.Y, in.W, PaneGripH}
}

// clearHidden takes away the room that the tasks and the body had. The head
// of a hidden pane stands where they were, and they would take its presses.
func (p *DetailsPane) clearHidden() {
	p.scroll.Bounds = Rect{}
	if p.Tasks != nil {
		p.Tasks.Bounds = Rect{}
	}
}

func (p *DetailsPane) Layout(x *Ctx, r Rect) {
	p.Bounds = r
	if p.paged() {
		p.Focusable = !p.Hides()
		p.layoutPage(x, r)
		return
	}
	in := p.inner()
	p.scroll.Hidden = p.Hides()
	if p.Tasks != nil {
		p.Tasks.Off = p.Hides()
	}
	if p.Hides() {
		p.head.Layout(x, Rect{in.X, in.Y, in.W, PaneHeadH})
		p.clearHidden()
		return
	}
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
	if p.paged() {
		p.paintPage(x, c)
		return
	}
	t := x.Theme
	r := p.Bounds
	c.FillRoundRect(r, 8, t.Surface)
	c.PushClip(r)
	PaintChildren(x, c, &p.Node)
	in := p.inner()
	if p.Hides() {
		c.PopClip()
		c.StrokeRoundRect(r, 8, 1, t.LineToken)
		return
	}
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
		if p.drag && p.page != nil {
			p.dragNow = p.dragH - (e.Pos.Y - p.dragY)
			if p.page.right {
				p.dragNow = p.dragH - (e.Pos.X - p.dragY)
			}
			if p.page.change != nil {
				p.page.change()
			}
			x.Invalidate()
			return true
		}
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
			if p.paged() && p.page.right {
				p.Cursor = CursorResizeEW
			}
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
			p.dragY, p.dragH = e.Pos.Y, p.Height
			if p.page != nil {
				p.dragH = p.bodyH()
				if p.page.right {
					p.dragY, p.dragH = e.Pos.X, p.rightW()
				}
				p.dragNow = p.dragH
			}
			p.drag = true
			x.Capture(p)
			return true
		}
	case MouseUp:
		if p.drag {
			if p.page != nil {
				s := p.page.store.PaneState()
				if p.page.right {
					s.W = p.rightW()
				} else {
					s.H = p.bodyH()
				}
				p.drag = false
				p.setState(s)
				x.Invalidate()
				return true
			}
			p.drag = false
			if p.OnHeight != nil {
				p.OnHeight(p.Height)
			}
			x.Invalidate()
			return true
		}
	case KeyDown:
		if p.paged() && x.Focused(p) && p.gripKey(e.Key) {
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
	// Source is the button this task stands for, as the page's tasks click
	// their button: its words, state and tooltip are the button's.
	Source *Button
	// Sel is an action of the ticked rows, not of the row in the pane.
	Sel bool
	// Data is what the task acts on when a menu offers more ways to do it
	// (a console's VM).
	Data any
}

// Label, Off and Run are the task's words, state and action now.
func (t *Task) Label() string { return t.label() }
func (t *Task) Off() bool     { return t.off() }
func (t *Task) Run() {
	if f := t.run(); f != nil && !t.off() {
		f()
	}
}

// Tip is the task's tooltip now; Target is its Data or its button's.
func (t *Task) Tip() string { return t.tip() }
func (t *Task) Target() any {
	if t.Data == nil && t.Source != nil {
		return t.Source.Data
	}
	return t.Data
}

func (t *Task) label() string {
	if t.Source != nil {
		return t.Source.Text
	}
	return t.Text
}

func (t *Task) off() bool { return t.Disabled || t.Source != nil && t.Source.Disabled }

func (t *Task) tip() string {
	tip := t.Tooltip
	if t.Source != nil {
		tip = t.Source.Tooltip
	}
	// One that is off says why (offReason).
	if t.off() && len([]rune(tip)) <= 24 {
		return offWith(tip, offInPane)
	}
	return tip
}

func (t *Task) run() func() {
	if t.Source != nil {
		return t.Source.OnClick
	}
	return t.OnClick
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
	// Also is what comes and goes with the state: a fix, or the main action
	// that a fix took the place of. It stands last, since above the others
	// it would push them away under the pointer (rule 451).
	Also []*Task
	// Flow leaves no place for a primary button that is not there now
	// (Virtualization Platforms' own column); the others keep it.
	Flow bool
	// Page is the page's own look, for every pane but Jobs': quiet rows
	// with an icon each and headings as written. Under puts the column
	// under the body (Dock right); Off leaves it out (Hide details).
	Page, Under, Off bool

	x      *Ctx // the last layout's, to measure headings
	offset float64
	hover  *Task
	press  *Task
	spots  []taskSpot
}

// All is every task in the column, in order.
func (l *TaskList) All() []*Task {
	var out []*Task
	if l.Primary != nil {
		out = append(out, l.Primary)
	}
	lead := l.dangerLeads()
	if lead {
		out = append(out, l.Danger...)
	}
	for _, g := range l.Groups {
		out = append(out, g.Tasks...)
	}
	if !lead {
		out = append(out, l.Danger...)
	}
	return append(out, l.Also...)
}

// dangerLeads: the ticked rows leave only a destructive action to press, as
// Roll back after a failed cutover, so it stands above the ones that are off
// instead of below the visible part (rule 534).
func (l *TaskList) dangerLeads() bool {
	if l.Primary != nil && !l.Primary.off() {
		return false
	}
	ticked := l.Primary != nil && l.Primary.Sel
	for _, g := range l.Groups {
		for _, t := range g.Tasks {
			if t.Sel && !t.off() {
				return false
			}
			ticked = ticked || t.Sel
		}
	}
	for _, t := range l.Danger {
		if ticked && t.Sel && !t.off() {
			return true
		}
	}
	return false
}

func (l *TaskList) empty() bool {
	return l.Primary == nil && len(l.Groups) == 0 && len(l.Danger) == 0 && len(l.Also) == 0
}

// alsoH is the height of the last group with the gap above it.
func (l *TaskList) alsoH(row, gap float64) float64 {
	n := float64(len(l.Also))
	if n == 0 {
		return 0
	}
	return gap + n*row + (n-1)*taskGap
}

// Labels are the words of every task in the column, in order.
func (l *TaskList) Labels() []string {
	var out []string
	for _, t := range l.All() {
		out = append(out, t.label())
	}
	return out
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

const taskHeadSpacing = 0.44

// headLines breaks a heading into lines that fit w, as it is drawn.
func (l *TaskList) headLines(s string, w float64) []string {
	f, s := l.headFont(), strings.ToUpper(s)
	if l.x == nil || l.x.Measure(f, s).W+taskHeadSpacing*float64(len([]rune(s))) <= w {
		return []string{s}
	}
	return wrapText(l.x, f, s, w*0.92) // the rest is the letter spacing
}

// place lays the tasks out from the top (offset applied) and returns the
// headings and the content height.
func (l *TaskList) place() ([]taskText, float64) {
	if l.Page {
		return l.placePage()
	}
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
	keep := l.Primary == nil && !l.Flow && !l.empty()
	if l.Head != "" || l.Primary != nil || keep {
		if l.Head != "" {
			gap()
			heads = append(heads, taskText{l.Head, y})
			y += taskHdH
		}
		if l.Primary != nil {
			gap()
			l.spots = append(l.spots, taskSpot{task: l.Primary, r: Rect{x, math.Round(y), w, taskH}, primary: true})
			y += taskH + 4
		} else if keep {
			gap()
			y += taskH + 4
		}
	}
	lead := l.dangerLeads()
	danger := func() {
		if len(l.Danger) == 0 {
			return
		}
		gap()
		need := 9 + float64(len(l.Danger))*taskH + float64(len(l.Danger)-1)*taskGap
		// margin-top:auto: pinned to the bottom when there is room.
		if bottom := r.Bottom() - 10 - need - l.alsoH(taskH, tasksGp) - l.offset; !lead && bottom > y {
			y = bottom
		}
		if !lead {
			heads = append(heads, taskText{"\x00line", math.Round(y)})
			y += 9
		}
		for i, t := range l.Danger {
			if i > 0 {
				y += taskGap
			}
			l.spots = append(l.spots, taskSpot{task: t, r: Rect{x, math.Round(y), w, taskH}, danger: true})
			y += taskH
		}
	}
	if lead {
		danger()
	}
	for _, g := range l.Groups {
		gap()
		if g.Name != "" {
			// A long server name goes on in the next line (rule 527).
			for _, line := range l.headLines(g.Name, w) {
				heads = append(heads, taskText{line, y})
				y += taskHdH
			}
			y += taskGap
		}
		for i, t := range g.Tasks {
			if i > 0 {
				y += taskGap
			}
			l.spots = append(l.spots, taskSpot{task: t, r: Rect{x, math.Round(y), w, taskH}})
			y += taskH
		}
	}
	if !lead {
		danger()
	}
	if len(l.Also) > 0 {
		gap()
		for i, t := range l.Also {
			if i > 0 {
				y += taskGap
			}
			l.spots = append(l.spots, taskSpot{task: t, r: Rect{x, math.Round(y), w, taskH}})
			y += taskH
		}
	}
	return heads, y - top + 20
}

func (l *TaskList) Measure(_ *Ctx, avail Size) Size { return Size{PaneTasksW, avail.H} }

func (l *TaskList) Layout(x *Ctx, r Rect) {
	l.x = x
	l.Bounds = r
	l.clamp()
}

func (l *TaskList) clamp() {
	_, h := l.place()
	max := math.Max(0, h-l.Bounds.H)
	l.offset = math.Max(0, math.Min(l.offset, max))
}

func (l *TaskList) Paint(x *Ctx, c Canvas) {
	if l.Off {
		return
	}
	t := x.Theme
	r := l.Bounds
	if l.Page {
		l.paintPageBack(x, c)
	} else {
		c.FillRect(r, t.Surface2)
		c.FillRect(Rect{r.X, r.Y, 1, r.H}, t.LineToken)
	}
	heads, total := l.place()
	c.PushClip(r)
	hf := l.headFont()
	for i, h := range heads {
		if l.Page {
			l.paintPageHead(x, c, h, i == 0)
			continue
		}
		if h.text == "\x00line" {
			c.FillRect(Rect{r.X + 13, h.y, r.W - 25, 1}, t.LineToken)
			continue
		}
		TextSpaced(c, hf, t.Ink2, r.X+13, h.y+(taskHdH-c.MeasureText(hf, "Ag").H)/2, strings.ToUpper(h.text), taskHeadSpacing)
	}
	for _, s := range l.spots {
		if l.Page {
			l.paintPageTask(x, c, s)
			continue
		}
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
	hover := l.hover == task && !task.off()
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
	case task.off() && s.primary:
		// A disabled primary task takes the page's disabled primary button
		// look (gray, not a faded blue that still looks clickable).
		bg, border, ink, icon = t.Surface3, t.LineStrong, t.Ink2, t.Ink2
	case task.off():
		ink, icon = Mix(ink, 0.45, bg), Mix(icon, 0.45, bg)
	}
	c.FillRoundRect(r, 6, bg)
	c.StrokeRoundRect(r, 6, 1, border)
	tx := ix
	if HasIcon(task.Icon) {
		DrawIcon(c, Icons[task.Icon], Rect{X: ix, Y: r.Y + 7, W: 14, H: 14}, icon, IconStroke)
		tx += 14 + gap
	}
	TextCentered(c, f, ink, tx, r, TextFits(c, f, task.label(), r.Right()-9-tx))
}

func (l *TaskList) at(p Point) *Task {
	if l.Off {
		return nil
	}
	l.place()
	for _, s := range l.spots {
		if s.r.Contains(p) {
			return s.task
		}
	}
	return nil
}

// TipAt is the tooltip of the task under p; one that is off says why.
func (l *TaskList) TipAt(p Point) string {
	if t := l.at(p); t != nil {
		return t.tip()
	}
	return ""
}

func (l *TaskList) Event(x *Ctx, e *Event) bool {
	switch e.Kind {
	case MouseMove:
		h := l.at(e.Pos)
		if h != l.hover {
			l.hover = h
			x.Invalidate()
		}
		l.Cursor = CursorArrow
		if h != nil && !h.off() {
			l.Cursor = CursorHand
		}
	case MouseLeave:
		l.hover = nil
		x.Invalidate()
	case MouseWheel:
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		if _, h := l.place(); h <= l.Bounds.H {
			return false
		}
		l.offset -= e.Wheel * WheelLine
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
		if p != nil && p == l.at(e.Pos) && !p.off() && p.run() != nil {
			p.run()()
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
	// Tips are tooltips other than the step's name and state.
	Tips map[int]string
	// at are the steps' places as last painted.
	at []Rect
}

// TipAt is the title of the step under p.
func (s *StagePath) TipAt(p Point) string {
	for i, r := range s.at {
		if !r.Contains(p) {
			continue
		}
		if t := s.Tips[i]; t != "" {
			return t
		}
		return s.Steps[i] + ": " + map[StageState]string{StageDone: "done", StageNow: "now", StageNeed: "now, needs you", StageTodo: "still to come"}[s.state(i)]
	}
	return ""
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
	s.at = s.at[:0]
	c.PushClip(r)
	for i, name := range s.Steps {
		st := s.state(i)
		f := s.font(st)
		w := 10 + 7 + 6 + c.MeasureText(f, name).W + 10
		step := Rect{px, r.Y, w, r.H - 1}
		s.at = append(s.at, step)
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
		// In the dark look the page's dots are all the same gray.
		if t.IsDark() {
			dot = DarkTwin(Hex("#98A2B3"), TwinFill)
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

// ToTop scrolls the pane's body back to its top.
func (p *DetailsPane) ToTop() { p.scroll.Offset = 0 }

// RevealNear scrolls the pane's body as little as shows w (scrollIntoView
// with block nearest).
func (p *DetailsPane) RevealNear(x *Ctx, w Widget) {
	if w == nil || !Visible(w) {
		return
	}
	b := w.Base().Bounds
	top := b.Y - p.scroll.Bounds.Y + p.scroll.Offset
	p.scroll.ScrollTo(x, math.Max(0, top), math.Max(0, top)+math.Min(b.H, p.scroll.Bounds.H))
}

// TipAt is the page's .dp-grip title on the grip.
func (p *DetailsPane) TipAt(at Point) string {
	if p.grip().Contains(at) {
		if p.paged() && p.page.right {
			return "Drag to make the details wider or narrower"
		}
		return "Drag to make the details taller or shorter"
	}
	return ""
}

// KeyParts are the tasks that can run.
func (l *TaskList) KeyParts() []Rect {
	if l.Off {
		return nil
	}
	l.place()
	var out []Rect
	for _, s := range l.spots {
		if !s.task.off() && s.task.run() != nil {
			out = append(out, s.r)
		}
	}
	return out
}

// PartName is a task's words without its count.
func (l *TaskList) PartName(part int) string {
	for _, s := range l.spots {
		if !s.task.off() && s.task.run() != nil {
			if part--; part < 0 {
				name, _, _ := strings.Cut(s.task.Label(), " (")
				return name
			}
		}
	}
	return ""
}

// ShowPart scrolls the column to a task.
func (l *TaskList) ShowPart(_ *Ctx, r Rect) {
	if r.Y < l.Bounds.Y+4 {
		l.offset -= l.Bounds.Y + 4 - r.Y
	} else if r.Bottom() > l.Bounds.Bottom()-4 {
		l.offset += r.Bottom() - l.Bounds.Bottom() + 4
	}
	l.clamp()
}
