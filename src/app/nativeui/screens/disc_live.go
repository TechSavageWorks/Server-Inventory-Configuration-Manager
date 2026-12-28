package screens

import (
	"fmt"
	"math"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// ServerLive is Discovery > Servers > Collection progress (#tabCollection):
// This server's collection as it runs: the status line with its dot and
// elapsed time, the progress bar, the current step, the bundle notice, the
// recursive permissions panel with Skip remaining ACL exports, the four
// tiles (Estimated progress, Sections processed, Warnings, Errors), the
// Log (a right-side drawer, rule 330, with Find, the level, Follow live,
// Next issue, Copy and Clear view) and the actions after a collection.
type ServerLive struct {
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	// ShowView switches Servers' view; OpenReport shows Report Viewer.
	ShowView   func(id string)
	OpenReport func()
	Reset      func()

	ctx     *ui.Ctx
	st      *CollState
	log     []liveLine
	skipped bool // aclSkipPending

	dot      *statusDot
	title    *ui.Label
	message  *ui.Label
	elapsed  *ui.Label
	bar      *liveBar
	step     *ui.Label
	bundle   *ui.Label
	bundleB  *NoteBox
	acl      *NoteBox
	aclTitle *ui.Label
	aclText  *ui.Label
	aclHelp  *ui.Label
	aclSkip  *ui.Button
	tiles    []*liveTile
	logB     *ui.Button
	acts     map[string]*ui.Button
	errLine  *ui.Label
	logW     *liveLogPanel
	logClose func()
}

type liveLine struct{ text, level string }

// logSeverity is logSeverity.
func logSeverity(text string) string {
	u := strings.ToUpper(text)
	switch {
	case strings.Contains(u, "[ERROR]") || strings.Contains(u, "FAILED"):
		return "error"
	case strings.Contains(u, "[WARN]"):
		return "warn"
	case strings.Contains(u, "COMPLETED:") || strings.Contains(u, "SUCCESS"):
		return "good"
	}
	return "info"
}

// NewServerLive builds the view.
func NewServerLive(api API) *ServerLive {
	l := &ServerLive{api: api, Now: time.Now, acts: map[string]*ui.Button{}}
	l.errLine = discError()
	l.dot = &statusDot{}
	l.title = ui.Text("Ready", 13, ui.WeightBold, ui.ToneText)
	l.message = inked(ui.Text("No collection is running.", 10.5, ui.WeightNormal, ui.ToneMuted), "#718096")
	l.elapsed = ui.Text("00:00:00", 10.5, ui.WeightNormal, ui.ToneMuted)
	head := runHead(l.dot, l.title, l.message, l.elapsed)
	l.bar = &liveBar{Thin: true}
	l.step = bodyText("No active collector.", 12, ui.WeightNormal, "#1b2333")
	l.step.Mono, l.step.Wrap, l.step.LineHeight = true, true, 1.3
	stepBox := &NoteBox{Fill: ui.Hex("#f3f6fa"), Line: ui.Hex("#f3f6fa"), Pad: ui.Insets{Top: 7, Right: 8.4, Bottom: 7, Left: 8.4}}
	stepBox.Children = []ui.Widget{l.step}
	l.bundle = ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
	l.bundle.Wrap = true
	l.bundleB = &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	l.bundleB.Children = []ui.Widget{l.bundle}
	l.bundleB.Hidden = true

	l.aclTitle = ui.Text("Recursive permissions export", 12, ui.WeightBold, ui.ToneText)
	l.aclText = ui.Text("", 11.5, ui.WeightNormal, ui.ToneText)
	l.aclText.Wrap = true
	l.aclHelp = formHelp("")
	l.aclSkip = ui.SecondaryButton("Skip remaining ACL exports", "", l.skipACL)
	l.acl = &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 11, Right: 12, Bottom: 11, Left: 12}}
	l.acl.Children = []ui.Widget{ui.VBox(6, l.aclTitle, l.aclText, l.aclHelp, ui.HBox(0, l.aclSkip, ui.Spacer()))}
	l.acl.Hidden = true

	tiles := ui.HBox(16.4)
	for _, t := range [][3]string{{"Estimated progress", "all", "Show the whole log"}, {"Sections processed", "all", "Show every section in the log"},
		{"Warnings", "issues", "Show warnings and errors in the log"}, {"Errors", "error", "Show errors in the log"}} {
		lv := t[1]
		tw := &liveTile{Title: t[0], Value: "0"}
		tw.Focusable, tw.Cursor, tw.Tooltip = true, ui.CursorHand, t[2]
		tw.OnClick = func() { l.openLog(lv) }
		l.tiles = append(l.tiles, tw)
		tiles.Children = append(tiles.Children, tw)
	}
	tiles.Children = append(tiles.Children, ui.Spacer())
	l.logB = ui.SecondaryButton("Log", "lines", func() { l.openLog("") })
	l.logB.Height, l.logB.ExactHeight, l.logB.BodyInk, l.logB.PageFill = 24, true, true, true
	logRow := ui.HBox(0, l.logB, ui.Spacer())

	acts := ui.HBox(5.6)
	for _, a := range []struct{ id, text string }{{"cancel", "Cancel collection"}, {"diagnostics", "Open diagnostics"}, {"new", "New inventory"},
		{"report", "View report"}, {"folder", "Open output folder"}, {"zip", "Show ZIP archive"}} {
		id := a.id
		b := ui.SecondaryButton(a.text, "", func() { l.act(id) })
		l.acts[id] = b
		acts.Children = append(acts.Children, b)
	}
	acts.Children = append(acts.Children, ui.Spacer())
	acts.Wrap = true
	acts.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e5eaf0"), ui.TwinFill), BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 8}}
	}
	l.bar.Above, stepBox.Above, tiles.Above, logRow.Above, acts.Above = 17.8, 17.1, 18.5, 14, 15
	l.logW = newLiveLogPanel(l)
	card := ui.NewToolCard("Live collection", l.openAbout, l.errLine, head, l.bar, stepBox, l.bundleB, l.acl, tiles, logRow, acts)
	card.Grow = 1
	card.Body().Bleed = 4 // the dot's halo
	card.Body().GapFn = func(*ui.Ctx, ui.Widget) float64 { return 8 }
	l.Children = []ui.Widget{card}
	l.Grow = 1
	l.render()
	return l
}

func (l *ServerLive) onUI(fn func()) {
	if l.Post != nil {
		l.Post(fn)
	} else {
		fn()
	}
}

func (l *ServerLive) relayout() {
	if l.Relayout != nil {
		l.Relayout()
	} else if l.ctx != nil && l.ctx.UI != nil {
		l.ctx.UI.Layout()
	}
}

// Start and Stop are the view's: the state is read by Servers.
func (l *ServerLive) Start() {}
func (l *ServerLive) Stop()  {}

// AddLogs is appendLogs.
func (l *ServerLive) AddLogs(st *CollState) {
	for _, e := range st.Logs {
		l.log = append(l.log, liveLine{text: e.Text, level: logSeverity(e.Text)})
	}
	if len(st.Logs) > 0 {
		l.logW.changed()
	}
}

// ClearLogs is clearLogs.
func (l *ServerLive) ClearLogs() {
	l.log = nil
	l.logW.changed()
}

// SetState is renderState's part for this view.
func (l *ServerLive) SetState(st *CollState) {
	if l.st != nil && l.st.RunID != st.RunID {
		l.skipped = false
	}
	l.st = st
	l.render()
}

func formatElapsed(ms int64) string {
	if ms <= 0 {
		return "00:00:00"
	}
	t := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", t/3600, t/60%60, t%60)
}

func (l *ServerLive) render() {
	st := l.st
	if st == nil {
		st = &CollState{}
	}
	l.title.Text = st.Phase
	if l.title.Text == "" {
		l.title.Text = "Ready"
	}
	l.message.Text = st.Message
	switch {
	case st.Running:
		l.dot.State = "running"
	case st.Status == "success":
		l.dot.State = "success"
	case st.Status == "failed":
		l.dot.State = "failed"
	default:
		l.dot.State = ""
	}
	l.bar.Pct, l.bar.State = st.Progress, st.Status
	l.step.Text = st.CurrentStep
	if l.step.Text == "" {
		l.step.Text = "No active collector."
	}
	l.bundle.Text, l.bundleB.Hidden = st.Bundle, st.Bundle == ""
	if st.BundleFailed {
		l.bundleB.Fill, l.bundleB.Line = ui.Hex("#fff4f3"), ui.Hex("#f1b3ad")
	} else {
		l.bundleB.Fill, l.bundleB.Line = ui.Hex("#f5f8fd"), ui.Hex("#c9d6ea")
	}
	end := st.EndedAtUnixMs
	if end == 0 {
		end = l.Now().UnixMilli()
	}
	l.elapsed.Text = "00:00:00"
	if st.StartedAtUnixMs > 0 {
		l.elapsed.Text = formatElapsed(end - st.StartedAtUnixMs)
	}
	vals := []int{st.Progress, st.CompletedSteps, st.WarningCount, st.ErrorCount}
	for i, t := range l.tiles {
		t.Value = fmt.Sprint(vals[i])
		if i == 0 {
			t.Value += "%"
		}
	}
	// renderACLExport.
	a := st.ACLExport
	same := a.RunID != "" && a.RunID == st.RunID
	active := same && st.Running && a.State == "Running"
	l.acl.Hidden = !(same && (active || a.Incomplete || a.SkipRequested))
	switch {
	case active:
		l.aclTitle.Text = fmt.Sprintf("Recursive permissions: share %d of %d", a.ShareIndex, a.ShareCount)
	case a.Incomplete:
		l.aclTitle.Text = "Some permission exports are incomplete"
	default:
		l.aclTitle.Text = "Skipping remaining permission exports"
	}
	det := ""
	if a.ShareName != "" {
		det = a.ShareName + " — "
	}
	if active {
		det += fmt.Sprintf("Elapsed %ds / %ds limit", a.ElapsedSeconds, a.TimeoutSeconds)
	} else {
		det += a.State
	}
	if a.SkipRequested {
		det += " — skip requested"
	}
	l.aclText.Text = det
	if a.Incomplete {
		l.aclHelp.Text = "Timed-out, failed or skipped ACL files are incomplete and must not be treated as complete permission backups. Other inventory can continue."
	} else {
		l.aclHelp.Text = "This is one collection stage, not an estimate of files remaining. Skip stops only this run’s recursive permission exports; other inventory continues."
	}
	l.aclSkip.Hidden = !active
	l.aclSkip.Disabled = !active || a.SkipRequested || l.skipped
	l.aclSkip.Text = "Skip remaining ACL exports"
	if a.SkipRequested || l.skipped {
		l.aclSkip.Text = "Skip requested…"
	}
	l.acts["cancel"].Hidden = !st.Running
	l.acts["diagnostics"].Hidden = st.DiagnosticPath == ""
	l.acts["new"].Hidden = st.Running || st.Status == "idle" || st.Status == ""
	l.acts["report"].Hidden = !st.LoadedReportAvailable
	l.acts["folder"].Hidden = st.Running || st.PackagePath == ""
	l.acts["zip"].Hidden = st.Running || st.ZipPath == ""
}

func (l *ServerLive) act(id string) {
	post := func(path string, body map[string]any, then func()) {
		go func() {
			err := discPost(l.api, path, body, nil)
			l.onUI(func() {
				if err != nil {
					discSay(l.errLine, err.Error())
				} else {
					discSay(l.errLine, "")
					if then != nil {
						then()
					}
				}
				l.relayout()
			})
		}()
	}
	switch id {
	case "cancel":
		post("/api/cancel", map[string]any{}, nil)
	case "diagnostics", "folder", "zip":
		post("/api/open", map[string]any{"kind": id}, nil)
	case "new":
		post("/api/reset", map[string]any{}, func() {
			l.ClearLogs()
			if l.ShowView != nil {
				l.ShowView("server")
			}
		})
	case "report":
		if l.OpenReport != nil {
			l.OpenReport()
		}
	}
}

// skipACL is skipACLExport.
func (l *ServerLive) skipACL() {
	st := l.st
	if st == nil || !st.Running || st.ACLExport.RunID != st.RunID || st.ACLExport.State != "Running" || st.ACLExport.SkipRequested || l.skipped {
		return
	}
	l.skipped = true
	l.render()
	run := st.RunID
	go func() {
		err := discPost(l.api, "/api/skip-acl-export", map[string]any{"expectedRunId": run}, nil)
		l.onUI(func() {
			if l.st == nil || l.st.RunID != run {
				return
			}
			l.skipped = false
			if err != nil {
				discSay(l.errLine, err.Error())
			} else {
				l.st.ACLExport.SkipRequested = true
				discSay(l.errLine, "")
			}
			l.render()
			l.relayout()
		})
	}()
}

// openLog opens the Log drawer at level ("" keeps the level chosen).
func (l *ServerLive) openLog(level string) {
	if l.ctx == nil {
		return
	}
	if level != "" {
		l.logW.setLevel(level)
	}
	if l.logClose != nil {
		return
	}
	closeB := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("Execution log", l.logW.box, closeB)
	d.Width = ui.DrawerWide + 160
	d.OnClose = func() { l.logClose = nil }
	l.logClose = d.Open(l.ctx)
	closeB.OnClick = func() {
		if c := l.logClose; c != nil {
			l.logClose = nil
			c()
		}
	}
}

func (l *ServerLive) openAbout() {
	if l.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About Live collection", aboutBox("collection",
		discHelp("Live status from the embedded PowerShell collector for this server. You can switch views or pillars without interrupting collection.")), closeBtn)
	closeBtn.OnClick = d.Open(l.ctx)
}

func (l *ServerLive) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (l *ServerLive) Layout(x *ui.Ctx, rc ui.Rect) {
	l.ctx = x
	l.Bounds = rc
	l.Children[0].Layout(x, rc)
}

func (l *ServerLive) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &l.Node) }

func (l *ServerLive) Event(*ui.Ctx, *ui.Event) bool { return false }

// statusDot is .status-indicator: an 11 px dot in a soft 4 px ring.
type statusDot struct {
	ui.Node
	State string
}

var dotColors = map[string]ui.Color{"": ui.Hex("#98a5b7"), "running": ui.Hex("#2563eb"), "success": ui.Hex("#27a365"), "failed": ui.Hex("#c84b4b")}
var dotRings = map[string]ui.Color{"": ui.Hex("#eef0f4"), "running": ui.Hex("#dfe8fc"), "success": ui.Hex("#dff2e8"), "failed": ui.Hex("#f6e2e2")}

func (d *statusDot) Measure(*ui.Ctx, ui.Size) ui.Size { return ui.Size{W: 11, H: 11} }
func (d *statusDot) Layout(_ *ui.Ctx, r ui.Rect)      { d.Bounds = r }
func (d *statusDot) Event(*ui.Ctx, *ui.Event) bool    { return false }
func (d *statusDot) Paint(x *ui.Ctx, c ui.Canvas) {
	r := d.Bounds
	r = ui.Rect{X: r.X, Y: r.Y + (r.H-11)/2, W: 11, H: 11}
	c.FillRoundRect(r.Inset(ui.Uniform(-4)), 9.5, x.Theme.Themed(dotRings[d.State], ui.TwinFill))
	c.FillRoundRect(r, 5.5, dotColors[d.State])
}

// runHead is .status-header: the status dot, the run's title over its
// message, and its running time at the right (nil leaves that out).
func runHead(dot *statusDot, title, msg, age *ui.Label) ui.Widget {
	title.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#243249"), ui.TwinText) }
	h := ui.HBox(6.3, dot, grow(ui.VBox(2, title, msg)))
	if age != nil {
		age.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#5f6d80"), ui.TwinText) }
		h.Children = append(h.Children, age)
	}
	h.Align, h.Bleed = ui.AlignCenter, 4
	return h
}

// runDot is the dot's (and the bar's) state for a run's status.
func runDot(status string) string {
	switch status {
	case "running", "failed", "success":
		return status
	case "succeeded":
		return "success"
	}
	return ""
}

// liveBar is .progress-track with its fill: blue while running, green on
// success, red on failure.
type liveBar struct {
	ui.Node
	Pct   int
	State string
	// Thin is the collection's own 6 px bar (.col-prog-track).
	Thin bool
}

func (b *liveBar) Measure(_ *ui.Ctx, avail ui.Size) ui.Size {
	if b.Thin {
		return ui.Size{W: avail.W, H: 6}
	}
	return ui.Size{W: avail.W, H: 10}
}
func (b *liveBar) Layout(_ *ui.Ctx, r ui.Rect)   { b.Bounds = r }
func (b *liveBar) Event(*ui.Ctx, *ui.Event) bool { return false }
func (b *liveBar) Paint(x *ui.Ctx, c ui.Canvas) {
	r := b.Bounds
	rad, track := 5.0, ui.Hex("#e7ecf3")
	if b.Thin {
		rad, track = 3, ui.Hex("#f1f4f9")
	}
	trackFill := x.Theme.Themed(track, ui.TwinFill)
	if b.Thin && x.Theme.IsDark() {
		trackFill = x.Theme.Page().LineToken
	}
	c.FillRoundRect(r, rad, trackFill)
	if b.Pct > 0 {
		f := r
		f.W = math.Max(10, r.W*math.Min(100, float64(b.Pct))/100)
		col := ui.Hex("#2563eb")
		switch b.State {
		case "success":
			col = ui.Hex("#27a365")
		case "failed":
			col = ui.Hex("#c84b4b")
		}
		c.FillRoundRect(f, rad, col)
	}
}

// liveTile is .metric.metric-action: the label over the value; a click
// opens the log at the tile's level.
type liveTile struct {
	ui.Node
	Title, Value string
	OnClick      func()
	press        bool
}

func (t *liveTile) Measure(x *ui.Ctx, _ ui.Size) ui.Size {
	w := x.Measure(x.Theme.SansFont(11, 500), t.Title).W + 26
	return ui.Size{W: math.Max(128, math.Ceil(w)), H: 56}
}
func (t *liveTile) Layout(_ *ui.Ctx, r ui.Rect) { t.Bounds = r }
func (t *liveTile) Paint(x *ui.Ctx, c ui.Canvas) {
	r := t.Bounds
	th := x.Theme
	// .col-metric-tile names the :root tokens.
	fill, line := th.Page().Surface, th.Page().LineToken
	if x.Hovered(t) {
		fill, line = th.Themed(ui.Hex("#f8f9fb"), ui.TwinFill), th.Themed(ui.Hex("#cbd5e3"), ui.TwinFill)
	}
	c.FillRoundRect(r, 8, fill)
	c.StrokeRoundRect(r, 8, 1, line)
	c.Text(th.SansFont(11, 500), th.QuietInk(), r.X+13, r.Y+9, t.Title)
	c.Text(th.SansFont(18, ui.WeightSemibold), th.BodyInk(), r.X+13, r.Y+25.3, t.Value)
	if x.FocusVisible(t) {
		c.StrokeRoundRect(r.Inset(ui.Uniform(-2)), 10, 2, th.Primary)
	}
}

func (t *liveTile) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove, ui.MouseLeave:
		x.Invalidate()
	case ui.MouseDown:
		t.press = true
		return true
	case ui.MouseUp:
		if t.press && t.Bounds.Contains(e.Pos) && t.OnClick != nil {
			t.OnClick()
		}
		t.press = false
		return true
	case ui.KeyDown:
		if (e.Key == ui.KeyEnter || e.Key == ui.KeySpace) && t.OnClick != nil {
			t.OnClick()
			return true
		}
	}
	return false
}

// liveLogPanel is the Log's toolbar, count and view (.log-toolbar,
// .log-meta, #logView).
type liveLogPanel struct {
	l      *ServerLive
	box    *ui.Box
	find   *ui.TextField
	level  *ui.Select
	follow *ui.Checkbox
	next   *ui.Button
	copyB  *ui.Button
	count  *ui.Label
	view   *logView
	save   *logPane
	cursor int
}

func newLiveLogPanel(l *ServerLive) *liveLogPanel {
	p := &liveLogPanel{l: l, cursor: -1}
	p.find = ui.NewTextField("Find in log", func(string) { p.changed() })
	p.find.Search, p.find.FixedW = true, 220
	p.level = ui.NewSelect([]ui.Option{{Value: "all", Text: "All messages"}, {Value: "issues", Text: "Warnings and errors"}, {Value: "error", Text: "Errors only"}}, "all", func(string) { p.changed() })
	p.follow = &ui.Checkbox{Text: "Follow live", Checked: true, OnChange: func(bool) { p.changed() }}
	p.follow.Focusable, p.follow.Cursor = true, ui.CursorHand
	p.next = ui.SecondaryButton("Next issue", "", p.nextIssue)
	p.next.Tooltip = "Jump to the next warning or error"
	p.copyB = ui.SecondaryButton("Copy", "copy", p.copyShown)
	p.copyB.Tooltip = "Copy the messages currently shown"
	clear := ui.SecondaryButton("Clear view", "", func() { l.ClearLogs() })
	tools := ui.HBox(8, p.find, p.level, p.follow, p.next, p.copyB, clear)
	tools.Align, tools.Wrap = ui.AlignCenter, true
	p.count = formHelp("No messages yet")
	meta := ui.HBox(12, p.count, formHelp("Filtering does not change saved logs."), ui.Spacer())
	p.view = &logView{focus: -1}
	p.view.Grow = 1
	// #logView gets the bar of every log (logToolsAll): the messages shown.
	p.save = newLogPane("Execution log", l.api, func() *ui.Ctx { return l.ctx }, l.onUI)
	p.save.source = p.shownText
	p.box = ui.VBox(8, tools, meta, p.view, p.save.bar)
	p.box.Grow = 1
	p.changed()
	return p
}

func (p *liveLogPanel) setLevel(v string) {
	p.level.Value = v
	p.changed()
}

func (p *liveLogPanel) matches(ln liveLine) bool {
	q := strings.ToLower(p.find.Value)
	if q != "" && !strings.Contains(strings.ToLower(ln.text), q) {
		return false
	}
	switch p.level.Value {
	case "issues":
		return ln.level == "warn" || ln.level == "error"
	case "error":
		return ln.level == "error"
	}
	return true
}

// changed is filterLogs and updateLogCount.
func (p *liveLogPanel) changed() {
	var shown []int
	warn, errs := 0, 0
	for i, ln := range p.l.log {
		if p.matches(ln) {
			shown = append(shown, i)
		}
		switch ln.level {
		case "warn":
			warn++
		case "error":
			errs++
		}
	}
	p.view.lines, p.view.shown = p.l.log, shown
	if p.follow.Checked {
		p.view.toEnd = true
	}
	p.count.Text = "No messages yet"
	if len(p.l.log) > 0 {
		p.count.Text = fmt.Sprintf("%d of %d messages", len(shown), len(p.l.log))
	}
	p.level.Options[1].Text = fmt.Sprintf("Warnings and errors (%d)", warn+errs)
	p.level.Options[2].Text = fmt.Sprintf("Errors only (%d)", errs)
	p.next.Disabled = warn+errs == 0
	p.copyB.Disabled = len(shown) == 0
}

func (p *liveLogPanel) nextIssue() {
	n := len(p.view.shown)
	for step := 1; step <= n; step++ {
		i := (p.cursor + step) % n
		ln := p.l.log[p.view.shown[i]]
		if ln.level == "warn" || ln.level == "error" {
			p.cursor = i
			p.follow.Checked = false
			p.view.focus = i
			p.view.reveal = true
			p.count.Text = fmt.Sprintf("Issue: message %d of %d", p.view.shown[i]+1, len(p.l.log))
			return
		}
	}
	p.count.Text = "No warnings or errors match the current filter."
}

// shownText is the messages the filter leaves.
func (p *liveLogPanel) shownText() string {
	if p.view == nil {
		return ""
	}
	var b strings.Builder
	for _, i := range p.view.shown {
		b.WriteString(p.l.log[i].text)
		b.WriteString("\n")
	}
	return b.String()
}

func (p *liveLogPanel) copyShown() {
	discCopy(p.l.ctx, strings.Replace(p.shownText(), "\n", "\r\n", -1))
	p.copyB.Text = "Copied"
}

// logView is #logView: the dark log, one line a row, colored by level.
type logView struct {
	ui.Node
	lines  []liveLine
	shown  []int
	offset float64
	toEnd  bool
	focus  int
	reveal bool
}

const logRowH = 17

func (v *logView) Measure(_ *ui.Ctx, avail ui.Size) ui.Size { return ui.Size{W: avail.W, H: 120} }
func (v *logView) Layout(_ *ui.Ctx, r ui.Rect)              { v.Bounds = r }

func (v *logView) maxOff() float64 {
	return math.Max(0, float64(len(v.shown))*logRowH+24-v.Bounds.H)
}

func (v *logView) Paint(x *ui.Ctx, c ui.Canvas) {
	r := v.Bounds
	c.FillRoundRect(r, 8, ui.Hex("#111827"))
	c.StrokeRoundRect(r, 8, 1, ui.Hex("#202a3b"))
	if v.toEnd {
		v.offset, v.toEnd = v.maxOff(), false
	}
	if v.reveal {
		v.reveal = false
		v.offset = math.Max(0, float64(v.focus)*logRowH-r.H/3)
	}
	v.offset = math.Min(math.Max(0, v.offset), v.maxOff())
	c.PushClip(r.Inset(ui.Uniform(1)))
	f := x.Theme.MonoFont(11, ui.WeightNormal)
	cols := map[string]ui.Color{"info": ui.Hex("#d2d9e5"), "warn": ui.Hex("#f1cf77"), "error": ui.Hex("#ff9a9a"), "good": ui.Hex("#89d8ad")}
	first := int(v.offset / logRowH)
	for i := first; i < len(v.shown); i++ {
		y := r.Y + 12 + float64(i)*logRowH - v.offset
		if y > r.Bottom() {
			break
		}
		ln := v.lines[v.shown[i]]
		if i == v.focus && v.focus >= 0 {
			c.FillRect(ui.Rect{X: r.X + 4, Y: y - 1, W: r.W - 8, H: logRowH}, ui.Hex("#24324a"))
		}
		c.Text(f, cols[ln.level], r.X+13, y, ln.text)
	}
	c.PopClip()
}

func (v *logView) Event(x *ui.Ctx, e *ui.Event) bool {
	if e.Kind == ui.MouseWheel {
		if e.Ctrl() {
			return false // Ctrl+wheel zooms the window
		}
		v.offset -= e.Wheel * ui.WheelLine
		v.offset = math.Min(math.Max(0, v.offset), v.maxOff())
		x.Invalidate()
		return true
	}
	return false
}
