//go:build drivetoolkit

package main

// The window's Activity page (rule 466): how busy each drive is, which
// programs and files keep it busy, and why.

import (
	"fmt"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

type acScreen struct {
	view     acView
	asked    bool // Start was pressed once
	busy     bool // starting or stopping
	watched  bool
	disk     int // -1 for all
	files    bool
	span     int
	sel      string
	list     *ui.List
	ofFiles  bool // what the list shows
	order    map[string]int
	drives   *acCards
	title    *ui.Label
	text     *ui.Label
	err      string
	footNow  func()
	byKey    map[string]*acRow
	selected acRow // stays known when it leaves the list
}

func (s *mvScreen) watchStart() {
	h := &s.live
	if h.busy {
		return
	}
	h.busy, h.asked, h.err = true, true, ""
	h.view, h.sel, h.order, h.list = acView{}, "", nil, nil
	s.render()
	go func() {
		err := s.eng.WatchStart()
		s.Post(func() {
			h.busy = false
			if err != nil {
				h.err = err.Error()
			} else {
				h.view.Running = true
				s.followActivity()
			}
			s.render()
		})
	}()
}

func (s *mvScreen) watchStop() {
	h := &s.live
	if h.busy {
		return
	}
	h.busy = true
	a := h.ask()
	s.render()
	go func() {
		s.eng.WatchStop()
		v := s.eng.Watch(a)
		s.Post(func() {
			h.busy = false
			s.showActivity(v)
			s.render()
		})
	}()
}

func (h *acScreen) ask() acAsk { return acAsk{Disk: h.disk, Files: h.files, Span: h.span} }

// followActivity shows what is new once a second while it runs.
func (s *mvScreen) followActivity() {
	h := &s.live
	if h.watched {
		return
	}
	h.watched = true
	go func() {
		for {
			ask := make(chan acAsk, 1)
			s.Post(func() { ask <- h.ask() })
			a := <-ask
			v := s.eng.Watch(a)
			on := make(chan bool, 1)
			s.Post(func() {
				if h.ask() == a && !h.busy {
					s.showActivity(v)
				}
				if h.watched = v.Running; !v.Running && !h.busy && s.tab == mvTabLive {
					s.render()
				}
				on <- v.Running
			})
			if !<-on {
				return
			}
			mvRest(time.Second)
		}
	}()
}

// reask shows another choice at once, also after watching was stopped.
func (s *mvScreen) reask() {
	h := &s.live
	a := h.ask()
	h.order = nil
	go func() {
		v := s.eng.Watch(a)
		s.Post(func() {
			if h.ask() == a && !h.busy {
				s.showActivity(v)
				s.render()
			}
		})
	}()
	s.render()
}

// showActivity takes new numbers into the page without building it again, so
// that nothing under the pointer goes away.
func (s *mvScreen) showActivity(v acView) {
	h := &s.live
	build := len(v.Drives) != len(h.view.Drives) || v.Names != h.view.Names || v.Error != h.view.Error || v.Missed != h.view.Missed || v.Running != h.view.Running
	h.view, h.byKey = v, map[string]*acRow{}
	for i := range v.Rows {
		h.byKey[v.Rows[i].Key] = &v.Rows[i]
	}
	if r := h.byKey[h.sel]; r != nil {
		h.selected = *r
	}
	// While the pointer is on the list the rows keep their places.
	if held := h.list != nil && s.tab == mvTabLive && s.Ctx != nil && s.Ctx().Hovered(h.list); !held || h.order == nil {
		h.order = map[string]int{}
	}
	for _, r := range v.Rows {
		if _, ok := h.order[r.Key]; !ok {
			h.order[r.Key] = len(h.order)
		}
	}
	if s.tab != mvTabLive {
		return
	}
	if build || h.drives == nil {
		s.render()
		return
	}
	h.drives.drives = v.Drives
	h.title.Text, h.text.Text = acHeadline(v, h.disk)
	if h.footNow != nil {
		h.footNow()
	}
	s.Relay()
}

func (s *mvScreen) activityPage() (page, foot []ui.Widget) {
	h := &s.live
	h.drives, h.footNow = nil, nil
	if h.err != "" {
		page = append(page, ui.Notice("safetyWarn", h.err, ui.ToneBad))
	}
	if !h.asked || h.err != "" {
		return append(page, s.askFirst("See what your drives are doing", "This shows live which drive is busy, and which programs and files keep it busy. Watching reads nothing from the drives and changes nothing.", "Start watching", s.watchStart)), nil
	}
	v := h.view
	if len(v.Drives) == 0 {
		return append(page, mvText("Asking Windows about the drives…", 13, ui.WeightNormal, ui.ToneMuted)), nil
	}
	h.drives = &acCards{drives: v.Drives, picked: h.disk, hover: -1}
	h.drives.Focusable, h.drives.Label = true, "Drives"
	h.drives.pick = func(n int) {
		if h.disk == n {
			n = -1 // a second click shows all drives again
		}
		h.disk = n
		s.reask()
	}
	title, text := acHeadline(v, h.disk)
	h.title, h.text = mvText(title, 15, ui.WeightBold, ui.ToneText), mvText(text, 13, ui.WeightNormal, ui.ToneMuted)
	words := ui.VBox(2, h.title, h.text)
	words.Grow, words.Shrink = 1, true
	run := ui.SecondaryButton("Stop", "", s.watchStop)
	if !v.Running {
		run = ui.PrimaryButton("Start again", s.watchStart)
	}
	if h.busy {
		run.Disabled, run.Text = true, "One moment…"
	}
	page = append(page, h.drives, ui.HBox(12, words, run))
	if v.Error != "" {
		page = append(page, ui.Notice("safetyWarn", "Programs and files cannot be shown. "+v.Error, ui.ToneWarn))
	}
	if !v.Names {
		return page, nil
	}
	what := ui.NewSegSwitch([]string{"Programs", "Files"}, func(i int) {
		if h.files != (i == 1) {
			h.files, h.sel = i == 1, ""
			s.reask()
		}
	})
	if h.files {
		what.Active = 1
	}
	span := ui.NewSegSwitch([]string{"Now", "Last minute", "Since the start"}, func(i int) { h.span = i; s.reask() })
	span.Active = h.span
	bar := ui.HBox(10, what, span, ui.Spacer())
	if h.disk >= 0 {
		bar.Children = append(bar.Children, ui.NewLinkButton("Show all drives", func() { h.disk = -1; s.reask() }))
	}
	page = append(page, bar)
	if v.Missed {
		page = append(page, mvText("There was more going on than Windows could report, so some numbers are too low.", 12.5, ui.WeightNormal, ui.ToneWarn))
	}
	s.scroll.MinH = 440
	l := s.activityList()
	l.Grow, l.Shrink = 1, true
	return append(page, l), s.activityFoot()
}

func (h *acScreen) row(key string) *acRow {
	if r := h.byKey[key]; r != nil {
		return r
	}
	return &acRow{}
}

func (h *acScreen) onDrives(r *acRow) string {
	var out []string
	for i := range h.view.Drives { // in the order of the cards
		for _, n := range r.Drives {
			if d := &h.view.Drives[i]; d.Number == n {
				out = append(out, d.title())
			}
		}
	}
	return strings.Join(out, ", ")
}

func (s *mvScreen) activityList() *ui.List {
	h := &s.live
	if h.list != nil && h.ofFiles == h.files {
		h.list.Selected = h.sel
		return h.list
	}
	name, first := "Program", 190.0
	if h.files {
		name, first = "File", 220
	}
	l := ui.NewList([]*ui.ListColumn{
		{Key: "name", Title: name, Width: first, Weight: ui.WeightSemibold, Text: func(k string) string { return h.row(k).Name },
			Less: func(a, b string) bool { return strings.ToLower(h.row(a).Name) < strings.ToLower(h.row(b).Name) }},
		{Key: "share", Title: "Share of the work", Width: 130, Paint: func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
			const room = 38
			spShare(x, c, ui.Rect{X: r.X, Y: r.Y, W: r.W - room, H: r.H}, h.row(k).Share, x.Theme.Primary)
			f, text := x.Theme.SansFont(12, ui.WeightNormal), acPercent(h.row(k).Share)
			ui.TextCentered(c, f, x.Theme.Ink, r.Right()-c.MeasureText(f, text).W, r, text)
		}, Less: func(a, b string) bool { return h.order[a] > h.order[b] }},
		{Key: "read", Title: "Read", Width: 78, Right: true, Text: func(k string) string { return acAmount(h.row(k).Read) },
			Less: func(a, b string) bool { return h.row(a).Read < h.row(b).Read }},
		{Key: "write", Title: "Written", Width: 78, Right: true, Text: func(k string) string { return acAmount(h.row(k).Write) },
			Less: func(a, b string) bool { return h.row(a).Write < h.row(b).Write }},
		{Key: "drive", Title: "Drive", Width: 78, Text: func(k string) string { return h.onDrives(h.row(k)) }},
		{Key: "why", Title: "Why", Width: 330, Text: func(k string) string { return h.row(k).Why }},
	}, nil)
	l.Rows = func() []string {
		out := make([]string, len(h.view.Rows))
		for i := range h.view.Rows {
			out[i] = h.view.Rows[i].Key
		}
		return out
	}
	l.RowH, l.Squeeze = 28, 0.6
	l.SortKey, l.SortDesc, l.SortFixed = "share", true, true
	l.Empty = "Nothing uses the drives now."
	l.OnSelect = func(k string) { h.sel, h.selected = k, *h.row(k); s.render() }
	l.OnContext = func(k string, p ui.Point) {
		h.sel, h.selected = k, *h.row(k)
		s.render()
		ui.OpenRowMenu(s.Ctx(), p, s.activityMenu(h.selected), nil)
	}
	h.list, h.ofFiles = l, h.files
	return l
}

func acAmount(n int64) string {
	if n == 0 {
		return ""
	}
	return spSize(n)
}

func (s *mvScreen) activityMenu(r acRow) []ui.MenuItem {
	var out []ui.MenuItem
	if r.Real {
		out = append(out, ui.MenuItem{Text: "Show in Explorer", Icon: "external", Action: func() { s.showUsed(r) }},
			ui.MenuItem{Text: "Copy path", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), r.Path, "Path") }})
	}
	return append(out, ui.MenuItem{Text: "Copy name", Icon: "copy", Action: func() { ui.CopyNotice(s.Ctx(), r.Name, "Name") }})
}

func (s *mvScreen) showUsed(r acRow) {
	if err := s.eng.Show(r.Path); err != nil {
		s.shell.toast.Notice(err.Error(), true)
	}
}

// activityFoot tells about the picked row, always in the same place.
func (s *mvScreen) activityFoot() []ui.Widget {
	h := &s.live
	if h.sel == "" {
		tip := mvText("Click a program or file to see more about it. Click a drive to see only that one.", 12.5, ui.WeightNormal, ui.ToneMuted)
		tip.Grow, tip.Shrink = 1, true
		return []ui.Widget{tip}
	}
	name := ui.Text("", 13, ui.WeightSemibold, ui.ToneText)
	why, with := mvText("", 12.5, ui.WeightNormal, ui.ToneText), ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	name.Shrink, with.Shrink = true, true
	col := ui.VBox(1, name, why, with)
	col.Grow, col.Shrink = 1, true
	h.footNow = func() {
		r := h.selected
		name.Text = r.Name
		if h.files && r.Path != "" {
			name.Text = r.Path
		}
		name.Tooltip = name.Text
		why.Text = r.Why + "."
		word := "Uses most: "
		if h.files {
			word = "Used by: "
		}
		most := r.With
		if len(most) > 3 {
			most = most[:3]
		}
		with.Text, with.Tooltip = word+strings.Join(most, ", "), strings.Join(r.With, "\n")
	}
	h.footNow()
	out := []ui.Widget{col}
	if r := h.selected; r.Real {
		out = append(out, ui.SecondaryButton("Show in Explorer", "external", func() { s.showUsed(r) }))
	}
	return out
}

// acCards draws the drives side by side: how busy each is now and in the last
// minute. A click shows only that drive in the list.
type acCards struct {
	ui.Node
	drives []acDrive
	picked int
	hover  int
	pick   func(number int)
}

const (
	acCardW   = 214.0
	acCardH   = 112.0
	acCardGap = 10.0
)

func (g *acCards) across(w float64) int {
	n := int((w + acCardGap) / (acCardW + acCardGap))
	if n > len(g.drives) {
		n = len(g.drives)
	}
	if n < 1 {
		n = 1
	}
	return n
}

func (g *acCards) Measure(_ *ui.Ctx, a ui.Size) ui.Size {
	rows := math.Ceil(float64(len(g.drives)) / float64(g.across(a.W)))
	return ui.Size{W: a.W, H: rows*(acCardH+acCardGap) - acCardGap}
}

func (g *acCards) Layout(_ *ui.Ctx, r ui.Rect) { g.Bounds = r }

func (g *acCards) rect(i int) ui.Rect {
	n := g.across(g.Bounds.W)
	w := math.Min(340, (g.Bounds.W-acCardGap*float64(n-1))/float64(n))
	return ui.Rect{X: g.Bounds.X + float64(i%n)*(w+acCardGap), Y: g.Bounds.Y + float64(i/n)*(acCardH+acCardGap), W: w, H: acCardH}
}

func (g *acCards) at(p ui.Point) int {
	for i := range g.drives {
		if g.rect(i).Contains(p) {
			return i
		}
	}
	return -1
}

func (g *acCards) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove, ui.MouseLeave:
		n := -1
		if e.Kind == ui.MouseMove {
			n = g.at(e.Pos)
		}
		if n != g.hover {
			g.hover, g.Cursor, g.Tooltip = n, ui.CursorArrow, ""
			if n >= 0 {
				g.Cursor, g.Tooltip = ui.CursorHand, g.drives[n].about()
			}
			x.Invalidate()
		}
	case ui.MouseDown:
		if n := g.at(e.Pos); n >= 0 && e.Button == ui.ButtonLeft {
			g.pick(g.drives[n].Number)
			return true
		}
	case ui.KeyDown:
		at := -1
		for i := range g.drives {
			if g.drives[i].Number == g.picked {
				at = i
			}
		}
		switch e.Key {
		case ui.KeyArrowRight:
			at++
		case ui.KeyArrowLeft:
			at--
		default:
			return false
		}
		if at >= 0 && at < len(g.drives) {
			g.pick(g.drives[at].Number)
		}
		return true
	}
	return false
}

func (d *acDrive) about() string {
	out := []string{vmNonEmpty(d.Name, d.title()), fmt.Sprintf("Drive %d in Windows", d.Number)}
	if d.Wait > 0 {
		out = append(out, fmt.Sprintf("%.1f ms for each request", d.Wait))
	}
	if d.Queue > 0 {
		out = append(out, fmt.Sprintf("%d requests waiting", d.Queue))
	}
	return strings.Join(out, "\n")
}

func (d *acDrive) tone() ui.Tone {
	switch busy := acRecent(d.Past); {
	case d.Gone || busy < acQuiet:
		return ui.ToneMuted
	case busy >= 0.8:
		return ui.ToneWarn
	}
	return ui.ToneAccent
}

func (g *acCards) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	for i := range g.drives {
		d, r := &g.drives[i], g.rect(i)
		bg, line, w := t.Surface, t.LineToken, 1.0
		if d.Number == g.picked {
			bg, line, w = t.RowSelected, t.Primary, 2
		} else if i == g.hover {
			line = t.LineStrong
		}
		c.FillRoundRect(r, 8, bg)
		tone := d.tone().Color(t)
		plot := ui.Rect{X: r.X + 2, Y: r.Y + 74, W: r.W - 4, H: r.H - 76} // the last minute
		if n := len(d.Past); n > 1 {
			step := plot.W / float64(acKeep-1)
			var top []ui.Point
			for k, v := range d.Past {
				top = append(top, ui.Point{X: plot.Right() - float64(n-1-k)*step, Y: plot.Bottom() - 2 - v*(plot.H-4)})
			}
			area := append(append([]ui.Point{}, top...), ui.Point{X: plot.Right(), Y: plot.Bottom()}, ui.Point{X: top[0].X, Y: plot.Bottom()})
			fill := tone
			fill.A = 38
			c.PushClip(plot)
			c.FillPath([][]ui.Point{area}, fill)
			c.StrokePath([][]ui.Point{top}, 1.5, tone)
			c.PopClip()
		}
		c.StrokeRoundRect(r, 8, w, line)
		bold, small := t.SansFont(14, ui.WeightBold), t.SansFont(12, ui.WeightNormal)
		left, right := r.X+12, r.Right()-12
		state := acLevel(acRecent(d.Past))
		if d.Gone {
			state = "Disconnected"
		}
		big := ""
		if busy := acRecent(d.Past); !d.Gone && busy >= acQuiet {
			big = acPercent(busy)
		}
		bw := c.MeasureText(bold, big).W
		c.Text(bold, t.Ink, right-bw, r.Y+9, big)
		c.Text(bold, t.Ink, left, r.Y+9, ui.TextFits(c, bold, d.title(), right-left-bw-8))
		sw := c.MeasureText(small, state).W
		c.Text(small, tone, right-sw, r.Y+30, state)
		c.Text(small, t.Muted, left, r.Y+30, ui.TextFits(c, small, d.Name, right-left-sw-8))
		if !d.Gone && d.Read+d.Write >= 1000 {
			c.Text(small, t.Ink2, left, r.Y+50, "Reads "+acRate(d.Read)+"  ·  Writes "+acRate(d.Write))
		}
	}
	if x.FocusVisible(g) {
		c.StrokeRoundRect(ui.Rect{X: g.Bounds.X - 3, Y: g.Bounds.Y - 3, W: g.Bounds.W + 6, H: g.Bounds.H + 6}, 10, 1, t.Primary)
	}
}
