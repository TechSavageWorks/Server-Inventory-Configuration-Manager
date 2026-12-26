package screens

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// MoveShares is Build & Move > Move file shares (#tabMigrate, the page's
// migrate* functions): connect to the old server, choose shares and where
// they go, check the plan, copy as often as needed, then cut over, with the
// optional steps after cutover. Every step posts the page's own
// /api/migrate/... requests; the state comes from GET /api/state's migrate.
type MoveShares struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenJobs shows the migration's row in Jobs (asOpenFor task:shares).
	OpenJobs func(key string)
	// OpenTool switches to another tool (the Files and shares switch).
	OpenTool func(id string)
	// Elevate restarts the application as administrator (restartAsAdmin);
	// nil posts /api/restart-admin itself.
	Elevate func()
	Now     func() time.Time

	ctx  *ui.Ctx
	stop chan struct{}
	st   *MgPageState
	busy bool

	sel        map[string]*mgSel
	order      []string
	rows       map[string]*mgRow
	discKey    string
	runKey     string
	cutKey     string
	accessKey  string
	wantRemote bool
	bwDirty    bool
	step       int
	showAll    bool
	lastMile   int

	switcher *ViewPills
	admin    *NoteBox
	message  *ui.Label

	// 1. Connect.
	source, target            *ui.TextField
	connectB, resetB          *ui.Button
	tHere, tOther             *radioOpt
	targetBox                 *ui.Box
	taSame, taCur, taOther    *radioOpt
	taFields                  *ui.Box
	tUser, tPass              *ui.TextField
	aCur, aOther              *radioOpt
	accountWhy, accountDetail *ui.Label
	aFields                   *ui.Box
	user, pass                *ui.TextField
	connectStatus             *ui.Label
	facts                     *ui.Box
	factSource, factTarget    *ui.Label
	factShares, factCopies    *ui.Label
	sourceWarn                *ui.Box

	// 2. Choose shares.
	chooseHelp    *ui.Label
	parentRow     *ui.Box
	parentB       *ui.Button
	shares        *ui.Box
	space         *ui.Box
	checkB        *ui.Button
	selSummary    *ui.Label
	checkStatus   *ui.Label
	checkFailOpen map[string]bool

	// 3. Copy.
	run         *ui.Box
	copyB       *ui.Button
	autoRow     *ui.Box
	auto        *ui.Checkbox
	autoMins    *ui.Select
	autoNote    *ui.Label
	bwRow       *ui.Box
	bwBiz       *ui.TextField
	bwOff       *ui.TextField
	bwStart     *ui.Select
	bwEnd       *ui.Select
	bwSave      *ui.Button
	bwNote      *ui.Label
	cutRun      *ui.Box
	cutB        *ui.Button
	after       *ui.Box
	roText      *ui.Label
	roB, roUndo *ui.Button
	dfsB        *ui.Button
	dfsResult   *ui.Box
	aliasCheck  *ui.Button
	aliasB      *ui.Button
	aliasRes    *ui.Box

	panes                   []*ui.Box
	stepper                 *ui.Stepper
	back                    *ui.Button
	viewB                   *ui.Button
	why                     *ui.Label
	next                    *ui.Button
	openJobsB, stopB, logsB *ui.Button
	logW                    *cvLogWin
}

type mgSel struct {
	on             bool
	destName       string
	destPath       string
	allowOverwrite bool
}

type mgRow struct {
	share    MgShare
	box      *ui.Box
	tick     *ui.Checkbox
	dest     *ui.Box
	pathL    *ui.Label
	path     *ui.TextField
	browse   *ui.Button
	dname    *ui.TextField
	over     *ui.Checkbox
	overNote *ui.Label
	check    *ui.Box
}

// mgStepNames are the stepper's four steps.
var mgStepNames = []string{"Connect", "Choose shares", "Copy", "Cut over"}

// NewMoveShares builds the screen; Start reads the state.
func NewMoveShares(api API) *MoveShares {
	s := &MoveShares{api: api, Now: time.Now, sel: map[string]*mgSel{}, rows: map[string]*mgRow{}, checkFailOpen: map[string]bool{}}
	s.switcher = fsSwitcher("shares", func(id string) {
		if id != "shares" && s.OpenTool != nil {
			s.OpenTool(id)
		}
	})
	s.build()
	return s
}

// fsSwitcher is the Files and shares switch (#tabMigrate and #tabFiles'
// [data-fs-mode] buttons): One-time share migration or Continuous folder
// replication.
func fsSwitcher(selected string, pick func(string)) *ViewPills {
	v := &ViewPills{Items: [][2]string{{"shares", "One-time share migration"}, {"files", "Continuous folder replication"}}, Selected: selected, hover: -1, Bar: true}
	v.OnPick = pick
	return v
}

func (s *MoveShares) onUI(fn func()) {
	if s.Post != nil {
		s.Post(fn)
	} else {
		fn()
	}
}

func (s *MoveShares) relayout() {
	if s.Relayout != nil {
		s.Relayout()
	} else if s.ctx != nil && s.ctx.UI != nil {
		s.ctx.UI.Layout()
	}
}

// Start reads the state now and every 2 seconds until Stop.
func (s *MoveShares) Start() {
	if s.stop != nil {
		return
	}
	s.stop = make(chan struct{})
	stop := s.stop
	go func() {
		for {
			s.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (s *MoveShares) Stop() {
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
}

func (s *MoveShares) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st MgPageState
	err := s.api.Get(ctx, "/api/state", &st)
	s.onUI(func() {
		if err != nil {
			return
		}
		noteConfirmStyle(st.UI.ConfirmStyle)
		s.st = &st
		s.render()
		s.relayout()
	})
}

func (s *MoveShares) mig() *MgState {
	if s.st == nil || s.st.Migrate == nil {
		return &MgState{Status: "idle"}
	}
	return s.st.Migrate
}

func (s *MoveShares) running() bool { return s.mig().Running }

// discovery is migrateDiscovery: what Connect read, once it has finished.
func (s *MoveShares) discovery() *MgDiscovery {
	m := s.mig()
	if m.Discovery != nil && m.Action != "discover" {
		return m.Discovery
	}
	return nil
}

func (s *MoveShares) isAdmin() bool { return s.st != nil && s.st.IsAdministrator }

func (s *MoveShares) busyNow() bool { return s.busy || s.running() || s.st.otherBusy() }

func (s *MoveShares) remoteChosen() bool { return s.tOther.On }

func (s *MoveShares) remote() bool { return s.mig().Target != "" }

// locked is migrateLocked.
func (s *MoveShares) locked() bool {
	return s.busyNow() || (!s.isAdmin() && !s.remoteChosen() && !s.remote())
}

func (s *MoveShares) computerName() string {
	if s.st != nil && s.st.ComputerName != "" {
		return s.st.ComputerName
	}
	return ""
}

// targetName is migrateTargetName.
func (s *MoveShares) targetName() string {
	if n := s.mig().TargetName; n != "" {
		return n
	}
	if n := s.computerName(); n != "" {
		return n
	}
	return "this server"
}

func (s *MoveShares) targetLabel() string {
	if s.remote() {
		return s.targetName()
	}
	return "this server"
}

func (s *MoveShares) planFor(name string) *MgPlanShare {
	m := s.mig()
	for i := range m.Plan {
		if strings.EqualFold(m.Plan[i].Name, name) {
			return &m.Plan[i]
		}
	}
	return nil
}

// mgChosen is one share of migrateSelectedShares.
type mgChosen struct {
	Name           string `json:"name"`
	DestName       string `json:"destName"`
	DestPath       string `json:"destPath"`
	AllowOverwrite bool   `json:"allowOverwrite"`
}

func (s *MoveShares) selected() []mgChosen {
	var out []mgChosen
	for _, n := range s.order {
		if sel := s.sel[n]; sel != nil && sel.on {
			out = append(out, mgChosen{Name: n, DestName: strings.TrimSpace(sel.destName), DestPath: strings.TrimSpace(sel.destPath), AllowOverwrite: sel.allowOverwrite})
		}
	}
	return out
}

// planDirty is migratePlanDirty: the posted plan no longer matches the
// shares, names and folders chosen here.
func (s *MoveShares) planDirty() bool {
	plan, chosen := s.mig().Plan, s.selected()
	if len(plan) != len(chosen) {
		return true
	}
	for _, c := range chosen {
		p := s.planFor(c.Name)
		if p == nil || p.DestName != c.DestName || !strings.EqualFold(p.DestPath, c.DestPath) || p.AllowOverwrite != c.AllowOverwrite {
			return true
		}
	}
	return false
}

func mgLabel(t string) *ui.Label { return bodyText(t, 12, ui.WeightSemibold, "#334156") }

func mgTitle(t string) *ui.Label { return bodyText(t, 14, ui.WeightBold, "#1b2942") }

func mgDetail(t string) *ui.Label {
	l := ui.Text(t, 11.5, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

// mgStatus is .migrate-inline-status.
func mgStatus() *ui.Label {
	l := ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap, l.Hidden = true, true
	return l
}

func mgSay(l *ui.Label, text string, bad bool) {
	l.Text, l.Hidden = text, text == ""
	l.Tone = ui.ToneMuted
	if bad {
		l.Tone = ui.ToneBad
	}
}

func mgRadioRow(label string, opts ...*radioOpt) *ui.Box {
	kids := []ui.Widget{mgLabel(label)}
	for _, o := range opts {
		kids = append(kids, o)
	}
	b := ui.HBox(11.2, kids...)
	b.Align, b.Wrap, b.RowGap = ui.AlignCenter, true, 4
	return b
}

func mgRow2(kids ...ui.Widget) *ui.Box {
	b := ui.HBox(8, kids...)
	b.Align, b.Wrap, b.RowGap = ui.AlignCenter, true, 6
	return b
}

// mgDangerBox is .restore-alert.danger holding widgets.
func mgDangerBox(kids ...ui.Widget) *NoteBox {
	nb := &NoteBox{Fill: ui.Hex("#fff4f3"), Line: ui.Hex("#f1b3ad"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{ui.VBox(8, kids...)}
	return nb
}

// mgHead is a section's title with its help close under it.
func mgHead(title string, help ui.Widget) ui.Widget { return ui.VBox(2.8, mgTitle(title), help) }

// section is .migrate-section: a card, grayer until its step can be used.
func (s *MoveShares) section(i int, kids ...ui.Widget) *ui.Box {
	b := ui.VBox(8, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		fill := ui.Hex("#ffffff")
		if s.inactive(i) {
			fill = ui.Hex("#f8fafc")
		}
		sp := x.Sp()
		return ui.Style{Background: x.Theme.Themed(fill, ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Radius: 10,
			Padding: ui.Insets{Top: 1 + 12*sp, Right: 1 + 14*sp, Bottom: 1 + 12*sp, Left: 1 + 14*sp}}
	}
	return b
}

// inactive is a step's .inactive: nothing in it can be done yet.
func (s *MoveShares) inactive(i int) bool {
	switch i {
	case 1:
		return s.discovery() == nil
	case 2:
		return !s.mig().CanCopy
	case 3:
		return !s.mig().CanCutover
	}
	return false
}

func (s *MoveShares) build() {
	adminTxt := mvRich("", "", "**Run the application as administrator to move shares to this computer.** Every step needs administrator rights here and on the old server. To move them to another server instead, choose Another server below: then this computer only directs the move.", "#8c2626", ui.SecondaryButton("Restart as administrator", "", s.elevate))
	s.admin = mgDangerBox(adminTxt)
	s.admin.Hidden = true
	s.message = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	s.message.Wrap, s.message.Hidden = true, true

	// 1. Connect to the old and new servers.
	s.source = formInput("Old server name, for example FS01", 0)
	s.source.OnChange = func(string) { s.sync(); s.relayout() }
	s.source.OnEnter = s.connect
	s.connectB = ui.PrimaryButton("Connect", s.connect)
	s.resetB = ui.SecondaryButton("Start over", "", s.reset)
	srcRow := upTo(360, s.source, s.connectB, s.resetB)
	srcRow.Gap = 8
	srcRow.Align = ui.AlignCenter
	s.tHere = &radioOpt{Text: "This computer", On: true}
	s.tOther = &radioOpt{Text: "Another server"}
	s.tHere.OnPick = func() { s.setTargetMode(false) }
	s.tOther.OnPick = func() { s.setTargetMode(true) }
	s.target = formInput("New server name, for example FS02", 0)
	s.target.OnChange = func(string) { s.sync(); s.relayout() }
	s.target.OnEnter = s.connect
	how := ui.Text("How this works: this computer only directs the move. The new server copies straight from the old one with Robocopy through PowerShell remoting, so files cross the network once, old server to new server, and never pass through this computer. Nothing is installed on either server: copy logs and the saved old share permissions are kept as data in ProgramData on the new server. Needs PowerShell remoting on the new server (on by default on Windows Server 2012 and later). Keep this application open here while copies run.", 12, ui.WeightNormal, ui.ToneText)
	how.Wrap = true
	howBox := &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	howBox.Children = []ui.Widget{how}
	s.taSame = &radioOpt{Text: "The same as the old server's", On: true}
	s.taCur = &radioOpt{Text: "My current sign-in"}
	s.taOther = &radioOpt{Text: "A different account"}
	pickTA := func(o *radioOpt) func() {
		return func() {
			s.taSame.On, s.taCur.On, s.taOther.On = o == s.taSame, o == s.taCur, o == s.taOther
			s.sync()
			s.relayout()
		}
	}
	s.taSame.OnPick, s.taCur.OnPick, s.taOther.OnPick = pickTA(s.taSame), pickTA(s.taCur), pickTA(s.taOther)
	s.tUser = formInput(`User name, for example DOMAIN\admin`, 0)
	s.tPass = formInput("Password", 0)
	s.tPass.Password = true
	s.tUser.OnEnter, s.tPass.OnEnter = s.connect, s.connect
	s.taFields = upTo(360, s.tUser, s.tPass)
	s.taFields.Gap, s.tPass.MaxW = 8, 360
	grow(s.tPass)
	s.targetBox = ui.VBox(8, upTo(360, s.target), howBox, mgRadioRow("New server account", s.taSame, s.taCur, s.taOther), s.taFields,
		mgDetail("An administrator on the new server. Passwords are kept in memory until you close the application or start over, and are never saved."))
	s.aCur = &radioOpt{Text: "My current sign-in", On: true}
	s.aOther = &radioOpt{Text: "A different account"}
	s.aCur.OnPick = func() {
		if s.remoteChosen() {
			return
		}
		s.aCur.On, s.aOther.On = true, false
		s.sync()
		s.relayout()
	}
	s.aOther.OnPick = func() {
		s.aCur.On, s.aOther.On = false, true
		s.sync()
		s.relayout()
	}
	s.accountWhy = formHelp("Your current sign-in cannot be used here: the new server reads the old one, and Windows cannot pass your sign-in on from one server to another without CredSSP, which this application never uses because security software flags it. Type an administrator of the old server.")
	s.user = formInput(`User name, for example DOMAIN\admin`, 0)
	s.user.OnChange = func(string) { s.sync(); s.relayout() }
	s.pass = formInput("Password", 0)
	s.pass.Password = true
	s.user.OnEnter, s.pass.OnEnter = s.connect, s.connect
	s.accountDetail = mgDetail("")
	signRow := upTo(360, s.user, grow(s.pass))
	signRow.Gap, s.pass.MaxW = 8, 360
	s.aFields = ui.VBox(6, signRow, s.accountDetail)
	s.connectStatus = mgStatus()
	s.factSource, s.factTarget, s.factShares, s.factCopies = mgFact(), mgFact(), mgFact(), mgFact()
	s.facts = ui.HBox(20, mgFactBox("Old server", s.factSource), mgFactBox("New server", s.factTarget), mgFactBox("Shares found", s.factShares), mgFactBox("Shares copied", s.factCopies))
	s.facts.Wrap, s.facts.RowGap, s.facts.Hidden = true, 8, true
	s.sourceWarn = ui.VBox(4)
	s.sourceWarn.Hidden = true
	p0 := s.section(0, mgHead("1. Connect to the old and new servers",
		formHelp("Type the name of the server the shares are on now, and choose the new server they go to.")),
		srcRow, mgRadioRow("New server", s.tHere, s.tOther), s.targetBox,
		mgRadioRow("Connect to the old server as", s.aCur, s.aOther), s.accountWhy, s.aFields,
		s.connectStatus, s.facts, s.sourceWarn)

	// 2. Choose shares.
	s.chooseHelp = formHelp("Check the plan: it measures each share and checks free space and permissions. Nothing is copied yet.")
	s.parentB = ui.SecondaryButton("Choose a folder for all…", "", s.chooseParent)
	s.parentRow = mgRow2(s.parentB, grow(formHelp("Puts each selected share in its own folder inside the folder you choose. Or use Browse on a share. New folders are created when copying starts.")))
	s.shares = ui.VBox(8)
	s.space = ui.VBox(4)
	s.checkB = ui.SecondaryButton("Check plan", "", s.checkPlan)
	s.selSummary = formHelp("")
	s.checkStatus = mgStatus()
	p1 := s.section(1, mgHead("2. Choose shares", s.chooseHelp), s.parentRow, s.shares, s.space, mgRow2(s.checkB, grow(s.selSummary)), s.checkStatus)

	// 3. Copy.
	s.run = ui.VBox(8)
	s.copyB = ui.PrimaryButton("Copy now", s.copyNow)
	s.auto = ui.NewCheckbox("Keep copying until cutover, every", false, func(bool) { s.setAuto() })
	s.autoMins = pageSelect([]ui.Option{{Value: "15", Text: "15 minutes"}, {Value: "30", Text: "30 minutes"}, {Value: "60", Text: "hour"}, {Value: "120", Text: "2 hours"}, {Value: "240", Text: "4 hours"}, {Value: "480", Text: "8 hours"}, {Value: "1440", Text: "day"}}, "60")
	s.autoMins.OnChange = func(string) {
		if s.auto.Checked {
			s.setAuto()
		}
	}
	s.autoNote = formHelp("")
	s.autoRow = mgRow2(s.auto, s.autoMins, grow(s.autoNote))
	var hours []ui.Option
	for h := 0; h <= 24; h++ {
		v := strconv.Itoa(h)
		hours = append(hours, ui.Option{Value: v, Text: map[bool]string{true: "0", false: ""}[h < 10] + v + ":00"})
	}
	s.bwBiz, s.bwOff = formInput("", 70), formInput("", 70)
	s.bwBiz.SetValue("0")
	s.bwOff.SetValue("0")
	s.bwStart, s.bwEnd = pageSelect(hours, "8"), pageSelect(hours, "18")
	dirty := func(string) { s.bwDirty = true; s.bwNote.Text = "Press Save limit to use it."; s.relayout() }
	s.bwBiz.OnChange, s.bwOff.OnChange, s.bwStart.OnChange, s.bwEnd.OnChange = dirty, dirty, dirty, dirty
	s.bwSave = ui.SecondaryButton("Save limit", "", s.saveBw)
	s.bwNote = formHelp("")
	s.bwRow = mgRow2(mgLabel("Limit copies to"), s.bwBiz, formHelp("Mbps from"), s.bwStart, formHelp("to"), s.bwEnd, formHelp("on weekdays, and"), s.bwOff, formHelp("Mbps otherwise (0 for none)"), s.bwSave, s.bwNote)
	p2 := s.section(2, mgHead("3. Copy",
		formHelp("Users can keep working on the old server while you copy. Each copy after the first brings over only what changed, so copy again as often as you like.")),
		s.run, ui.HBox(0, s.copyB, ui.Spacer()), s.autoRow, s.bwRow,
		mgDetail("Copies files, folders, timestamps and NTFS permissions with Robocopy. Files removed from the old share are also removed from the copy. Automatic copies keep the new server minutes behind the old one, so the cutover's final copy is short; they run while this application stays open."))

	// 4. Cut over, and the optional steps after it.
	s.cutRun = ui.VBox(8)
	s.cutB = ui.PrimaryButton("Cut over…", s.cutover)
	s.cutB.DangerFill = true
	s.roText = formHelp("")
	s.roB = ui.SecondaryButton("Make read-only…", "", s.readOnly)
	s.roUndo = ui.SecondaryButton("Undo", "", func() {
		s.post("/api/migrate/source-restore", map[string]any{}, nil, func(err error, _ json.RawMessage) {
			if err == nil {
				s.markRunning("restoresource", "working", "Putting back the old shares' permissions.")
			}
		})
	})
	s.dfsB = ui.SecondaryButton("Find DFS links", "", func() {
		s.post("/api/migrate/dfs", map[string]any{}, nil, func(err error, _ json.RawMessage) {
			if err == nil {
				s.markRunning("dfs", "working", "Looking for DFS links that point at the old server.")
			}
		})
	})
	s.dfsResult = ui.VBox(6)
	s.aliasCheck = ui.SecondaryButton("Check", "", func() {
		s.post("/api/migrate/alias-check", map[string]any{}, nil, func(err error, _ json.RawMessage) {
			if err == nil {
				s.markRunning("aliascheck", "working", "Checking whether the new server can take over the old server's name.")
			}
		})
	})
	s.aliasB = ui.SecondaryButton("Add name…", "", s.addAlias)
	s.aliasRes = ui.VBox(6)
	cards := newEqualCols(3, 12)
	cards.Top = true
	cards.Children = []ui.Widget{
		mgCard("Make the old shares read-only", s.roText, mgRow2(s.roB, s.roUndo)),
		mgCard("Find DFS links to update", formHelp("Lists DFS namespace links that still point at the old server, with the new path to use."), mgRow2(s.dfsB), s.dfsResult),
		mgCard("Give the new server the old server's name", formHelp("Lets old paths that use the old server's name keep working. Only after the old server is shut down."), mgRow2(s.aliasCheck, s.aliasB), s.aliasRes),
	}
	s.after = ui.VBox(10, mgTitle("After cutover (optional)"), cards,
		formHelp("Then update mapped drives, logon scripts, Group Policy drive maps and shortcuts that use the old server's name, unless you gave the new server that name."))
	s.after.Hidden = true
	p3 := s.section(3, mgHead("4. Cut over",
		formHelp("Ask users to stop using the old shares first. Cutover makes a final copy, creates the shares on the new server with the old share settings and permissions, and compares the old and new files.")),
		s.cutRun, ui.HBox(0, s.cutB, ui.Spacer()), s.after)
	s.panes = []*ui.Box{p0, p1, p2, p3}

	s.stepper = ui.NewStepper(mgStepNames...)
	s.stepper.OnPick = s.goStep
	logRow := logRow("Migration log", s.openLog)
	body := ui.VBox(15.4, s.admin, s.message, p0, p1, p2, p3, logRow)
	body.Style.Padding = ui.Insets{Top: 8, Right: 3, Bottom: 8}
	fade := &fadeBox{on: func() bool { return s.locked() && !s.running() && s.isAdmin() }}
	fade.Children = []ui.Widget{body}
	sc := ui.NewScroll(fade)
	sc.Grow = 1
	s.back = ui.SecondaryButton("Back", "", func() { s.goStep(s.step - 1) })
	s.viewB = ui.SecondaryButton("Show all steps", "", func() {
		s.showAll = !s.showAll
		s.syncStepper()
		s.relayout()
	})
	s.why = formHelp("")
	s.next = ui.PrimaryButton("Next: Choose shares", func() { s.goStep(s.step + 1) })
	foot := wizardFoot(s.back, s.viewB, s.why, s.next)
	s.openJobsB = ui.SecondaryButton("Open in Jobs", "", func() {
		if s.OpenJobs != nil {
			s.OpenJobs("task:shares")
		}
	})
	s.stopB = ui.SecondaryButton("Stop", "", s.cancel)
	s.stopB.Kind = ui.BtnDanger
	s.logsB = ui.SecondaryButton("Open logs folder", "", func() { s.post("/api/open", map[string]any{"kind": "migrationlogs"}, nil, nil) })
	bar := ui.HBox(8, grow(formHelp("The old server is not changed unless you choose an optional step.")), s.openJobsB, s.stopB, s.logsB)
	card := ui.NewToolCard("Move file shares", s.openAbout, stepBar(s.stepper), sc, foot)
	card.SetFoot(bar)
	card.Grow = 1
	top := ui.HBox(0, grow(s.switcher))
	s.Children = []ui.Widget{ui.VBox(8, top, grow(card))}
	s.Grow = 1
	s.render()
}

func mgFact() *ui.Label { return bodyText("", 14, ui.WeightBold, "#1b2942") }

// mgFactBox is .restore-facts' label over its value.
func mgFactBox(label string, v *ui.Label) ui.Widget {
	l := ui.Text(label, 11, ui.WeightSemibold, ui.ToneMuted)
	l.Upper, l.Spacing = true, 0.4
	return ui.VBox(2, l, v)
}

// mgCard is .migrate-card.
func mgCard(title string, kids ...ui.Widget) ui.Widget {
	var head ui.Widget = bodyText(title, 13, ui.WeightBold, "#1b2942")
	if len(kids) > 0 {
		switch kids[0].(type) {
		case *ui.Label, *mvRichW:
			// The card's help follows its title closely.
			head, kids = ui.VBox(2.8, head, kids[0]), kids[1:]
		}
	}
	return migrateCard(ui.VBox(8, append([]ui.Widget{head}, kids...)...))
}

// migrateCard gives b the look of .migrate-card: white, a thin line and
// 10 px corners.
func migrateCard(b *ui.Box) *ui.Box {
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Radius: 10, Padding: ui.Uniform(1 + 14*x.Sp())}
	}
	return b
}

func (s *MoveShares) setTargetMode(remote bool) {
	if s.busyNow() || s.mig().Source != "" || s.discovery() != nil {
		return
	}
	s.tHere.On, s.tOther.On = !remote, remote
	s.render()
	s.relayout()
}

func (s *MoveShares) elevate() {
	if s.Elevate != nil {
		s.Elevate()
		return
	}
	s.post("/api/restart-admin", map[string]any{}, s.message, nil)
}

// post is migratePost: one request at a time; a refusal shows in status
// (or the message line), and the state is read again.
func (s *MoveShares) post(path string, body any, status *ui.Label, done func(error, json.RawMessage)) {
	if s.busy {
		return
	}
	s.busy = true
	if status != nil {
		mgSay(status, "", false)
	}
	s.sync()
	api := s.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, path, body, &raw)
		s.onUI(func() {
			s.busy = false
			if err != nil {
				if status != nil {
					mgSay(status, err.Error(), true)
				} else {
					mgSay(s.message, err.Error(), true)
				}
			}
			if done != nil {
				done(err, raw)
			}
			s.sync()
			s.relayout()
		})
		s.load()
	}()
}

// markRunning is migrateMarkRunning: show the step as started at once.
func (s *MoveShares) markRunning(action, status, message string) {
	if s.st == nil {
		return
	}
	if s.st.Migrate == nil {
		s.st.Migrate = &MgState{}
	}
	m := s.st.Migrate
	m.Running, m.Action, m.Status, m.Message, m.CancelRequested = true, action, status, message, false
	s.render()
	s.relayout()
}

// connect is connectMigrate.
func (s *MoveShares) connect() {
	source := strings.TrimSpace(s.source.Value)
	if source == "" || s.locked() {
		return
	}
	m := s.mig()
	body := map[string]any{"source": source}
	label, remote := source, s.remoteChosen()
	var target string
	if remote {
		target = strings.TrimSpace(s.target.Value)
		if target == "" {
			mgSay(s.connectStatus, "Type the new server's name.", true)
			s.relayout()
			return
		}
		body["target"] = target
		s.aCur.On, s.aOther.On = false, true
	}
	var user, password string
	if s.aOther.On {
		user, password = strings.TrimSpace(s.user.Value), s.pass.Value
		if user == "" {
			mgSay(s.connectStatus, `Type the user name of an administrator on `+source+`, for example DOMAIN\admin.`, true)
			s.relayout()
			return
		}
		held := m.Account != "" && strings.EqualFold(m.Account, user) && strings.EqualFold(m.Source, source)
		if password == "" && !held {
			mgSay(s.connectStatus, "Type the password for "+user+".", true)
			s.relayout()
			return
		}
		body["user"], body["password"] = user, password
		label = source + " as " + user
	}
	if remote {
		switch {
		case s.taSame.On:
			body["targetUser"], body["targetPassword"] = user, password
		case s.taOther.On:
			tu, tp := strings.TrimSpace(s.tUser.Value), s.tPass.Value
			theld := m.TargetAccount != "" && strings.EqualFold(m.TargetAccount, tu) && strings.EqualFold(m.Target, target)
			if tu == "" {
				mgSay(s.connectStatus, "Type the user name of an administrator on "+target+".", true)
				s.relayout()
				return
			}
			if tp == "" && !theld {
				mgSay(s.connectStatus, "Type the password for "+tu+".", true)
				s.relayout()
				return
			}
			body["targetUser"], body["targetPassword"] = tu, tp
		}
		label = "the new server " + target + ", which reads " + source
	}
	s.post("/api/migrate/discover", body, s.connectStatus, func(err error, _ json.RawMessage) {
		s.pass.SetValue("")
		s.tPass.SetValue("")
		if err == nil {
			s.markRunning("discover", "discovering", "Connecting to "+label+".")
		}
	})
}

// reset is Start over.
func (s *MoveShares) reset() {
	s.post("/api/migrate/reset", map[string]any{}, s.connectStatus, func(err error, _ json.RawMessage) {
		if err != nil {
			return
		}
		for _, f := range []*ui.TextField{s.source, s.user, s.pass, s.tUser, s.tPass} {
			f.SetValue("")
		}
		if !s.remoteChosen() {
			s.aCur.On, s.aOther.On = true, false
		}
		s.accessKey, s.discKey, s.runKey, s.cutKey = "", "", "", ""
		if s.st != nil {
			s.st.Migrate = &MgState{Status: "idle"}
		}
		s.render()
	})
}

// pick is migratePick: a folder on this computer through the backend, or on
// another new server through its administrative shares.
func (s *MoveShares) pick(body map[string]any, remoteTitle, current string, done func(path string)) {
	path, req := "/api/migrate/browse", any(body)
	if t := s.mig().Target; t != "" {
		path, req = "/api/pick", map[string]any{"kind": "remote", "host": t, "current": current, "title": remoteTitle}
	}
	s.post(path, req, s.checkStatus, func(err error, raw json.RawMessage) {
		if err != nil {
			return
		}
		var out struct {
			Selected bool   `json:"selected"`
			Path     string `json:"path"`
		}
		_ = json.Unmarshal(raw, &out)
		if out.Selected && out.Path != "" {
			done(out.Path)
		}
	})
}

func (s *MoveShares) browse(name string) {
	sel := s.sel[name]
	if s.locked() || sel == nil {
		return
	}
	s.pick(map[string]any{"share": name}, "Choose the folder on "+s.targetName()+" for the share "+name+". It must be empty or new.", sel.destPath, func(p string) {
		sel.destPath = p
		if r := s.rows[name]; r != nil {
			r.path.SetValue(p)
		}
		s.sync()
	})
}

// chooseParent is chooseMigrateParent.
func (s *MoveShares) chooseParent() {
	if s.locked() || len(s.selected()) == 0 {
		return
	}
	s.pick(map[string]any{"parent": true}, "Choose the parent folder on "+s.targetName()+" for the new shares. Each share gets its own folder inside it.", "", func(p string) {
		base, count := strings.TrimRight(p, `\`), 0
		for _, name := range s.order {
			sel := s.sel[name]
			if sel == nil || !sel.on {
				continue
			}
			dn := strings.TrimSpace(sel.destName)
			if dn == "" {
				dn = name
			}
			sel.destPath = base + `\` + mgFolderName(dn)
			count++
			if r := s.rows[name]; r != nil {
				r.path.SetValue(sel.destPath)
			}
		}
		s.sync()
		mgSay(s.checkStatus, plural(count, "share")+" will go in "+p+". Check the plan again.", false)
	})
}

// checkPlan posts the plan, then the precheck.
func (s *MoveShares) checkPlan() {
	shares := s.selected()
	if len(shares) == 0 || s.locked() {
		return
	}
	s.post("/api/migrate/plan", map[string]any{"shares": shares}, s.checkStatus, func(err error, _ json.RawMessage) {
		if err != nil {
			return
		}
		s.post("/api/migrate/precheck", map[string]any{}, s.checkStatus, func(err2 error, _ json.RawMessage) {
			if err2 == nil {
				s.markRunning("precheck", "checking", "Checking the old shares, the new server's folders and free space.")
			}
		})
	})
}

func (s *MoveShares) overwrites() []string {
	var out []string
	for _, p := range s.mig().Plan {
		if p.AllowOverwrite {
			out = append(out, p.DestName+" - "+p.DestPath)
		}
	}
	return out
}

func (s *MoveShares) confirmLabel() string {
	if s.remote() {
		return "Type the new server's name to confirm"
	}
	return "Type this server's name to confirm"
}

func (s *MoveShares) dialog(o migrateDialog) {
	openMigrateDialog(s.ctx, s.api, s.onUI, s.relayout, o)
}

// liveAsk is migrateLiveAsk: it asks before a copy into folders the new
// server already shares (rule 481), also when confirmations are off. False
// when nothing is shared yet.
func (s *MoveShares) liveAsk(title, button string, do func()) bool {
	var names []string
	for _, p := range s.mig().Plan {
		if p.CreatedShare {
			names = append(names, p.DestName)
		}
	}
	if len(names) == 0 {
		return false
	}
	cfmAskAlert(s.ctx, title, "Files saved on "+s.targetName()+" since the cutover would be deleted or replaced by those of the old server.",
		[]string{"The new server already shares " + strings.Join(names, ", ") + ". Copying makes the folders match the old server again. First save every file you still need from there to another folder."}, button, do)
	return true
}

func (s *MoveShares) postLive(path string, after func()) {
	s.post(path, map[string]any{"overLive": true, "confirmComputerName": s.targetName()}, nil, func(err error, _ json.RawMessage) {
		if err == nil {
			after()
		}
	})
}

// copyNow is #migrateCopy.
func (s *MoveShares) copyNow() {
	if s.copyB.Disabled {
		return
	}
	if s.liveAsk("Copy over the live shares", "Copy", func() {
		s.postLive("/api/migrate/sync", func() { s.markRunning("sync", "copying", "Copying.") })
	}) {
		return
	}
	over := s.overwrites()
	if len(over) == 0 {
		s.post("/api/migrate/sync", map[string]any{}, nil, func(err error, _ json.RawMessage) {
			if err == nil {
				s.markRunning("sync", "copying", "Copying.")
			}
		})
		return
	}
	s.dialog(migrateDialog{Title: "Confirm overwrite and copy", Understand: "I understand files that exist only at the destination will be deleted",
		Path: "/api/migrate/sync", Field: "confirmComputerName", Expected: s.targetName(), Label: s.confirmLabel(), Button: "Overwrite and copy",
		Alert: "This is an exact mirror: files that exist only at the destination will be permanently deleted. There is no automatic file rollback.",
		Paras: []string{"You selected overwrite for the following shares. Existing destination files may be replaced. Repeat copies will mirror future changes and deletions. Existing share names can also be replaced when you cut over."},
		List:  over, After: func() { s.markRunning("sync", "copying", "Copying with approved overwrite.") },
		Failed: func(e string) { mgSay(s.message, e, true); s.relayout() }})
}

// setAuto is setMigrateAuto.
func (s *MoveShares) setAuto() {
	minutes := 0
	if s.auto.Checked {
		minutes, _ = strconv.Atoi(s.autoMins.Value)
	}
	if over := s.overwrites(); minutes > 0 && len(over) > 0 {
		s.auto.Checked = false
		s.dialog(migrateDialog{Title: "Keep copying with overwrite", Understand: "I understand each automatic copy deletes files that exist only at the destination",
			Path: "/api/migrate/autosync", Body: map[string]any{"minutes": minutes}, Field: "confirmComputerName", Expected: s.targetName(), Label: s.confirmLabel(), Button: "Keep copying",
			Alert: "Each automatic copy is an exact mirror: files that exist only at the destination are permanently deleted. There is no automatic file rollback.",
			Paras: []string{"Overwrite is allowed for these shares. Automatic copies mirror every change and deletion from the old server until you cut over."},
			List:  over, After: func() {
				if s.st != nil && s.st.Migrate != nil {
					s.st.Migrate.AutoSyncMinutes = minutes
				}
				s.sync()
				s.relayout()
			}, Failed: func(e string) { mgSay(s.message, e, true); s.relayout() }})
		s.relayout()
		return
	}
	s.post("/api/migrate/autosync", map[string]any{"minutes": minutes}, nil, func(err error, _ json.RawMessage) {
		if err != nil {
			s.auto.Checked = !s.auto.Checked
			return
		}
		if s.st != nil && s.st.Migrate != nil {
			s.st.Migrate.AutoSyncMinutes, s.st.Migrate.AutoSyncWaiting = minutes, ""
		}
	})
}

func mgWhole(v string) (int, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		v = "0"
	}
	if len(v) > 6 {
		return 0, false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}

// saveBw is #migrateBwSave.
func (s *MoveShares) saveBw() {
	biz, ok1 := mgWhole(s.bwBiz.Value)
	off, ok2 := mgWhole(s.bwOff.Value)
	if !ok1 || !ok2 {
		s.bwNote.Text = "Type the limits as whole numbers of Mbps (0 for none)."
		s.relayout()
		return
	}
	start, _ := strconv.Atoi(s.bwStart.Value)
	end, _ := strconv.Atoi(s.bwEnd.Value)
	api := s.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		err := api.Post(ctx, "/api/migrate/throttle", map[string]any{"throttle": map[string]any{"businessMbps": biz, "limitMbps": off, "businessStart": start, "businessEnd": end}}, nil)
		s.onUI(func() {
			if err != nil {
				s.bwNote.Text = err.Error()
			} else {
				s.bwDirty = false
				s.bwNote.Text = "Saved. The next copy uses it."
			}
			s.relayout()
		})
	}()
}

// cutover is #migrateCutover.
func (s *MoveShares) cutover() {
	if s.cutB.Disabled {
		return
	}
	if s.liveAsk("Cut over again", "Cut over again", func() {
		s.postLive("/api/migrate/cutover", func() {
			s.markRunning("cutover", "cuttingover", "Final copy, then creating the shares on the new server and comparing.")
		})
	}) {
		return
	}
	m, computer := s.mig(), s.targetName()
	where := "this server"
	if m.Target != "" {
		where = computer
	}
	alert := "Ask users to stop using the old shares now. Files they change during cutover may need another pass."
	if len(s.overwrites()) > 0 {
		alert = "Overwrite is enabled: the final mirror may delete destination-only files, and an existing share name may be replaced, disconnecting its users. System shares may affect Windows roles."
	}
	para := "This makes a final copy, then creates these shares on " + where + " with the old share settings and permissions, and compares the old and new files. The old server is not changed."
	if m.AutoSyncMinutes > 0 {
		para += " Automatic copies stop once the shares are live."
	}
	var list []string
	for _, p := range m.Plan {
		list = append(list, p.Name+` → \\`+computer+`\`+p.DestName+" ("+p.DestPath+")")
	}
	s.dialog(migrateDialog{Title: "Cut over to " + where, Understand: "I understand the shares are created on " + where + " now", Path: "/api/migrate/cutover",
		Field: "confirmComputerName", Expected: computer, Label: s.confirmLabel(), Button: "Cut over now", Danger: true, Alert: alert, Paras: []string{para}, List: list,
		After: func() {
			s.markRunning("cutover", "cuttingover", "Final copy, then creating the shares on the new server and comparing.")
		},
		Failed: func(e string) { mgSay(s.message, e, true); s.relayout() }})
}

func (s *MoveShares) readOnly() {
	m := s.mig()
	old := mgShort(m.Source)
	var list []string
	for _, p := range m.Plan {
		list = append(list, p.Name)
	}
	s.dialog(migrateDialog{Title: "Make the old shares read-only", Understand: "I understand people can no longer save changes on " + old, Path: "/api/migrate/source-readonly",
		Field: "confirmSourceName", Expected: old, Label: "Type the old server's name to confirm", Button: "Make read-only",
		Paras: []string{"People can still open files on " + old + " but cannot save changes there. The old share permissions are saved first, and Undo puts them back."}, List: list,
		After:  func() { s.markRunning("readonly", "working", "Making the old shares read-only.") },
		Failed: func(e string) { mgSay(s.message, e, true); s.relayout() }})
}

func (s *MoveShares) addAlias() {
	m := s.mig()
	old := mgShort(m.Source)
	if m.Alias != nil && m.Alias.OldName != "" {
		old = m.Alias.OldName
	}
	where := "this server"
	if m.Target != "" {
		where = s.targetName()
	}
	s.dialog(migrateDialog{Title: "Give " + where + " the old server's name", Understand: "I understand this changes DNS and Active Directory", Path: "/api/migrate/alias",
		Field: "confirmOldName", Expected: old, Label: "Type the old server's name to confirm", Button: "Add name",
		Alert:  "This changes DNS and Active Directory. It needs Domain Admin rights (your Windows account on this computer), and " + where + " must be restarted afterwards.",
		Paras:  []string{"Only do this after " + old + ` is shut down for good and removed from DNS. Old paths such as \\` + old + `\Share will then open the shares on ` + where + "."},
		After:  func() { s.markRunning("alias", "working", "Adding the old server's name to the new server.") },
		Failed: func(e string) { mgSay(s.message, e, true); s.relayout() }})
}

func (s *MoveShares) cancel() {
	s.stopB.Disabled = true
	api := s.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		err := api.Post(ctx, "/api/migrate/cancel", map[string]any{}, nil)
		s.onUI(func() {
			if err != nil {
				s.stopB.Disabled = false
				mgSay(s.message, err.Error(), true)
			} else if s.st != nil && s.st.Migrate != nil {
				s.st.Migrate.CancelRequested = true
			}
			s.sync()
			s.relayout()
		})
	}()
}

func (s *MoveShares) openAbout() {
	if s.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Move file shares", aboutBox("shares",
		formHelp("Copy shares, files and permissions from an old server to this computer or to another server, then switch users over. The old server is not changed unless you choose an optional step at the end.")))
	dr.Kind = ui.DrawerFold
	dr.Open(s.ctx)
}

// openLog is the Migration log fold as a right-side drawer (rule 330).
func (s *MoveShares) openLog() {
	if s.ctx == nil {
		return
	}
	w := &cvLogWin{count: -1}
	w.text = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
	w.text.MinH, w.text.Rows = 360, 24
	copyB := ui.SecondaryButton("Copy all", "", func() {
		if s.ctx != nil && s.ctx.Host != nil {
			s.ctx.Host.SetClipboardText(w.text.Value)
		}
	})
	closeB := ui.SecondaryButton("Close", "", nil)
	w.d = ui.NewDrawer("Migration log", w.text, copyB, closeB)
	w.d.Width = ui.DrawerWide
	w.sync(s.logLines())
	s.logW = w
	cl := w.d.Open(s.ctx)
	done := func() { s.logW = nil; cl() }
	closeB.OnClick = done
	w.d.OnClose = done
}

func (s *MoveShares) logLines() []string {
	logs := s.mig().Logs
	if len(logs) == 0 {
		return []string{"No migration messages yet."}
	}
	out := make([]string, 0, len(logs))
	for _, l := range logs {
		out = append(out, l.Text)
	}
	return out
}

func (s *MoveShares) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (s *MoveShares) Layout(x *ui.Ctx, rc ui.Rect) {
	s.ctx = x
	s.Bounds = rc
	s.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (s *MoveShares) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &s.Node) }

func (s *MoveShares) Event(*ui.Ctx, *ui.Event) bool { return false }
