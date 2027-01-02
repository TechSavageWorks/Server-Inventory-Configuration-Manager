package nativeui

import (
	"fmt"
	"math"
	"regexp"
)

// The page's own details pane (dpPanePhase4), which every tool but Jobs
// shows: a name in the page's font, Dock right (or Dock bottom) and Hide
// details at the head's right end, and quiet tasks with an icon each. Docked
// right it stands beside the list, with its tasks under its body.
const (
	paneRightMinWindow = 1101 // DP_RIGHT_MIN_VIEWPORT
	paneRightMinW      = 320
	paneRightMaxW      = 620
	pageGrip           = 10
	pageHeadH          = 37
	pageFoot           = 6 // .dp-pane's bottom padding
	pageTasksMaxH      = 210
)

// PaneState is what the page remembers for a pane (place.pane[key]): its
// body height and docked width, whether it is hidden and where it docks.
// Zero sizes mean the page's own default.
type PaneState struct {
	H, W        float64
	Hide, Right bool
}

// PaneStore keeps a pane's state between runs.
type PaneStore interface {
	PaneState() PaneState
	SetPaneState(PaneState)
}

// memPane keeps the state for this run only.
type memPane struct{ s PaneState }

func (m *memPane) PaneState() PaneState     { return m.s }
func (m *memPane) SetPaneState(s PaneState) { m.s = s }

// pagePane is the page look's own part of a DetailsPane.
type pagePane struct {
	store  PaneStore
	inline bool // dpPane's inline: no Dock right, tasks in the head
	on     bool // the page look; off keeps Jobs' look and only hides
	dock   *Button
	hide   *Button
	count  *bulkPill
	clear  *bulkPill
	nSel   int
	// room is the space the pane shares with its list (dpScroller's
	// clientHeight and the list's width).
	room  Size
	short bool // the window is under 700 px tall
	// least is the largest BodyLeast so far, while heights gives leastIn.
	least, leastIn float64
	right          bool
	x              *Ctx
	change         func()
}

// UsePage gives the pane the page's look and controls. change lays the
// window out again after Hide details, Dock right or a resize; inline is
// the Directory pane's variant, which never docks right.
func (p *DetailsPane) UsePage(store PaneStore, inline bool, change func()) {
	p.Remember(store, change)
	g := p.page
	g.on, g.inline = true, inline
	p.title.Mono, p.title.Size, p.title.FzMin, p.title.Weight = false, 13.5, 10.5, WeightBold
	p.title.ColorFn = func(x *Ctx) Color {
		if g.nSel >= 2 {
			return x.Theme.Themed(Hex("#1d4ed8"), TwinText)
		}
		return x.Theme.Themed(Hex("#1b2942"), TwinText)
	}
	p.meta.Size = 11.5
	g.dock = SecondaryButton("Dock right", "dockRight", func() {
		s := g.store.PaneState()
		s.Right = !s.Right
		if s.Right {
			s.Hide = false
		}
		p.setState(s)
	})
	g.hide = SecondaryButton("Hide details", "details", func() { p.SetHide(!p.Hides()) })
	g.count = &bulkPill{fill: true}
	g.clear = &bulkPill{text: "Clear"}
	g.clear.Focusable, g.clear.Cursor, g.clear.Label = true, CursorHand, "Clear"
	g.count.Hidden, g.clear.Hidden = true, true
	if p.Tasks != nil {
		p.Tasks.Page = true
	}
	p.arrange(false)
}

// Remember keeps the pane's height and whether it is hidden in store,
// without changing its look (Jobs, whose pane is hidden from the menu only).
func (p *DetailsPane) Remember(store PaneStore, change func()) {
	if store == nil {
		store = &memPane{}
	}
	p.page = &pagePane{store: store, change: change}
}

// Hides reports whether the details are hidden; the head still shows.
func (p *DetailsPane) Hides() bool { return p.page != nil && p.page.store.PaneState().Hide }

// SetHide hides or shows the details.
func (p *DetailsPane) SetHide(hide bool) {
	if p.page == nil {
		return
	}
	s := p.page.store.PaneState()
	s.Hide = hide
	p.setState(s)
}

func (p *DetailsPane) setState(s PaneState) {
	p.page.store.SetPaneState(s)
	if p.page.change != nil {
		p.page.change()
	}
}

// SetSelected is dpSyncBulkHead: with two or more ticked rows the head
// turns blue and shows how many, and Clear.
func (p *DetailsPane) SetSelected(n int, clear func()) {
	g := p.page
	if g == nil || !g.on {
		return
	}
	g.nSel = n
	multi := n >= 2
	g.count.text = fmt.Sprintf("%d selected", n)
	g.count.Hidden = !multi || selectedTitle.MatchString(p.title.Text)
	g.clear.Hidden = !multi
	g.clear.run = clear
}

var selectedTitle = regexp.MustCompile(`(?i)\b\d+\b.*selected`)

func (p *DetailsPane) paged() bool { return p.page != nil && p.page.on }

// canDockRight is dpCanDockRight.
func (p *DetailsPane) canDockRight(x *Ctx) bool {
	return p.paged() && !p.page.inline && !p.InDialog && x.ViewW() >= paneRightMinWindow
}

// dockedRight reports whether the pane stands beside its list now.
func (p *DetailsPane) dockedRight(x *Ctx) bool {
	if !p.canDockRight(x) || !Visible(p) {
		return false
	}
	s := p.page.store.PaneState()
	return s.Right && !s.Hide
}

// DockedRight says whether the pane stands beside its list now.
func (p *DetailsPane) DockedRight(x *Ctx) bool { return p.dockedRight(x) }

// widths is dpRightWidthLimits.
func (g *pagePane) widths() (max, def float64) {
	max = math.Max(paneRightMinW, math.Min(paneRightMaxW, math.Round(g.room.W*0.48)))
	def = math.Max(paneRightMinW, math.Min(480, math.Round(g.room.W*0.34)))
	return max, def
}

func (p *DetailsPane) rightW() float64 {
	max, def := p.page.widths()
	w := p.page.store.PaneState().W
	if p.drag {
		w = p.dragNow
	}
	if w <= 0 {
		w = def
	}
	return math.Max(paneRightMinW, math.Min(max, w))
}

// SetRoom gives the size of the area the pane shares with its list
// (dpScroller's), for a window that lays the pane out itself.
func (p *DetailsPane) SetRoom(s Size) { p.page.room = s }

// heights is dpLimits, for the body.
func (p *DetailsPane) heights() (max, def float64) {
	h := p.page.room.H
	if h <= 0 {
		h = 600
	}
	if p.Low {
		return math.Max(110, math.Round(h*0.62)), paneBodyMin
	}
	max = math.Max(110, math.Round(h*0.62))
	if h < 600 {
		def = math.Max(paneBodyMin, math.Min(230, h-355))
	} else {
		def = math.Max(110, math.Min(340, math.Round(h*0.34)))
	}
	if !p.page.short {
		// The start height depends on the picked row. Picking another one never
		// makes the pane lower: the list above would grow and its rows move
		// away from under the pointer, so a double click opened another row
		// (rule 543).
		g := p.page
		if g.leastIn != max {
			g.least, g.leastIn = 0, max
		}
		g.least = math.Max(g.least, p.BodyLeast)
		def = math.Max(def, g.least)
	}
	return max, math.Min(max, def)
}

const paneBodyMin = 72

func (p *DetailsPane) bodyH() float64 {
	max, def := p.heights()
	h := p.page.store.PaneState().H
	if p.drag {
		h = p.dragNow
	}
	if h <= 0 {
		h = def
	}
	return math.Max(paneBodyMin, math.Min(max, h))
}

// pageHeight is the bottom-docked pane's height.
func (p *DetailsPane) pageHeight() float64 {
	if p.Hides() {
		return 2 + pageHeadH - 1 + pageFoot
	}
	return 2 + pageGrip + pageHeadH + p.bodyH() + pageFoot
}

// arrange puts the head's parts in one row, or, docked right, the name, the
// chips, the description and the buttons under each other.
func (p *DetailsPane) arrange(right bool) {
	g := p.page
	s := g.store.PaneState()
	g.right = right
	g.dock.Text, g.dock.Icon = "Dock right", "dockRight"
	g.dock.Tooltip, g.dock.Weight = "Move details pane to the right side", 500
	if s.Right {
		g.dock.Text, g.dock.Icon = "Dock bottom", "dockBottom"
		g.dock.Tooltip, g.dock.Weight = "Move details pane to the bottom", WeightSemibold
	}
	g.dock.Label = g.dock.Text
	g.hide.Text = "Hide details"
	if s.Hide {
		g.hide.Text = "Show details"
	}
	g.hide.Label = g.hide.Text
	p.meta.Wrap, p.meta.Shrink, p.title.Shrink = right, !right, !right
	buttons := HBox(8, p.tools, g.dock, g.hide)
	buttons.Align = AlignCenter
	p.tools.Hidden = len(p.tools.Children) == 0
	p.badges.Hidden, p.act.Hidden = len(p.badges.Children) == 0, len(p.act.Children) == 0
	p.badges.Wrap, p.badges.RowGap = right, 4
	if !right {
		p.head.Axis, p.head.Gap, p.head.Align = AxisRow, 8, AlignCenter
		p.head.Style.Padding = Insets{Top: 4, Right: 10, Bottom: 4, Left: 10}
		p.head.Children = []Widget{p.title, p.badges, p.meta, p.act, g.count, g.clear, Spacer(), buttons}
		if g.inline && p.tools.Hidden {
			// .dp-inline .dp-tools has no margin of its own: without tasks,
			// Hide details stands beside the title.
			p.head.Children = []Widget{p.title, p.badges, p.meta, p.act, g.count, g.clear, buttons, Spacer()}
		}
		return
	}
	first := HBox(8, p.title, g.count, g.clear)
	first.Align = AlignCenter
	p.head.Axis, p.head.Gap, p.head.Align = AxisColumn, 4, AlignStretch
	p.head.Style.Padding = Insets{Top: 4, Right: 10, Bottom: 5, Left: 10}
	p.head.Children = []Widget{first, p.badges, p.meta, p.act, HBox(0, Spacer(), buttons)}
}

// layoutPage lays the page look out in r.
func (p *DetailsPane) layoutPage(x *Ctx, r Rect) {
	g := p.page
	right := p.dockedRight(x)
	p.meta.Hidden = p.meta.Text == "" || (p.MetaOver > 0 && x.ViewW() <= p.MetaOver)
	g.dock.Hidden = !p.canDockRight(x)
	p.arrange(right)
	in := p.inner()
	hidden := p.Hides()
	p.scroll.Hidden = hidden
	ScaleText(p.content)
	tasks := p.Tasks != nil && !p.Tasks.Hidden
	if p.Tasks != nil {
		p.Tasks.Off = hidden
		p.Tasks.Under = right
	}
	if hidden {
		p.head.Layout(x, Rect{in.X, in.Y, in.W, pageHeadH - 1})
		p.clearHidden()
		return
	}
	if right {
		in.X, in.W = in.X+pageGrip, in.W-pageGrip
		hh := MeasureOf(x, p.head, Size{in.W, math.Inf(1)}).H
		p.head.Layout(x, Rect{in.X, in.Y, in.W, hh})
		body := Rect{in.X, in.Y + hh, in.W, math.Max(0, in.H-hh)}
		if tasks {
			th := math.Min(pageTasksMaxH, p.Tasks.natural(in.W))
			th = math.Max(0, math.Min(th, body.H-paneBodyMin))
			body.H -= th
			p.Tasks.Layout(x, Rect{in.X, body.Bottom(), in.W, th})
		}
		p.scroll.Layout(x, body)
		return
	}
	p.head.Layout(x, Rect{in.X, in.Y + pageGrip, in.W, pageHeadH - 1})
	top := in.Y + pageGrip + pageHeadH
	body := Rect{in.X, top, in.W, math.Max(0, in.Bottom()-pageFoot-top)}
	if tasks {
		tw := math.Max(185, math.Min(245, 0.15*x.ViewW()))
		body.W -= tw
		p.Tasks.Layout(x, Rect{body.Right(), top, tw, body.H})
	}
	p.scroll.Layout(x, body)
}

func (p *DetailsPane) paintPage(x *Ctx, c Canvas) {
	t := x.Theme
	g := p.page
	r := p.Bounds
	head := t.Themed(Hex("#ffffff"), TwinFill)
	line := t.Themed(Hex("#e3e9f2"), TwinFill)
	c.FillRoundRect(r, 8, t.Themed(Hex("#fbfcfe"), TwinFill))
	c.PushClip(r)
	hb := p.head.Bounds
	top := Rect{r.X, r.Y, r.W, hb.Bottom() - r.Y}
	if g.nSel >= 2 {
		head = t.Themed(Hex("#eff6ff"), TwinFill)
	}
	c.FillRoundRect(top, 8, head)
	if !p.Hides() {
		c.FillRect(Rect{r.X, top.Bottom() - 8, r.W, 8}, head)
		if g.right {
			// The grip's own strip runs the pane's height.
			c.FillRoundRect(Rect{r.X, r.Y, pageGrip + 1, r.H}, 8, t.Themed(Hex("#ffffff"), TwinFill))
			c.FillRect(Rect{r.X + pageGrip, r.Y, 1, r.H}, t.Themed(Hex("#e4e8ef"), TwinFill))
		} else {
			c.FillRect(Rect{r.X, hb.Y - 1, r.W, 1}, t.Themed(Hex("#e4e8ef"), TwinFill))
		}
		c.FillRect(Rect{hb.X, hb.Bottom(), hb.W, 1}, line)
	}
	PaintChildren(x, c, &p.Node)
	if !p.Hides() {
		b := p.grip()
		hc := t.Themed(Hex("#9fb2cc"), TwinFill)
		if p.gripHover || p.drag || x.FocusVisible(p) {
			hc = t.Primary
		}
		w, h := 36.0, 4.0
		if g.right {
			w, h = h, w
		}
		c.FillRoundRect(Rect{b.X + (b.W-w)/2, b.Y + (b.H-h)/2, w, h}, 2, hc)
		if x.FocusVisible(p) {
			c.StrokeRoundRect(b.Inset(Uniform(1)), 2, 2, t.Primary)
		}
	}
	c.PopClip()
	c.StrokeRoundRect(r, 8, 1, t.Themed(Hex("#cbd5e3"), TwinFill))
}

// gripKey resizes the pane from the keyboard, as the page's grip does.
func (p *DetailsPane) gripKey(k Key) bool {
	g := p.page
	s := g.store.PaneState()
	if g.right {
		max, _ := g.widths()
		w := p.rightW()
		switch k {
		case KeyArrowLeft:
			w += 24
		case KeyArrowRight:
			w -= 24
		case KeyHome:
			w = paneRightMinW
		case KeyEnd:
			w = max
		default:
			return false
		}
		s.W = math.Max(paneRightMinW, math.Min(max, w))
	} else {
		max, _ := p.heights()
		h := p.bodyH()
		switch k {
		case KeyArrowUp:
			h += 24
		case KeyArrowDown:
			h -= 24
		case KeyHome:
			h = paneBodyMin
		case KeyEnd:
			h = max
		default:
			return false
		}
		s.H = math.Max(paneBodyMin, math.Min(max, h))
	}
	p.setState(s)
	return true
}

// layoutBeside lays a column's children out around a pane docked right
// (.dock-list.dp-dock-right): those over the list keep the full width, the
// list and what follows it take the left column, and the pane with the
// lines after it takes the right one. from is the left column's first child
// (nil: the first that grows, the list).
func (b *Box) layoutBeside(x *Ctx, in Rect, p *DetailsPane) {
	at, pane := -1, -1
	for i, c := range b.Children {
		if h, ok := c.(interface{ HeldPane() *DetailsPane }); ok && h.HeldPane() == p {
			pane = i
		}
		if at < 0 && (c == b.LeftFrom || b.LeftFrom == nil && c.Base().Grow > 0 && Visible(c)) {
			at = i
		}
	}
	if at < 0 || at > pane {
		at = pane
	}
	col := func(kids []Widget, r Rect) {
		cb := &Box{Axis: AxisColumn, Gap: b.Gap, beside: true}
		cb.Children = kids
		cb.Layout(x, r)
	}
	top := &Box{Axis: AxisColumn, Gap: b.Gap}
	top.Children = b.Children[:at]
	if len(top.visible()) > 0 {
		h := top.Measure(x, Size{in.W, math.Inf(1)}).H
		top.Layout(x, Rect{in.X, in.Y, in.W, h})
		in.Y += h + b.Gap
		in.H = math.Max(0, in.H-h-b.Gap)
	}
	w := p.rightW()
	left := &Box{Axis: AxisColumn, Gap: b.Gap, beside: true}
	left.Children = b.Children[at:pane]
	leftH := left.Measure(x, Size{math.Max(0, in.W-w-8), math.Inf(1)}).H
	col(b.Children[at:pane], Rect{in.X, in.Y, math.Max(0, in.W-w-8), in.H})
	right := b.Children[pane:]
	if band, ok := right[0].(*DockBand); ok {
		// The band stands beside the list, so it has no line over it.
		band.Bounds = Rect{in.Right() - w, in.Y, w, in.H}
		band.beside = true
		right = append(append([]Widget(nil), band.Children...), right[1:]...)
	}
	// The pane is as tall as its own details or the list beside it, whichever
	// is more, and the lines after it stand right under it.
	most := math.Max(p.besideH(x, w), leftH)
	if after := (&Box{Axis: AxisColumn, Gap: b.Gap, Node: Node{Children: withoutPane(right, p)}}); len(after.visible()) > 0 {
		most += after.Measure(x, Size{w, math.Inf(1)}).H + b.Gap
	}
	if most < in.H {
		in.H = most
	}
	p.Grow = 1
	col(right, Rect{in.Right() - w, in.Y, w, in.H})
	p.Grow = 0
}

func withoutPane(kids []Widget, p *DetailsPane) []Widget {
	var out []Widget
	for _, c := range kids {
		if h, ok := c.(interface{ HeldPane() *DetailsPane }); ok && h.HeldPane() == p {
			continue
		}
		out = append(out, c)
	}
	return out
}

// besideH is how tall the pane docked right is for what it shows.
func (p *DetailsPane) besideH(x *Ctx, w float64) float64 {
	p.arrange(true)
	in := w - 2 - pageGrip
	h := 2 + MeasureOf(x, p.head, Size{in, math.Inf(1)}).H
	h += math.Max(120, MeasureOf(x, p.content, Size{in, math.Inf(1)}).H)
	if p.Tasks != nil && !p.Tasks.Hidden {
		p.Tasks.Under = true
		h += math.Min(pageTasksMaxH, p.Tasks.natural(in))
	}
	return math.Max(paneBesideMin, h)
}

const paneBesideMin = 260

// HeldPane is the pane itself, for the column that places it.
func (p *DetailsPane) HeldPane() *DetailsPane {
	if p.paged() {
		return p
	}
	return nil
}

// sizedPane is the pane whose height follows the room its column has: every
// pane that remembers its state, Jobs' among them.
func (b *Box) sizedPane() *DetailsPane {
	if p := b.paneOf(); p != nil {
		return p
	}
	for _, c := range b.Children {
		if p, ok := c.(*DetailsPane); ok && p.page != nil {
			return p
		}
	}
	return nil
}

// paneOf is the details pane among a column's children, if any.
func (b *Box) paneOf() *DetailsPane {
	for _, c := range b.Children {
		if h, ok := c.(interface{ HeldPane() *DetailsPane }); ok {
			if p := h.HeldPane(); p != nil {
				return p
			}
		}
	}
	return nil
}

// bulkPill is the head's "N selected" badge, or its Clear button.
type bulkPill struct {
	Node
	text string
	fill bool
	run  func()
}

func (b *bulkPill) font(x *Ctx) Font {
	if b.fill {
		return x.Theme.MonoFont(x.FzSize(11.5, 10.5), WeightSemibold)
	}
	return x.Theme.SansFont(x.FzSize(11.5, 10.5), WeightSemibold)
}

func (b *bulkPill) Measure(x *Ctx, _ Size) Size {
	return Size{math.Ceil(x.Measure(b.font(x), b.text).W) + 18, 20}
}
func (b *bulkPill) Layout(_ *Ctx, r Rect) { b.Bounds = r }
func (b *bulkPill) Paint(x *Ctx, c Canvas) {
	t, r := x.Theme, b.Bounds
	if b.fill {
		c.FillRoundRect(r, r.H/2, t.Primary)
		TextCentered(c, b.font(x), t.OnPrimary, r.X+9, r, b.text)
		return
	}
	bg := t.Themed(Hex("#ffffff"), TwinFill)
	if x.Hovered(b) {
		bg = t.Themed(Hex("#e3ebfb"), TwinFill)
	}
	c.FillRoundRect(r, 6, bg)
	c.StrokeRoundRect(r, 6, 1, t.Themed(Hex("#b9cdf2"), TwinFill))
	TextCentered(c, b.font(x), t.Themed(Hex("#1d4ed8"), TwinText), r.X+9, r, b.text)
	if x.FocusVisible(b) {
		focusRing(c, x, r, 6)
	}
}
func (b *bulkPill) Event(x *Ctx, e *Event) bool {
	return !b.fill && (&Button{OnClick: b.run, Node: b.Node}).Event(x, e)
}

// The page look's tasks (.dp-tasks with .dp-task-link, .dp-task-primary and
// .dp-task-danger).
const (
	pageTaskH    = 24.7
	pageTaskPrim = 28
	pageTaskHead = 15.2
)

func (l *TaskList) placePage() ([]taskText, float64) {
	r := l.Bounds
	x := r.X + 11
	y := r.Y + 8 - l.offset
	if l.Under {
		x--
		y++
	}
	w := r.Right() - 8 - x
	top := y
	var heads []taskText
	l.spots = l.spots[:0]
	first := true
	gap := func() {
		if !first {
			y += 8
		}
		first = false
	}
	put := func(t *Task, h float64, primary, danger bool) {
		l.spots = append(l.spots, taskSpot{task: t, r: Rect{x, y, w, h}, primary: primary, danger: danger})
		y += h
	}
	rows := func(ts []*Task, danger bool) {
		for i, t := range ts {
			if i > 0 {
				y += 6
			}
			put(t, pageTaskH, false, danger)
		}
	}
	if l.empty() {
		return nil, 0
	}
	gap()
	heads = append(heads, taskText{"Tasks", y})
	y += pageTaskHead
	if l.Primary != nil {
		gap()
		put(l.Primary, pageTaskPrim, true, false)
		y += 4
	} else if !l.Flow {
		gap()
		y += pageTaskPrim + 4
	}
	lead := l.dangerLeads()
	danger := func() {
		n := float64(len(l.Danger))
		if n == 0 {
			return
		}
		gap()
		need := 9 + n*pageTaskH + (n-1)*6
		if bottom := r.Bottom() - 8 - need - l.alsoH(pageTaskH, 8) - l.offset; !lead && bottom > y {
			y = bottom
		}
		if !lead {
			heads = append(heads, taskText{"\x00line", math.Round(y)})
			y += 9
		}
		rows(l.Danger, true)
	}
	if lead {
		danger()
	}
	for _, g := range l.Groups {
		gap()
		// The page names its groups only when there are several, and the
		// ticked rows' group always.
		if g.Name != "" && (len(l.Groups) > 1 || selectedTitle.MatchString(g.Name)) {
			heads = append(heads, taskText{g.Name, y})
			y += pageTaskHead + 6
		}
		rows(g.Tasks, false)
	}
	if !lead {
		danger()
	}
	if len(l.Also) > 0 {
		gap()
		rows(l.Also, false)
	}
	return heads, y - top + 16
}

// NaturalH is the column's own height at width w.
func (l *TaskList) NaturalH(w float64) float64 { return l.natural(w) }

// natural is the column's own height at width w, for a pane docked right.
func (l *TaskList) natural(w float64) float64 {
	was, off := l.Bounds, l.offset
	l.Bounds, l.offset = Rect{0, 0, w, 0}, 0
	_, h := l.place()
	l.Bounds, l.offset = was, off
	return h
}

func (l *TaskList) paintPageBack(x *Ctx, c Canvas) {
	t, r := x.Theme, l.Bounds
	c.FillRect(r, t.Themed(Hex("#f6f8fc"), TwinFill))
	line := t.Themed(Hex("#e3e9f2"), TwinFill)
	if l.Under {
		c.FillRect(Rect{r.X, r.Y, r.W, 1}, line)
	} else {
		c.FillRect(Rect{r.X, r.Y, 1, r.H}, line)
	}
}

func (l *TaskList) paintPageHead(x *Ctx, c Canvas, h taskText, first bool) {
	t, r := x.Theme, l.Bounds
	left := r.X + 11
	if l.Under {
		left--
	}
	if h.text == "\x00line" {
		c.FillRect(Rect{left, h.y, r.Right() - 8 - left, 1}, t.Themed(Hex("#e4e8ef"), TwinFill))
		return
	}
	f, ink := t.SansFont(x.FzSize(12.5, 10.5), WeightBold), t.Themed(Hex("#1b2942"), TwinText)
	if !first {
		f, ink = t.SansFont(x.FzSize(11, 10.5), WeightNormal), t.Themed(Hex("#52647c"), TwinText)
	}
	TextCentered(c, f, ink, left, Rect{left, h.y, r.W, pageTaskHead}, h.text)
}

func (l *TaskList) paintPageTask(x *Ctx, c Canvas, s taskSpot) {
	t := x.Theme
	r, label, off := s.r, s.task.label(), s.task.off()
	hover := l.hover == s.task && !off
	name := IconFor(label)
	if name == "" {
		name = "go"
	}
	icon := func(at float64, col Color) {
		if HasIcon(name) {
			Icon(c, name, Rect{at + 1, r.Y + (r.H-14)/2, 14, 14}, col)
		}
	}
	if s.primary {
		bg, border, ink := t.Primary, t.PrimaryHover, t.OnPrimary
		if hover {
			bg, border = t.PrimaryHover, t.Themed(Hex("#1e40af"), TwinFill)
		}
		if off {
			bg, border, ink = t.Themed(Hex("#eef1f5"), TwinFill), t.Themed(Hex("#d6dce5"), TwinFill), t.Themed(Hex("#8a95a6"), TwinText)
		}
		c.FillRoundRect(r, 8, bg)
		c.StrokeRoundRect(r, 8, 1, border)
		f := t.SansFont(x.FzSize(12.5, 11.5), WeightSemibold)
		text := TextFits(c, f, label, r.W-26-22)
		at := r.X + (r.W-c.MeasureText(f, text).W-22)/2
		icon(at, ink)
		TextCentered(c, f, ink, at+22, r, text)
		return
	}
	ink, ic := t.Themed(Hex("#283247"), TwinText), t.Themed(Hex("#52647c"), TwinText)
	bg, border := t.Themed(Hex("#ffffff"), TwinFill), t.Themed(Hex("#e4e8ef"), TwinFill)
	if s.danger {
		ink, ic = t.Themed(Hex("#9b2c22"), TwinText), t.Themed(Hex("#c2413a"), TwinText)
		bg, border = t.Themed(Hex("#fff4f3"), TwinFill), t.Themed(Hex("#f1b3ad"), TwinFill)
	}
	if hover {
		c.FillRoundRect(r, 7, bg)
		c.StrokeRoundRect(r, 7, 1, border)
		if s.danger {
			ink = t.Themed(Hex("#b42318"), TwinText)
		} else {
			ink, ic = t.Themed(Hex("#101828"), TwinText), t.Primary
		}
	}
	if off { // .dp-tasks button:disabled is 45%, red ones too
		back := t.Themed(Hex("#f6f8fc"), TwinFill)
		ink, ic = Mix(ink, 0.45, back), Mix(ic, 0.45, back)
	}
	icon(r.X+9, ic)
	f := t.SansFont(x.FzSize(12.5, 10.5), 500)
	TextCentered(c, f, ink, r.X+29, r, TextFits(c, f, label, r.Right()-9-r.X-29))
}

// State is what is remembered for the pane now.
func (p *DetailsPane) State() PaneState {
	if p.page == nil {
		return PaneState{}
	}
	return p.page.store.PaneState()
}

// SetState changes what is remembered for the pane.
func (p *DetailsPane) SetState(s PaneState) {
	if p.page != nil {
		p.setState(s)
	}
}

// NewCountPill is the head's "N selected".
func NewCountPill(n int) Widget {
	return &bulkPill{fill: true, text: fmt.Sprintf("%d selected", n)}
}

// NewClearPill is the head's Clear button beside "N selected".
func NewClearPill(run func()) Widget {
	b := &bulkPill{text: "Clear", run: run}
	b.Focusable, b.Cursor, b.Label = true, CursorHand, "Clear"
	return b
}
