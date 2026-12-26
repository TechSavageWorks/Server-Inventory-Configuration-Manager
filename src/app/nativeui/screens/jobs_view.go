package screens

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// API is what a screen needs from the app: the same /api/ routes the page
// calls, with the session token (engine.Client).
type API interface {
	Get(ctx context.Context, path string, out any) error
	Post(ctx context.Context, path string, body, out any) error
}

// Jobs is the native Build & Move > Jobs screen (#tabServers, allservers.go):
// the stage tiles, the toolbar, the one-line list and the pinned details pane.
type Jobs struct {
	planHeads map[string]*planHeadRow // the headings of the list (planHead)
	ui.Node
	api API
	// Post runs fn on the UI thread (win32.Window.Post).
	Post func(fn func())
	// Relayout lays the window out again and repaints.
	Relayout func()
	Now      func() time.Time

	mu    sync.Mutex
	state *JobsState
	// openFor is an asOpenFor waiting for the next read.
	openFor *jobsOpen
	// vs is this computer's live move plan (GET /api/repl/volsync): the
	// drives copied as files for the job it is bound to.
	vs *VSState
	// vss is the Shadow Copy answers the Drive Inspector read.
	vss *vssCache
	// OpenReplicateJob shows a job in Replicate servers (rpOpenJob), the
	// Drive Inspector's Open in Replicate servers.
	OpenReplicateJob func(agent, job string)
	// OpenRunbook opens Runbook and network map from Plan settings.
	OpenRunbook func()
	// CanGrow says whether Extend target drive… works for a job now, GrowDrive
	// opens it (growJobInfo and growJobDrive of Replicate servers).
	CanGrow   func(agent, job string) bool
	GrowDrive func(x *ui.Ctx, agent, job string)
	// OpenTask opens the tool a task row belongs to (asListClick's task
	// branch: shares, files|<job>, diskcopy, sql, dc, convert), given the
	// row key without "task:".
	OpenTask func(which string)
	// OpenAgent and OpenMove are the page's Open on an agent row (Replicate
	// servers, with a new job when it has none) and on a Move VMs row.
	OpenAgent func(agent string, newJob bool)
	OpenMove  func(vm string)
	// OpenRollback shows a cutover in Roll back (vaOpenRollback).
	OpenRollback func(id string)
	// OpenSettings opens Help > Settings at a tab (production, vddk).
	OpenSettings func(tab string)
	// OnRows gets every /api/servers answer's rows (the status bar's
	// activity, activityCounts).
	OnRows func(rows []JobRow)
	// OpenInDiscovery shows a VM in Virtualization Platforms.
	OpenInDiscovery func(name string)
	// OpenGuest opens Prepare and fix up preset on a new VM and the Hyper-V
	// host it runs on (vmGuestTargetNewVm, then showTool('guest')).
	OpenGuest func(vm, host string)
	// vssWin is the open Shadow Copies window (tests).
	vssWin *VSSWindow
	// planConfirmLast is the last /api/plans confirmation (tests).
	planConfirmLast *planConfirmUI
	// whereWin and dynWin are the open placement windows (tests).
	whereWin *WhereWindow
	dynWin   *DynWindow
	// signInWin is the open Sign in window (tests).
	signInWin *SignInWindow
	loadErr   string
	// actErr is the last action's refusal, shown at the top of the details
	// pane until the next action or another row is picked.
	actErr string
	// note is the last action's plain answer (Install agents), shown the
	// same way.
	note string
	busy bool
	// dock is the row under the details pane: how many servers are ticked
	// and the last action on many servers (#asBar, #asBulkLine).
	dock jobsDock

	filter, text, method string
	// pickLabel and pickKeys are asPlanPick: a Plan settings count shown
	// in the list (rule 356), with the filter bar's label.
	pickLabel string
	pickKeys  map[string]bool
	fbar      *NoteBox
	bar       *ui.Box
	fbarText  *ui.Label
	fbarLabel *ui.Label
	// Places is the remembered places shared with the page (columns,
	// the Jobs or Servers view); nil keeps nothing.
	Places    *Places
	colChoice map[string]bool
	// fixAt is where each row's fix button was last drawn.
	fixAt              map[string]ui.Rect
	tiles              *ui.StageTiles
	view               *ui.SegSwitch
	search             *ui.TextField
	stateSel, movedSel *ui.Select
	list               *ui.List
	srv                *ui.List
	groups             []ServerGroup
	servers            bool
	pane               *ui.DetailsPane
	body               *ui.Box
	tasks              *ui.TaskList
	keys               []string
	byKey              map[string]JobRow
	stop               chan struct{}
	// bg is set while Background reads every 30 s.
	bg  bool
	ctx *ui.Ctx
	// meter measures each disk's speed between reads (rpMeasure); insp
	// is the open Drive Inspector.
	meter *RateMeter
	insp  *DriveInspector
	// rx is this computer's receiver (vmware.receiver of /api/state),
	// read only while the Drive Inspector shows.
	rx *ReceiverNow
	// plansMore and after are the plans (/api/plans) and the fix-ups and
	// role checks behind plan VM rows (asMpVm, rowWork, mpRowHint).
	plansMore *PlansMore
	after     *AfterCutover
	// acBusy holds the after-cutover buttons whose request is out.
	acBusy map[string]bool
	// rbWin is the open Roll back window (tests); confirmStyle is Help >
	// Settings' confirmation style (none hides the tick box).
	rbWin *RBWindow
	// cpb is .cp-banner: kept checkpoints that need the user.
	cpb *cpBanner
	hvw *hvWaits
	// svcWin is the open service picker (tests).
	svcWin *SvcPicker
	// logWin is the open VM log (tests).
	logWin       *VMLogWindow
	consoles     *Consoles
	confirmStyle string
}

// NewJobs builds the screen; call Start to begin reading /api/servers.
func NewJobs(api API) *Jobs {
	j := &Jobs{api: api, Now: time.Now, byKey: map[string]JobRow{}, fixAt: map[string]ui.Rect{}}
	var tiles []*ui.StageTile
	for _, s := range Stages {
		tiles = append(tiles, &ui.StageTile{Key: s.ID, Label: s.Label, Sub: s.Sub, Value: "0"})
	}
	j.tiles = ui.NewStageTiles(tiles...)
	j.tiles.OnPick = func(id string) {
		for _, s := range Stages {
			if s.ID == id {
				j.filter = s.Filter
				if id == "all" {
					j.filter = ""
				}
			}
		}
		j.stateSel.Value = j.filter
		j.refresh()
	}
	j.view = ui.NewSegSwitch([]string{"Jobs", "Servers"}, func(i int) { j.setMode(i == 1) })
	j.view.Tips = []string{"Every configured migration and replication job", "Every server any job uses, or that has an agent or was read in, with its connection"}
	j.search = ui.NewTextField("Filter servers", func(s string) { j.text = strings.TrimSpace(s); j.refresh() })
	j.search.Search, j.search.FixedW = true, 200
	j.stateSel = ui.NewSelect(stateOptions, "", func(v string) { j.filter = v; j.refresh() })
	j.stateSel.PageLook, j.stateSel.FixedW = true, 64
	j.movedSel = ui.NewSelect(movedOptions, "", func(v string) { j.method = v; j.refresh() })
	j.movedSel.PageLook, j.movedSel.FixedW = true, 90
	bar := ui.HBox(6, j.view, j.search, j.stateSel, j.movedSel,
		ui.SecondaryButton("Plan settings", "props", func() { j.openPlanSettings() }), ui.SecondaryButton("History", "migHistory", func() { j.openHistory() }),
		ui.Spacer(), ui.SecondaryButton("Columns…", "columns", func() { j.openColumns() }), reportsBtn(func() { j.openReports() }))
	bar.Align = ui.AlignCenter
	// Wrap is only for a window narrower than the page's own toolbar needs.
	bar.Wrap, bar.RowGap = true, 6
	j.bar = bar

	j.fbarText = ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
	j.fbarText.Shrink = true
	j.fbarLabel = ui.Text("", 12.5, ui.WeightBold, ui.ToneText)
	showAll := ui.NewLinkButton("Show all", func() { j.clearFilters() })
	j.fbar = &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea")}
	j.fbar.Children = []ui.Widget{ui.HBox(4, j.fbarLabel, j.fbarText, showAll, ui.Spacer())}
	j.fbar.Pad = ui.Insets{Top: 4, Right: 10, Bottom: 4, Left: 10}
	j.fbar.Hidden = true

	j.list = ui.NewList(j.columns(), func() []string { return j.keys })
	remember(j.list, "asTable", func() *Places { return j.Places })
	j.list.Checks, j.list.RowH, j.list.Grow = true, 35, 1
	j.list.Empty = "Nothing here yet."
	j.attachPlans()
	j.list.OnSelect = func(string) { j.actErr, j.note = "", ""; j.showPane() }
	j.list.OnChecked = func() { j.showPane(); j.relayout() }
	j.srv = ui.NewList(j.serverColumns(), func() []string {
		keys := make([]string, len(j.groups))
		for i, g := range j.groups {
			keys[i] = g.Key
		}
		return keys
	})
	remember(j.srv, "sdSrvTable", func() *Places { return j.Places })
	j.srv.RowH, j.srv.Grow, j.srv.Hidden = 28.2, 1, true
	j.srv.Empty = "Nothing here yet."
	j.srv.OnSelect = j.pickServer

	j.body = ui.VBox(8)
	j.tasks = &ui.TaskList{}
	j.pane = ui.NewDetailsPane(j.body, j.tasks)
	j.pane.Remember(&placePane{places: func() *Places { return j.Places }, key: "as"}, j.relayout)
	rowMenus{ctx: func() *ui.Ctx { return j.ctx }, list: j.list, pane: j.pane, std: stdJobs, def: regexp.MustCompile(`^Open\b`), consoles: j.Consoles}.attach()

	gap := func(h float64) ui.Widget { g := ui.Spacer(); g.Base().Grow, g.Base().FixedH = 0, h; return g }
	j.cpb = newCpBanner(func() { j.OpenCheckpoints(j.ctx) })
	cpWrap := ui.VBox(0, j.cpb, gap(8))
	j.cpb.wrap, cpWrap.Hidden = cpWrap, true
	// #asHvConnect: the Hyper-V hosts the plans wait to connect to.
	j.hvw = newHvWaits(j.api, j.onUI, j.relayout)
	root := ui.VBox(0, j.hvw, cpWrap, j.tiles, gap(16), bar, gap(8), j.fbar, gap(16), j.list, j.srv, gap(8), j.pane, j.newDock())
	root.Style.Padding = ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}
	j.Children = []ui.Widget{root}
	j.Grow = 1
	return j
}

var stateOptions = func() []ui.Option {
	o := []ui.Option{{Value: "", Text: "State"}}
	for _, s := range Stages[1:6] {
		o = append(o, ui.Option{Value: s.Filter, Text: s.Label, Group: "Stages"})
	}
	for _, s := range [][2]string{{"bucket:active", "Active / Copying"}, {"bucket:ready", "Ready / In sync"}, {"bucket:attention", "Needs you"}, {"bucket:testing", "Testing & Scheduled"}, {"bucket:done", "Cut over / Done"}} {
		o = append(o, ui.Option{Value: s[0], Text: s[1], Group: "Summary groups"})
	}
	for _, s := range [][2]string{{"notconfigured", "Not configured"}, {"agent", "Agent, no job"}, {"unreachable", "Not answering"}, {"seeding", "Initial copy"}, {"atcutover", "Copies at cutover"}, {"insync", "In sync"}, {"syncing", "Syncing"}, {"behind", "Behind"}, {"paused", "Paused"}, {"testing", "Testing"}, {"scheduled", "Cutover scheduled"}, {"cuttingover", "Cutting over"}, {"cutover", "Cut over"}, {"rolledback", "Rolled back"}, {"failed", "Failed"}, {"running", "Running"}, {"finished", "Finished"}} {
		o = append(o, ui.Option{Value: s[0], Text: s[1], Group: "Granular states"})
	}
	return o
}()

var movedOptions = []ui.Option{{Value: "", Text: "Moved by"}, {Value: "job", Text: "Agent replication"}, {Value: "plan", Text: "Migration plans"}, {Value: "move", Text: "Move VMs"}, {Value: "vm", Text: "Not configured"}, {Value: "task", Text: "Conversions, restores, shares, SQL and DC"}}

// stateTone is asStateClass: the state chip's color.
var stateTone = map[string]ui.ChipTone{"rolledback": ui.ChipWarning, "insync": ui.ChipGood, "syncing": ui.ChipActive, "cutover": ui.ChipGood, "seeding": ui.ChipActive, "cuttingover": ui.ChipActive, "behind": ui.ChipWarning, "testing": ui.ChipWarning, "unreachable": ui.ChipWarning, "failed": ui.ChipDanger}

func (j *Jobs) row(k string) JobRow { return j.byKey[k] }

func (j *Jobs) columns() []*ui.ListColumn {
	text := func(f func(JobRow) string) func(string) string { return func(k string) string { return f(j.row(k)) } }
	server := &ui.ListColumn{Key: "server", Title: "Server", Width: 188, Mono: true, Weight: ui.WeightSemibold, Text: text(func(r JobRow) string { return r.Name })}
	server.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		r := j.row(k)
		f := x.Theme.MonoFont(12.5, ui.WeightSemibold)
		roles := RoleList(r)
		badgeW := 0.0
		var chips []*ui.Chip
		for _, role := range roles {
			if _, ok := ui.RoleKinds[role]; !ok {
				continue
			}
			ch := ui.NewRoleBadge(role, false)
			s := ch.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)})
			chips = append(chips, ch)
			badgeW += s.W + 6
		}
		name := ui.TextFits(c, f, r.Name, math.Max(40, cell.W-badgeW-4))
		ui.TextCentered(c, f, x.Theme.Ink, cell.X, cell, name)
		px := cell.X + c.MeasureText(f, name).W + 6
		for _, ch := range chips {
			s := ch.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)})
			if px+s.W > cell.Right() {
				break
			}
			ch.Layout(x, ui.Rect{X: px, Y: cell.Y + (cell.H-s.H)/2, W: s.W, H: s.H})
			ch.Paint(x, c)
			px += s.W + 6
		}
	}
	stage := &ui.ListColumn{Key: "stage", Title: "Stage", Width: 202,
		Text: text(func(r JobRow) string { return StageLabel[StageOf(r)] }),
		Less: func(a, b string) bool { return stageSort(j.row(a)) < stageSort(j.row(b)) }}
	stage.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		row := j.row(k)
		st, ny := StageOf(row), NeedsYou(row)
		ci := indexOf(StageOrder, st)
		y := r.Y + (r.H-5)/2
		for i := 0; i < 6; i++ {
			col := x.Theme.LineStrong
			switch {
			case row.State == "finished" || i < ci:
				col = x.Theme.Success
			case i == ci && ny:
				col = x.Theme.Warning
			case i == ci:
				col = x.Theme.Primary
			}
			c.FillRoundRect(ui.Rect{X: r.X + float64(i)*14, Y: y, W: 12, H: 5}, 2.5, col)
		}
		ui.TextCentered(c, x.Theme.SansFont(12.5, ui.WeightNormal), x.Theme.Ink, r.X+88, r, StageLabel[st])
	}
	now := &ui.ListColumn{Key: "now", Title: "Now", Width: 359, Text: text(nowText)}
	now.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		row := j.row(k)
		text, _ := j.rowFix(row)
		if b, ok := paintNow(x, c, row, r, text); ok {
			j.fixAt[k] = b
		} else {
			delete(j.fixAt, k)
		}
	}
	now.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		b, ok := j.fixAt[k]
		if !ok || !b.Contains(p) {
			return false
		}
		if _, run := j.rowFix(j.row(k)); run != nil {
			run()
			return true
		}
		return false
	}
	last := &ui.ListColumn{Key: "last", Title: "Last copy", Width: 214, Mono: true, Text: text(func(r JobRow) string { return LastText(r, j.Now()) })}
	last.Paint = func(x *ui.Ctx, c ui.Canvas, k string, r ui.Rect) {
		row := j.row(k)
		paintLast(x, c, row, LastText(row, j.Now()), r)
	}
	return []*ui.ListColumn{
		server,
		{Key: "method", Title: "How it moves", Width: 169, Text: text(HowText)},
		stage,
		now,
		last,
		{Key: "wave", Title: "Wave / plan", Width: 180, Text: text(func(r JobRow) string { return WaveText(r, j.state) })},
		{Key: "next", Title: "Next", Width: 150, Hidden: true, Text: text(func(r JobRow) string { return j.nextText(r) })},
		j.cutoverColumn(),
	}
}

// cutoverColumn is the Cutover column: when the row was cut over, or a
// warning chip with the time a cutover is set for.
func (j *Jobs) cutoverColumn() *ui.ListColumn {
	txt := func(r JobRow) (string, bool) {
		switch {
		case r.State == "cutover" && rpTime(r.CutOver) != "":
			return FmtWhen(r.CutOver, j.Now(), false), false
		case Scheduled(r):
			return "At " + FmtWhen(r.CutoverAt, j.Now(), false), true
		}
		return "", false
	}
	c := &ui.ListColumn{Key: "cutover", Title: "Cutover", Hidden: true, Text: func(k string) string { s, _ := txt(j.row(k)); return s }}
	c.Paint = func(x *ui.Ctx, cv ui.Canvas, k string, r ui.Rect) {
		s, chip := txt(j.row(k))
		if s == "" {
			return
		}
		if chip {
			ch := ui.NewChip(s, ui.ChipWarning)
			sz := ch.Measure(x, ui.Size{W: r.W, H: r.H})
			ch.Layout(x, ui.Rect{X: r.X, Y: r.Y + (r.H-sz.H)/2, W: math.Min(sz.W, r.W), H: sz.H})
			ch.Paint(x, cv)
			return
		}
		f := x.Theme.SansFont(12.5, ui.WeightNormal)
		ui.TextCentered(cv, f, x.Theme.Text, r.X, r, ui.TextFits(cv, f, s, r.W))
	}
	return c
}

func stageSort(r JobRow) string {
	ny := "1"
	if NeedsYou(r) {
		ny = "0"
	}
	return fmt.Sprint(indexOf(StageOrder, StageOf(r))) + ny
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// Start reads /api/servers now and every 4 s while the screen shows, as the
// page does (asLoad).
func (j *Jobs) Start() {
	if j.stop != nil && !j.bg {
		return
	}
	j.Stop()
	if j.Places != nil {
		go func() {
			if j.Places.Load() != nil {
				return
			}
			j.onUI(func() {
				j.applyCols()
				if j.Places.Pick("migView") == "servers" {
					j.setMode(true)
				}
			})
		}()
	}
	j.poll(4 * time.Second)
}

// Background reads /api/servers every 30 s while another screen shows, as
// the page's own timer does, so the status bar's Network now and the
// activity keep their figures.
func (j *Jobs) Background() {
	if j.stop != nil && j.bg {
		return
	}
	j.Stop()
	j.bg = true
	j.poll(30 * time.Second)
}

func (j *Jobs) poll(every time.Duration) {
	j.stop = make(chan struct{})
	stop := j.stop
	go func() {
		for {
			j.load()
			select {
			case <-stop:
				return
			case <-time.After(every):
			}
		}
	}()
}

// Stop ends the reading.
func (j *Jobs) Stop() {
	if j.stop != nil {
		close(j.stop)
		j.stop = nil
	}
	j.bg = false
}

func (j *Jobs) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st JobsState
	err := j.api.Get(ctx, "/api/servers", &st)
	vs, vsErr := j.readVolsync(ctx, st)
	rx, after, rxErr := j.readAfterCutover(ctx, st)
	pm, pmErr := j.readPlansMore(ctx, st)
	apply := func() {
		j.hvw.refresh(j.Post)
		if rxErr == nil {
			j.rx, j.after = rx, after
			if after != nil {
				j.cpb.sync(after.Checkpoints, j.Now())
			}
			if after != nil {
				j.confirmStyle = after.ConfirmStyle
				noteConfirmStyle(after.ConfirmStyle)
			}
		}
		if pmErr == nil {
			j.plansMore = pm
		}
		if err != nil {
			j.loadErr = err.Error()
		} else {
			j.loadErr = ""
			j.SetState(&st)
		}
		if vsErr == nil {
			j.vs = vs
		}
		j.refresh()
		j.tellRefused()
		if err == nil && j.openFor != nil {
			o := *j.openFor
			j.openFor = nil
			j.applyOpenFor(o)
		}
	}
	if j.Post != nil {
		j.Post(apply)
	} else {
		apply()
	}
}

// SetState takes a new /api/servers answer (on the UI thread).
func (j *Jobs) SetState(st *JobsState) {
	j.state = st
	j.byKey = map[string]JobRow{}
	for i, r := range st.Rows {
		r = j.withPlan(r)
		st.Rows[i] = r
		j.byKey[r.Key] = r
	}
	if j.OnRows != nil {
		j.OnRows(st.Rows)
	}
}

// refresh recomputes the tiles, the shown rows and the pane.
func (j *Jobs) refresh() {
	var rows []JobRow
	total := 0
	if j.state != nil {
		rows, total = j.state.Rows, j.state.Summary.Total
	}
	counts, need, failed := StageCounts(rows, total)
	for i, s := range Stages {
		tile := j.tiles.Tiles[i]
		n := counts[s.ID]
		tile.Value = fmt.Sprint(n)
		tile.Zero = n == 0
		tile.Need = ""
		if k := need[s.ID]; k > 0 && s.ID != "all" && s.ID != "attention" {
			tile.Need = fmt.Sprintf("%d needs you", k)
			if k > 1 {
				tile.Need = fmt.Sprintf("%d need you", k)
			}
		}
		if s.ID == "attention" {
			tile.Alert = n > 0
			tile.Sub = s.Sub
			if n > 0 {
				tile.Sub = "Blocked across stages"
			}
			_ = failed
		}
	}
	sel := "all"
	for _, s := range Stages {
		if s.Filter == j.filter {
			sel = s.ID
		}
	}
	j.tiles.Selected = sel
	j.groups = ServerGroups(rows)
	j.keys = j.keys[:0]
	for _, r := range rows {
		if j.pickMatch(r) && TileMatch(j.filter, r) && MethodMatch(j.method, r) && TextMatch(j.text, r) {
			j.keys = append(j.keys, r.Key)
		}
	}
	j.fbar.Hidden = !(j.filter != "" || j.method != "" || j.text != "" || j.pickKeys != nil)
	if !j.fbar.Hidden {
		label := j.pickLabel
		if label == "" {
			label = "Filtered"
			if j.filter != "" {
				label = optionText(stateOptions, j.filter)
			}
		}
		j.fbarLabel.Text = label + ":"
		j.fbarText.Text = plural(len(j.keys), "server") + " of " + formatCount(len(rows)) + "."
	}
	if j.list.Selected == "" || j.byKey[j.list.Selected].Key == "" || !contains(j.keys, j.list.Selected) {
		j.list.Selected = j.firstPick()
	}
	// The open Drive Inspector follows its row (refreshDriveInspector).
	if n := j.insp; n != nil {
		if r, ok := j.byKey[n.row]; ok && r.Key != "" {
			n.refresh(r)
		} else if n.close != nil {
			n.close()
		}
	}
	j.showPane()
	if j.Relayout != nil {
		j.Relayout()
	}
}

// firstPick is asPaneRender's default: the first row that needs attention,
// else the first row shown.
func (j *Jobs) firstPick() string {
	for _, k := range j.list.Order() {
		r := j.byKey[k]
		if r.State == "failed" || r.State == "unreachable" {
			return k
		}
	}
	for _, k := range j.list.Order() {
		if !ui.IsGroupRow(k) {
			return k
		}
	}
	if len(j.keys) > 0 {
		return j.keys[0]
	}
	return ""
}

func contains(list []string, s string) bool { return indexOf(list, s) >= 0 }

// actionLabels are asAppendSingleRowActions' buttons that run at once.
var quickActions = []struct{ act, text, icon, tip string }{
	{"sync", "Sync now", "sync", "Copies the changes of %s now"},
	{"pause", "Pause", "pause", "Holds syncs and any scheduled cutover of %s only"},
	{"resume", "Resume", "play", "Carries on with %s only"},
	{"cancelcutover", "Cancel scheduled cutover", "", "Cancels the scheduled cutover of %s"},
}

// formActions open the page's own forms; the native forms come in a later
// stage, so the tasks show and say so.
var formActions = []struct{ act, text, icon string }{
	{"cutover", "Cut over…", "cutover"},
	{"install", "Install agent…", ""},
	{"createjob", "Create replication job…", ""},
	{"test", "Test failover…", "test"},
	{"endtest", "End test…", ""},
	{"wave", "Set wave…", ""},
}

func (j *Jobs) relayout() {
	if j.Relayout != nil {
		j.Relayout()
	}
}

// ticked is asSelected: the ticked rows still in the list.
func (j *Jobs) ticked() []JobRow {
	var out []JobRow
	for _, k := range j.list.Order() {
		if j.list.Checked[k] {
			out = append(out, j.byKey[k])
		}
	}
	// asSelected: a ticked row the filter hides stays selected, after the
	// shown ones (showBulk names it and offers to unselect it).
	if j.state != nil {
		shown := map[string]bool{}
		for _, k := range j.keys {
			shown[k] = true
		}
		for _, r := range j.state.Rows {
			if j.list.Checked[r.Key] && !shown[r.Key] {
				out = append(out, j.byKey[r.Key])
			}
		}
	}
	return out
}

// hiddenTicked is the ticked rows the filter hides now.
func (j *Jobs) hiddenTicked(sel []JobRow) []JobRow {
	shown := map[string]bool{}
	for _, k := range j.keys {
		shown[k] = true
	}
	var out []JobRow
	for _, r := range sel {
		if !shown[r.Key] {
			out = append(out, r)
		}
	}
	return out
}

// bulkActs are asActs: what the ticked rows can do together.
var bulkActs = []struct{ act, text, tip string }{
	{"install", "Install agents", "Install the replication agent on the selected servers through PowerShell remoting (Windows) or SSH (Linux)"},
	{"createjob", "Create replication jobs", "Create one job per selected server with the agent and no job, all to one receiver"},
	{"sync", "Sync now", "Start a round for each selected server now"},
	{"pause", "Pause", "Pause the selected jobs and plan VMs (only those VMs; the rest of their plans carry on)"},
	{"resume", "Resume", "Resume the selected jobs and plan VMs (only those VMs)"},
	{"test", "Test failover", "Start an isolated test VM from each selected server's copy"},
	{"endtest", "End test", "Remove the test VMs of the selected servers"},
	{"wave", "Set wave", "Put the selected servers in a cutover wave"},
	{"cutover", "Cut over", "Cut the selected servers over now or at a time, wave by wave"},
	{"cancelcutover", "Cancel scheduled cutover", "Cancel the scheduled cutover of the selected servers"},
}

// applies is asApplies: the rows an action applies to.
func applies(act string, rows []JobRow) []JobRow {
	var out []JobRow
	for _, r := range rows {
		if contains(r.Actions, act) {
			out = append(out, r)
		}
	}
	return out
}

// showBulk is asPaneRender with several ticked rows: "N servers selected",
// the rows by plan, and every action with how many rows it applies to.
func (j *Jobs) showBulk(sel []JobRow) {
	j.pane.SetHead(plural(len(sel), "server")+" selected", "")
	j.pane.SetStrip(nil)
	by := map[string][]string{}
	var groups []string
	for _, r := range sel {
		g := r.GroupName
		if g == "" {
			g = "Not in a plan"
		}
		if _, ok := by[g]; !ok {
			groups = append(groups, g)
		}
		by[g] = append(by[g], r.Name)
	}
	var lines []ui.Widget
	for _, g := range groups {
		k, v := ui.Text(g, 12, ui.WeightSemibold, ui.ToneMuted), ui.Text(strings.Join(by[g], ", "), 12, ui.WeightNormal, ui.ToneText)
		k.Base().FixedW, v.Base().Grow = 140, 1
		lines = append(lines, ui.HBox(8, k, v))
	}
	if hid := j.hiddenTicked(sel); len(hid) > 0 {
		var names []string
		for _, r := range hid {
			names = append(names, r.Name)
		}
		t := ui.Text(fmt.Sprintf("%s hidden by the filter: %s.", formatCount(len(hid)), strings.Join(names, ", ")), 12, ui.WeightNormal, ui.ToneWarn)
		t.Wrap = true
		drop := ui.NewLinkButton("Unselect the hidden ones", func() {
			for _, r := range j.hiddenTicked(j.ticked()) {
				delete(j.list.Checked, r.Key)
			}
			j.showPane()
			j.relayout()
		})
		lines = append(lines, mpRow(t, drop))
	}
	note := ui.Text("Pick an action in Tasks. It runs one server after another and skips any it does not apply to, saying why.", 12, ui.WeightNormal, ui.ToneMuted)
	note.Wrap = true
	if j.actErr != "" {
		lines = append([]ui.Widget{ui.Text(j.actErr, 12, ui.WeightSemibold, ui.ToneBad)}, lines...)
	}
	if j.note != "" {
		lines = append([]ui.Widget{formHelp(j.note)}, lines...)
	}
	j.body.Children = append(lines, note)
	j.tasks.Head, j.tasks.Primary, j.tasks.Danger, j.tasks.Also = "", nil, nil, nil
	var tasks []*ui.Task
	for _, a := range bulkActs {
		a := a
		list := applies(a.act, sel)
		t := &ui.Task{Text: fmt.Sprintf("%s (%d)", a.text, len(list)), Tooltip: a.tip, Disabled: len(list) == 0, Sel: true}
		switch {
		case nativeForms[a.act]:
			t.OnClick = func() { j.openForm(a.act, list) }
		default:
			keys := keysOf(list)
			t.OnClick = func() { j.runKeys(a.act, keys) }
		}
		tasks = append(tasks, t)
	}
	add := j.addPlanTask(sel)
	add.Sel = true
	tasks = append(tasks, add)
	j.tasks.Groups = []ui.TaskGroup{{Name: "For the selected", Tasks: tasks}}
}

// actionName is an action's button words, for its error.
func actionName(act string) string {
	for _, a := range bulkActs {
		if a.act == act {
			return a.text
		}
	}
	switch act {
	case "resumecutover":
		return "Cut over now"
	case "oldvm":
		return "Change the old VM"
	}
	return ""
}

func (j *Jobs) showPane() {
	j.syncDock()
	if sel := j.ticked(); len(sel) > 1 {
		j.showBulk(sel)
		return
	}
	r, ok := j.byKey[j.list.Selected]
	if !ok {
		j.pane.SetHead("Nothing selected", "")
		j.pane.SetStrip(nil)
		msg := "Pick a server in the list to see its messages, actions and details here."
		if j.loadErr != "" {
			msg = "The list could not be read: " + j.loadErr
		}
		j.body.Children = []ui.Widget{ui.Text(msg, 12, ui.WeightNormal, ui.ToneMuted)}
		j.tasks.Primary, j.tasks.Groups, j.tasks.Danger, j.tasks.Also = nil, nil, nil, nil
		return
	}
	chips := []ui.Widget{ui.NewChip(r.StateText, stateTone[r.State])}
	for _, role := range RoleList(r) {
		if _, ok := ui.RoleKinds[role]; ok {
			chips = append(chips, ui.NewRoleBadge(role, true))
		}
	}
	j.pane.SetHead(r.Name, HowText(r), chips...)
	st, ny := StageOf(r), NeedsYou(r)
	ci := indexOf(StageOrder, st)
	path := &ui.StagePath{Steps: []string{"Discover", "Plan", "Replicate", "Cut over", "Verify", "Protect"}}
	for i, id := range StageOrder {
		s := ui.StageTodo
		switch {
		case i < ci:
			s = ui.StageDone
		case i == ci && ny:
			s = ui.StageNeed
		case i == ci:
			s = ui.StageNow
		}
		if id == "verify" && i == ci && r.State == "finished" {
			s = ui.StageDone
		}
		path.States = append(path.States, s)
	}
	if r.State == "finished" {
		path.States = append(path.States, ui.StageNow)
	}
	j.pane.SetStrip(path)
	var lines []ui.Widget
	if j.actErr != "" {
		lines = append(lines, ui.Text(j.actErr, 12, ui.WeightSemibold, ui.ToneBad))
	}
	if j.note != "" {
		lines = append(lines, formHelp(j.note))
	}
	lines = append(lines, j.reasonLines(r)...)
	if r.CutoverBlocked != "" {
		lines = append(lines, ui.Text(r.CutoverBlocked, 12, ui.WeightNormal, ui.ToneWarn))
	}
	if r.CutoverMissed != "" && !strings.Contains(r.Reason, r.CutoverMissed) {
		l := ui.Text(r.CutoverMissed, 12, ui.WeightNormal, ui.ToneWarn)
		l.Wrap = true
		lines = append(lines, l)
	}
	if r.Attention != "" {
		lines = append(lines, ui.Text(r.Attention, 12, ui.WeightNormal, ui.ToneWarn))
	}
	if r.Kind == "job" {
		lines = append(lines, j.jobBody(r)...)
	} else {
		for _, f := range j.facts(r) {
			if f[1] != "" {
				k, v := ui.Text(f[0], 12, ui.WeightSemibold, ui.ToneMuted), ui.Text(f[1], 12, ui.WeightNormal, ui.ToneText)
				k.Base().FixedW, v.Base().Grow = 110, 1
				lines = append(lines, ui.HBox(8, k, v))
			}
		}
		if r.Kind == "plan" {
			lines = append(lines, j.planStateLines(r)...)
			lines = append(lines, j.planVMFacts(r)...)
			if rb := j.rckBox(r); rb != nil {
				lines = append(lines, rb)
			}
		}
	}
	j.body.Children = lines
	j.tasks.Head = "Next step"
	j.tasks.Primary = nil
	var acts, later []*ui.Task
	for _, a := range formActions {
		if contains(r.Actions, a.act) {
			t := &ui.Task{Text: a.text, Icon: a.icon, Disabled: true, Tooltip: "Opens in the current window for now; the native form comes in a later stage."}
			if nativeForms[a.act] {
				act, row := a.act, r
				t.Disabled, t.Tooltip = false, ""
				t.OnClick = func() { j.openForm(act, []JobRow{row}) }
			}
			if j.tasks.Primary == nil && (a.act == "cutover" || a.act == "install" || a.act == "createjob") {
				j.tasks.Primary = t
				continue
			}
			later = append(later, t)
		}
	}
	if t := j.openTask(r); t != nil {
		// With a next step of its own, the row's Open sits under More.
		open := &acts
		for _, a := range []string{"cutover", "install", "createjob", "test", "sync"} {
			if contains(r.Actions, a) {
				open = &later
			}
		}
		*open = append(*open, t)
	}
	for _, a := range quickActions {
		// Sync now keeps its place beside Pause and Resume, so no button moves
		// under the pointer when the job is paused or a round starts (rule 413).
		if a.act == "sync" && !contains(r.Actions, "sync") && (contains(r.Actions, "pause") || contains(r.Actions, "resume")) {
			acts = append(acts, &ui.Task{Text: a.text, Icon: a.icon, Disabled: true, Tooltip: syncOffWhy(contains(r.Actions, "resume"))})
			continue
		}
		if contains(r.Actions, a.act) {
			a, key, name := a, r.Key, r.Name
			if a.act == "cancelcutover" && r.CutoverMissed != "" {
				a.text, a.tip = "Clear the missed time", "Forgets the missed time of %s. Copies carry on."
			}
			acts = append(acts, &ui.Task{Text: a.text, Icon: a.icon, Tooltip: fmt.Sprintf(a.tip, name), OnClick: func() { j.run(a.act, key) }})
		}
	}
	acts = append(acts, j.planVMTasks(r)...)
	j.tasks.Danger = j.planVMDanger(r)
	j.tasks.Also = j.comingTasks(r)
	if t := j.historyTask(r); t != nil {
		later = append(later, t)
	}
	if r.Kind != "plan" {
		later = append(later, j.addPlanTask([]JobRow{r}))
	}
	j.tasks.Groups = nil
	if len(acts) > 0 {
		j.tasks.Groups = append(j.tasks.Groups, ui.TaskGroup{Name: "Actions", Tasks: acts})
	}
	if len(later) > 0 {
		j.tasks.Groups = append(j.tasks.Groups, ui.TaskGroup{Name: "More", Tasks: later})
	}
	if vm := j.vmTasks(r); len(vm) > 0 {
		j.tasks.Groups = append(j.tasks.Groups, ui.TaskGroup{Name: "This VM", Tasks: vm})
	}
}

// TaskTool is the tool a task row opens (asListClick): restores and
// server moves open Restore and move roles (on a package or a live move,
// Restore.OpenFrom).
func TaskTool(which string) string {
	switch {
	case which == "restore" || which == "servermove":
		return "restore"
	case which == "diskcopy":
		return "diskcopy"
	case which == "sql" || strings.HasPrefix(which, "sql:"):
		return "sqlmove"
	case which == "dc" || strings.HasPrefix(which, "dc:"):
		return "dcmove"
	case strings.HasPrefix(which, "files|"):
		return "files"
	case which == "shares":
		return "shares"
	}
	return "convert"
}

// openTask is the row's Open (the page's data-as-open button).
func (j *Jobs) openTask(r JobRow) *ui.Task {
	switch {
	case r.Kind == "job" && j.OpenReplicateJob != nil:
		return &ui.Task{Text: "Open job", Tooltip: "Open " + r.Name + " in Replicate servers", OnClick: func() { j.OpenReplicateJob(r.Agent, r.Job) }}
	case r.Kind == "agent" && j.OpenAgent != nil:
		return &ui.Task{Text: "Open", Tooltip: "Open " + r.Name + " in Replicate servers", OnClick: func() { j.OpenAgent(r.Agent, r.State == "agent") }}
	case r.Kind == "move" && j.OpenMove != nil:
		return &ui.Task{Text: "Open in Move VMs", Tooltip: "Open " + r.Name + " in Move VMs", OnClick: func() { j.OpenMove(r.VM) }}
	case r.Kind == "vm" && j.OpenInDiscovery != nil:
		return &ui.Task{Text: "Open VM", Tooltip: "Open " + r.Name + " in Virtualization Platforms", OnClick: func() { j.OpenInDiscovery(r.VM) }}
	}
	which := strings.TrimPrefix(r.Key, "task:")
	if r.Kind != "task" || j.OpenTask == nil || TaskTool(which) == "" {
		return nil
	}
	return &ui.Task{Text: "Open", Tooltip: "Open " + r.Name + " in its own tool", OnClick: func() { j.OpenTask(which) }}
}

// syncOffWhy is syncOffWhy: why Sync now is off.
func syncOffWhy(paused bool) string {
	if paused {
		return "Paused. Press Resume first."
	}
	return "Not now: a copy is already running or another step comes first."
}

// run posts one row's action, as asPost({action, keys}) does, then reads
// the list again.
func (j *Jobs) run(action, key string) { j.runKeys(action, []string{key}) }

func (j *Jobs) runKeys(action string, keys []string) {
	if j.busy {
		return
	}
	j.busy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err := j.api.Post(ctx, "/api/servers", map[string]any{"action": action, "keys": keys}, nil)
		done := func() {
			j.busy = false
			j.actErr, j.note = "", ""
			if err != nil {
				j.actErr = action + ": " + err.Error()
			} else {
				j.bulkStarted(action, keys)
			}
			if err != nil {
				if name := actionName(action); name != "" {
					j.actErr = name + " did not run: " + err.Error()
				}
			}
			j.showPane()
			j.relayout()
		}
		if j.Post != nil {
			j.Post(done)
		} else {
			done()
		}
		j.load()
	}()
}

// sortedKeys is for tests.
func (j *Jobs) sortedKeys() []string {
	out := append([]string{}, j.keys...)
	sort.Strings(out)
	return out
}

func (j *Jobs) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (j *Jobs) Layout(x *ui.Ctx, r ui.Rect) {
	j.Bounds = r
	j.ctx = x
	j.fitBar(x, r.W-15)
	j.Children[0].Layout(x, r)
}

// fitBar gives the search box its 200 px, 84 on a window 1024 px wide or
// less (the page's rule), and less still before a button would be cut off.
func (j *Jobs) fitBar(x *ui.Ctx, w float64) {
	want := 200.0
	if ww := x.WindowSize().W; ww > 0 && ww <= 1024 {
		want = 84
	}
	used, n := 0.0, 0
	for _, c := range j.bar.Children {
		if c.Base().Hidden {
			continue
		}
		n++
		if c != ui.Widget(j.search) {
			used += ui.MeasureOf(x, c, ui.Size{W: math.Inf(1), H: 28}).W
		}
	}
	left := w - used - j.bar.Gap*float64(n-1)
	j.search.FixedW = math.Max(64, math.Min(want, math.Floor(left)))
}

func (j *Jobs) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &j.Node) }

func (j *Jobs) Event(*ui.Ctx, *ui.Event) bool { return false }

// nextText is asNextText.
func (j *Jobs) nextText(r JobRow) string {
	switch r.State {
	case "cutover":
		return ""
	case "paused":
		return "Paused"
	case "testing":
		return "After the test"
	}
	if rpTime(r.NextSync) != "" {
		return FmtWhen(r.NextSync, j.Now(), false)
	}
	return ""
}

// facts are the details pane's facts for a row other than a job
// (asPaneRender's dpFacts): wave, how it moves, last copy, next sync,
// cutover and details.
func (j *Jobs) facts(r JobRow) [][2]string {
	wave := "No wave"
	if r.Wave > 0 {
		wave = fmt.Sprint(r.Wave)
	}
	last := "Never"
	if rpTime(r.LastSync) != "" {
		last = FmtWhen(r.LastSync, j.Now(), false)
	}
	if r.LagSeconds >= 0 && rpTime(r.LastSync) != "" {
		last += "  " + asAge(float64(r.LagSeconds)) + " old"
	}
	next := j.nextText(r)
	if next == "" {
		next = "None"
	}
	cut := "Not scheduled"
	switch {
	case r.State == "cutover" && rpTime(r.CutOver) != "":
		cut = "Cut over " + FmtWhen(r.CutOver, j.Now(), false)
	case r.State == "cutover":
		cut = "Cut over"
	case Scheduled(r):
		cut = "Scheduled " + FmtWhen(r.CutoverAt, j.Now(), false)
	}
	return [][2]string{{"Wave", wave}, {"Moved by", r.Method}, {"Last copy", last}, {"Next sync", next}, {"Cutover", cut}, {"Details", r.Detail}}
}

// asAge is the page's asAge.
func asAge(sec float64) string {
	switch {
	case sec < 60:
		return "under a minute"
	case sec < 3600:
		return fmt.Sprintf("%d min", int(sec/60+0.5))
	case sec < 172800:
		m := int(float64(int(sec)%3600)/60 + 0.5)
		if m > 0 {
			return fmt.Sprintf("%d h %d min", int(sec)/3600, m)
		}
		return fmt.Sprintf("%d h", int(sec)/3600)
	}
	return fmt.Sprintf("%d days", int(sec/86400+0.5))
}

// openHistory opens Build & Move > History over the Jobs list.
func (j *Jobs) openHistory() *HistoryView {
	if j.ctx == nil {
		return nil
	}
	return OpenHistory(j.ctx, j.api, j.onUI, j.Places)
}

// pickMatch is asPlanPickMatch.
func (j *Jobs) pickMatch(r JobRow) bool {
	return j.pickKeys == nil || j.pickKeys[r.Key]
}

// ShowPick is mpShowInJobs: show only these rows, every other filter
// cleared, in the Jobs view.
func (j *Jobs) ShowPick(label string, keys map[string]bool) {
	j.pickLabel, j.pickKeys = label, keys
	j.filter, j.method, j.text = "", "", ""
	j.stateSel.Value, j.movedSel.Value = "", ""
	j.search.SetValue("")
	j.setMode(false)
	j.view.Active = 0
	j.refresh()
}

// jobsOpen is asOpenFor's options.
type jobsOpen struct{ Plan, PlanName, Key string }

// OpenFor is asOpenFor: every filter cleared, the plan's name searched
// and key picked, once the list has its rows. The next read applies it
// again with the rows New migration's Start just made.
func (j *Jobs) OpenFor(plan, planName, key string) {
	o := jobsOpen{plan, planName, key}
	if j.state != nil {
		j.applyOpenFor(o)
	}
	j.openFor = &o
}

func (j *Jobs) applyOpenFor(o jobsOpen) {
	j.clearFilters()
	j.setMode(false)
	j.view.Active = 0
	if o.Plan != "" && j.state != nil {
		for _, r := range j.state.Rows {
			if r.Plan == o.Plan || r.Group == o.Plan {
				j.text = r.Name
				if r.Group == o.Plan {
					j.text = r.GroupName
					if j.text == "" {
						j.text = o.PlanName
					}
					if j.text == "" {
						j.text = r.Name
					}
				}
				break
			}
		}
		if j.text == "" {
			j.text = o.PlanName
		}
	} else if o.PlanName != "" {
		j.text = o.PlanName
	}
	j.search.SetValue(j.text)
	j.refresh()
	if o.Key != "" && j.list != nil {
		// asChosen holds only the new row.
		j.list.Checked = map[string]bool{o.Key: true}
		j.list.Select(o.Key)
		if j.list.OnChecked != nil {
			j.list.OnChecked()
		}
	} else if o.Plan != "" && j.list != nil {
		j.list.ShowGroup(o.Plan)
	}
}

// ShowFilter is the activity popover's entries (asOpenFor({}) then
// asFilter = f): every filter cleared, then the state filter f ("" or
// "all" shows every row).
func (j *Jobs) ShowFilter(f string) {
	j.clearFilters()
	j.setMode(false)
	j.view.Active = 0
	if f == "all" {
		f = ""
	}
	j.filter = f
	j.stateSel.Value = f
	j.refresh()
}

// clearFilters is the filter bar's Show all.
func (j *Jobs) clearFilters() {
	j.pickLabel, j.pickKeys = "", nil
	j.filter, j.method, j.text = "", "", ""
	j.stateSel.Value, j.movedSel.Value = "", ""
	j.search.SetValue("")
	j.refresh()
}

func optionText(opts []ui.Option, v string) string {
	for _, o := range opts {
		if o.Value == v {
			return o.Text
		}
	}
	return v
}

// OpenPlanAt opens Plan settings on the plan id.
func (j *Jobs) OpenPlanAt(id string) {
	if s := j.openPlanSettings(); s != nil {
		s.selected = id
	}
}

// openPlanSettings opens Build & Move > Plan settings over the list.
func (j *Jobs) openPlanSettings() *PlanSettings {
	if j.ctx == nil {
		return nil
	}
	s := OpenPlanSettings(j.ctx, j.api, j.onUI, j.ShowPick)
	s.OpenRunbook = j.OpenRunbook
	s.SignIn = func(server, kind string, again, choose bool, done func()) {
		j.openSignInWith(server, kind, again, choose, done)
	}
	// Cut over wave: the wave's VMs show in the list and the Cut over
	// form opens for them (mpCutOpenForm).
	s.CutOver = func(keys map[string]bool) {
		var rows []JobRow
		for k := range keys {
			if r, ok := j.byKey[k]; ok && contains(r.Actions, "cutover") {
				rows = append(rows, r)
			}
		}
		sort.Slice(rows, func(a, b int) bool { return rows[a].Name < rows[b].Name })
		if s.Close != nil {
			s.Close()
		}
		j.ShowPick("Cut over", keys)
		if len(rows) == 0 {
			j.note = "None of these VMs can be cut over now. Read the message under each one."
			j.refresh()
			return
		}
		j.openForm("cutover", rows)
	}
	return s
}

// openReports opens Write reports (srOpen).
func (j *Jobs) openReports() *Reports {
	if j.ctx == nil {
		return nil
	}
	return OpenReports(j.ctx, j.api, j.Places, j.onUI)
}

func reportsBtn(fn func()) *ui.Button {
	b := ui.SecondaryButton("Write reports…", "", fn)
	b.Tooltip = "Write status, cutover, risk and summary reports as an interactive web page, Word, PDF or CSV"
	return b
}

// useCtx lets another screen of the same window open a Jobs window (the
// VM's Log) before Jobs was ever shown.
func (j *Jobs) useCtx(x *ui.Ctx) {
	if j.ctx == nil {
		j.ctx = x
	}
}

// snapshot is the last /api/servers read (the command palette's Plans &
// Jobs entries), or nil before the first. Read it on the UI thread.
func (j *Jobs) snapshot() *JobsState { return j.state }

// StageLook keeps the dark Stage tokens for Jobs (ui.Theme.Classic).
func (j *Jobs) StageLook() bool { return true }

// Refresh draws the list and its pane again, for a change that another
// screen's data made.
func (j *Jobs) Refresh() { j.refresh() }
