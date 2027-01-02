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

// Replicate is the native Build & Move > Replicate servers screen
// (#tabReplication): the summary tiles, the Jobs, Sources and Targets lists,
// and the pinned details pane with the selected job's drive cards and Tasks.
// It reads GET /api/repl/state every 4 seconds, as rpRefresh does.
type Replicate struct {
	// jobFor is the agent whose New job waits for the first answer.
	jobFor string
	// takenOff is the target just removed: nothing is picked in its place, so
	// a second click can't remove the next one too (lab, point 369).
	takenOff string
	vssOwn   *vssCache // the drives' shadow copy answers when Jobs isn't there
	// seenSeeded is which jobs had their initial copy at the last read.
	seenSeeded map[string]bool
	// pushSeen is which servers of the installs in pushSeenOf were in the list
	// since (rule 684).
	pushSeen         map[string]bool
	pushSeenOf       int
	emptyTop, emptyT ui.Widget
	// emptyGap keeps the details pane at the bottom while the empty Targets
	// card stands in for the list.
	emptyGap ui.Widget
	// none is the dashed line that stands in for a list without rows.
	none     *ui.Box
	noneText *ui.Label
	// noServers: no server has an agent yet, so emptyTop shows where it fits.
	noServers bool
	card      *ui.ToolCard
	ui.Node
	// lp is the password row for live drive copies (#rpLivePass) and
	// rcBusy is Reconnect Windows files while it checks.
	lp *rpLivePass
	// pairing is the agent update, start or pairing whose result is awaited.
	pairing rpPairing
	// found is what the last search for agents on the network answered
	// (rpFound), sign the current sign-in.
	found   []NwFoundAgent
	finding bool
	findAt  time.Time
	sign    SignInState
	// anyNeeds: a row shows what its drive copies need, so a narrow window
	// leaves out the Agent OK chips (.rp-any-needs).
	anyNeeds bool
	// tgtUpdating holds the targets whose service is being updated from a
	// job (rule 388); tgtOther is the last sign-in picked for a target: a
	// different account, or the current one.
	tgtUpdating map[string]bool
	tgtOther    *bool
	rcBusy      bool
	// jdRedraw redraws an open Job details drawer (rpSyncOpenJobDetails).
	jdRedraw func()
	// rvRedraw redraws an open Protect in reverse window after each read
	// (rvComparisonRead).
	rvRedraw     func()
	isoJobs      *ui.Button
	isoRow       *ui.Box
	unRedraw     func()
	unTimer      bool
	lcRestarting map[string]bool // agent|job|start: Restart was pressed
	lcQuestion   *lcAsked        // the open question about a restart
	// lcAsking holds the silent cutovers Check now asks about, lcStops what
	// came of Stop the cutover, lmTold until when a roll back may still be
	// telling the target (rules 445 to 447), lmRedraw redraws an open Roll
	// back when the cutover's state changes.
	lcAsking map[string]bool
	lcStops  map[string]*lcStopped
	lmTold   map[string]time.Time
	lmRedraw func()
	// growRead: Jobs reads the state for Extend target drive…, last at growAt.
	growRead bool
	growAt   time.Time
	api      API
	Post     func(fn func())
	Relayout func()
	Now      func() time.Time
	// Jobs opens the native forms Jobs already has (Cut over…, Test
	// failover…) on this screen, and Open in Jobs.
	Jobs *Jobs
	// Places remembers what was shown once (the Post-cutover checklist).
	Places *Places
	// OpenJobs shows a row in Jobs (asOpenFor).
	OpenJobs func(key string)
	// OpenHistory shows Migration history with this record picked.
	OpenHistory func(key string)
	// OpenTool opens another tool (Start VMs from copies).
	OpenTool func(tool string)
	// OpenFailover opens Start VMs from copies on a target ("" is this
	// computer).
	OpenFailover func(target string)
	// NewMigration starts New migration with servers picked (nwStartWith).
	NewMigration func()

	mu      sync.Mutex
	state   *RpFull
	loadErr string
	loaded  bool
	busy    bool
	// view is jobs, agents (Sources) or targets; filter is the tile.
	view, filter string
	// arm is Remove from list waiting for its second press.
	arm   map[string]bool
	note  string
	isErr bool
	noteW *saidLine // the line the details show note in
	// planReads are the drive plan reads by target, planReadW the line the
	// details show a failed one in (replicate_planread.go).
	planReads map[string]*rpPlanRead
	planReadW *saidLine
	// cutSaid is the note of a cutover asked for here, until it ends.
	cutSaid *cutSaid
	// cancelLate is the note of a cancel that came after the last copy.
	cancelLate *cutSaid
	// soonAt is when a note that a round starts soon was first shown.
	soonAt time.Time
	meter  *RateMeter
	// vs is this computer's live move plan (GET /api/repl/volsync), for the
	// drives a job copies as files.
	vs *VSState
	// rx is this computer's receiver, with what it takes in now.
	rx *ReceiverNow

	tiles   *StatTiles
	views   *ViewPills
	runbook *ui.Button
	// runbookOpen are Open runbook, Open in Word and Open PDF, shown once
	// a runbook was written.
	runbookOpen []*ui.Button
	errLine     *ui.Label
	fbar        *NoteBox
	fbarTxt     *ui.Label
	list        *ui.List
	pane        *ui.DetailsPane
	body        *ui.Box
	tasks       *ui.TaskList
	count       *ui.Label
	keys        []string
	stop        chan struct{}
	ctx         *ui.Ctx
	fixAt       map[string]ui.Rect
	// tips are what the badges of the Server cells say.
	tips tipSpots
	// lastDrawer is the last confirmation opened (tests).
	lastDrawer *rpConfirmUI
	// add is the open Add a server drawer.
	add *rpAdd
	// editor is the open job editor.
	editor *rpEditor
	// rpco is the open Cutover settings.
	rpco *rpcoCtx
	jd   *jdCtx
	// net is Network now at the toolbar's right end (#rpBwBox).
	net *rpNet
	// tt is the target platform test state (GET /api/repl/targettest),
	// read when ttAt is old; ttWin is its open window.
	tt            *TtState
	ttAt          time.Time
	ttSeq         int
	ttBusy, ttBad bool
	ttMsg         string
	ttWin         *ttWin
	// OpenPlan opens Plan settings on one migration plan.
	OpenPlan func(id string)
	// insp is the open Drive Inspector (a drive card's click).
	insp *DriveInspector
	// cutWaitSeq is the newest wait for answers before Cut over opens, and
	// savedPass what each target remembers (replicate_cutwait.go).
	cutWaitSeq int
	savedPass  map[string]*rpSavedPass
	// cut is the open Cut over window; svcCache is rpcoSvcCache.
	cut *cutWin
	// here is the open This computer's role window.
	here *hereWin
	// alertWin is the Open alerts window (rpAlertDialog).
	alertWin *rpAlertWin
	svcCache map[string]*rpcoSvcHit
	// cutEntry is jdCache: each job's saved cutover plan as last read.
	cutEntry map[string]*RpcoEntry
	// cutEst are the jobs' cutover estimates as last read, for the Cutover
	// tile's card; cutEstAsk the ones being read.
	cutEst    map[string]*CeEstimate
	cutEstAsk map[string]bool
	alertBox  *rpAlertsBox
}

type rpConfirmUI struct {
	tick *ui.ConfirmTick
	run  *ui.Button
}

// rpTips are the tiles' tooltips.
var rpTips = map[string]string{
	"agents":      "Show every server and its jobs",
	"unreachable": "Show servers whose agent does not answer",
	"jobs":        "Show every job",
	"healthy":     "Show jobs whose initial copy is complete and within their recovery point limit: ready for a test failover or cutover",
	"behind":      "Show jobs behind their recovery point limit, with the reason",
	"failing":     "Show failing jobs, with the error",
	"paused":      "Show paused jobs",
	"cutover":     "Show jobs that are cut over",
	"alerts":      "Show the open alerts, what each means and how to fix it",
}

// RpTiles are the summary tiles (renderRp's rpSummary): key, label, tone.
var RpTiles = [][3]string{{"agents", "Servers", ""}, {"unreachable", "Not answering", "warning"}, {"jobs", "Jobs", ""}, {"healthy", "Up to date", "good"}, {"behind", "Behind", "warning"}, {"failing", "Failing", "danger"}, {"paused", "Paused", ""}, {"cutover", "Cut over", ""}, {"alerts", "Alerts", "danger"}}

var rpFilterNames = map[string]string{"alerts": "Jobs with open alerts", "agents": "All servers", "unreachable": "Servers not answering", "jobs": "All jobs", "healthy": "Jobs up to date (initial copy complete, within their recovery point limit)", "behind": "Jobs behind their recovery point limit", "failing": "Failing jobs", "paused": "Paused jobs", "cutover": "Jobs cut over"}

// NewReplicate builds the screen; Start begins reading.
func NewReplicate(api API) *Replicate {
	r := &Replicate{api: api, Now: time.Now, view: "jobs", arm: map[string]bool{}, meter: &RateMeter{}, fixAt: map[string]ui.Rect{}, tips: tipSpots{}}
	r.tiles = &StatTiles{Tiles: RpTiles, Counts: map[string]int{}, hover: -1, Tips: rpTips}
	r.tiles.OnPick = r.setFilter
	r.views = &ViewPills{Items: [][2]string{{"jobs", "Jobs"}, {"agents", "Sources"}, {"targets", "Targets"}}, Selected: "jobs"}
	r.views.OnPick = r.setView
	newJob := ui.PrimaryButton("New job", func() { r.newJob("") })
	add := ui.SecondaryButton("Add a server", "", func() { r.addServer() })
	barButtons(newJob, add)
	r.runbook = ui.SecondaryButton("Write runbook", "", func() { r.writeRunbook() })
	r.runbook.Tooltip = "Every job with its steps: test failover, cutover, verify and fail back"
	open := func(text, kind string) *ui.Button {
		b := ui.SecondaryButton(text, "", func() { r.openKind(kind) })
		b.Hidden = true
		return b
	}
	r.runbookOpen = []*ui.Button{open("Open runbook", "replrunbook"), open("Open in Word", "replrunbookdocx"), open("Open PDF", "replrunbookpdf")}
	r.isoJobs = ui.SecondaryButton("Isolated jobs…", "", func() { r.openIsolation("", "", nil) })
	r.isoJobs.Hidden = true
	r.isoRow = spaceOver(0, 14, r.isoJobs)
	r.isoRow.Hidden = true
	r.net = newRpNet(r)
	bar := ui.HBox(8, r.views, newJob, add, r.runbook, r.runbookOpen[0], r.runbookOpen[1], r.runbookOpen[2], ui.Spacer(), r.net.w)
	bar.Align = ui.AlignCenter
	// The page's toolbar wraps (dock-row), so the Network now meter moves
	// to its own line on a narrow window rather than being cut off.
	bar.Wrap, bar.SpaceOver = true, 960
	r.errLine = ui.Text("", 12, ui.WeightNormal, ui.ToneBad)
	r.errLine.Wrap, r.errLine.Hidden = true, true
	r.fbarTxt = ui.Text("", 12.5, ui.WeightNormal, ui.ToneText)
	r.fbarTxt.Shrink = true
	r.fbar = &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 4, Right: 10, Bottom: 4, Left: 10}}
	r.fbar.Children = []ui.Widget{ui.HBox(6, r.fbarTxt, ui.NewLinkButton("Show all", func() { r.filter = ""; r.refresh() }), ui.Spacer())}
	r.fbar.Hidden = true
	r.list = ui.NewList(r.jobColumns(), func() []string { return r.keys })
	r.list.FitCols = true
	r.list.Memory = &listMemory{places: func() *Places { return r.Places }, key: func() string {
		if r.view == "agents" || r.view == "targets" {
			return "rp-" + r.view
		}
		return "rp-jobs"
	}}
	r.list.Squeeze = 0.9
	r.list.RowH, r.list.Grow, r.list.Dense = 28.5, 1, true
	// A live cutover's row is taller: its words, bar and percent stack. So is
	// a row whose recovery point has a second line, such as Last known.
	r.list.More = func(k string) float64 {
		a, j, ok := r.rowJob(k)
		if !ok {
			return 0
		}
		if r.progressFor(a.ID, j, nil).Side != "" {
			return 10
		}
		_, hint, _ := rpRecoveryCell(j)
		switch half := j.Recovery.halfHint(); {
		case hint != "" && half != "":
			return 8.5 + halfLine
		case hint != "" || half != "":
			return 8.5
		}
		return 0
	}
	r.list.Empty = "No jobs yet. New job picks a server and what to copy."
	r.list.OnSelect = func(string) { r.note = ""; r.showPane(); r.pollPlan() }
	r.body = ui.VBox(8)
	r.tasks = &ui.TaskList{Head: "Tasks"}
	r.pane = ui.NewDetailsPane(r.body, r.tasks)
	pagePane(r.pane, "rp", func() *Places { return r.Places }, r.relayout)
	r.pane.MetaLook(11, hintInk)
	r.pane.MetaOver = 960
	r.pane.Low = true
	rowMenus{ctx: func() *ui.Ctx { return r.ctx }, list: r.list, pane: r.pane, def: regexp.MustCompile(`^(New job|Failover & prep|Set up again)`), fixes: r.rowFixes, arrange: r.menuOrder}.attach()
	r.count = inked(ui.Text("", 11.5, ui.WeightBold, ui.ToneText), "#1f2d3d")
	// The page's empty states: above the list while no server has an
	// agent (rpEmptyTop), and in place of the Targets table while there is
	// no target server.
	r.emptyTop = emptyModern("No servers yet", "Keep a whole server copied to its new home until you cut over.",
		emptyAction{Label: "New job", Primary: true, Run: func() { r.newJob("") }},
		emptyAction{Label: "Set up this computer", Run: func() { r.OpenHere() }},
		emptyAction{Label: "Start in New migration", Run: func() {
			if r.NewMigration != nil {
				r.NewMigration()
			}
		}})
	r.emptyT = emptyModern("No target servers yet", "Add the server that receives the copies, or use this computer.",
		emptyAction{Label: "Add a target server", Primary: true, Run: func() { r.openAdd("target", "").focusFirst() }},
		emptyAction{Label: "This computer’s role", Run: func() { r.OpenHere() }})
	r.emptyGap = ui.Spacer()
	r.noneText = dashedText("")
	r.none = ui.VBox(0, dashedNote(r.noneText))
	r.none.Style.Padding.Top = 7 // .vm-empty's margin
	r.none.Hidden = true
	r.emptyTop.Base().Hidden, r.emptyT.Base().Hidden, r.emptyGap.Base().Hidden = true, true, true
	r.alertBox = newRpAlertsBox(r.openAlerts)
	card := ui.NewToolCard("Replicate whole servers", r.openAbout, ui.NewDockTop(r.tiles, bar), r.errLine, r.alertBox, r.isoRow, r.fbar, r.emptyTop, r.emptyT, r.none, r.emptyGap, r.list, ui.NewDockBar(r.pane, r.count)).AsDock(12)
	card.Grow = 1
	r.card = card
	// Beside a pane docked right, what is under the toolbar stays over the list.
	card.Body().LeftFrom = r.alertBox
	r.Children = []ui.Widget{card}
	r.Grow = 1
	r.refresh()
	return r
}

func (r *Replicate) onUI(fn func()) {
	if r.Post != nil {
		r.Post(fn)
	} else {
		fn()
	}
}

func (r *Replicate) relayout() {
	if r.Relayout != nil {
		r.Relayout()
	} else if r.ctx != nil && r.ctx.UI != nil {
		r.ctx.UI.Layout()
	}
}

// Start reads /api/repl/state now and every 4 seconds until Stop.
func (r *Replicate) Start() {
	if r.stop != nil {
		return
	}
	r.stop = make(chan struct{})
	stop := r.stop
	r.net.start()
	go func() {
		for {
			r.load()
			select {
			case <-stop:
				return
			case <-time.After(4 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (r *Replicate) Stop() {
	if r.stop != nil {
		close(r.stop)
		r.stop = nil
	}
	r.net.halt()
}

func (r *Replicate) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st RpFull
	err := r.api.Get(ctx, "/api/repl/state", &st)
	var vs *VSState
	var now struct {
		VMware struct {
			Receiver *ReceiverNow `json:"receiver"`
		} `json:"vmware"`
		Computer string `json:"computerName"`
		Account  string `json:"signedInAccount"`
	}
	if err == nil {
		_ = r.api.Get(ctx, "/api/state", &now) // without it nothing arrives here
	}
	rx := now.VMware.Receiver
	receives := err == nil && (st.localReceiver().Running || rx != nil && (rx.Running || rx.ServiceRunning))
	if err == nil && (receives || st.Summary.Jobs+rpJobCount(&st) > 0) {
		var v VSState
		if r.api.Get(ctx, "/api/repl/volsync", &v) == nil {
			vs = &v
		}
	}
	r.onUI(func() {
		r.loaded = true
		r.vs, r.rx = vs, rx
		if now.Account != "" {
			r.sign.ComputerName, r.sign.SignedInAccount = now.Computer, now.Account
		}
		if err != nil {
			r.loadErr = err.Error()
		} else {
			r.loadErr, r.state = "", &st
			r.pairResult()
		}
		r.refresh()
		if a := r.jobFor; err == nil && a != "" {
			r.jobFor = ""
			r.newJob(a)
		}
		if err == nil {
			r.noticeSeeded()
			r.findLost()
		}
		r.markPushed()
		if r.add != nil {
			r.add.sync()
		}
		r.relayout()
		r.pollPlan()
		if kind, a, j := rpKeyParts(r.list.Selected); err == nil && kind == "j" && r.stop != nil {
			r.checklistAfterSwitch(a, j)
		}
	})
}

// RefreshTargets asks every target now what it needs (rule 381).
func (r *Replicate) RefreshTargets() {
	if r.state == nil || len(r.state.Targets) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if r.api.Post(ctx, "/api/repl/targets", map[string]any{"action": "refresh"}, nil) == nil {
			r.load()
		}
	}()
}

// ShowView picks Jobs, Sources or Targets (setRpView), as the cards of New
// migration open the screen on Jobs.
func (r *Replicate) ShowView(v string) { r.setView(v) }

func (r *Replicate) setView(v string) {
	if v != "agents" && v != "targets" {
		v = "jobs"
	}
	r.view, r.views.Selected = v, v
	r.list.Columns = r.columns()
	r.list.ToStart()
	r.list.Selected = ""
	r.refresh()
	r.relayout()
}

// setFilter is setRpFilter: a tile filters the list to what it counts;
// the same tile again, or Show all, clears it.
func (r *Replicate) setFilter(name string) {
	if name == "alerts" {
		if r.filter == "alerts" {
			r.filter = ""
		} else {
			r.filter = "alerts"
		}
		r.refresh()
		r.relayout()
		if r.filter != "" {
			r.openAlerts()
		}
		return
	}
	if r.filter == name || name == "agents" || name == "jobs" {
		r.filter = ""
	} else {
		r.filter = name
	}
	want := "jobs"
	if name == "agents" || name == "unreachable" {
		want = "agents"
	}
	if want != r.view {
		r.view, r.views.Selected = want, want
		r.list.Columns = r.columns()
		r.list.ToStart()
	}
	r.refresh()
	r.relayout()
}

func (r *Replicate) agents() []RpAgentRow {
	if r.state == nil {
		return nil
	}
	return r.state.Agents
}

func (r *Replicate) agent(id string) (RpAgentRow, bool) {
	for _, a := range r.agents() {
		if a.ID == id {
			return a, true
		}
	}
	return RpAgentRow{}, false
}

func (r *Replicate) job(agentID, jobID string) (RpAgentRow, RpJob, bool) {
	a, ok := r.agent(agentID)
	if !ok {
		return a, RpJob{}, false
	}
	for _, j := range a.Live.Jobs {
		if j.Spec.ID == jobID {
			return a, j, true
		}
	}
	return a, RpJob{}, false
}

func (r *Replicate) target(id string) (RpTargetRow, bool) {
	if id == localTargetID {
		if t := r.localTarget(); t != nil {
			return *t, true
		}
		return RpTargetRow{}, false
	}
	if r.state != nil {
		for _, t := range r.state.Targets {
			if t.ID == id {
				return t, true
			}
		}
	}
	return RpTargetRow{}, false
}

// rpKeyParts splits a list key: "j|agent|job", "a|agent" or "t|target".
func rpKeyParts(k string) (kind, a, b string) {
	p := strings.SplitN(k, "|", 3)
	kind = p[0]
	if len(p) > 1 {
		a = p[1]
	}
	if len(p) > 2 {
		b = p[2]
	}
	return
}

func (r *Replicate) alertJobs() map[string]bool {
	out := map[string]bool{}
	for _, a := range r.agents() {
		for _, al := range a.Live.Alerts {
			if !al.Cleared && al.Job != "" {
				out[al.Job] = true
			}
		}
	}
	return out
}

func (r *Replicate) jobMatches(j RpJob, alerts map[string]bool) bool {
	switch r.filter {
	case "alerts":
		return alerts[j.Spec.ID]
	case "", "agents", "jobs", "unreachable":
		return true
	}
	return rpJobBucket(j) == r.filter
}

// refresh recomputes the tiles, the rows and the pane.
func (r *Replicate) refresh() {
	r.lcAskSync()
	r.attachFlows()
	r.attachDrives()
	st := r.state
	if w := r.here; w != nil && !w.closed {
		w.renderBar()
	}
	if w := r.alertWin; w != nil && !w.closed {
		r.renderAlerts()
	}
	sum := RpSummary{}
	if st != nil {
		sum = st.Summary
		n := map[string]int{}
		jobs := 0
		for _, a := range st.Agents {
			for _, j := range a.Live.Jobs {
				jobs++
				n[rpJobBucket(j)]++
			}
		}
		if jobs > 0 {
			sum.Jobs, sum.Healthy, sum.Behind, sum.Failing, sum.Paused, sum.CutOver = jobs, n["healthy"], n["behind"], n["failing"], n["paused"], n["cutover"]
		}
	}
	r.tiles.Counts = map[string]int{"agents": sum.Agents, "unreachable": sum.Unreachable, "jobs": sum.Jobs, "healthy": sum.Healthy, "behind": sum.Behind, "failing": sum.Failing, "paused": sum.Paused, "cutover": sum.CutOver, "alerts": sum.Alerts}
	r.alertBox.show(r.openAlertItems(), r.Now())
	r.tiles.Hidden = sum.Agents == 0 && sum.Jobs == 0
	r.runbook.Disabled = r.busy || sum.Jobs == 0
	switch {
	case r.loadErr != "":
		r.errLine.Text = "The replication state could not be read: " + r.loadErr + ". It is read again every few seconds."
	case st != nil && st.Error != "":
		r.errLine.Text = "The console's records could not be opened: " + st.Error
	default:
		r.errLine.Text = ""
	}
	r.errLine.Hidden = r.errLine.Text == ""
	r.keys = r.rowKeys()
	r.fitNeeds()
	r.fbar.Hidden = r.filter == "" || r.view == "targets"
	if !r.fbar.Hidden {
		r.fbarTxt.Text = rpFilterNames[r.filter] + ": " + r.filterCount()
	}
	switch {
	case !r.loaded:
		r.list.Empty = "Reading the replication state…"
	case r.view == "targets":
		r.list.Empty = "No target servers yet. Add a server adds the server that receives the copies."
	case r.filter != "":
		r.list.Empty = "Nothing matches. Show all to see every job."
	case len(r.agents()) == 0:
		r.list.Empty = "No servers yet. New job installs the agent on the server you are moving."
	default:
		r.list.Empty = "No jobs yet. New job picks a server and what to copy."
	}
	nt := len(r.allTargets())
	noServers := r.loaded && len(r.agents()) == 0
	r.noServers = noServers && r.view != "targets"
	r.emptyTop.Base().Hidden = !r.noServers
	r.emptyT.Base().Hidden = !(r.loaded && r.view == "targets" && len(r.keys) == 0)
	r.none.Hidden = !(r.loaded && r.view != "targets" && len(r.keys) == 0)
	r.noneText.Text = r.list.Empty
	r.list.Hidden = !r.emptyT.Base().Hidden || !r.none.Hidden
	r.pane.Hidden = r.loaded && len(r.agents()) == 0 && nt == 0
	r.emptyGap.Base().Hidden = !r.list.Hidden
	switch {
	case r.view == "targets" && nt > 0:
		r.count.Text = plural(nt, "target server")
	case r.view != "targets" && len(r.agents()) > 0:
		r.count.Text = plural(len(r.agents()), "server") + ", " + plural(sum.Jobs, "job")
	default:
		r.count.Text = ""
	}
	r.count.Hidden = r.count.Text == ""
	if !contains(r.keys, r.list.Selected) {
		r.list.Selected = ""
		if r.takenOff == "" || r.view != "targets" {
			r.list.Selected = r.firstPick()
			r.takenOff = ""
		}
	} else if r.list.Selected != "t|"+r.takenOff {
		r.takenOff = ""
	}
	r.showPane()
	if r.isoJobs != nil {
		n := 0
		if r.state != nil {
			n = len(r.state.Isolation)
		}
		r.isoJobs.Hidden, r.isoJobs.Text = n == 0, "Isolated jobs ("+itoa(n)+")…"
		r.isoRow.Hidden = n == 0
	}
	if r.rvRedraw != nil {
		r.rvRedraw()
	}
	if r.unRedraw != nil {
		r.unRedraw()
		// rpUnRender reads again every 1.5 s while the removal runs.
		if u := r.state; u != nil && u.Uninstall != nil && u.Uninstall.Running && !r.unTimer {
			r.unTimer = true
			time.AfterFunc(1500*time.Millisecond, func() {
				r.onUI(func() { r.unTimer = false })
				r.load()
			})
		}
	}
	if r.net != nil {
		r.net.render()
	}
	if r.jdRedraw != nil {
		r.jdRedraw()
	}
	if r.lmRedraw != nil {
		r.lmRedraw()
	}
}

func (r *Replicate) filterCount() string {
	if r.filter == "unreachable" {
		return plural(len(r.keys), "server")
	}
	n := 0
	for _, k := range r.keys {
		if strings.HasPrefix(k, "j|") {
			n++
		}
	}
	return plural(n, "job")
}

// rowKeys is renderRpAgents' rows for the view and filter.
func (r *Replicate) rowKeys() []string {
	var keys []string
	if r.view == "targets" {
		for _, t := range r.allTargets() {
			keys = append(keys, "t|"+t.ID)
		}
		return keys
	}
	alerts := r.alertJobs()
	agents := r.agents()
	if r.filter != "" {
		var keep []RpAgentRow
		for _, a := range agents {
			if r.filter == "unreachable" {
				if !a.Live.Reachable && !a.Live.Pending {
					keep = append(keep, a)
				}
				continue
			}
			for _, j := range a.Live.Jobs {
				if r.jobMatches(j, alerts) {
					keep = append(keep, a)
					break
				}
			}
		}
		agents = keep
	}
	if r.view == "agents" {
		for _, a := range agents {
			keys = append(keys, "a|"+a.ID)
		}
		return keys
	}
	for _, a := range agents {
		for _, j := range a.Live.Jobs {
			if r.jobMatches(j, alerts) {
				keys = append(keys, "j|"+a.ID+"|"+j.Spec.ID)
			}
		}
	}
	if r.filter == "" {
		for _, a := range agents {
			if len(a.Live.Jobs) == 0 {
				keys = append(keys, "a|"+a.ID)
			}
		}
	}
	return keys
}

// firstPick is rpPaneRender's choice: a failing or behind job first, then
// the first job, then the first row.
func (r *Replicate) firstPick() string {
	for _, k := range r.keys {
		if kind, a, b := rpKeyParts(k); kind == "j" {
			if _, j, ok := r.job(a, b); ok && (j.Status.State == "error" || rpJobBucket(j) == "behind") {
				return k
			}
		}
	}
	for _, k := range r.keys {
		if strings.HasPrefix(k, "j|") {
			return k
		}
	}
	if len(r.keys) > 0 {
		return r.keys[0]
	}
	return ""
}

func (r *Replicate) columns() []*ui.ListColumn {
	switch r.view {
	case "agents":
		return r.agentColumns()
	case "targets":
		return r.targetColumns()
	}
	return r.jobColumns()
}

func (r *Replicate) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (r *Replicate) Layout(x *ui.Ctx, rc ui.Rect) {
	r.ctx = x
	r.Bounds = rc
	in := rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7})
	// The "No servers yet" card repeats the toolbar's New job and the list's
	// own empty line; a short window gives its room to the list and the
	// details pane. The shortest ones give up the title line too.
	r.emptyTop.Base().Hidden = !r.noServers || rc.H < 600
	r.card.NoHead = rc.H < 450
	r.alertBox.fit(x, r.card, r.pane.DockedRight(x), in)
	r.Children[0].Layout(x, in)
}

func (r *Replicate) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &r.Node) }

func (r *Replicate) Event(*ui.Ctx, *ui.Event) bool { return false }

func (r *Replicate) openAbout() {
	if r.ctx == nil {
		return
	}
	paras := []string{
		"Install the replication agent on the servers you are moving, physical or virtual, then keep every disk copied to the new machine until you cut over. Each round sends only what changed since the last one.",
		"Jobs shows one line per job, Sources one line per server with the agent, and Targets the servers that receive the copies. Pick a line to see its details and tasks below the list.",
		"Alerts: a job raises an alert when its recovery point is older than its RPO limit, when three rounds fail in a row, or when a cutover is rolled back.",
	}
	var kids []ui.Widget
	for _, p := range paras {
		kids = append(kids, formHelp(p))
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	d := ui.NewDrawer("About Replicate servers", aboutBox("replicate", kids...), closeBtn)
	cl := d.Open(r.ctx)
	closeBtn.OnClick = cl
}

// ViewPills is .vm-views: round buttons, the picked one filled blue.
type ViewPills struct {
	ui.Node
	Items    [][2]string // key, label
	Selected string
	OnPick   func(key string)
	// Bar is .srv-switch: a light bar across the page whose open view is a
	// raised white tab.
	Bar   bool
	hover int
	rects []ui.Rect
}

func (v *ViewPills) font(x *ui.Ctx) ui.Font {
	return x.Theme.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightBold)
}

func (v *ViewPills) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	if v.Bar {
		return ui.Size{W: avail.W, H: 32*x.Fz() + 12}
	}
	f, w := v.font(x), 0.0
	for i, it := range v.Items {
		if i > 0 {
			w += 6
		}
		w += x.Measure(f, it[1]).W + 28
	}
	return ui.Size{W: w, H: 32 * x.Fz()}
}

func (v *ViewPills) Layout(x *ui.Ctx, r ui.Rect) {
	v.Bounds = r
	f, px := v.font(x), r.X
	v.rects = v.rects[:0]
	if v.Bar {
		px += 6
		for _, it := range v.Items {
			w := 2 + 2*11*x.Sp() + x.Measure(f, it[1]).W
			v.rects = append(v.rects, ui.Rect{X: px, Y: r.Y + 6, W: w, H: r.H - 12})
			px += w + 6
		}
		return
	}
	for _, it := range v.Items {
		w := x.Measure(f, it[1]).W + 28
		v.rects = append(v.rects, ui.Rect{X: px, Y: r.Y, W: w, H: r.H})
		px += w + 6
	}
}

func (v *ViewPills) Paint(x *ui.Ctx, c ui.Canvas) {
	t, f := x.Theme, v.font(x)
	if v.Bar {
		line := t.Themed(ui.Hex("#e4e8ef"), ui.TwinFill)
		c.FillRoundRect(v.Bounds, 8, t.Themed(ui.Hex("#f8f9fb"), ui.TwinFill))
		c.StrokeRoundRect(v.Bounds, 8, 1, line)
		for i, rc := range v.rects {
			ink := ui.Hex("#52647c")
			if v.Items[i][0] == v.Selected {
				ink = ui.Hex("#101828")
				c.FillRoundRect(rc, 6, t.Themed(ui.Hex("#ffffff"), ui.TwinFill))
				c.StrokeRoundRect(rc, 6, 1, line)
			} else {
				f.Weight = ui.WeightMedium
				darkViewEdge(t, c, rc)
				if x.Hovered(v) && v.hover == i {
					ink = ui.Hex("#101828")
				}
			}
			ui.TextCentered(c, f, t.Themed(ink, ui.TwinText), rc.X+1+11*x.Sp(), rc, v.Items[i][1])
			f.Weight = ui.WeightSemibold
		}
		return
	}
	for i, rc := range v.rects {
		on := v.Items[i][0] == v.Selected
		fill, line, ink := ui.Hex("#ffffff"), ui.Hex("#cfd8e4"), ui.Hex("#334156")
		if !on && x.Hovered(v) && v.hover == i {
			fill = ui.Hex("#f5f7fa")
		}
		if on {
			fill, line, ink = t.Primary, t.Primary, ui.Hex("#ffffff")
		}
		if !on {
			fill = t.Themed(fill, ui.TwinFill)
		}
		c.FillRoundRect(rc, rc.H/2, fill)
		c.StrokeRoundRect(rc, rc.H/2, 1, t.Themed(line, ui.TwinFill))
		if on {
			ui.TextCentered(c, f, ink, rc.X+14, rc, v.Items[i][1])
		} else {
			ui.TextCentered(c, f, t.Themed(ink, ui.TwinText), rc.X+14, rc, v.Items[i][1])
		}
	}
}

func (v *ViewPills) Event(x *ui.Ctx, e *ui.Event) bool {
	at := -1
	for i, rc := range v.rects {
		if rc.Contains(e.Pos) {
			at = i
		}
	}
	switch e.Kind {
	case ui.MouseMove:
		if at != v.hover {
			v.hover = at
			x.Invalidate()
		}
		return at >= 0
	case ui.MouseDown:
		return at >= 0
	case ui.MouseUp:
		if at >= 0 && v.OnPick != nil {
			v.OnPick(v.Items[at][0])
		}
		return at >= 0
	}
	return false
}

// paintTrack draws statusTrack's five arrow steps (.vm-track) at x in
// cell and returns where they end. spot, if any, gets each step's place
// with what its color means.
func paintTrack(x *ui.Ctx, c ui.Canvas, states []string, at float64, cell ui.Rect, spot ...func(ui.Rect, string)) float64 {
	t := x.Theme
	f := t.SansFont(10.5, ui.WeightNormal)
	fb := t.SansFont(10.5, ui.WeightSemibold)
	h := 17.75
	y := cell.Y + (cell.H-h)/2
	padL, padR := 9*x.Sp(), 7*x.Sp()
	// A step that does not fit is cut at the cell's edge, as the page does.
	c.PushClip(cell)
	defer c.PopClip()
	for i, name := range TrackStages {
		st := trkTodo
		if i < len(states) {
			st = states[i]
		}
		fill, ink, font := ui.Hex("#eef1f5"), ui.Hex("#7a889b"), f
		switch st {
		case trkDone:
			fill, ink = ui.Hex("#dcefe3"), ui.Hex("#1d6b43")
		case trkCurrent:
			fill, ink, font = ui.Hex("#2563eb"), ui.Hex("#ffffff"), fb
		case trkFailed:
			fill, ink, font = ui.Hex("#c0392b"), ui.Hex("#ffffff"), fb
		case trkWarn:
			fill, ink, font = ui.Hex("#fdf0d5"), ui.Hex("#8a5a00"), fb
		case trkSkip:
			fill, ink = ui.Hex("#f6f7f9"), ui.Hex("#9aa6b5")
		}
		pl := padL
		if i == 0 {
			pl = padR
		}
		w := c.MeasureText(font, name).W + pl + padR
		if at >= cell.Right() {
			break
		}
		for _, s := range spot {
			s(ui.Rect{X: at, Y: y, W: math.Min(w, cell.Right()-at), H: h}, name+": "+trackWord[st])
		}
		left := 5.0
		if i == 0 {
			left = 0
		}
		poly := []ui.Point{{X: at, Y: y}, {X: at + w - 5, Y: y}, {X: at + w, Y: y + h/2}, {X: at + w - 5, Y: y + h}, {X: at, Y: y + h}, {X: at + left, Y: y + h/2}}
		if st == trkCurrent || st == trkFailed {
			c.FillPath([][]ui.Point{poly}, fill)
		} else {
			c.FillPath([][]ui.Point{poly}, t.Themed(fill, ui.TwinFill))
		}
		col := ink
		if st != trkCurrent && st != trkFailed {
			col = t.Themed(ink, ui.TwinText)
		}
		ui.TextCentered(c, font, col, at+pl, ui.Rect{X: at, Y: y, W: w, H: h}, name)
		if st == trkSkip {
			tw := c.MeasureText(font, name).W
			c.FillRect(ui.Rect{X: at + pl, Y: y + h/2, W: tw, H: 1}, col)
		}
		at += w + 2
	}
	return at
}

// trackWord is what a step's color means (statusTrack's titles).
var trackWord = map[string]string{trkDone: "done", trkCurrent: "now", trkFailed: "failed here", trkWarn: "finished, check the steps", trkTodo: "not yet", trkSkip: "optional, not done"}

// trackWidth is what paintTrack takes for states.
func trackWidth(x *ui.Ctx, states []string) float64 {
	w := 0.0
	for i, name := range TrackStages {
		weight := ui.WeightNormal
		if i < len(states) && (states[i] == trkCurrent || states[i] == trkFailed || states[i] == trkWarn) {
			weight = ui.WeightSemibold
		}
		w += x.Measure(x.Theme.SansFont(10.5, weight), name).W + 16*x.Sp() + 2
	}
	return w
}

// paintRowButton draws a row's small button (.dp-fix), primary or not,
// and returns its rectangle.
func paintRowButton(x *ui.Ctx, c ui.Canvas, text string, primary bool, at float64, cell ui.Rect) ui.Rect {
	t := x.Theme
	w := rowButtonW(x, text, primary)
	if at+w > cell.Right() {
		at = cell.Right() - w
	}
	b := ui.Rect{X: at, Y: cell.Y + (cell.H-22)/2, W: w, H: 22}
	fill, line, ink := t.Primary, t.Primary, ui.Hex("#ffffff")
	if !primary {
		fill, line, ink = t.Surface, t.LineStrong, t.Ink
		if t.IsDark() && !t.IsStage() && strings.HasPrefix(text, "Roll back") {
			fill = ui.DarkTwin(ui.Hex("#fffafa"), ui.TwinFill) // .danger-button
		}
	}
	paintRowButtonIn(x, c, b, text, primary, fill, line, ink)
	ui.RowButton(x, b)
	return b
}

// rowButton is paintRowButton while no request runs, else the same button
// off (syncRpButtons): a press on it does nothing then.
func (r *Replicate) rowButton(x *ui.Ctx, c ui.Canvas, text string, primary bool, at float64, cell ui.Rect) ui.Rect {
	if !r.busy {
		return paintRowButton(x, c, text, primary, at, cell)
	}
	if !primary {
		var b ui.Rect
		ui.WithOpacity(c, 0.5, func() { b = paintRowButton(x, c, text, false, at, cell) })
		return b
	}
	w := rowButtonW(x, text, true)
	b := ui.Rect{X: math.Min(at, cell.Right()-w), Y: cell.Y + (cell.H-22)/2, W: w, H: 22}
	t := x.Theme
	fill, ink := t.Surface3, t.Ink2
	if t.IsDark() {
		fill, ink = ui.DarkTwin(ui.Hex("#c3cbd8"), ui.TwinFill), ui.DarkTwin(ui.Hex("#ffffff"), ui.TwinText)
	}
	paintRowButtonIn(x, c, b, text, true, fill, t.Page().LineStrong, ink)
	return b
}

func paintRowButtonIn(x *ui.Ctx, c ui.Canvas, b ui.Rect, text string, primary bool, fill, line, ink ui.Color) {
	c.FillRoundRect(b, 6, fill)
	c.StrokeRoundRect(b, 6, 1, line)
	tx := b.X + 9
	if n := ui.IconFor(text); ui.HasIcon(n) {
		ui.Icon(c, n, ui.Rect{X: tx - 2, Y: b.Y + 4, W: 14, H: 14}, ink)
		tx += 15.5
	}
	ui.TextCentered(c, rowButtonFont(x, primary), ink, tx, b, text)
}

func rowButtonFont(x *ui.Ctx, primary bool) ui.Font {
	if primary {
		return x.Theme.SansFont(11.5, ui.WeightSemibold)
	}
	return x.Theme.SansFont(11.5, 500)
}

// rowButtonW is how wide paintRowButton draws text: 8 px at each side, and
// its icon (uiIconRules) when its words have one.
func rowButtonW(x *ui.Ctx, text string, primary bool) float64 {
	w := x.Measure(rowButtonFont(x, primary), text).W + 18
	if ui.HasIcon(ui.IconFor(text)) {
		w += 15.5
	}
	return w
}

// paintChipAt draws a chip at x, centered in cell, and returns its width. A
// chip wider than its room is drawn narrower with its words cut, so a cell
// never hides a state; it draws nothing only where another part of the cell
// left no room worth using.
func paintChipAt(x *ui.Ctx, c ui.Canvas, ch *ui.Chip, at float64, cell ui.Rect) float64 {
	s := ch.Measure(x, ui.Size{W: math.Inf(1), H: math.Inf(1)})
	if room := cell.Right() - at; s.W > room {
		if room < 28 && at > cell.X+0.5 {
			return 0
		}
		s.W = math.Max(0, room)
	}
	ch.Layout(x, ui.Rect{X: at, Y: cell.Y + (cell.H-s.H)/2, W: s.W, H: s.H})
	ch.Paint(x, c)
	return s.W
}

// rpChipTone is .rp-chip's colors. The page styles only these three:
// info, active and error chips are the plain ones.
var rpChipTone = map[string]ui.ChipTone{"good": ui.ChipGood, "warning": ui.ChipWarning, "danger": ui.ChipDanger, "": ui.ChipNeutral}

// agentFix is the agent's fix button in its row: Pair again, Start agent
// or Update agent.
func (r *Replicate) agentFix(a RpAgentRow) (text string, run func()) {
	st := rpAgentState(a)
	up := RpAgentUpdates{}
	console := ""
	if r.state != nil {
		up, console = r.state.AgentUpdates, r.state.ConsoleVersion
	}
	running := r.state != nil && r.state.Pushing && up.Running == a.ID
	if running {
		return "", nil
	}
	switch {
	case st.Pair:
		return "Pair again", func() { r.repair(a, "pair") }
	case st.Start:
		return "Start agent", func() { r.repair(a, "start") }
	}
	if _, wait := up.Waiting[a.ID]; wait {
		return "", nil
	}
	if rpNeedsUpdate(a, console) {
		return "Update agent", func() { r.repair(a, "update") }
	}
	return "", nil
}

// listFix is agentFix in a list: up to 1200 px wide only its details offer
// Start agent for a server that just doesn't answer (.rp-start-maybe).
func (r *Replicate) listFix(x *ui.Ctx, a RpAgentRow) (string, func()) {
	if rpAgentState(a).Maybe && x != nil && x.WindowSize().W <= 1200 {
		return "", nil
	}
	return r.agentFix(a)
}

// agentFixTip is the title of agentFix's button; Pair again has none.
func (r *Replicate) agentFixTip(a RpAgentRow, text string) string {
	switch text {
	case "Start agent":
		return "Starts the agent service on " + agentName(a) + " remotely. Nothing is installed and its jobs carry on where they stopped."
	case "Update agent":
		how := ""
		if rpCanDirectUpdate(a) {
			how = " over its paired connection (no Windows password needed)"
		}
		version := ""
		if r.state != nil {
			version = r.state.ConsoleVersion
		}
		return "Installs this console's version (" + version + ") on " + hostPort.ReplaceAllString(a.Address, "") + how + ". Its port, key and jobs are kept, and replication carries on after."
	}
	return ""
}

// agentChips are the chips after the server's name in its row.
func (r *Replicate) agentChips(a RpAgentRow) []*ui.Chip {
	st := rpAgentState(a)
	chips := []*ui.Chip{ui.NewChip(st.Text, rpChipTone[st.Tone])}
	if !a.Live.Reachable && a.Live.Error != "" {
		chips[0].Tooltip = a.Live.Error
		if st.Flow {
			chips[0].Tooltip = "Its data arrives at this receiver, but its status did not answer this console: " + a.Live.Error
		}
	}
	add := func(text string, tone ui.ChipTone, tip string) {
		ch := ui.NewChip(text, tone)
		ch.Tooltip = tip
		chips = append(chips, ch)
	}
	if r.state == nil {
		return chips
	}
	up := r.state.AgentUpdates
	switch {
	case r.state.Pushing && up.Running == a.ID:
		verb := map[string]string{"update": "Updating", "start": "Starting", "pair": "Pairing"}[r.runMode(a, st.Start)]
		add(verb+" agent…", ui.ChipNeutral, verb+" the agent on "+agentName(a)+". This takes about a minute.")
	case hasKey(up.Waiting, a.ID):
		add("Update queued", ui.ChipNeutral, "Waits until the current copy round finishes, then updates by itself.")
	case rpNeedsUpdate(a, r.state.ConsoleVersion):
		add("Out of date", ui.ChipWarning, "Agent "+a.Live.Version+"; this console is "+r.state.ConsoleVersion+".")
	}
	return chips
}

func hasKey[V any](m map[string]V, k string) bool { _, ok := m[k]; return ok }

// paintServer draws the server cell: the name (600), its agent chips and
// its fix button.
func (r *Replicate) paintServer(x *ui.Ctx, c ui.Canvas, key string, a RpAgentRow, cell ui.Rect) {
	f := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightSemibold)
	name := ui.TextFits(c, f, agentName(a), math.Max(60, cell.W*0.45))
	ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, cell, name)
	delete(r.tips, key)
	spot := func(at ui.Rect, t string) { r.tips.add(key, at, t) }
	px := paintRolesAt(x, c, roleNames.of(a.Name), cell.X+c.MeasureText(f, name).W+8, cell, spot)
	for i, ch := range r.agentChips(a) {
		if i == 0 && r.anyNeeds && rpAgentState(a).Tone == "good" && x.WindowSize().W <= 1200 {
			continue
		}
		w := paintChipAt(x, c, ch, px, cell)
		if w == 0 {
			break
		}
		if ch.Tooltip != "" {
			spot(ch.Bounds, ch.Tooltip)
		}
		px += w + 4
	}
	if text, run := r.listFix(x, a); run != nil && px < cell.Right() {
		r.fixAt[key] = r.rowButton(x, c, text, true, px, cell)
		if tip := r.agentFixTip(a, text); tip != "" {
			spot(r.fixAt[key], tip)
		}
	} else {
		delete(r.fixAt, key)
	}
}

func (r *Replicate) clickFix(key string, p ui.Point) bool {
	b, ok := r.fixAt[key]
	if !ok || !b.Contains(p) {
		return false
	}
	if r.busy {
		return true
	}
	_, id, _ := rpKeyParts(key)
	if a, ok := r.agent(id); ok {
		if _, run := r.agentFix(a); run != nil {
			run()
			return true
		}
	}
	return false
}

func (r *Replicate) rowJob(k string) (RpAgentRow, RpJob, bool) {
	kind, a, b := rpKeyParts(k)
	if kind != "j" {
		ag, ok := r.agent(a)
		return ag, RpJob{}, ok && false
	}
	return r.job(a, b)
}

func (r *Replicate) rowAgent(k string) (RpAgentRow, bool) {
	_, a, _ := rpKeyParts(k)
	return r.agent(a)
}

// jobColumns is the Jobs view: Job, Server, State, Progress, Recovery
// point, Next round and the row's button.
func (r *Replicate) jobColumns() []*ui.ListColumn {
	jobText := func(k string) string {
		if _, j, ok := r.rowJob(k); ok {
			return j.Spec.Name
		}
		return "No job yet"
	}
	name := &ui.ListColumn{Key: "job", Title: "Job", Width: 191, Text: jobText}
	name.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		f := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal)
		col := x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText)
		chip := r.watchChip(k)
		room := cell.W
		if chip != nil {
			room = math.Max(40, room-chip.Measure(x, ui.Size{W: cell.W, H: cell.H}).W-5)
		}
		name := ui.TextFits(c, f, jobText(k), room)
		ui.TextCentered(c, f, col, cell.X, cell, name)
		if chip != nil {
			paintChipAt(x, c, chip, cell.X+c.MeasureText(f, name).W+5, cell)
		}
	}
	// The name and its chip stand whole: the page's table sizes this column
	// by them.
	name.Least = func(x *ui.Ctx) float64 {
		f, w := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal), 0.0
		for _, k := range r.list.Rows() {
			if chip := r.watchChip(k); chip != nil {
				w = math.Max(w, x.Measure(f, jobText(k)).W+5+chip.Measure(x, ui.Size{W: 400, H: 30}).W)
			}
		}
		return math.Min(w, 420)
	}
	server := &ui.ListColumn{Key: "server", Title: "Server", Width: 336, Text: func(k string) string { a, _ := r.rowAgent(k); return agentName(a) }}
	server.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		if a, ok := r.rowAgent(k); ok {
			r.paintServer(x, c, k, a, cell)
		}
	}
	server.Click = func(k string, p ui.Point, _ ui.Rect) bool { return r.clickFix(k, p) }
	server.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if t := r.tips.under(k, p); t != "" {
			return t
		}
		a, ok := r.rowAgent(k)
		if !ok {
			return ""
		}
		t := a.Address
		if a.Live.Platform != "" {
			t += ", " + a.Live.Platform
		}
		if v := r.seenVer(a); v != "" {
			t += ", agent " + v
		}
		if !a.Live.Reachable && len(a.Live.Jobs) > 0 {
			t += ", last known state"
		}
		return t
	}
	name.Tip = func(k string, p ui.Point, in ui.Rect) string {
		if ch := r.watchChip(k); ch != nil && ch.Tooltip != "" && p.X > in.X+in.W/2 {
			return ch.Tooltip
		}
		return jobText(k)
	}
	state := &ui.ListColumn{Key: "state", Title: "State", Width: 206, Text: func(k string) string {
		if a, j, ok := r.rowJob(k); ok {
			if a.Live.Pending && !a.Live.Reachable {
				return "Checking the agent"
			}
			if !a.Live.Reachable {
				return "Agent not answering"
			}
			return rpStateText(j)
		}
		return ""
	}}
	state.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		a, j, ok := r.rowJob(k)
		if !ok {
			return
		}
		states, _ := rpJobTrack(j, !a.Live.Reachable && len(a.Live.Jobs) > 0)
		r.paintState(x, c, k, a, j, states, cell)
	}
	state.Least = func(x *ui.Ctx) float64 {
		w := 0.0
		for _, k := range r.list.Rows() {
			if a, j, ok := r.rowJob(k); ok {
				w = math.Max(w, r.stateNeed(x, a, j))
			}
		}
		return w
	}
	state.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if t := r.tips.under("state:"+k, p); t != "" {
			return t
		}
		a, j, ok := r.rowJob(k)
		if !ok {
			return ""
		}
		if n := r.rowNeed(a, j); n.Tip != "" {
			return n.Tip
		}
		return rpJobAdvice(a, j, r.passwordNeeded(a.ID, j), r.copiesEnded(a.ID, j), r.Now())
	}
	state.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		b, ok := r.fixAt["copies:"+k]
		if !ok || !b.Contains(p) {
			return false
		}
		if a, j, ok := r.rowJob(k); ok {
			if n := r.rowNeed(a, j); n.Run != nil && !n.Busy && !r.busy {
				n.Run()
			}
		}
		return true
	}
	progress := &ui.ListColumn{Key: "progress", Title: "Progress", Width: 224, Text: func(k string) string {
		if a, j, ok := r.rowJob(k); ok {
			return r.progressFor(a.ID, j, nil).Word
		}
		return ""
	}}
	progress.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		a, j, ok := r.rowJob(k)
		if !ok {
			return
		}
		p := r.progressFor(a.ID, j, r.meter)
		delete(r.fixAt, "restart:"+k)
		if p.Fix != "" {
			// The words give way, the button is always whole (rule 702).
			f := x.Theme.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
			room := cell
			room.W = math.Min(c.MeasureText(f, p.Word).W, math.Max(0, cell.W-8-rowButtonW(x, p.Fix, false)))
			r.paintProgress(x, c, p, room)
			r.fixAt["restart:"+k] = r.rowButton(x, c, p.Fix, false, room.Right()+8, cell)
			return
		}
		r.paintProgress(x, c, p, cell)
	}
	progress.Least = func(x *ui.Ctx) float64 {
		w := 0.0
		for _, k := range r.list.Rows() {
			if a, j, ok := r.rowJob(k); ok {
				p := r.progressFor(a.ID, j, nil)
				if p.Fix != "" {
					f := x.Theme.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
					w = math.Max(w, x.Measure(f, p.Word).W+8+rowButtonW(x, p.Fix, false))
				} else if len(p.Keep) > 0 && p.Side == "" && !p.Hide {
					// Room for the percentage and the time left (dpPct).
					w = math.Max(w, thinBarW(x)+8+x.Measure(x.Theme.MonoFont(10.5, ui.WeightNormal), "100% · about 59 min left").W+2)
				}
			}
		}
		return w
	}
	progress.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		if b, ok := r.fixAt["restart:"+k]; !ok || !b.Contains(p) {
			return false
		}
		if a, j, ok := r.rowJob(k); ok {
			if run := r.progressFor(a.ID, j, nil).Run; run != nil {
				run()
			}
		}
		return true
	}
	progress.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		if a, j, ok := r.rowJob(k); ok {
			return r.progressFor(a.ID, j, r.meter).Line
		}
		return ""
	}
	rec := &ui.ListColumn{Key: "recovery", Title: "Recovery point", Width: 108, Text: func(k string) string {
		if _, j, ok := r.rowJob(k); ok {
			t, _, _ := rpRecoveryCell(j)
			return t
		}
		return ""
	}}
	rec.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		_, j, ok := r.rowJob(k)
		if !ok {
			return
		}
		t, hint, warn := rpRecoveryCell(j)
		half := j.Recovery.halfHint()
		if hint == "" {
			hint, half, warn = half, "", half != ""
		}
		f := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal)
		if hint == "" {
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, cell, ui.TextFits(c, f, t, cell.W))
			return
		}
		hf := x.Theme.SansFont(10.5, ui.WeightNormal)
		col := ui.Hex("#52647c")
		if warn {
			col = hintWarn
		}
		// The lines set close, centered in the row, so none is cut off.
		h1 := c.MeasureText(f, t).H - 2
		extra := 0.0
		if half != "" {
			extra = halfLine
		}
		top := cell.Y + (cell.H-h1-extra-c.MeasureText(hf, hint).H)/2
		c.Text(f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, top, ui.TextFits(c, f, t, cell.W))
		if half != "" {
			c.Text(hf, x.Theme.Themed(hintWarn, ui.TwinText), cell.X, top+h1, ui.TextFits(c, hf, half, cell.W))
		}
		c.Text(hf, x.Theme.Themed(col, ui.TwinText), cell.X, top+h1+extra, ui.TextFits(c, hf, hint, cell.W))
	}
	rec.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		if _, j, ok := r.rowJob(k); ok && j.Recovery != nil {
			return j.Recovery.Summary
		}
		return ""
	}
	next := &ui.ListColumn{Key: "next", Title: "Next round", Width: 121, Text: func(k string) string {
		if a, j, ok := r.rowJob(k); ok {
			return rpNextRound(j, !a.Live.Reachable, r.Now())
		}
		return ""
	}}
	next.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		if a, j, ok := r.rowJob(k); ok {
			return rpNextWhy(j, !a.Live.Reachable)
		}
		return ""
	}
	next.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		f := x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal)
		t := next.Text(k)
		lines := ui.WrapText(x, f, t, cell.W)
		if len(lines) < 2 {
			ui.TextCentered(c, f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, cell, t)
			return
		}
		// Longer words take a second line, as in the page's cell.
		h := c.MeasureText(f, "Ag").H - 2
		top := cell.Y + (cell.H-2*h)/2 - 1
		c.Text(f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, top, lines[0])
		c.Text(f, x.Theme.Themed(ui.Hex("#23334b"), ui.TwinText), cell.X, top+h, ui.TextFits(c, f, strings.Join(lines[1:], " "), cell.W))
	}
	act := &ui.ListColumn{Key: "act", Title: "", NoSort: true, Text: func(string) string { return "" }}
	act.Least = func(x *ui.Ctx) float64 {
		w := math.Max(rowButtonW(x, "New job", false), rowButtonW(x, "Cut over", true))
		for _, k := range r.list.Rows() {
			if text, _ := r.rowAction(k); text == failNowText {
				w = math.Max(w, rowButtonW(x, text, true))
			}
		}
		return w
	}
	act.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		text, primary := r.rowAction(k)
		if text == "" {
			delete(r.fixAt, "act:"+k)
			return
		}
		w := rowButtonW(x, text, primary)
		r.fixAt["act:"+k] = r.rowButton(x, c, text, primary, cell.Right()-w, cell)
	}
	act.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		b, ok := r.fixAt["act:"+k]
		text, _ := r.rowAction(k)
		if !ok || !b.Contains(p) || text != "Cut over" {
			return ""
		}
		if _, j, ok := r.rowJob(k); ok && rpIsFilesOnly(j) {
			return ""
		}
		return "Test failover is in the job's details."
	}
	act.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		b, ok := r.fixAt["act:"+k]
		if !ok || !b.Contains(p) {
			return false
		}
		if !r.busy {
			r.runRowAction(k)
		}
		return true
	}
	return []*ui.ListColumn{name, server, state, progress, rec, next, act}
}

// rowAction is the row's last cell: Cut over once seeded, or New job on a
// server with no job.
func (r *Replicate) rowAction(k string) (string, bool) {
	kind, _, _ := rpKeyParts(k)
	if kind == "a" {
		return "New job", false
	}
	a, j, ok := r.rowJob(k)
	if !ok {
		return "", false
	}
	if v := r.rmViewOf(a.ID, j.Spec.ID); v.CanFailNow && v.Status.State == "down" {
		return failNowText, true
	}
	if !r.rowStale(a) && !r.rollbackUntold(a.ID, j) && rpSeeded(j) && !rpCutAsked(j) && !a.cutRuns && j.Status.State != "cut-over" && j.Status.State != "cutting-over" && !rpHeldByTest(j.Status) {
		return "Cut over", true
	}
	return "", false
}

// failNowText is the row's button once the watched server is down.
const failNowText = "Fail over now…"

// rowFixes are the buttons a row holds, left to right: the agent's, what
// the job needs, and the last cell's. They lead its right-click menu.
func (r *Replicate) rowFixes(k string) []rowAct {
	var out []rowAct
	if a, ok := r.rowAgent(k); ok {
		if text, run := r.listFix(r.ctx, a); run != nil {
			out = append(out, rowAct{label: text, tip: r.agentFixTip(a, text), run: run})
		}
	}
	if a, j, ok := r.rowJob(k); ok {
		if n := r.rowNeed(a, j); n.Fix != "" && n.Run != nil {
			out = append(out, rowAct{label: n.Fix, tip: n.Tip, off: n.Busy, run: n.Run})
		}
		if p := r.progressFor(a.ID, j, nil); p.Fix != "" {
			out = append(out, rowAct{label: p.Fix, tip: p.Line, off: p.Run == nil, run: p.Run})
		}
	}
	if kind, id, _ := rpKeyParts(k); kind == "t" {
		if t, ok := r.target(id); ok && r.targetStale(t) {
			text, tip, busy := r.targetUpdateFace(t)
			out = append(out, rowAct{label: text, tip: tip, off: busy, run: func() { r.updateTarget(id) }})
		}
	}
	if text, _ := r.rowAction(k); text != "" {
		out = append(out, rowAct{label: text, run: func() { r.runRowAction(k) }})
	}
	return out
}

func (r *Replicate) runRowAction(k string) { r.rowActionNow(k, false) }

func (r *Replicate) rowActionNow(k string, waited bool) {
	kind, a, b := rpKeyParts(k)
	if kind == "a" {
		r.newJob(a)
		return
	}
	if text, _ := r.rowAction(k); text == failNowText {
		r.rmFailAsk(a, b)
		return
	}
	r.cutOpen(k, waited)
}

// cutOpen is rpCutOpenForm: the job's Cut over window, or why it can't open.
func (r *Replicate) cutOpen(k string, waited bool) {
	_, a, b := rpKeyParts(k)
	r.list.Selected = k
	r.showPane()
	// A press that cannot open the window says why (rule 398).
	if p := r.tasks.Primary; p == nil || p.Disabled {
		if r.busy {
			return
		}
		if !waited && rdyUnread(r.rdyFor(a, b)) {
			r.cutWait(k)
			return
		}
		why := ""
		if _, j, ok := r.job(a, b); ok {
			_, why = r.canCutNow(a, b, j)
		}
		if why == "" {
			why = "This job cannot be cut over now. Its details say what is missing."
		}
		if r.ctx != nil && r.ctx.UI != nil && r.ctx.UI.Notice != nil {
			r.ctx.UI.Notice(why, true) // stays until it is dismissed
			return
		}
		r.setNote(why, true)
		return
	}
	r.openCutForm(a, b)
}

func thinBarW(x *ui.Ctx) float64 { return math.Min(90, math.Max(48, x.WindowSize().W*0.05)) }

// fitKeep joins a row's figures. Where they don't all fit, those between the
// percentage and the time left go first: the tooltip has them.
func fitKeep(parts []string, fits func(string) bool) string {
	p := append([]string(nil), parts...)
	for s := strings.Join(p, " · "); ; s = strings.Join(p, " · ") {
		if len(p) < 2 || fits(s) {
			return s
		}
		if len(p) == 2 {
			return s
		}
		p = append(p[:1], p[2:]...)
	}
}

func (r *Replicate) paintProgress(x *ui.Ctx, c ui.Canvas, p rpProgress, cell ui.Rect) {
	t := x.Theme
	// .rp-bar-thin: clamp(48px,5vw,90px) wide, 8 px high.
	bar := ui.Rect{X: cell.X, Y: cell.Y + (cell.H-8)/2, W: thinBarW(x), H: 8}
	if p.Hide {
		f := t.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
		ui.TextCentered(c, f, t.Themed(hintInk, ui.TwinText), cell.X, cell, ui.TextFits(c, f, p.Word, cell.W))
		return
	}
	if p.Side != "" {
		n := NowCell{Top: p.Word, Sub: strings.Join(p.Keep, " · "), Pct: p.Pct}
		f := t.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
		w := math.Max(c.MeasureText(t.SansFont(math.Max(10.5, 11.5*x.Fz()), ui.WeightSemibold), n.Top).W, c.MeasureText(t.SansFont(10.5, ui.WeightNormal), n.Sub).W)
		w = math.Min(cell.W, math.Max(w, stackLeast(x)))
		stack := cell
		stack.W = w
		paintStack(x, c, n, p.Tone, stack)
		at := cell.X + w + 8
		ui.TextCentered(c, f, t.Themed(hintInk, ui.TwinText), at, cell, ui.TextFits(c, f, p.Side, math.Max(0, cell.Right()-at)))
		return
	}
	c.FillRoundRect(bar, 4, t.Themed(barTrack, ui.TwinFill))
	fill := map[string]ui.Color{"danger": ui.Hex("#c2413a"), "warning": ui.Hex("#d08a14"), "active": ui.Hex("#2563eb"), "good": ui.Hex("#1d8a52")}[p.Tone]
	if fill == (ui.Color{}) {
		fill = ui.Hex("#7b8aa0")
	}
	if p.Pct > 0 {
		c.FillRoundRect(ui.Rect{X: bar.X, Y: bar.Y, W: bar.W * float64(p.Pct) / 100, H: bar.H}, 4, fill)
	}
	f := t.SansFont(math.Max(10.5, 12*x.Fz()), ui.WeightNormal)
	px := bar.Right() + 8
	room := cell.Right() - px
	kf := t.MonoFont(10.5, ui.WeightNormal)
	keep := fitKeep(p.Keep, func(s string) bool { return c.MeasureText(kf, s).W <= room })
	kw := 0.0
	if keep != "" {
		kw = math.Min(room, c.MeasureText(kf, keep).W) + 8
	}
	word := ui.TextFits(c, f, p.Word, math.Max(0, room-kw))
	ui.TextCentered(c, f, t.Themed(hintInk, ui.TwinText), px, cell, word)
	if keep != "" {
		ui.TextCentered(c, kf, t.Themed(ui.Hex("#1b2942"), ui.TwinText), math.Max(px+c.MeasureText(f, word).W+8, cell.Right()-kw+8), cell, ui.TextFits(c, kf, keep, kw))
	}
}

// agentColumns is the Sources view: Server, Address, Platform, Agent
// version, Agent, Jobs and New job.
func (r *Replicate) agentColumns() []*ui.ListColumn {
	agent := func(k string) RpAgentRow { a, _ := r.rowAgent(k); return a }
	server := &ui.ListColumn{Key: "server", Title: "Server", Width: 200, Weight: ui.WeightSemibold, Text: func(k string) string { return agentName(agent(k)) }}
	withRoles(server, func(k string) vmRoles { return roleNames.of(agent(k).Name) })
	state := &ui.ListColumn{Key: "agent", Title: "Agent", Width: 260, Text: func(k string) string { return rpAgentState(agent(k)).Text }}
	state.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		a := agent(k)
		px := cell.X
		for _, ch := range r.agentChips(a) {
			w := paintChipAt(x, c, ch, px, cell)
			if w == 0 {
				break
			}
			px += w + 4
		}
		if text, run := r.listFix(x, a); run != nil {
			r.fixAt[k] = r.rowButton(x, c, text, true, px, cell)
		} else {
			delete(r.fixAt, k)
		}
	}
	state.Click = func(k string, p ui.Point, _ ui.Rect) bool { return r.clickFix(k, p) }
	state.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if b, ok := r.fixAt[k]; ok && b.Contains(p) {
			text, _ := r.agentFix(agent(k))
			return r.agentFixTip(agent(k), text)
		}
		for _, ch := range r.agentChips(agent(k)) {
			if ch.Tooltip != "" {
				return ch.Tooltip
			}
		}
		return ""
	}
	act := &ui.ListColumn{Key: "act", Title: "", NoSort: true, Text: func(string) string { return "" }}
	act.Least = func(x *ui.Ctx) float64 { return rowButtonW(x, "New job", false) }
	act.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		w := rowButtonW(x, "New job", false)
		r.fixAt["act:"+k] = r.rowButton(x, c, "New job", false, cell.Right()-w, cell)
	}
	act.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if b, ok := r.fixAt["act:"+k]; ok && b.Contains(p) {
			return "New replication job for " + agentName(agent(k))
		}
		return ""
	}
	act.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		if b, ok := r.fixAt["act:"+k]; ok && b.Contains(p) {
			if _, id, _ := rpKeyParts(k); !r.busy {
				r.newJob(id)
			}
			return true
		}
		return false
	}
	return []*ui.ListColumn{
		server,
		{Key: "address", Title: "Address", Width: 190, Text: func(k string) string { return agent(k).Address }},
		{Key: "platform", Title: "Platform", Width: 190, Text: func(k string) string { return agent(k).Live.Platform }},
		{Key: "version", Title: "Agent version", Width: 110, Text: func(k string) string {
			a := agent(k)
			v := r.seenVer(a)
			if v != "" && a.Live.Version == "" {
				v += " (found on the network)"
			}
			return v
		}},
		state,
		{Key: "jobs", Title: "Jobs", Width: 60, Text: func(k string) string { return fmt.Sprint(len(agent(k).Live.Jobs)) }},
		act,
	}
}

// targetColumns is the Targets view: Target, Address, Type, Status, Jobs
// and Failover & prep.
func (r *Replicate) targetColumns() []*ui.ListColumn {
	tg := func(k string) RpTargetRow { _, id, _ := rpKeyParts(k); t, _ := r.target(id); return t }
	name := func(t RpTargetRow) string {
		if t.Name != "" {
			return t.Name
		}
		return t.Address
	}
	target := &ui.ListColumn{Key: "target", Title: "Target", Width: 100, Weight: ui.WeightSemibold, Text: func(k string) string { return name(tg(k)) }}
	withRoles(target, func(string) vmRoles { return vmRoles{} }, func(k string) *ui.Chip {
		if tg(k).IsLocal {
			return ui.NewChip("This computer", ui.ChipNeutral)
		}
		return nil
	})
	// The page's columns are as wide as what they hold: names, badges and
	// addresses are whole while Destinations gives way.
	target.Least = func(x *ui.Ctx) float64 {
		w := 0.0
		for _, t := range r.allTargets() {
			w = math.Max(w, target.FitW(x, "t|"+t.ID))
		}
		return w
	}
	address := &ui.ListColumn{Key: "address", Title: "Address", Width: 125, Text: func(k string) string { return tg(k).Address }}
	address.Least = func(x *ui.Ctx) float64 {
		w := 0.0
		for _, t := range r.allTargets() {
			w = math.Max(w, x.Measure(x.Theme.SansFont(x.FzSize(12.5, 10.5), ui.WeightNormal), t.Address).W)
		}
		return w
	}
	status := &ui.ListColumn{Key: "status", Title: "Status", Width: 70, Text: func(k string) string { s, _ := rpTargetStatus(tg(k)); return s }}
	status.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		s, tone := rpTargetStatus(tg(k))
		paintChipAt(x, c, ui.NewChip(s, rpChipTone[tone]), cell.X, cell)
	}
	// The page's column is as wide as its widest badge.
	status.Least = func(x *ui.Ctx) float64 {
		w := 0.0
		if r.state != nil {
			for _, t := range r.state.Targets {
				s, tone := rpTargetStatus(t)
				w = math.Max(w, ui.NewChip(s, rpChipTone[tone]).Measure(x, ui.Size{W: 400, H: 30}).W)
			}
		}
		return w
	}
	status.Tip = func(k string, _ ui.Point, _ ui.Rect) string {
		if t := tg(k); !t.Live.Reachable || t.Live.NeedsKey {
			return t.Live.Error
		}
		return ""
	}
	act := &ui.ListColumn{Key: "act", Title: "", NoSort: true, Text: func(string) string { return "" }}
	act.Least = func(x *ui.Ctx) float64 {
		w := math.Max(rowButtonW(x, "Failover & prep", false), rowButtonW(x, "Set up again", false))
		for _, t := range r.allTargets() {
			if r.targetStale(t) {
				text, _, _ := r.targetUpdateFace(t)
				w = math.Max(w, rowButtonW(x, "Failover & prep", false)+8+rowButtonW(x, text, false))
			}
		}
		return w
	}
	act.Paint = func(x *ui.Ctx, c ui.Canvas, k string, cell ui.Rect) {
		text := "Failover & prep"
		if rpTargetAgain(tg(k)) {
			text = "Set up again"
		}
		w := rowButtonW(x, text, false)
		r.fixAt["act:"+k] = paintRowButton(x, c, text, false, cell.Right()-w, cell)
		delete(r.fixAt, "upd:"+k)
		if t := tg(k); r.targetStale(t) {
			up, _, _ := r.targetUpdateFace(t)
			r.fixAt["upd:"+k] = paintRowButton(x, c, up, false, cell.Right()-w-8-rowButtonW(x, up, false), cell)
		}
	}
	act.Tip = func(k string, p ui.Point, _ ui.Rect) string {
		if b, ok := r.fixAt["upd:"+k]; ok && b.Contains(p) {
			_, tip, _ := r.targetUpdateFace(tg(k))
			return tip
		}
		return ""
	}
	act.Click = func(k string, p ui.Point, _ ui.Rect) bool {
		if b, ok := r.fixAt["upd:"+k]; ok && b.Contains(p) {
			r.updateTarget(tg(k).ID)
			return true
		}
		if b, ok := r.fixAt["act:"+k]; ok && b.Contains(p) {
			if t := tg(k); rpTargetAgain(t) {
				r.openTargetAgain(t.ID, "")
			} else {
				r.openFailoverOn(t.ID)
			}
			return true
		}
		return false
	}
	return []*ui.ListColumn{
		target,
		address,
		{Key: "type", Title: "Type", Width: 110, Text: func(k string) string { return rpTargetType(tg(k)) }},
		status,
		{Key: "folder", Title: "Destinations", Width: 580,
			Text: func(k string) string { return rpTargetStorage(r.state, tg(k)).Summary },
			Tip:  func(k string, _ ui.Point, _ ui.Rect) string { return rpTargetStorage(r.state, tg(k)).Tip }},
		{Key: "jobs", Title: "Jobs", Width: 60, Text: func(k string) string {
			if r.state == nil {
				return "0"
			}
			return fmt.Sprint(rpTargetJobsCount(r.state, tg(k)))
		}},
		act,
	}
}

// rpTargetAgain says a target answers but takes only its own key (rule 372).
func rpTargetAgain(t RpTargetRow) bool {
	s, _ := rpTargetStatus(t)
	return s == "Set up again"
}

// openTargetAgain is rpTargetAgain: starting the target's service once from
// here fixes it, so the form opens with what is already known.
func (r *Replicate) openTargetAgain(id, why string) {
	t, ok := r.target(id)
	if !ok {
		return
	}
	a := r.openAdd("target", "")
	if a == nil {
		return
	}
	host, _ := rpHostPort(t.Address)
	name := t.Name
	if name == "" {
		name = t.Address
	}
	a.tHost.SetValue(host)
	a.tFolder.SetValue("")
	if why == "" {
		why = "Press Start target service."
	}
	a.tStatus.Text, a.tStatus.Tone = why+" "+name+" keeps its folder, port, certificate and jobs.", ui.ToneMuted
	a.tStatus.Hidden = false
	a.sync()
	r.ctx.Focus(a.tPush)
	r.relayout()
}

func (r *Replicate) openFailover() {
	if r.OpenTool != nil {
		r.OpenTool("failover")
	}
}

// sortedNames is a stable list of the agents' names (tests).
func (r *Replicate) sortedNames() []string {
	var out []string
	for _, a := range r.agents() {
		out = append(out, agentName(a))
	}
	sort.Strings(out)
	return out
}

func rpJobCount(st *RpFull) int {
	n := 0
	for _, a := range st.Agents {
		n += len(a.Live.Jobs)
	}
	return n
}

// KeyParts are the views.
func (v *ViewPills) KeyParts() []ui.Rect { return v.rects }
