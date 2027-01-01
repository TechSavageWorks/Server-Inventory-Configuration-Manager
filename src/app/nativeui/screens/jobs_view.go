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
	// planCut is the open Cut over window of a plan's VMs.
	planCut   *planCutWin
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
	// meters work out a copy speed where the method reports none.
	meters rateMeters
	// openFor is an asOpenFor waiting for the next read.
	openFor *jobsOpen
	// vs is this computer's live move plan (GET /api/repl/volsync): the
	// drives copied as files for the job it is bound to.
	vs *VSState
	// rp is the replication state: the targets' own drive plans.
	rp *RpFull
	// vss is the Shadow Copy answers the Drive Inspector read.
	vss *vssCache
	// OpenAgentSetup shows the commands that set an agent up on a server
	// itself, in Replicate servers.
	OpenAgentSetup func(host string)
	push           *jobsPush
	// OpenReplicateJob shows a job in Replicate servers (rpOpenJob), the
	// Drive Inspector's Open in Replicate servers.
	OpenReplicateJob func(agent, job string)
	// OnRead follows every redraw of the row's details: new data, or an
	// action's answer.
	OnRead func()
	// OpenRunbook opens Runbook and network map from Plan settings.
	OpenRunbook func()
	// CanGrow says whether Extend target drive… works for a job now, GrowDrive
	// opens it (growJobInfo and growJobDrive of Replicate servers).
	CanGrow   func(agent, job string) bool
	GrowDrive func(x *ui.Ctx, agent, job string)
	// RestartOf is the restart a job's cutover or failover left to a person:
	// the button's words and its press, or nothing.
	RestartOf func(x *ui.Ctx, agent, job string) (string, func())
	// OpenTask opens the tool a task row belongs to (asListClick's task
	// branch: shares, files|<job>, diskcopy, sql, dc, convert), given the
	// row key without "task:".
	OpenTask func(which string)
	// RestoreChoices says, before OpenTask, whether Restore opens on its
	// choices (a plan that has not started) or on the last result.
	RestoreChoices func(show bool)
	// ConvertRow says the same for Convert disk images: whether it hides the
	// last conversion, which is another plan's (rule 527).
	ConvertRow func(hide bool)
	// ConvertPick fills Convert disk images with what New migration chose
	// for a conversion that has not run.
	ConvertPick func(p *DiskPick)
	// OpenFailover opens Start VMs from copies on a target ("" is this
	// computer).
	OpenFailover func(target string)
	// Notice shows an error over whatever tool is open.
	Notice func(text string)
	// OpenAgent and OpenMove are the page's Open on an agent row (Replicate
	// servers, with a new job when it has none) and on a Move VMs row.
	OpenAgent func(agent string, newJob bool)
	OpenMove  func(vm, name string)
	// MigrateVMs starts New migration with these VMs, OpenTool opens a Build
	// & Move tool, and Elevate restarts the app as administrator: what an
	// explained error's button may need (vmErrorFixes).
	MigrateVMs func(ids []string)
	// StartElsewhere is PlanSettings'.
	StartElsewhere func(ids []string)
	OpenTool       func(id string)
	Elevate        func()
	// OpenRollback shows a cutover in Roll back (vaOpenRollback).
	OpenRollback func(id string)
	// OpenSettings opens Help > Settings at a tab (production, vddk).
	OpenSettings func(tab string)
	// OnRows gets every /api/servers answer's rows (the status bar's
	// activity, activityCounts).
	OnRows func(rows []JobRow)
	// Loaded runs after each read, before the screen is drawn again.
	Loaded func()
	// OpenInDiscovery shows a VM in Virtualization Platforms.
	OpenInDiscovery func(id, name string)
	// InventoryID finds a VM in the inventory read in Discovery
	// (VmPlatforms.InventoryID).
	InventoryID func(id, name, moved string) string
	// ReadServer reads a VM's own inventory in Servers; CanReadServer says
	// whether it can be read (rdVmWhyNot).
	ReadServer    func(vm string)
	CanReadServer func(vm string) bool
	// SourceConsole is the original VM's console, with why it is off
	// (VmPlatforms.SourceConsole).
	SourceConsole func(name string) (t ConsoleTarget, why string, ok bool)
	roleBusy      bool
	// OpenGuest opens Prepare and fix up preset on a new VM and the Hyper-V
	// host it runs on (vmGuestTargetNewVm, then showTool('guest')).
	OpenGuest func(vm, host string)
	// closeACDetails closes the Details drawer of a cut-over VM.
	closeACDetails func()
	acOpen         *acDetailsOpen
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
	// paneOne is asPaneOne: a clicked row's details show while these rows are
	// ticked (rule 641).
	paneOne string
	said    string // actErr and note as last shown
	// planBusy is mpBusy: a plan action is on its way.
	planBusy bool
	// downRead is the VM whose Check now reads both hosts, and rbReads the
	// roll backs whose new VM is read again (mpDownReads, rbReads).
	downRead string
	rbReads  map[string]bool
	// note is the last action's plain answer (Install agents), shown the
	// same way.
	note string
	// handPlan is sdHandPlan: the plan of the row last chosen by hand.
	handPlan string
	// handRow is that row; one the filter hides no longer counts.
	handRow string
	busy    bool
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
	// fbarMoved and fbarWork say what a filter keeps and what it hides.
	fbarMoved, fbarWork *ui.Label
	// stick holds the rows seen while stickFilter is on (asStick).
	stick       map[string]bool
	stickFilter string
	// Places is the remembered places shared with the page (columns,
	// the Jobs or Servers view); nil keeps nothing.
	Places    *Places
	colChoice map[string]bool
	// fixAt is where each row's fix button was last drawn.
	fixAt              map[string]ui.Rect
	srvFixAt           map[string]ui.Rect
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
	planBtn   *ui.Button
	colBtn    *ui.Button
	repBtn    *ui.Button
	// none is what stands under the list's header while no row shows:
	// noneCard before anything was read, noneText while a filter hides all.
	none, noneBox *ui.Box
	noneCard      ui.Widget
	noneText      *ui.Label
	noneGap       ui.Widget
	after         *AfterCutover
	// acBusy holds the after-cutover buttons whose request is out.
	acBusy map[string]bool
	guests map[string]*guestSlot
	// rbWin is the open Roll back window (tests); confirmStyle is Help >
	// Settings' confirmation style (none hides the tick box).
	rbWin *RBWindow
	// cpb is .cp-banner: kept checkpoints that need the user.
	cpb    *cpBanner
	hvw    *hvWaits
	hvLine *hvWaitLine
	// svcWin is the open service picker (tests).
	svcWin *SvcPicker
	// logWin is the open VM log (tests).
	logWin       *VMLogWindow
	consoles     *Consoles
	confirmStyle string
}

// NewJobs builds the screen; call Start to begin reading /api/servers.
func NewJobs(api API) *Jobs {
	j := &Jobs{api: api, Now: time.Now, byKey: map[string]JobRow{}, fixAt: map[string]ui.Rect{}, srvFixAt: map[string]ui.Rect{}}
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
	j.view.Tight = true
	j.view.Tips = []string{"Every configured migration and replication job", "Every server any job uses, or that has an agent or was read in, with its connection"}
	j.search = ui.NewTextField("Filter servers", func(s string) { j.text = strings.TrimSpace(s); j.refresh() })
	j.search.Search, j.search.FixedW = true, 200
	j.search.Tooltip = "Filter by name, address or state"
	j.stateSel = ui.NewSelect(stateOptions, "", func(v string) { j.filter = v; j.refresh() })
	j.stateSel.PageLook, j.stateSel.Medium, j.stateSel.FixedW = true, true, 64
	j.movedSel = ui.NewSelect(movedOptions, "", func(v string) { j.method = v; j.refresh() })
	j.movedSel.PageLook, j.movedSel.Medium, j.movedSel.FixedW = true, true, 90
	// Plan settings has nothing to show without a plan.
	j.planBtn = ui.SecondaryButton("Plan settings", "", func() { j.openRowPlan() }).WordIcon()
	j.planBtn.Tooltip = "Waves, cutover actions, boot order and replica checks of each migration plan"
	history := ui.SecondaryButton("History", "", func() { j.openHistoryHere() }).WordIcon()
	history.Tooltip = "Every migration that ran, with its steps, times and report"
	columns := ui.SecondaryButton("Columns…", "", func() { j.openColumns() })
	columns.Tooltip = "Choose the columns this list shows"
	j.colBtn, j.repBtn = columns, reportsBtn(func() { j.openReports() })
	bar := ui.HBox(6, j.view, j.search, j.stateSel, j.movedSel, j.planBtn, history,
		ui.Spacer(), columns, j.repBtn)
	bar.Align = ui.AlignCenter
	// Wrap is only for a window narrower than the page's own toolbar needs.
	bar.Wrap, bar.RowGap = true, 6
	j.bar = bar

	j.fbarText = ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
	j.fbarText.Shrink = true
	j.fbarLabel = ui.Text("", 12.5, ui.WeightBold, ui.ToneText)
	showAll := ui.NewLinkButton("Show all", func() {
		j.clearFilters()
		// The row the details are about can be anywhere in the longer list
		// (asShowRow).
		j.list.ShowKey(j.list.Selected)
	})
	j.fbarText.FzMin, j.fbarLabel.FzMin = 10.5, 10.5
	j.fbar = &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea")}
	j.fbarMoved = ui.Text("", 11.5, ui.WeightNormal, ui.ToneMuted)
	j.fbarWork = ui.Text("", 12.5, ui.WeightSemibold, ui.ToneText)
	j.fbarWork.FzMin = 10.5
	j.fbarWork.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex("#1f4fa8"), ui.TwinText) }
	j.fbar.Children = []ui.Widget{ui.HBox(4, j.fbarLabel, j.fbarText, j.fbarMoved, j.fbarWork, showAll, ui.Spacer())}
	j.fbar.Pad = ui.Insets{Top: 4, Right: 10, Bottom: 4, Left: 10}
	j.fbar.Hidden = true

	j.list = ui.NewList(j.columns(), func() []string { return j.keys })
	j.list.FitCols = true
	j.list.BodyInk = true // .sd-tr td
	j.list.Whole = true
	remember(j.list, "asTable", func() *Places { return j.Places })
	j.list.Checks, j.list.RowH, j.list.GroupH, j.list.Grow = true, 32.5, 36, 1
	j.list.More = j.rowMore
	j.list.Empty = "Nothing here yet."
	j.attachPlans()
	j.list.OnSelect = func(key string) {
		j.actErr, j.note = "", ""
		j.hand(key)
		j.paneOne = j.tickSig()
		j.showPane()
	}
	j.list.OnChecked = func() {
		t := j.ticked()
		if len(t) == 1 {
			// A tick change that leaves one row ticked shows that row, so the
			// details' buttons are never another server's (rule 627).
			j.list.Selected = t[0].Key
			j.hand(t[0].Key)
		}
		j.showPane()
		j.relayout()
	}
	j.srv = ui.NewList(j.serverColumns(), func() []string {
		keys := make([]string, len(j.groups))
		for i, g := range j.groups {
			keys[i] = g.Key
		}
		return keys
	})
	// Every column is as wide as the others (table-layout: fixed).
	j.srv.Spread, j.srv.Squeeze = true, 0.2
	remember(j.srv, "sdSrvTable", func() *Places { return j.Places })
	j.srv.RowH, j.srv.Grow, j.srv.Hidden = 28.2, 1, true
	// A row with its fix is as tall as the button asks (22 px and the padding).
	j.srv.More = j.serverMore
	j.srv.Empty = "Nothing here yet."
	j.srv.OnSelect = j.pickServer

	j.body = ui.VBox(8)
	j.tasks = &ui.TaskList{}
	j.tasks.ID = "jobs-tasks"
	j.pane = ui.NewDetailsPane(j.body, j.tasks)
	j.pane.Remember(&placePane{places: func() *Places { return j.Places }, key: "as"}, j.relayout)
	rowMenus{ctx: func() *ui.Ctx { return j.ctx }, list: j.list, pane: j.pane, std: stdJobs, tickFirst: true, arrange: j.menuOrder, bar: j.tickedActs, def: regexp.MustCompile(`^Open\b`), consoles: j.Consoles, shared: func(key string) string { return j.row(key).Name },
		fix: func(key string) (string, func()) { return j.rowFix(j.row(key)) }}.attach()
	menu := j.list.OnContext
	j.list.OnContext = func(key string, at ui.Point) {
		if j.paneOne != "" && len(j.ticked()) > 1 {
			// The menu acts on the ticked rows, so the details stay theirs.
			j.paneOne = ""
			j.showPane()
		}
		menu(key, at)
	}

	gap := func(h float64) ui.Widget { g := ui.Spacer(); g.Base().Grow, g.Base().FixedH = 0, h; return g }
	j.cpb = newCpBanner(func() { j.OpenCheckpoints(j.ctx) })
	cpWrap := ui.VBox(0, j.cpb, gap(8))
	j.cpb.wrap, cpWrap.Hidden = cpWrap, true
	// #asHvConnect: the Hyper-V hosts the plans wait to connect to.
	j.hvw = newHvWaits(j.api, j.onUI, j.relayout)
	j.hvLine = newHvWaitLine(j.hvw, func() *ui.Ctx { return j.ctx })
	// #asEmpty stands under the bare header while no row shows.
	j.noneCard = emptyModern("Nothing to show yet", "Start a migration, or read VMware, Hyper-V, Nutanix, Proxmox, Scale HyperCore or KVM in Discovery to list its VMs here.",
		emptyAction{Label: "Start in New migration", Primary: true, Run: func() { j.openTool("wizard") }},
		emptyAction{Label: "Read a virtualization platform in Discovery", Run: func() { j.openTool("environment") }})
	j.noneText = dashedText("Nothing matches. Show all to see every server.")
	j.noneBox = dashedNote(j.noneText)
	j.none = ui.VBox(0, gap(16), j.noneBox)
	j.noneGap = ui.Spacer()
	j.none.Hidden, j.noneGap.Base().Hidden = true, true
	root := ui.VBox(0, j.hvLine.wrap, cpWrap, j.tiles, gap(16), bar, gap(8), j.fbar, gap(16), j.list, j.none, j.noneGap, j.srv, gap(8), j.pane, j.newDock())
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

// stateCounts is asSyncStateFilter: each state with how many servers are
// in it.
func stateCounts(rows []JobRow) []ui.Option {
	o := append([]ui.Option(nil), stateOptions...)
	for i := range o[1:] {
		v, n := &o[i+1], 0
		for _, r := range rows {
			var on bool
			switch {
			case v.Value == "bucket:attention":
				on = NeedsYou(r)
			case strings.HasPrefix(v.Value, "stage:"):
				on = StageOf(r) == v.Value[6:]
			case strings.HasPrefix(v.Value, "bucket:"):
				on = BucketMatches(v.Value[7:], r)
			case v.Value == "scheduled":
				on = Scheduled(r)
			default:
				on = r.State == v.Value
			}
			if on {
				n++
			}
		}
		if n > 0 {
			v.Text += " (" + formatCount(n) + ")"
		}
	}
	return o
}

var movedOptions = []ui.Option{{Value: "", Text: "Moved by"}, {Value: "job", Text: "Agent replication"}, {Value: "plan", Text: "Migration plans"}, {Value: "move", Text: "Move VMs"}, {Value: "vm", Text: "Not configured"}, {Value: "task", Text: "Conversions, restores, shares, SQL and DC"}}

// stateTone is asStateClass: the state chip's color.
var stateTone = map[string]ui.ChipTone{"rolledback": ui.ChipWarning, "insync": ui.ChipGood, "syncing": ui.ChipActive, "cutover": ui.ChipGood, "seeding": ui.ChipActive, "cuttingover": ui.ChipActive, "behind": ui.ChipWarning, "testing": ui.ChipWarning, "unreachable": ui.ChipWarning, "failed": ui.ChipDanger}

func (j *Jobs) row(k string) JobRow { return j.byKey[k] }

// rowMore is what a row's cells add to the height of a plain line: a second
// line under the last copy, a progress stack, a fix button or a chip.
func (j *Jobs) rowMore(k string) float64 {
	r := j.row(k)
	if hint, _ := lastHint(r); hint != "" {
		if lastHalf(r) != "" {
			return 11.2 + halfLine
		}
		return 11.2
	}
	n := Now(r)
	if n.Stack {
		return 4.6
	}
	if n.Tone == "bad" || n.Tone == "warn" {
		if fix, _ := j.rowFix(r); fix != "" {
			return 4.5
		}
	}
	if n.Chip != "" {
		return 1.2
	}
	return 0
}

func (j *Jobs) columns() []*ui.ListColumn {
	text := func(f func(JobRow) string) func(string) string { return func(k string) string { return f(j.row(k)) } }
	server := &ui.ListColumn{Key: "server", Title: "Server", Width: 188, Mono: true, Weight: ui.WeightSemibold, BodyInk: true, Text: text(func(r JobRow) string { return r.Name })}
	withRolesNote(server, func(k string) vmRoles { return rolesOfRow(j.row(k)) }, func(k string) (string, string) {
		name := j.row(k).JobName
		return name, "This server has several jobs. This row is the job " + name
	}, func(k string) *ui.Chip { return failoverChip(j.row(k)) })
	badgeTip := server.Tip
	server.Tip = func(k string, p ui.Point, in ui.Rect) string {
		r := j.row(k)
		if t := badgeTip(k, p, in); t != r.Name {
			return t
		}
		t := r.Name
		for _, s := range []string{r.Method, r.Detail} {
			if s != "" {
				t += "\n" + s
			}
		}
		return t
	}

	stage := &ui.ListColumn{Key: "stage", Title: "Stage", Width: 202,
		Text: text(func(r JobRow) string { return StageLabel[StageOf(r)] }),
		Less: func(a, b string) bool { return stageSort(j.row(a)) < stageSort(j.row(b)) }}
	stage.FitW = func(x *ui.Ctx, k string) float64 {
		row, w := j.row(k), ui.WeightMedium
		if NeedsYou(row) {
			w = ui.WeightSemibold
		}
		return 88 + x.Measure(x.Theme.SansFont(12.5, w), StageLabel[StageOf(row)]).W
	}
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
		f, ink := x.Theme.SansFont(12.5, ui.WeightMedium), x.Theme.Ink
		if ny {
			f, ink = x.Theme.SansFont(12.5, ui.WeightSemibold), x.Theme.WarningInk
		}
		ui.TextCentered(c, f, ink, r.X+88, r, StageLabel[st])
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
	now.FitW = func(x *ui.Ctx, k string) float64 {
		row := j.row(k)
		text, _ := j.rowFix(row)
		return nowW(x, row, text)
	}
	now.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if b, ok := j.fixAt[k]; ok && b.Contains(p) {
			return ""
		}
		return Now(j.row(k)).tip()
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
	last.FitW = func(x *ui.Ctx, k string) float64 {
		row := j.row(k)
		return lastW(x, row, LastText(row, j.Now()))
	}
	last.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		r := j.row(k)
		if r.Recovery != nil && r.State != "cutover" && r.Recovery.Summary != "" {
			return r.Recovery.Summary
		}
		if r.LastRound == nil {
			return ""
		}
		t, kind := ViaText(r.LastRound.Via, r.LastRound.Mode)
		if kind == "" {
			return ""
		}
		return t
	}
	return []*ui.ListColumn{
		server,
		{Key: "method", Title: "How it moves", Width: 169, Text: text(HowText), Tip: func(k string, _ ui.Point, _ ui.Rect) string { return j.row(k).Method }},
		stage,
		now,
		last,
		{Key: "wave", Title: "Wave / plan", Width: 180, Text: text(func(r JobRow) string { return WaveText(r, j.state) })},
		{Key: "next", Title: "Next", Width: 150, Hidden: true, Text: text(func(r JobRow) string { return j.nextText(r) })},
		j.cutoverColumn(),
	}
}

// failoverChip is what a job's failover monitoring wants seen beside its
// server's name: Network check, Server unreachable, Failed over.
func failoverChip(r JobRow) *ui.Chip {
	if r.Failover == "" {
		return nil
	}
	c := ui.NewChip(r.Failover, ui.ChipWarning)
	if l := strings.ToLower(r.Failover); strings.Contains(l, "down") || strings.HasSuffix(l, "failed") {
		// .rp-chip has no error colors, so the page draws this one plain.
		c = ui.NewChip(r.Failover, rpChipTone[""])
	}
	c.Tooltip = r.FailoverWhy
	return c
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
	rp := j.readRepl(ctx, st)
	rx, after, rxErr := j.readAfterCutover(ctx, st)
	pm, pmErr := j.readPlansMore(ctx, st)
	apply := func() {
		j.hvw.refresh(j.Post)
		if rxErr == nil {
			j.rx, j.after = rx, after
			j.rbWin.news(after)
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
			j.planBtn.Hidden = err == nil && !hasMigrationPlan(pm, st.Summary.Plans)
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
		if rp != nil {
			j.rp = rp
		}
		if j.Loaded != nil {
			j.Loaded()
		}
		j.refresh()
		if j.planCut != nil {
			j.planCut.sync()
		}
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

// MovedSig changes when a plan's VMs, one's new or test VM or a cutover that
// can be rolled back does, for the screens that show those too.
func (j *Jobs) MovedSig() string {
	var b strings.Builder
	if j.plansMore != nil {
		for _, p := range j.plansMore.Plans {
			fmt.Fprint(&b, p.ID, p.Name, "\x01")
			for _, v := range p.VMs {
				fmt.Fprint(&b, v.ID, v.HyperVID, v.State == "done", v.RolledBack != nil, v.Test != nil, "\x00")
			}
		}
	}
	if j.after != nil {
		for _, r := range j.after.Rollback.Records {
			fmt.Fprint(&b, r.ID, r.State, "\x02")
		}
	}
	return b.String()
}

// SetState takes a new /api/servers answer (on the UI thread).
func (j *Jobs) SetState(st *JobsState) {
	j.meters.fill(st, time.Now())
	j.state = st
	j.byKey = map[string]JobRow{}
	for i, r := range st.Rows {
		r = j.withPlan(r)
		r.rollsNow = (r.State == "cutover" || halfRow(r)) && j.after.runsNow(r.Name)
		r.mayBeDown = r.State == "cutover" && j.after.backOpen(r.Name)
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
		tile.Need, tile.Tip = "", s.Title+"."
		if k := need[s.ID]; k == 1 {
			tile.Tip = s.Title + ". 1 row here needs you."
		} else if k > 1 {
			tile.Tip = fmt.Sprintf("%s. %s here need you.", s.Title, plural(k, "row"))
		}
		if k := need[s.ID]; k > 0 && s.ID != "all" && s.ID != "attention" {
			tile.Need = fmt.Sprintf("%d needs you", k)
			if k > 1 {
				tile.Need = fmt.Sprintf("%d need you", k)
			}
		}
		if s.ID == "attention" {
			tile.Alert, tile.Dim = n > 0, n == 0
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
	// A row shown under a filter stays while the filter is on, also once its
	// state changed (asStick): it must not vanish under the pointer.
	if j.stick == nil || j.stickFilter != j.filter {
		j.stick, j.stickFilter = map[string]bool{}, j.filter
	}
	moved, working := 0, 0
	for _, r := range rows {
		match := TileMatch(j.filter, r)
		if match {
			j.stick[r.Key] = true
		}
		if j.pickMatch(r) && j.stick[r.Key] && MethodMatch(j.method, r) && TextMatch(j.text, r) {
			j.keys = append(j.keys, r.Key)
			if !match {
				moved++
			}
		} else if rowWorking(r) {
			working++
		}
	}
	if j.fbar.Hidden = !(j.filter != "" || j.method != "" || j.text != "" || j.pickKeys != nil); !j.fbar.Hidden {
		// The Servers view follows the filter; a server whose job matches
		// keeps the facts of all its rows.
		shown := map[string]bool{}
		for _, k := range j.keys {
			shown[strings.ToLower(j.byKey[k].Name)] = true
		}
		kept := j.groups[:0]
		for _, g := range j.groups {
			if shown[g.Key] {
				kept = append(kept, g)
			}
		}
		j.groups = kept
		label := j.pickLabel
		if label == "" {
			label = "Filtered"
			if j.filter != "" {
				label = optionText(stateOptions, j.filter)
			}
		}
		j.fbarLabel.Text = label + ":"
		j.fbarText.Text = plural(len(j.keys), "server") + " of " + formatCount(len(rows)) + "."
		stay, are := "stay", "are"
		if moved == 1 {
			stay = "stays"
		}
		if working == 1 {
			are = "is"
		}
		j.fbarMoved.Text = plural(moved, "server") + " changed state since and " + stay + " in view."
		j.fbarMoved.Hidden = moved == 0
		j.fbarWork.Text = plural(working, "more server") + " hidden by this filter " + are + " working now."
		j.fbarWork.Hidden = working == 0
	}
	j.stateSel.Options = stateCounts(rows)
	j.showNone(len(rows))
	if j.list.Selected == "" || j.byKey[j.list.Selected].Key == "" || !contains(j.keys, j.list.Selected) {
		j.list.Selected = j.firstPick()
		j.list.PickedAnew = j.list.Selected
	}
	// The open Drive Inspector follows its row (refreshDriveInspector).
	if n := j.insp; n != nil {
		if r, ok := j.byKey[n.row]; ok && r.Key != "" {
			n.refresh(r)
		} else if n.close != nil {
			n.close()
		}
	}
	if o := j.acOpen; o != nil {
		if r, ok := j.byKey[o.key]; ok {
			j.renewACDetails(j.acContext(r))
		}
	}
	j.showPane()
	if j.Relayout != nil {
		j.Relayout()
	}
}

// rowWorking is asWorking: the row copies, cuts over or runs a step now.
func rowWorking(r JobRow) bool {
	switch r.State {
	case "seeding", "syncing", "cuttingover", "running":
		return true
	}
	return r.Live != nil && r.Live != false || r.Percent >= 0 || r.Work != nil || LiveStep(r) != nil
}

// showNone is #asEmpty: a list without rows keeps only its header, with the
// first steps or what the filter does under it.
func (j *Jobs) showNone(total int) {
	none := j.state != nil && len(j.keys) == 0 && !j.servers
	j.list.Empty, j.list.Grow = "Nothing here yet.", 1
	if none {
		j.list.Empty, j.list.Grow = "", 0
	}
	j.noneBox.Children = []ui.Widget{j.noneText}
	if total == 0 {
		j.noneBox.Children = []ui.Widget{j.noneCard}
	}
	j.none.Hidden, j.noneGap.Base().Hidden = !none, !none
}

func (j *Jobs) openTool(id string) {
	if j.OpenTool != nil {
		j.OpenTool(id)
	}
}

// firstPick is asPaneRender's default: the first row that needs attention,
// else the first row shown, by wave and name (asShown) and not in the order
// of the list, which groups them by plan.
func (j *Jobs) firstPick() string {
	for _, k := range j.keys {
		r := j.byKey[k]
		if r.State == "failed" || r.State == "unreachable" || r.Leftover != nil || r.RolledBack != nil {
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
	{"resume", "Resume", "resume", "Carries on with %s only"},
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

// hand is sdHand: every way to one server counts as choosing it, a click, a
// tick, the search or Open in Jobs (rule 619). Plan settings and History open
// for it.
func (j *Jobs) hand(key string) {
	j.handPlan, j.handRow = "", key
	if r := j.byKey[key]; r.Kind == "plan" {
		j.handPlan = r.Plan
	}
}

func (j *Jobs) relayout() {
	if j.Relayout != nil {
		j.Relayout()
	}
}

// ticked is asSelected: the ticked rows still in the list.
func (j *Jobs) ticked() []JobRow {
	// asSelected: in the server's own order (by wave, then name) however the
	// list is sorted, and with the ticked rows a filter hides (showBulk names
	// those and offers to unselect them).
	var out []JobRow
	if j.state != nil {
		for _, r := range j.state.Rows {
			if j.list.Checked[r.Key] {
				out = append(out, r)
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

// tickedActs are the ticked rows' actions for the row menu, in the page's
// order: the details lead with their main one.
func (j *Jobs) tickedActs() []rowAct {
	acts := paneActs(j.pane, true)
	at := func(a rowAct) int {
		for i, b := range bulkActs {
			if strings.HasPrefix(a.label, b.text+"…") || strings.HasPrefix(a.label, b.text+" (") || a.label == b.text {
				return i
			}
		}
		return len(bulkActs)
	}
	sort.SliceStable(acts, func(a, b int) bool { return at(acts[a]) < at(acts[b]) })
	return acts
}

// ShowPicked is asShowPicked, when Jobs opens again.
func (j *Jobs) ShowPicked() { j.list.ShowPicked() }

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
// the rows by plan, and the actions for all of them.
func (j *Jobs) showBulk(sel []JobRow) {
	n := plural(len(sel), "server") + " selected"
	j.pane.SetHead(n, "", j.clearPill())
	j.pane.SetWhere(nil)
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
	var facts []fact
	for _, g := range groups {
		facts = append(facts, fact{g, factText(strings.Join(by[g], ", "))})
	}
	lines := append(j.saidLines(), factWidgets(facts...),
		paneInk("Pick an action in Tasks. It runs one server after another and skips any it does not apply to, saying why.", 12, ui.WeightNormal, "#52647c"))
	j.body.Children = lines
	j.arrange(j.bulkTasks(sel, "For the "+formatCount(len(sel))+" selected"))
}

// clearPill is the head's Clear: it unticks every row.
func (j *Jobs) clearPill() ui.Widget {
	return ui.NewClearPill(func() {
		j.list.Checked = map[string]bool{}
		j.showPane()
		j.relayout()
	})
}

// saidLines are the last action's answer (#asStatus). The page's is in the
// bar under the list; here a new one brings the details back to their top.
func (j *Jobs) saidLines() []ui.Widget {
	if s := j.actErr + j.note; s != j.said {
		if j.said = s; s != "" {
			j.pane.ToTop()
		}
	}
	var out []ui.Widget
	if j.actErr != "" {
		l := ui.Text(j.actErr, 12, ui.WeightSemibold, ui.ToneBad)
		l.Wrap = true
		out = append(out, l)
	}
	if j.note != "" {
		out = append(out, formHelp(j.note))
	}
	return out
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

// tickSig is asTickSig: which rows are ticked.
func (j *Jobs) tickSig() string {
	var keys []string
	for k, on := range j.list.Checked {
		if on {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n") + "\n"
}

func (j *Jobs) showPane() {
	if j.OnRead != nil {
		defer j.OnRead()
	}
	j.syncDock()
	j.markServer()
	j.pane.BodyLeast = 0
	ticks := len(j.ticked())
	if j.paneOne != j.tickSig() {
		j.paneOne = ""
	}
	j.list.NoMark = ticks > 1 && j.paneOne == ""
	if j.list.NoMark {
		j.showBulk(j.ticked())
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
		j.pane.SetWhere(nil)
		j.body.Children = []ui.Widget{dpEmpty(msg)}
		j.arrange(nil)
		j.tasks.Head = ""
		return
	}
	chips := []ui.Widget{ui.NewChip(chipText(r), rowTone(r, stateTone))}
	if (r.State == "cutover" || halfRow(r)) && j.after.runsNow(r.Name) {
		chips[0] = ui.NewChip("Rolling back", ui.ChipWarning)
	}
	chips = append(chips, headRoles(rolesOfRow(r))...)
	if ticks > 1 {
		chips = append(chips, ui.NewCountPill(ticks), j.clearPill())
	}
	how := HowText(r)
	if r.JobName != "" {
		how = r.JobName + " · " + how
	}
	j.pane.SetHead(r.Name, how, chips...)
	j.pane.SetWhere(whereLabel(WaveText(r, j.state)))
	st, ny := StageOf(r), NeedsYou(r)
	ci := indexOf(StageOrder, st)
	path := &ui.StagePath{Steps: []string{"Discover", "Plan", "Replicate", "Cut over", "Verify", "Protect"},
		Tips: map[int]string{5: "Protect: backups and identity after the move (Backups and identity)"}}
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
	lines := j.saidLines()
	switch _, v := j.planVM(r); {
	case r.Kind == "job":
		// What went wrong stands on the drive cards and in the inspector, as
		// in the page: a long message here pushed the cards out of sight.
		lines = append(lines, j.jobBody(r)...)
		if len(j.jobItems(r)) > 0 {
			j.pane.BodyLeast = 278
		}
	case v != nil:
		lines = append(lines, j.planBody(r)...)
	default:
		lines = append(lines, j.rowBody(r))
	}
	j.body.Children = lines
	// The page's .secondary-button keeps its look outside Jobs in here.
	ui.Walk(j.body, func(w ui.Widget) bool {
		if b, ok := w.(*ui.Button); ok && b.Kind == ui.BtnSecondary {
			b.ClassicLook = true
		}
		return true
	})

	// Ticking only this row changes nothing for a plan VM (its own tools
	// already act on it); another row's actions stand under its name.
	var sel []JobRow
	if ticks == 1 {
		sel = j.ticked()
	}
	list := j.rowTasks(r, len(sel) == 0 || r.Kind == "plan")
	if ticks > 1 {
		b := backToTicked(ticks, "servers", func() {
			j.paneOne = ""
			j.showPane()
			j.relayout()
		})
		list = append(list, paneTask{Task: &ui.Task{Text: b.Label, Tooltip: b.Tooltip, OnClick: b.OnClick}, group: b.Group, order: 90})
	}
	if len(sel) == 1 && (sel[0].Key != r.Key || r.Kind != "plan") {
		g := "Selected"
		if sel[0].Key != r.Key {
			g = "For the selected: " + sel[0].Name
		}
		list = append(list, j.bulkTasks(sel, g)...)
	}
	j.arrange(j.withWaiting(r, list))
}

// alertLines are what a row's cutover or last round needs a person for.
func (j *Jobs) alertLines(r JobRow) []ui.Widget {
	lines := j.reasonLines(r)
	if r.CutoverBlocked != "" {
		lines = append(lines, mpNote(r.CutoverBlocked, ui.ToneWarn))
	}
	if r.CutoverMissed != "" && !strings.Contains(r.Reason, r.CutoverMissed) {
		lines = append(lines, mpNote(r.CutoverMissed, ui.ToneWarn))
	}
	if r.Attention != "" && r.Kind != "plan" {
		lines = append(lines, mpNote(r.Attention, ui.ToneWarn))
	}
	return lines
}

// TaskOf is the task itself of a plan's own earlier run of it, whose key is
// past:<task>:<when>.
func TaskOf(which string) string {
	if w, ok := strings.CutPrefix(which, "past:"); ok {
		which, _, _ = strings.Cut(w, ":")
	}
	return which
}

// TaskTool is the tool a task row opens (asListClick): restores and
// server moves open Restore and move roles (on a package or a live move,
// Restore.OpenFrom).
func TaskTool(which string) string {
	which = TaskOf(which)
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
		return &ui.Task{Text: "Open in Move VMs", Tooltip: "Open " + r.Name + " in Move VMs", OnClick: func() { j.OpenMove(r.VM, r.Name) }}
	case r.Kind == "vm" && j.OpenInDiscovery != nil:
		return &ui.Task{Text: "Open VM", Tooltip: "Open " + r.Name + " in Virtualization Platforms", OnClick: func() { j.OpenInDiscovery(r.VM, r.Name) }}
	}
	which := strings.TrimPrefix(r.Key, "task:")
	if r.Kind != "task" || j.OpenTask == nil || TaskTool(which) == "" {
		return nil
	}
	return &ui.Task{Text: "Open", Tooltip: "Open " + r.Name + " in its own tool", OnClick: func() {
		notItsRun := r.StateText == "Ready to start" || strings.HasPrefix(which, "past:")
		switch task := TaskOf(which); {
		case task == "restore" && j.RestoreChoices != nil:
			j.RestoreChoices(notItsRun)
		case task == "convert" && j.ConvertRow != nil:
			j.ConvertRow(notItsRun)
			if j.ConvertPick != nil && r.DiskPick != nil {
				j.ConvertPick(r.DiskPick)
			}
		}
		j.OpenTask(which)
		if strings.HasPrefix(which, "past:") {
			key := r.Key
			earlierRun.open(TaskOf(which), func() { go j.rerun(key) })
		}
	}}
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
// rerun gives the run that has just started to the plan whose earlier run was
// opened (asRerunStarted).
func (j *Jobs) rerun(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	err := j.api.Post(ctx, "/api/servers", map[string]any{"action": "rerun", "keys": []string{key}}, nil)
	if err != nil {
		say := func() {
			if j.Notice != nil {
				j.Notice(err.Error())
			}
		}
		if j.Post != nil {
			j.Post(say)
		} else {
			say()
		}
	}
	j.load()
}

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
	// Picked, the State filter takes the words of its choice
	// (#asStateFilter.has-filter).
	j.stateSel.FixedW = 64
	if j.stateSel.Value != "" {
		j.stateSel.FixedW = 150
		if w := x.WindowSize().W; w > 0 && w <= 1024 {
			j.stateSel.FixedW = 110
		}
	}
	j.fitBar(x, r.W-15)
	j.Children[0].Layout(x, r)
}

// fitBar gives the search box its 200 px, 84 on a window 1024 px wide or
// less (the page's rule), and less still before a button would be cut off.
func (j *Jobs) fitBar(x *ui.Ctx, w float64) {
	want := 200.0
	j.colBtn.PadX, j.repBtn.PadX = 9, 9
	if ww := x.WindowSize().W; ww > 0 && ww <= 1599 {
		j.colBtn.PadX = 7
		if ww <= 1024 {
			want, j.repBtn.PadX = 84, 7
		}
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

// Paint draws the bars above the list and the strip below it on the panel
// color of the other screens, as the page's docks have it.
func (j *Jobs) Paint(x *ui.Ctx, c ui.Canvas) {
	dock, l := x.Theme.Classic().Surface, j.list.Base().Bounds
	c.FillRect(ui.Rect{X: j.Bounds.X, Y: j.Bounds.Y, W: j.Bounds.W, H: l.Y - 8 - j.Bounds.Y}, dock)
	c.FillRect(ui.Rect{X: j.Bounds.X, Y: l.Bottom(), W: j.Bounds.W, H: j.Bounds.Bottom() - l.Bottom()}, dock)
	ui.PaintChildren(x, c, &j.Node)
}

func (j *Jobs) Event(*ui.Ctx, *ui.Event) bool { return false }

// nextText is asNextText.
func (j *Jobs) nextText(r JobRow) string {
	switch r.State {
	case "cutover":
		return ""
	case "paused":
		if r.Kind == "task" && r.StateText == "Stopped" {
			return "When you start it again"
		}
		return "Paused"
	case "testing":
		return "After the test"
	}
	if rpTime(r.NextSync) != "" {
		return FmtWhen(r.NextSync, j.Now(), false)
	}
	return ""
}

// rowBody is asDetailMain and dpFacts for a row other than a job: its
// track, what runs and what it says, with the facts beside them.
func (j *Jobs) rowBody(r JobRow) ui.Widget {
	var main []ui.Widget
	if st := j.rowTrackStates(r); st != nil {
		main = append(main, &trackLine{States: st})
	}
	if s := paneStep(r, 520); s != nil {
		main = append(main, s)
	}
	if b := j.usableBadge(r); b != nil {
		main = append(main, badgeRow(b))
	}
	main = append(main, j.alertLines(r)...)
	wave := "No wave"
	if r.Wave > 0 {
		wave = fmt.Sprint(r.Wave)
	}
	last := ui.VBox(2)
	if rpTime(r.LastSync) != "" {
		last.Children = append(last.Children, factText(FmtWhen(r.LastSync, j.Now(), false)))
	} else {
		last.Children = append(last.Children, factText("Never"))
	}
	if r.LastRound != nil {
		last.Children = append(last.Children, readInfo(*r.LastRound)...)
	}
	if r.LagSeconds >= 0 && rpTime(r.LastSync) != "" {
		t, ink := asAge(float64(r.LagSeconds))+" old", "#52647c"
		if r.LimitMinutes > 0 {
			t += fmt.Sprintf(" (limit %d min)", r.LimitMinutes)
			if r.LagSeconds > int64(r.LimitMinutes)*60 {
				ink = "#9b5b00"
			}
		}
		last.Children = append(last.Children, paneInk(t, 12, ui.WeightNormal, ink))
	}
	next := j.nextText(r)
	if next == "" {
		next = "None"
	}
	cut := "Not scheduled"
	switch {
	case (r.State == "cutover" || r.State == "rolledback" && rpTime(r.CutoverAt) == "") && rpTime(r.CutOver) != "":
		cut = "Cut over " + FmtWhen(r.CutOver, j.Now(), false)
	case r.State == "cutover":
		cut = "Cut over"
	case r.State == "cuttingover":
		cut = "Running now"
	case Scheduled(r):
		cut = "Scheduled " + FmtWhen(r.CutoverAt, j.Now(), false)
	}
	return dpSplit(ui.VBox(6, main...), factWidgets(fact{"Wave", factText(wave)}, fact{"Moved by", factText(r.Method)}, fact{"Last copy", last}, fact{"Next sync", factText(next)}, fact{"Cutover", factText(cut)}, fact{"Details", factText(r.Detail)}))
}

// paneStep is asProgressInto in the details: the step's words, its bar and
// the figures, or nil when nothing runs.
func paneStep(r JobRow, max float64) ui.Widget {
	st := LiveStep(r)
	if st == nil {
		st = r.Work
	}
	if st == nil && (r.Percent < 0 || r.State == "failed") {
		return nil
	}
	text, tone := "", "active"
	if st != nil {
		text = st.Text
		if st.Own {
			return stepBox(text, st.Pct, st.Busy, tone, st.Bits, max)
		}
	}
	pct := r.Percent
	if pct < 0 {
		return stepBox(text, st.Pct, st.Busy, tone, st.Bits, max)
	}
	if pct > 100 {
		pct = 100
	}
	if r.Phase == "verify" {
		bits := append([]string{fmt.Sprintf("Verifying %d%%", pct)}, verifyBits(float64(r.BytesRead), float64(r.BytesTotal), float64(r.BytesPerSecond), float64(r.SecondsLeft))...)
		return stepBox(text, pct, false, "verify", bits, max)
	}
	bits := []string{fmt.Sprintf("%d%%", pct), "measuring speed"}
	if v := r.speed(); v > 0 {
		bits[1] = BytesShort(v) + "/s"
	}
	if r.Kind == "job" && r.BytesTotal > 0 {
		bits = append(bits, BytesShort(float64(r.BytesRead))+" of "+BytesShort(float64(r.BytesTotal))+" checked")
	}
	if r.SecondsLeft > 0 {
		bits = append(bits, XferDuration(float64(r.SecondsLeft))+" left")
	}
	return stepBox(text, pct, false, tone, bits, max)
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

// openHistoryHere is History above the list: it opens at the row chosen by
// hand last, while the list still shows it (rule 607).
func (j *Jobs) openHistoryHere() *HistoryView {
	h := j.openHistory()
	if h != nil && contains(j.keys, j.handRow) {
		r := j.byKey[j.handRow]
		h.want = &r
	}
	return h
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
		j.list.SelectMiddle(o.Key)
		j.hand(o.Key)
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

// NewPlan is vmBulkToPlans (Add to a migration plan): Plan settings on a new
// plan with these VMs ticked and this name, or New migration on a computer
// that is no Hyper-V host.
func (j *Jobs) NewPlan(x *ui.Ctx, ids []string, name string) {
	if x != nil {
		j.ctx = x
	}
	if s := j.openPlanSettings(); s != nil {
		s.startNew(ids, name)
	}
}

// hasMigrationPlan says whether Plan settings has something to show: the
// replication plans that SQL and server jobs are in have no settings.
func hasMigrationPlan(pm *PlansMore, groups []JobsPlan) bool {
	if pm != nil && len(pm.Plans) > 0 {
		return true
	}
	for _, g := range groups {
		if g.Kind == "migration" {
			return true
		}
	}
	return false
}

// shownPlan is sdShownPlan: the plan that every row the list shows is in.
func (j *Jobs) shownPlan() string {
	id := ""
	for i, k := range j.keys {
		r := j.byKey[k]
		if r.Kind != "plan" || i > 0 && r.Plan != id {
			return ""
		}
		id = r.Plan
	}
	return id
}

// openRowPlan is Plan settings above the list: the plan of the row last
// chosen by hand, once, else the one all shown rows are in (rule 603), or
// else the plan used last (rule 596).
func (j *Jobs) openRowPlan() {
	id := j.handPlan
	j.handPlan = ""
	if id == "" || !contains(j.keys, j.handRow) {
		id = j.shownPlan()
	}
	s := j.openPlanSettings()
	if s == nil || id == "" {
		return
	}
	s.selected = id
	if s.Places != nil {
		s.Places.SetPick("plan", id)
	}
}

// openPlanSettings opens Build & Move > Plan settings over the list.
func (j *Jobs) openPlanSettings() *PlanSettings {
	if j.ctx == nil {
		return nil
	}
	s := OpenPlanSettings(j.ctx, j.api, j.onUI, j.ShowPick)
	s.OpenRunbook, s.OpenTool, s.Places = j.OpenRunbook, j.openTool, j.Places
	s.StartElsewhere = j.StartElsewhere
	s.RollsNow = func(name string) bool { return j.after.runsNow(name) }
	s.BackOpen = func(name string) bool { return j.after.backOpen(name) }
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
		if planOnly(rows) {
			j.openPlanCutover(j.ctx, rows)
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
	r := OpenReports(j.ctx, j.api, j.Places, j.onUI)
	return r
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

// Read reads the list and the plans again now.
func (j *Jobs) Read() { go j.load() }
