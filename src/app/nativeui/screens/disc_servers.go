package screens

import (
	"math"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Servers is Discovery > Servers: the .srv-switch "Server list | What to
// collect | Collection progress" over the view picked (showTool others,
// server or collection). The left bar opens the view used last (srvLast,
// Server list at first).
type Servers struct {
	ui.Node
	List  *ServerList
	Setup *ServerSetup
	Live  *ServerLive

	Places *Places
	// OpenReport shows Report Viewer (Reports area).
	OpenReport func()

	api      API
	post     func(func())
	mode     string
	sw       *srvSwitch
	on       bool
	stopPoll chan struct{}
	since    int
	mu       sync.Mutex
	last     string
}

// srvModes are the switch's views, in order.
var srvModes = []struct{ id, text string }{{"others", "Server list"}, {"server", "What to collect"}, {"collection", "Collection progress"}}

// NewServers builds the three views.
func NewServers(api API) *Servers {
	s := &Servers{mode: "others", api: api}
	s.List = NewServerList(api)
	s.Setup = NewServerSetup(api)
	s.Live = NewServerLive(api)
	s.sw = &srvSwitch{OnPick: func(id string) { s.Show(id) }}
	for _, m := range srvModes {
		s.sw.Items = append(s.sw.Items, m.text)
	}
	s.sw.Badges = []string{"", "", "Ready"}
	s.sw.Focusable, s.sw.Cursor, s.sw.hover = true, ui.CursorHand, -1
	s.List.ShowView = s.Show
	s.List.Scope = s.Setup.Scope
	s.List.StartLocal = s.Setup.StartCollection
	s.List.LocalBusy = s.Setup.Busy
	s.List.ScopeText = s.Setup.Summary
	s.List.OutputPath = s.Setup.Output
	s.Setup.Started = func() { s.Show("collection") }
	s.Live.ShowView = s.Show
	s.Live.Reset = s.Setup.Reset
	open := func() {
		if s.OpenReport != nil {
			s.OpenReport()
		}
	}
	s.List.OpenReport, s.Live.OpenReport = open, open
	s.Children = []ui.Widget{s.sw, s.List}
	return s
}

// collBadge is syncCollectionBadges' text.
func collBadge(st *CollState) string {
	switch {
	case st == nil:
		return "Ready"
	case st.Running:
		return "Running"
	case st.Status == "success":
		return "Complete"
	case st.Status == "failed":
		return "Failed"
	case st.Status == "canceled":
		return "Canceled"
	}
	return "Ready"
}

// SetPost sets the UI-thread poster and relayout of every view.
func (s *Servers) SetPost(post func(func()), relayout func()) {
	s.post = post
	s.List.Post, s.List.Relayout = post, relayout
	s.Setup.Post, s.Setup.Relayout = post, relayout
	s.Live.Post, s.Live.Relayout = post, relayout
}

// SetNow sets the clock (tests).
func (s *Servers) SetNow(now func() time.Time) { s.List.Now, s.Live.Now = now, now }

func (s *Servers) view(id string) discTool {
	switch id {
	case "server":
		return s.Setup
	case "collection":
		return s.Live
	}
	return s.List
}

// Prefer makes id the view the next Start shows, or shows it now when the
// tool is already open.
func (s *Servers) Prefer(id string) {
	if s.on {
		s.Show(id)
		return
	}
	s.mode = id
	if s.Places != nil {
		s.Places.SetPick("srv", id)
	}
}

// Mode is the view shown.
func (s *Servers) Mode() string { return s.mode }

// Show switches to view id (others, server or collection).
func (s *Servers) Show(id string) {
	if id != "server" && id != "collection" {
		id = "others"
	}
	if s.on && id != s.mode {
		s.view(s.mode).Stop()
	}
	s.mode = id
	for i, m := range srvModes {
		if m.id == id {
			s.sw.Active = i
		}
	}
	s.Children = []ui.Widget{s.sw, s.view(id)}
	if s.Places != nil {
		s.Places.SetPick("srv", id)
	}
	if s.on {
		s.view(id).Start()
	}
	s.relayout()
}

func (s *Servers) relayout() {
	if s.List.Relayout != nil {
		s.List.Relayout()
	}
}

// Start shows the view used last.
func (s *Servers) Start() {
	if s.on {
		return
	}
	s.on = true
	s.stopPoll = make(chan struct{})
	collPoll(s.api, s.stopPoll, func() int { s.mu.Lock(); defer s.mu.Unlock(); return s.since }, func(st *CollState, err error) {
		if err != nil {
			return
		}
		s.mu.Lock()
		if st.NextLogIndex > 0 {
			s.since = st.NextLogIndex
		}
		s.mu.Unlock()
		s.onUI(func() { s.State(st) })
	})
	if s.Places != nil {
		if m := s.Places.Pick("srv"); m != "" {
			s.mode = m
		}
	}
	s.Show(s.mode)
}

// Stop ends every view's reading.
func (s *Servers) Stop() {
	if !s.on {
		return
	}
	s.on = false
	s.List.Stop()
	s.Setup.Stop()
	s.Live.Stop()
	if s.stopPoll != nil {
		close(s.stopPoll)
		s.stopPoll = nil
	}
}

func (s *Servers) onUI(fn func()) {
	if s.post != nil {
		s.post(fn)
	} else {
		fn()
	}
}

// State is renderState for Servers: every view hears the state read, and
// a collection that starts, ends or fails shows Collection progress (a
// success opens Report Viewer), as the page's lastStatus does.
func (s *Servers) State(st *CollState) {
	s.sw.Badges[2] = collBadge(st)
	s.Live.AddLogs(st)
	s.List.SetLocal(&st.LocalState)
	s.Setup.SetState(st)
	s.Live.SetState(st)
	if s.last != st.Status {
		first := s.last == ""
		s.last = st.Status
		if !first && s.on {
			switch st.Status {
			case "running", "failed", "canceled":
				s.Show("collection")
			case "success":
				if s.OpenReport != nil {
					s.OpenReport()
				}
			}
		}
	}
	s.relayout()
}

func (s *Servers) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (s *Servers) Layout(x *ui.Ctx, rc ui.Rect) {
	s.Bounds = rc
	in := rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7})
	sz := s.sw.Measure(x, ui.Size{W: in.W, H: in.H})
	s.sw.Layout(x, ui.Rect{X: in.X, Y: in.Y, W: in.W, H: sz.H})
	top := sz.H + 8
	s.Children[1].Layout(x, ui.Rect{X: in.X, Y: in.Y + top, W: in.W, H: in.H - top})
}

func (s *Servers) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &s.Node) }

func (s *Servers) Event(*ui.Ctx, *ui.Event) bool { return false }

// srvSwitch is .srv-switch: a light tray (#f8f9fb, 1 px #e4e8ef, 8 px
// corners, 5 px padding) of buttons 6 px apart; the pressed one is white
// with a line and a soft shadow, semibold. A button may end in a muted
// .tab-badge (Collection progress' Ready, Running, Complete…).
type srvSwitch struct {
	ui.Node
	Items  []string
	Badges []string
	Active int
	OnPick func(id string)
	// OnIndex, when set, takes the pick by its place (.rep-subtabs).
	OnIndex func(i int)
	// ItemH is a button's height; 0 is 26.
	ItemH float64
	rects []ui.Rect
	hover int
}

func (w *srvSwitch) fonts(x *ui.Ctx, i int) (ui.Font, ui.Font) {
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightMedium)
	if i == w.Active {
		f.Weight = ui.WeightSemibold
	}
	return f, x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightMedium)
}

func (w *srvSwitch) itemW(x *ui.Ctx, i int) float64 {
	f, bf := w.fonts(x, i)
	tw := x.Measure(f, w.Items[i]).W
	if i < len(w.Badges) && w.Badges[i] != "" {
		tw += 4 + 4 + x.Measure(bf, w.Badges[i]).W
	}
	return math.Ceil(tw) + 22*x.Sp() + 2
}

func (w *srvSwitch) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	tw := 10.0 + 2
	for i := range w.Items {
		tw += w.itemW(x, i)
		if i > 0 {
			tw += 6
		}
	}
	h := w.ItemH
	if h == 0 {
		h = 26
	}
	return ui.Size{W: tw, H: h + 10 + 2}
}

func (w *srvSwitch) Layout(x *ui.Ctx, r ui.Rect) {
	w.Bounds = r
	w.rects = w.rects[:0]
	px := r.X + 6
	for i := range w.Items {
		iw := w.itemW(x, i)
		w.rects = append(w.rects, ui.Rect{X: px, Y: r.Y + 6, W: iw, H: r.H - 12})
		px += iw + 6
	}
}

func (w *srvSwitch) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	r := w.Bounds
	c.FillRoundRect(r, 8, t.Themed(ui.Hex("#f8f9fb"), ui.TwinFill))
	c.StrokeRoundRect(r, 8, 1, t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
	for i, it := range w.Items {
		if i >= len(w.rects) {
			break
		}
		b := w.rects[i]
		f, bf := w.fonts(x, i)
		col := t.Themed(ui.Hex("#52647c"), ui.TwinText)
		if i == w.Active {
			sh := b
			sh.Y++
			c.FillRoundRect(sh, 6, t.Themed(ui.Hex("#eceff4"), ui.TwinFill))
			c.FillRoundRect(b, 6, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
			c.StrokeRoundRect(b, 6, 1, t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill))
			col = t.Themed(ui.Hex("#101828"), ui.TwinText)
		} else {
			darkViewEdge(t, c, b)
		}
		if i != w.Active && i == w.hover && x.Hovered(w) {
			col = t.Themed(ui.Hex("#101828"), ui.TwinText)
		}
		px := b.X + 11*x.Sp() + 1
		ui.TextCentered(c, f, col, px, b, it)
		if i < len(w.Badges) && w.Badges[i] != "" {
			px += c.MeasureText(f, it).W + 4 + 2
			if t.IsDark() {
				bw := c.MeasureText(bf, w.Badges[i]).W + 4
				bh := math.Round(15.2 * x.Fz())
				c.FillRoundRect(ui.Rect{X: px - 2, Y: b.Y + (b.H-bh)/2, W: bw, H: bh}, bh/2, t.Themed(ui.Hex("#e8edf4"), ui.TwinFill))
			}
			ui.TextCentered(c, bf, t.Themed(ui.Hex("#8a95a6"), ui.TwinText), px, b, w.Badges[i])
		}
		if i == w.Active && x.FocusVisible(w) {
			c.StrokeRoundRect(b.Inset(ui.Uniform(-2)), 8, 2, t.Primary)
		}
	}
}

// darkViewEdge is a view of the switch that isn't chosen: see-through in
// light, but with the older rule's fill and edge in the dark look (.vm-view).
func darkViewEdge(t ui.Theme, c ui.Canvas, r ui.Rect) {
	if t.IsDark() {
		c.FillRoundRect(r, 6, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
		c.StrokeRoundRect(r, 6, 1, t.Themed(ui.Hex("#cfd8e4"), ui.TwinFill))
	}
}

func (w *srvSwitch) at(p ui.Point) int {
	for i, r := range w.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

func (w *srvSwitch) pick(i int) {
	if i < 0 || i >= len(w.Items) || i == w.Active {
		return
	}
	w.Active = i
	if w.OnIndex != nil {
		w.OnIndex(i)
	}
	if w.OnPick != nil {
		w.OnPick(srvModes[i].id)
	}
}

func (w *srvSwitch) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if h := w.at(e.Pos); h != w.hover {
			w.hover = h
			x.Invalidate()
		}
		return w.hover >= 0
	case ui.MouseLeave:
		w.hover = -1
		x.Invalidate()
	case ui.MouseDown:
		return w.at(e.Pos) >= 0
	case ui.MouseUp:
		if i := w.at(e.Pos); i >= 0 {
			w.pick(i)
			return true
		}
	case ui.KeyDown:
		switch e.Key {
		case ui.KeyArrowRight:
			w.pick(w.Active + 1)
		case ui.KeyArrowLeft:
			w.pick(w.Active - 1)
		default:
			return false
		}
		return true
	}
	return false
}
