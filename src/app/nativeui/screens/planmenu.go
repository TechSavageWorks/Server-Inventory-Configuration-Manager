package screens

import (
	"fmt"
	"math"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// planAll is MP_ALL: Plan settings shows the counts of every plan at once.
// It is a view, not a plan: every action goes to each plan of its own.
const planAll = "*"

// allPlan is mpAllPlan: every plan's VMs and the sum of their counts.
func (s *PlanSettings) allPlan() *Plan {
	p := &Plan{ID: planAll, Name: "All plans"}
	for _, x := range s.state.Plans {
		p.Summary.add(x.Summary)
		p.VMs = append(p.VMs, x.VMs...)
	}
	return p
}

func (s *PlanSummary) add(o PlanSummary) {
	s.Total += o.Total
	s.Waiting += o.Waiting
	s.Copying += o.Copying
	s.Ready += o.Ready
	s.Testing += o.Testing
	s.Scheduled += o.Scheduled
	s.Done += o.Done
	s.Failed += o.Failed
	s.NotStarted += o.NotStarted
	s.Stopped += o.Stopped
	s.RolledBack += o.RolledBack
}

// isAll says that all plans show (mpIsAll).
func (s *PlanSettings) isAll() bool {
	return s.selected == planAll && s.state != nil && len(s.state.Plans) > 0
}

// syncEvery asks every plan that is not paused to sync, one after another
// (mpSync('all')).
func (s *PlanSettings) syncEvery() {
	var ids []string
	for _, p := range s.state.Plans {
		if !p.Paused {
			ids = append(ids, p.ID)
		}
	}
	var next func(errs []string)
	next = func(errs []string) {
		if len(ids) == 0 {
			s.status.Text, s.status.Tone = "Asked. Each VM syncs as soon as its plan can start it.", ui.ToneMuted
			if len(errs) > 0 {
				s.status.Text, s.status.Tone = strings.Join(errs, " "), ui.ToneBad
			}
			return
		}
		id := ids[0]
		ids = ids[1:]
		s.do(map[string]any{"action": "sync", "id": id, "vmIds": []string{}}, "Asking every VM to sync…", func(err error, _ map[string]any) {
			if err != nil {
				errs = append(errs, err.Error())
			}
			next(errs)
		})
	}
	if len(ids) > 0 {
		next(nil)
	}
}

// choosePlan is mpChoosePlan.
func (s *PlanSettings) choosePlan(id string) {
	s.selected = id
	s.status.Text = ""
	if s.Places != nil {
		s.Places.SetPick("plan", id)
	}
	s.apply()
	s.relayout()
}

// planMenu is #mpPlanMenu: a search over All plans and every plan, each
// with its state and how many VMs are cut over. The plans can be put in
// another order (rule 131).
type planMenu struct {
	ui.Box
	s      *PlanSettings
	search *ui.TextField
	list   *ui.Box
	scroll *ui.Scroll
	none   *ui.Label
	mover  *ui.TabMover
	close  func()
}

func (s *PlanSettings) openPick(x *ui.Ctx) *planMenu {
	if s.state == nil {
		return nil
	}
	m := &planMenu{s: s}
	m.Axis, m.Gap = ui.AxisColumn, 4
	m.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#c5d1e0"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Uniform(8 * x.Sp())}
	}
	m.search = ui.NewTextField("Find a plan or server", func(string) { m.fill(); m.s.relayout() })
	m.search.Label = "Find a plan"
	m.search.OnEnter = func() {
		if o := m.options(); len(o) > 0 {
			o[0].pick()
		}
	}
	m.list = ui.VBox(0)
	m.scroll = ui.NewScroll(m.list)
	m.none = inked(ui.Text("No plan matches.", 12, ui.WeightNormal, ui.ToneMuted), "#52647c")
	m.none.FzMin = 10.5
	m.Children = []ui.Widget{m.search, m.scroll, m.none}
	if s.Places != nil {
		m.mover = s.Places.TabMover("plans", func() []string {
			var ids []string
			for _, o := range m.plans() {
				ids = append(ids, o.id)
			}
			return ids
		}, func() []ui.Rect {
			var rs []ui.Rect
			for _, o := range m.plans() {
				rs = append(rs, o.Bounds)
			}
			return rs
		})
		move, reset := m.mover.Move, m.mover.Reset
		m.mover.Move = func(from, to int) { move(from, to); m.fill() }
		m.mover.Reset = func() { reset(); m.fill() }
	}
	m.fill()
	o := &ui.Overlay{Widget: m, Motion: ui.MotionMenu}
	m.close = func() {
		s.pick.open = false
		x.UI.CloseOverlay(o)
		x.Focus(s.pick)
	}
	o.Dismiss = m.close
	anchor := s.pick.Bounds
	o.Place = func(x *ui.Ctx, win ui.Rect) ui.Rect {
		w := math.Max(anchor.W, math.Min(560, 0.9*win.W))
		m.scroll.MaxH = math.Min(0.6*win.H, 420)
		h := math.Min(m.Measure(x, ui.Size{W: w, H: win.H}).H, win.H-16)
		return ui.Rect{X: math.Max(8, math.Min(anchor.X, win.W-8-w)), Y: math.Max(8, math.Min(anchor.Bottom()+4, win.H-8-h)), W: w, H: h}
	}
	s.pick.open = true
	x.UI.Open(o)
	x.Focus(m.search)
	return m
}

// fill lists what the search leaves (mpRenderPlanPick, mpPlanFilter).
func (m *planMenu) fill() {
	s := m.s
	q := strings.ToLower(strings.TrimSpace(m.search.Value))
	m.list.Children = nil
	add := func(p Plan, find, tip string) {
		if q != "" && !strings.Contains(strings.ToLower(find), q) {
			return
		}
		o := &planOption{m: m, id: p.ID, name: p.Name, on: p.ID == s.selected && s.form == nil}
		o.state, o.tone = PlanState(p.Summary, p.Paused)
		o.badge = fmt.Sprintf("%d/%d", p.Summary.Done, p.Summary.Total)
		o.Focusable, o.Cursor, o.Label, o.Tooltip = true, ui.CursorHand, p.Name, tip
		m.list.Children = append(m.list.Children, o)
	}
	if len(s.state.Plans) > 1 {
		add(*s.allPlan(), "all plans", "Every VM of every plan in one list")
	}
	ids := make([]string, len(s.state.Plans))
	for i, p := range s.state.Plans {
		ids[i] = p.ID
	}
	var saved []string
	if s.Places != nil {
		saved = s.Places.Order("plans")
	}
	for _, i := range ui.SavedOrder(ids, saved) {
		p := s.state.Plans[i]
		tip := fmt.Sprintf("%s: %d of %d VMs cut over", p.Name, p.Summary.Done, p.Summary.Total)
		if p.Summary.Failed > 0 {
			tip += ", " + p.Summary.failedText()
		}
		if p.Paused {
			tip += ", paused"
		}
		add(p, p.Name+" "+p.Server, tip)
	}
	m.none.Hidden = len(m.list.Children) > 0
	m.scroll.Hidden = !m.none.Hidden
}

func (m *planMenu) options() []*planOption {
	var out []*planOption
	for _, w := range m.list.Children {
		out = append(out, w.(*planOption))
	}
	return out
}

// plans are the options that can be moved: all but All plans.
func (m *planMenu) plans() []*planOption {
	o := m.options()
	if len(o) > 0 && o[0].id == planAll {
		o = o[1:]
	}
	return o
}

// step moves the focus from option i to its neighbor; before the first one
// is the search.
func (m *planMenu) step(x *ui.Ctx, i int) {
	o := m.options()
	if i < 0 {
		x.Focus(m.search)
		return
	}
	if i >= len(o) {
		i = len(o) - 1
	}
	if i >= 0 {
		x.Focus(o[i])
		m.scroll.Reveal(o[i].Bounds.Y-m.list.Bounds.Y, o[i].Bounds.Bottom()-m.list.Bounds.Y)
	}
}

// Event moves from the search into the list with the arrow keys.
func (m *planMenu) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.KeyDown && e.Key == ui.KeyArrowDown && x.Focused(m.search) {
		m.step(x, 0)
		return true
	}
	return m.Box.Event(x, e)
}

// planOption is .mp-plan-button.
type planOption struct {
	ui.Node
	m                            *planMenu
	id, name, state, tone, badge string
	on                           bool
}

func (o *planOption) pick() {
	o.m.close()
	o.m.s.choosePlan(o.id)
}

func (o *planOption) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	return ui.Size{W: avail.W, H: math.Max(32*x.Fz(), x.FzSize(12.5, 10.5)*1.45+8*x.Sp())}
}
func (o *planOption) Layout(_ *ui.Ctx, r ui.Rect) { o.Bounds = r }

func (o *planOption) Paint(x *ui.Ctx, c ui.Canvas) {
	t, r := x.Theme, o.Bounds
	bg, ink, w := ui.Hex("#ffffff"), ui.Hex("#1f2d3d"), ui.WeightNormal
	switch {
	case o.on:
		bg, ink, w = ui.Hex("#e6efff"), ui.Hex("#173e8f"), ui.WeightSemibold
	case x.Hovered(o) || x.Focused(o):
		bg = ui.Hex("#eef3fa")
	}
	c.FillRoundRect(r, 6, t.Themed(bg, ui.TwinFill))
	if o.id == planAll {
		c.FillRect(ui.Rect{X: r.X, Y: r.Bottom() - 1, W: r.W, H: 1}, t.Themed(ui.Hex("#e6ebf2"), ui.TwinFill))
	}
	pad, gap := 10*x.Sp(), 12*x.Sp()
	right := paintPlanBadge(x, c, r, r.Right()-pad, gap, o.badge, o.state, o.tone)
	f := t.SansFont(x.FzSize(12.5, 10.5), w)
	ui.TextCentered(c, f, t.Themed(ink, ui.TwinText), r.X+pad, r, ui.TextFits(c, f, o.name, right-r.X-pad))
	if i := o.index(); i >= 0 {
		o.m.mover.Paint(x, c, i, r, t.Themed(bg, ui.TwinFill))
	}
}

// index is the option's place among the plans that can be moved.
func (o *planOption) index() int {
	for i, p := range o.m.plans() {
		if p == o {
			return i
		}
	}
	return -1
}

func (o *planOption) Event(x *ui.Ctx, e *ui.Event) bool {
	if i := o.index(); i >= 0 && o.m.mover != nil && o.m.search.Value == "" && o.m.mover.Event(x, e, i) {
		return true
	}
	switch e.Kind {
	case ui.MouseDown:
		return true
	case ui.MouseUp:
		if e.Button == ui.ButtonLeft && o.Bounds.Contains(e.Pos) {
			o.pick()
		}
		return true
	case ui.KeyDown:
		at := 0
		for i, p := range o.m.options() {
			if p == o {
				at = i
			}
		}
		switch e.Key {
		case ui.KeyEnter, ui.KeySpace:
			o.pick()
		case ui.KeyArrowDown:
			o.m.step(x, at+1)
		case ui.KeyArrowUp:
			o.m.step(x, at-1)
		default:
			return false
		}
		return true
	}
	return false
}
