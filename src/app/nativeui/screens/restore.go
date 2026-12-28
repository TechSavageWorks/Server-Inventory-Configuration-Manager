package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Restore and move roles (#tabRestore, rule 75/76): restore configuration
// exports from an inventory package onto this server or another Windows
// server, or move a server's roles live from an old server to a new one
// (restore_live.go). It reads GET /api/state every 2 s while it shows and
// posts the page's /api/restore/* and /api/servermove/* routes.

// RsItem is a restore component's item (restoreScanItem).
type RsItem struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Detail          string `json:"detail"`
	Available       bool   `json:"available"`
	BlockedReason   string `json:"blockedReason"`
	DefaultSelected bool   `json:"defaultSelected"`
	NeedsSecret     string `json:"needsSecret"`
	SecretLabel     string `json:"secretLabel"`
	SecretOptional  bool   `json:"secretOptional"`
}

// RsComponent is restoreScanComponent.
type RsComponent struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	Impact        string   `json:"impact"`
	Available     bool     `json:"available"`
	BlockedReason string   `json:"blockedReason"`
	Warnings      []string `json:"warnings"`
	Items         []RsItem `json:"items"`
}

// RsMapping is one Change for the new server (restoreMapping).
type RsMapping struct {
	Kind      string   `json:"kind"`
	From      string   `json:"from"`
	To        string   `json:"to"`
	Suggested string   `json:"suggested"`
	Why       string   `json:"why"`
	Options   []string `json:"options"`
	UsedBy    []string `json:"usedBy"`
}

// RsScan is restoreScan: what a checked package holds.
type RsScan struct {
	PackagePath      string        `json:"packagePath"`
	SourceComputer   string        `json:"sourceComputer"`
	CurrentComputer  string        `json:"currentComputer"`
	SameComputer     bool          `json:"sameComputer"`
	CollectedAt      string        `json:"collectedAt"`
	ManifestVerified bool          `json:"manifestVerified"`
	ManifestMessage  string        `json:"manifestMessage"`
	IsAdministrator  bool          `json:"isAdministrator"`
	Components       []RsComponent `json:"components"`
	Bundle           struct {
		Present    bool     `json:"present"`
		Message    string   `json:"message"`
		Passphrase string   `json:"passphrase"`
		CreatedAt  string   `json:"createdAt"`
		Warnings   []string `json:"warnings"`
	} `json:"bundle"`
	Mappings   []RsMapping `json:"mappings"`
	NotMovable []struct {
		Role     string `json:"role"`
		Guidance string `json:"guidance"`
	} `json:"notMovable"`
}

// RsRunItem is one item of a running restore.
type RsRunItem struct {
	Component string `json:"component"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

// RsLog is a log line (logEntry).
type RsLog struct {
	Index int    `json:"index"`
	Text  string `json:"text"`
}

// RsRestore is state.restore.
type RsRestore struct {
	Status      string `json:"status"`
	Message     string `json:"message"`
	PackagePath string `json:"packagePath"`
	Packages    struct {
		LastCollection string `json:"lastCollection"`
		LoadedReport   string `json:"loadedReport"`
	} `json:"packages"`
	Scan            *RsScan     `json:"scan"`
	Items           []RsRunItem `json:"items"`
	Logs            []RsLog     `json:"logs"`
	RollbackPath    string      `json:"rollbackPath"`
	CancelRequested bool        `json:"cancelRequested"`
	StartedAtUnixMs int64       `json:"startedAtUnixMs"`
	EndedAtUnixMs   int64       `json:"endedAtUnixMs"`
	RestartNeeded   bool        `json:"restartNeeded"`
	Live            bool        `json:"live"`
	Target          string      `json:"target"`
	Remote          bool        `json:"remote"`
	// SourcePath is the package folder on this computer, also when the package
	// was checked on another server.
	SourcePath string `json:"sourcePath"`
}

// RsState is the part of GET /api/state this screen reads.
type RsState struct {
	SignInState
	IsAdministrator *bool      `json:"isAdministrator"`
	Running         bool       `json:"running"`
	Restore         *RsRestore `json:"restore"`
	ServerMove      *RsMove    `json:"serverMove"`
	Migrate         struct {
		Running bool `json:"running"`
	} `json:"migrate"`
	Convert struct {
		Running bool `json:"running"`
	} `json:"convert"`
	UI struct {
		ConfirmStyle string `json:"confirmStyle"`
	} `json:"ui"`
}

var rsStatusLabels = map[string]string{"pending": "Waiting", "snapshot": "Saving rollback", "restoring": "Restoring", "succeeded": "Restored", "failed": "Failed", "skipped": "Skipped", "canceled": "Stopped"}

// rsCatIDs are the What to restore categories, in the page's order.
var rsCatIDs = []string{"features", "iis", "webfiles", "certificates", "accounts", "shares", "dns", "dhcp", "other"}

var rsCatNames = map[string]string{
	"features": "Roles and features", "iis": "IIS sites, bindings and app pools", "webfiles": "Website files with their permissions",
	"certificates": "Certificates with private keys", "accounts": "Local users and groups", "shares": "File shares and permissions",
	"dns": "DNS server", "dhcp": "DHCP server", "other": "Other settings (firewall, scheduled tasks, printers, NPS, registry and policy)",
}

var rsCatOfComponent = map[string]string{"features": "features", "iis": "iis", "certificates": "certificates", "accounts": "accounts", "shares": "shares", "acls": "shares", "dns": "dns", "dhcp": "dhcp"}

// rsOneByOne is restoreOneByOne: with Stricter security on, the engine marks
// scheduled tasks high impact and each one is reviewed and ticked by itself
// (rule 372).
func rsOneByOne(c RsComponent) bool { return c.ID == "tasks" && c.Impact == "high" }

// rsCatOf is restoreCatOf. Tasks reviewed one by one are in no category ("").
func rsCatOf(c RsComponent, it RsItem) string {
	if rsOneByOne(c) {
		return ""
	}
	id := strings.ToLower(c.ID)
	if id == "iis" && strings.HasPrefix(strings.ToLower(it.ID), "iis:files:") {
		return "webfiles"
	}
	if k, ok := rsCatOfComponent[id]; ok {
		return k
	}
	return "other"
}

// rsItemsOf is restoreItemsOf: a component without items is one item.
func rsItemsOf(c RsComponent) []RsItem {
	if len(c.Items) > 0 {
		return c.Items
	}
	return []RsItem{{ID: c.ID, Title: c.Title, Available: c.Available, BlockedReason: c.BlockedReason, DefaultSelected: true}}
}

func rsFinished(r *RsRestore) bool {
	return r != nil && (r.Status == "succeeded" || r.Status == "failed" || r.Status == "canceled")
}
func rsRunning(r *RsRestore) bool { return r != nil && r.Status == "running" }

// rsCat is one row of What to restore.
type rsCat struct {
	id     string
	box    *ui.Checkbox
	count  *ui.Label
	items  *ui.Box
	limit  *ui.TextField
	limRow []ui.Widget
	row    *ui.Box
}

// RsPlanEntry is one component of the restore and the items chosen in it.
type RsPlanEntry struct {
	C     RsComponent
	Items []string
}

// Restore is the screen.
type Restore struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	// OpenJobs shows a task row in Jobs (asOpenFor task:restore or
	// task:servermove).
	OpenJobs func(key string)
	Now      func() time.Time

	ctx   *ui.Ctx
	stop  chan struct{}
	state *RsState
	busy  bool
	live  bool
	// touched: the operator chose the source (restoreLiveTouched).
	touched bool
	// chooser shows the chooser over a finished restore (restoreShowChooser).
	chooser bool

	sel        map[string]map[string]bool
	want       map[string]bool
	changes    map[string]map[string]string
	passwords  map[string]string
	scanKey    string
	packageKey string
	// ticksGone: the package was put away, so its next reading is ticked anew
	// (restoreTicksGone).
	ticksGone bool
	pwKey     string
	runKey    string
	localPath string
	localErr  bool
	dialog    *ui.ConfirmTick

	notice       *ui.Label
	fromPkg      *radioOpt
	fromLive     *radioOpt
	pkgBox       *ui.Box
	useLatest    *ui.Button
	useLoaded    *ui.Button
	browseB      *ui.Button
	pathL        *ui.Label
	tHere, tRem  *radioOpt
	remBox       *ui.Box
	aimBox       *NoteBox // asks for a new check for the chosen target
	aimText      *ui.Label
	aimB         *ui.Button
	aimed        bool // the target was picked by hand
	remServer    *ui.TextField
	remUser      *ui.TextField
	remPass      *ui.TextField
	whatHead     *ui.Label
	catsAll      *ui.Button
	catsNone     *ui.Button
	cats         map[string]*rsCat
	whatBox      *ui.Box
	status       *saidLine
	summary      *ui.Box
	components   *dxGrid
	passBox      *ui.Box
	passFields   map[string]*ui.TextField
	chooserBox   *ui.Box
	mapSels      []*ui.Select // the Changes choices, off while locked
	unlockB      *ui.Button   // the passphrase row's
	unlockF      *ui.TextField
	progress     *ui.Box
	runTitle     *ui.Label
	runDot       *statusDot
	runMsg       *ui.Label
	elapsed      *ui.Label
	restart      ui.Widget
	runItems     *joinedList
	runLog       *logPane
	logCount     int
	selSummary   *ui.Label
	hint         *ui.Label
	cancelB      *ui.Button
	rollbackB    *ui.Button
	openJobsB    *ui.Button
	againB       *ui.Button
	reviewB      *ui.Button
	liveUI       *rsLive
	compChecks   map[string]*ui.Checkbox
	compLinks    map[string]*ui.LinkButton
	dialogStatus *ui.Label
}

// NewRestore makes the screen; Start reads /api/state.
func NewRestore(api API) *Restore {
	r := &Restore{api: api, Now: time.Now, sel: map[string]map[string]bool{}, want: map[string]bool{}, passwords: map[string]string{},
		changes: map[string]map[string]string{"ip": {}, "path": {}}, cats: map[string]*rsCat{}, passFields: map[string]*ui.TextField{},
		compChecks: map[string]*ui.Checkbox{}, compLinks: map[string]*ui.LinkButton{}, logCount: -1}
	r.notice = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	r.notice.Wrap, r.notice.Hidden = true, true
	r.build()
	body := ui.VBox(14, r.chooserBox, r.progress)
	fade := &fadeBox{on: func() bool { return r.progress.Hidden && r.locked() }}
	// The log can be read while the move runs, which is when it is needed.
	fade.Children, fade.free = []ui.Widget{body}, r.liveUI.logRow
	sc := ui.NewScroll(fade)
	sc.Grow = 1

	r.selSummary = inked(ui.Text("No items selected.", 12.5, ui.WeightNormal, ui.ToneText), "#596b80")
	r.hint = ui.Text("The current configuration is saved to a rollback folder before each item.", 12, ui.WeightNormal, ui.ToneMuted)
	r.selSummary.Shrink, r.hint.Shrink = true, true
	r.hint.Wrap = true
	r.cancelB = ui.SecondaryButton("Stop after current item", "", r.doCancel)
	r.cancelB.Kind = ui.BtnDanger
	r.rollbackB = ui.SecondaryButton("Open rollback folder", "", func() { r.postPlain("/api/open", map[string]any{"kind": "restorerollback"}) })
	r.openJobsB = ui.SecondaryButton("Open in Jobs", "", func() {
		if r.OpenJobs != nil {
			// The restore of a live move is part of the move's row (rule 545).
			key := "task:restore"
			if r.state != nil && r.state.Restore != nil && r.state.Restore.Live {
				key = "task:servermove"
			}
			r.OpenJobs(key)
		}
	})
	r.againB = ui.SecondaryButton("Restore again", "", func() { r.chooser = true; r.render(); r.relayout() })
	r.reviewB = ui.PrimaryButton("Review restore", r.openReview)
	note := ui.VBox(2, r.selSummary, r.hint)
	actions := ui.HBox(8, grow(note), r.cancelB, r.rollbackB, r.openJobsB, r.againB, r.reviewB)
	card := ui.NewToolCard("Restore & move roles", r.openAbout, r.notice, sc)
	card.SetFoot(actions)
	card.Grow = 1
	r.Children = []ui.Widget{card}
	r.Grow = 1
	r.render()
	return r
}

func (r *Restore) onUI(fn func()) {
	if r.Post != nil {
		r.Post(fn)
	} else {
		fn()
	}
}

func (r *Restore) relayout() {
	if r.Relayout != nil {
		r.Relayout()
	} else if r.ctx != nil && r.ctx.UI != nil {
		r.ctx.UI.Layout()
	}
}

// Ctx is the window's context once laid out.
func (r *Restore) Ctx() *ui.Ctx { return r.ctx }

// Start reads the state now and every 2 seconds until Stop.
func (r *Restore) Start() {
	if r.stop != nil {
		return
	}
	r.stop = make(chan struct{})
	stop := r.stop
	go func() {
		for {
			r.load()
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (r *Restore) Stop() {
	if r.stop != nil {
		close(r.stop)
		r.stop = nil
	}
}

// RefreshList is F5.
func (r *Restore) RefreshList() { go r.load() }

func (r *Restore) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var st RsState
	err := r.api.Get(ctx, "/api/state", &st)
	r.onUI(func() {
		if err != nil {
			return
		}
		noteConfirmStyle(st.UI.ConfirmStyle)
		r.state = &st
		r.render()
		r.relayout()
	})
}

// ShowChoices opens the screen on its choices, not on the last plan's result.
func (r *Restore) ShowChoices(show bool) {
	r.chooser = show
	r.render()
	r.relayout()
}

// OpenFrom is openRestoreFrom: New migration's steps and Jobs' task rows
// open the screen on a package (false) or a live move (true). A check or
// restore in progress keeps what it shows.
func (r *Restore) OpenFrom(live bool) {
	rs := r.rs()
	if rsRunning(rs) || (rs != nil && rs.Status == "scanning") || r.liveUI.running() {
		return
	}
	r.touched = true
	r.setFrom(live)
}

func (r *Restore) rs() *RsRestore {
	if r.state == nil {
		return nil
	}
	return r.state.Restore
}

// scan is restoreScan: the checked package, not while one is read.
func (r *Restore) scan() *RsScan {
	rs := r.rs()
	if rs == nil || rs.Scan == nil || rs.Status == "scanning" {
		return nil
	}
	return rs.Scan
}

// scanOther is restoreScanOther: a check from the other source, or for
// another server than the one chosen now.
func (r *Restore) scanOther() bool {
	rs := r.rs()
	return r.scan() != nil && (rs.Live != r.live || r.targetMoved())
}

// chosenTarget is the server chosen now, "" for this computer; ok is false
// while its name is missing.
func (r *Restore) chosenTarget() (name string, ok bool) {
	here, f := !r.remote(), r.remServer
	if r.live {
		here, f = r.liveUI.newHere(), r.liveUI.newName
	}
	if here {
		return "", true
	}
	name = strings.TrimSpace(f.Value)
	if !r.live {
		name = strings.TrimSpace(strings.TrimLeft(name, `\`))
	}
	return name, name != ""
}

// targetMoved: the package was checked for another server than the one chosen
// now. A restore goes to the server of the last check, so nothing can be
// restored until the package is checked, or copied, for the chosen one.
func (r *Restore) targetMoved() bool {
	rs := r.rs()
	if r.scan() == nil || rs.Live != r.live {
		return false
	}
	checked := ""
	if rs.Remote {
		checked = rs.Target
	}
	name, ok := r.chosenTarget()
	return !ok || !strings.EqualFold(name, checked)
}

// syncTarget shows or hides the line that asks for a new check. Until a
// target is picked by hand, the choice follows the check.
func (r *Restore) syncTarget() {
	rs, sc := r.rs(), r.scan()
	if sc != nil && rs.Remote && !rs.Live && rs.Target != "" && !r.aimed {
		r.tHere.On, r.tRem.On, r.remBox.Hidden = false, true, false
		if r.remServer.Value == "" {
			r.remServer.SetValue(rs.Target)
		}
	}
	r.syncStatus()
	open := r.unchecked() != ""
	r.aimBox.Hidden = !open && !r.targetMoved()
	if r.aimBox.Hidden {
		return
	}
	here := "this computer"
	was := here
	if rs.Remote {
		was = rs.Target
	}
	now, ok := r.chosenTarget()
	now = firstNonEmpty(now, here)
	r.aimB.Hidden, r.aimB.Disabled = r.live && !open, r.locked()
	switch {
	// A folder without a check keeps its way to be checked, without browsing
	// (rules 560, 565).
	case open && ok:
		r.aimText.Text = "The package isn’t checked for " + now + " yet."
	case open:
		r.aimText.Text = "Type the destination server’s name."
	case r.live && ok:
		r.aimText.Text = "The copy is on " + was + ". Copy again for " + now + " before you restore."
	case r.live:
		r.aimText.Text = "The copy is on " + was + ". Type the new server’s name."
	case ok:
		r.aimText.Text = "The package was checked for " + was + ". Check it again for " + now + " before you restore."
	default:
		r.aimText.Text = "The package was checked for " + was + ". Type the destination server’s name."
	}
}

// retarget is a change of the target or its name.
func (r *Restore) retarget() {
	r.aimed = r.aimed || !r.live
	if r.scan() != nil {
		r.summary.Hidden = r.scanOther()
	}
	r.syncTarget()
	r.syncChecks()
	r.relayout()
}

// locked is restoreLocked.
func (r *Restore) locked() bool {
	rs := r.rs()
	if r.busy || rsRunning(rs) || (rs != nil && rs.Status == "scanning") {
		return true
	}
	s := r.state
	return s != nil && (s.Running || s.Migrate.Running || s.VMware.Running || s.Convert.Running || s.VMware.PlanCopy != nil && s.VMware.PlanCopy != false)
}

func (r *Restore) build() {
	r.fromPkg = &radioOpt{Text: "A package folder", On: true, Ink: true}
	r.fromLive = &radioOpt{Text: "Another server, live (move it to a new server)", Ink: true}
	r.fromPkg.OnPick = func() { r.touched = true; r.setFrom(false) }
	r.fromLive.OnPick = func() { r.touched = true; r.setFrom(true) }
	from := ui.HBox(16, cvFieldLabel("Restore from"), r.fromPkg, r.fromLive)
	from.Align, from.Wrap = ui.AlignCenter, true

	// A package folder.
	r.useLatest = ui.SecondaryButton("Use latest collection", "", func() {
		if rs := r.rs(); rs != nil {
			r.scanPackage(rs.Packages.LastCollection)
		}
	})
	r.useLoaded = ui.SecondaryButton("Use loaded report", "", func() {
		if rs := r.rs(); rs != nil {
			r.scanPackage(rs.Packages.LoadedReport)
		}
	})
	r.browseB = ui.SecondaryButton("Browse for package folder…", "", r.browse)
	r.browseB.BodyInk = false
	r.pathL = formHelp(rsNoPath)
	r.pathL.ColorFn = tickInk("#34465f")
	r.pathL.Wrap = true
	r.tHere = &radioOpt{Text: "Restore onto this computer", On: true, Ink: true}
	r.tRem = &radioOpt{Text: "Restore onto another Windows server over the network", Ink: true}
	r.tHere.OnPick = func() { r.tHere.On, r.tRem.On = true, false; r.remBox.Hidden = true; r.retarget() }
	r.tRem.OnPick = func() { r.tHere.On, r.tRem.On = false, true; r.remBox.Hidden = false; r.retarget() }
	dest := ui.HBox(11, r.tHere, r.tRem)
	dest.Align, dest.Wrap = ui.AlignCenter, true
	r.remServer = formInput("web02.example.com", 0)
	r.remServer.OnChange = func(string) { r.retarget() }
	r.remUser = formInput(`DOMAIN\admin`, 0)
	r.remPass = formInput("", 0)
	r.remPass.Password = true
	r.remBox = ui.VBox(0,
		newEqualCols(2, 7).box(rlField("Destination Windows server", r.remServer), rlField("User (blank keeps current sign-in)", r.remUser)),
		rlField("Password", r.remPass))
	r.remBox.Hidden = true
	// #restoreTargetNote, also for a live move.
	r.aimText = bodyText("", 12, ui.WeightNormal, "#74551f")
	r.aimText.Wrap, r.aimText.Shrink = true, true
	r.aimB = ui.SecondaryButton("Check the package again", "", func() {
		r.scanPackage(r.shownPath())
	})
	aim := ui.HBox(4, r.aimText, r.aimB)
	aim.Align = ui.AlignCenter
	r.aimBox = &NoteBox{Fill: ui.Hex("#fff9ea"), Line: ui.Hex("#f0cf8a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	r.aimBox.Children, r.aimBox.Hidden = []ui.Widget{aim}, true
	pkgBtns := ui.HBox(8, r.useLatest, r.useLoaded, r.browseB)
	pkgBtns.Wrap = true
	r.pkgBox = ui.VBox(7, cvFieldLabel("Inventory package"), pkgBtns, ui.VBox(0, r.pathL, dest), r.remBox)

	// What to restore.
	r.whatHead = bodyText("What to restore", 12, ui.WeightBold, "#23334b")
	r.catsAll = ui.SecondaryButton("Select all", "", func() { r.setAllCats(true) })
	r.catsNone = ui.SecondaryButton("Select none", "", func() { r.setAllCats(false) })
	head := ui.HBox(6, r.whatHead, ui.Spacer(), r.catsAll, r.catsNone)
	head.Align = ui.AlignCenter
	// .restore-cats: as many columns of at least 300 px as fit.
	cats := newDxGrid(300, 10, 4.2)
	for _, id := range rsCatIDs {
		c := r.newCat(id)
		r.cats[id] = c
		cats.Children = append(cats.Children, c.row)
	}
	r.whatBox = ui.VBox(5.6, head, cats)
	r.whatBox.StyleFn = rsWhatStyle

	r.liveUI = newRsLive(r)
	r.status = newSaidLine(formHelp(""), func(server string, done func(string, bool)) {
		askTrust(r.ctx, r.api, r.onUI, server, func(text string, bad bool) { done(text, bad); r.relayout() })
	})
	r.summary = ui.VBox(10)
	r.summary.Hidden = true
	r.components = newDxGrid(0, 7, 7)
	r.components.Cols = func(viewW float64) int {
		if viewW <= 900 {
			return 1
		}
		return 2
	}
	r.passBox = ui.VBox(8)
	r.chooserBox = ui.VBox(7, from, r.pkgBox, r.aimBox, r.liveUI.box, r.whatBox, r.liveUI.after, r.status, r.summary)

	// The progress view.
	r.runTitle = bodyText("Restoring configuration", 14, ui.WeightBold, "#243249")
	r.runDot = &statusDot{State: "running"}
	r.runMsg = formHelp("")
	r.runMsg.Wrap = true
	r.elapsed = bodyText("00:00:00", 12, ui.WeightNormal, "#5f6d80")
	runTop := runHead(r.runDot, r.runTitle, r.runMsg, r.elapsed)
	r.restart = warnLead("Restart this server to finish.", "Roles and features were installed that Windows completes at the next restart. Restart when it suits you, then check the restored roles.")
	r.runItems = newJoinedList(10, 7)
	r.runLog = newLogPane("Restore log", r.api, func() *ui.Ctx { return r.ctx }, r.onUI)
	r.runLog.text.MinH, r.runLog.text.MaxH = 78.7, 280
	r.progress = ui.VBox(9, runTop, r.restart, r.runItems, bodyText("Restore log", 12, 650, "#344258"), r.runLog.box)
	r.progress.Hidden = true
}

// rsWhatStyle is .restore-what and .restore-live-side: a thin rounded border.
func rsWhatStyle(x *ui.Ctx) ui.Style {
	sp := x.Sp()
	return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), Radius: 10, Padding: ui.Insets{Top: 1 + 10*sp, Right: 1 + 12*sp, Bottom: 1 + 10*sp, Left: 1 + 12*sp}}
}

func (r *Restore) newCat(id string) *rsCat {
	c := &rsCat{id: id}
	c.box = &ui.Checkbox{Text: rsCatNames[id], Wrap: true}
	c.box.OnChange = func(on bool) { r.setCat(id, on) }
	c.count = mutedVar(ui.Text("", 12, ui.WeightNormal, ui.ToneMuted))
	// .restore-cat-items is a row of its own under the category.
	fold := foldText("Items", 12, false, "#596b80", func() { r.liveUI.openItems(id) })
	fold.DarkInk = ui.Hex("#8092a7")
	c.items = ui.HBox(0, fold, ui.Spacer())
	line := ui.HBox(7, c.box, c.count)
	line.Align, line.Wrap, line.RowGap = ui.AlignCenter, true, 2.8
	if id == "webfiles" {
		c.limit = formInput("10", 70)
		c.limit.SetValue("10")
		c.limit.OnChange = func(string) { r.liveUI.sync() }
		up, gb := mutedVar(ui.Text("Up to", 12, ui.WeightNormal, ui.ToneMuted)), mutedVar(ui.Text("GB", 12, ui.WeightNormal, ui.ToneMuted))
		lim := ui.HBox(2.8, up, c.limit, gb)
		lim.Align = ui.AlignCenter
		c.limRow = []ui.Widget{lim}
		line.Children = []ui.Widget{c.box, lim, c.count}
	}
	c.row = spaceOver(0, 2.8, ui.VBox(2.8, line, c.items))
	return c
}

// setFrom is setRestoreFrom.
func (r *Restore) setFrom(live bool) {
	r.live = live
	r.render()
	r.relayout()
}

// setCat is setRestoreCat.
func (r *Restore) setCat(cat string, on bool) {
	if r.live {
		r.liveUI.pickCat(cat, on)
		return
	}
	r.want[cat] = on
	if sc := r.scan(); sc != nil {
		var all, picks [][2]string
		for _, c := range sc.Components {
			if !c.Available {
				continue
			}
			for _, it := range rsItemsOf(c) {
				if !it.Available || rsCatOf(c, it) != cat {
					continue
				}
				all = append(all, [2]string{c.ID, it.ID})
				if it.DefaultSelected {
					picks = append(picks, [2]string{c.ID, it.ID})
				}
			}
		}
		if !on {
			for _, x := range all {
				r.setItem(x[0], x[1], false)
			}
		} else {
			if len(picks) == 0 {
				picks = all
			}
			for _, x := range picks {
				r.setItem(x[0], x[1], true)
			}
		}
	}
	r.syncChecks()
	r.relayout()
}

func (r *Restore) setAllCats(on bool) {
	if r.locked() || r.liveUI.running() {
		return
	}
	if !on && !r.live {
		// Select none also clears the scheduled tasks picked one by one.
		r.sel = map[string]map[string]bool{}
		for _, k := range rsCatIDs {
			r.want[k] = false
		}
		r.syncChecks()
		r.relayout()
		return
	}
	for _, k := range rsCatIDs {
		r.setCat(k, on)
	}
}

// setItem is setRestoreItem.
func (r *Restore) setItem(comp, item string, on bool) {
	m := r.sel[comp]
	if m == nil {
		m = map[string]bool{}
	}
	if on {
		m[item] = true
	} else {
		delete(m, item)
	}
	if len(m) > 0 {
		r.sel[comp] = m
	} else {
		delete(r.sel, comp)
	}
}

// setComponent is setRestoreComponent: a component's tick picks its
// default items, or all when none is a default.
func (r *Restore) setComponent(c RsComponent, on bool) {
	if on && rsOneByOne(c) {
		return
	}
	delete(r.sel, c.ID)
	if !on {
		return
	}
	var avail, defs []RsItem
	for _, it := range rsItemsOf(c) {
		if it.Available {
			avail = append(avail, it)
			if it.DefaultSelected {
				defs = append(defs, it)
			}
		}
	}
	if len(defs) == 0 {
		defs = avail
	}
	for _, it := range defs {
		r.setItem(c.ID, it.ID, true)
	}
}

// plan is restoreSelectedPlan.
//
// It is in the engine's own order ($script:ComponentOrder in
// Restore-ServerConfiguration.ps1), which the review shows.
func (r *Restore) plan() []RsPlanEntry {
	sc := r.scan()
	if sc == nil {
		return nil
	}
	var out []RsPlanEntry
	for _, c := range sc.Components {
		chosen := r.sel[c.ID]
		if chosen == nil || !c.Available {
			continue
		}
		var ids []string
		for _, it := range rsItemsOf(c) {
			if it.Available && chosen[it.ID] {
				ids = append(ids, it.ID)
			}
		}
		if len(ids) > 0 {
			out = append(out, RsPlanEntry{C: c, Items: ids})
		}
	}
	at := func(e RsPlanEntry) int {
		for i, id := range rsOrder {
			if id == e.C.ID {
				return i
			}
		}
		return -1
	}
	sort.SliceStable(out, func(i, j int) bool { return at(out[i]) < at(out[j]) })
	return out
}

var rsOrder = []string{"features", "accounts", "registry", "secpol", "certificates", "firewall", "shares", "acls", "tasks", "printers", "iis", "dhcp", "nps", "dns", "gpo"}

// applyWants is restoreApplyWants: a new package starts with the default
// items of the categories chosen; a live move's copy with all of it.
func (r *Restore) applyWants(sc *RsScan) {
	r.sel = map[string]map[string]bool{}
	live := r.rs() != nil && r.rs().Live
	for _, c := range sc.Components {
		if !c.Available {
			continue
		}
		for _, it := range rsItemsOf(c) {
			if cat := rsCatOf(c, it); cat != "" && it.Available && (live || (it.DefaultSelected && r.want[cat])) {
				r.setItem(c.ID, it.ID, true)
			}
		}
	}
}

// render is renderRestore.
func (r *Restore) render() {
	rs := r.rs()
	if rs == nil {
		rs = &RsRestore{Status: "idle"}
	}
	r.liveUI.render()
	if rs.Status == "running" {
		r.chooser = false
	}
	showProgress := (rsRunning(rs) || rsFinished(rs)) && !r.chooser
	r.chooserBox.Hidden, r.progress.Hidden = showProgress, !showProgress
	r.hint.Hidden, r.selSummary.Hidden = showProgress, showProgress
	r.fromPkg.On, r.fromLive.On = !r.live, r.live
	r.pkgBox.Hidden = r.live
	r.pathL.Text = firstNonEmpty(r.shownPath(), rsNoPath)
	r.syncTarget()
	if sc := r.scan(); sc != nil {
		b, _ := json.Marshal(sc)
		if key := string(b); key != r.scanKey {
			same := r.packageKey == sc.PackagePath
			keep := map[string]map[string]bool{}
			if same {
				keep = r.sel
			}
			r.scanKey = key
			r.sel = map[string]map[string]bool{}
			if !same {
				r.packageKey = sc.PackagePath
				r.changes = map[string]map[string]string{"ip": {}, "path": {}}
				r.passwords = map[string]string{}
			}
			// Copy again reads the same package anew, so its items are ticked anew.
			if !same || r.ticksGone {
				r.applyWants(sc)
			}
			r.ticksGone = false
			for _, c := range sc.Components {
				old := keep[c.ID]
				for _, it := range rsItemsOf(c) {
					if it.Available && old[it.ID] {
						r.setItem(c.ID, it.ID, true)
					}
				}
			}
			r.pwKey = "-"
			r.buildSummary(sc)
		}
		r.summary.Hidden = r.scanOther()
	} else {
		r.scanKey = ""
		if rs.Status != "scanning" {
			r.sel, r.ticksGone = map[string]map[string]bool{}, true
		}
		r.summary.Hidden = true
	}
	if w, ok := r.restart.(interface{ Base() *ui.Node }); ok {
		w.Base().Hidden = !rs.RestartNeeded
	}
	if showProgress {
		r.renderProgress(rs)
	}
	r.syncChecks()
}

// say is restoreLocalStatus.
func (r *Restore) say(t string, bad bool) {
	r.status.Say(t, bad)
	r.localErr = bad && t != ""
}

// rsNoPath is the folder line before a package is chosen.
const rsNoPath = "No package selected. Choose the inventory package folder that holds the configuration exports."

// pathHere is restorePathHere: the package folder on this computer, also after
// it was copied to another server.
func (r *Restore) pathHere(rs *RsRestore) string {
	if rs.Remote {
		return firstNonEmpty(rs.SourcePath, r.localPath, rs.PackagePath)
	}
	return rs.PackagePath
}

// syncStatus is syncRestoreStatus: what the check said, with its fix, and only
// under the source it belongs to (rule 560).
func (r *Restore) syncStatus() {
	rs := r.rs()
	if rs == nil {
		rs = &RsRestore{}
	}
	mine := rs.Live == r.live
	switch {
	case mine && rs.Status == "scanning":
		r.status.Say(firstNonEmpty(rs.Message, "Reading the package…"), false)
	case mine && rs.Status == "scanfailed" && !r.busy:
		r.status.Say(firstNonEmpty(rs.Message, "The package could not be read."), true)
	case !r.busy && !r.localErr:
		r.status.Say("", false)
	}
}

// shownPath is restoreShownPath: the package folder on this computer; a live
// move's own copy isn't one, and Finish removes it (rule 560).
func (r *Restore) shownPath() string {
	if rs := r.rs(); rs != nil && !rs.Live && rs.PackagePath != "" {
		return r.pathHere(rs)
	}
	return r.localPath
}

// unchecked is restoreUnchecked: the shown folder when no check covers it. Its
// check failed, or a live move took its place (rule 565).
func (r *Restore) unchecked() string {
	rs := r.rs()
	if r.live || r.busy || rs != nil && (rs.Status == "scanning" || r.scan() != nil && !rs.Live) {
		return ""
	}
	return r.shownPath()
}

// rsImpactChip is the page's impactChip: a filled .impact-chip pill.
func rsImpactChip(impact string) ui.Widget {
	switch impact {
	case "high":
		return &vmPillW{text: "High impact", bg: ui.Hex("#fff1d8"), fg: ui.Hex("#8a5612"), weight: ui.WeightBold}
	case "domain":
		return &vmPillW{text: "Affects the whole domain", bg: ui.Hex("#fceceb"), fg: ui.Hex("#a1403d"), weight: ui.WeightBold}
	}
	return nil
}

// rsFacts is .restore-facts: four facts side by side in one box, two to a
// row in a narrow window.
func rsFacts(facts [][2]string) ui.Widget {
	var kids []ui.Widget
	for _, f := range facts {
		v := bodyText(f[1], 13, ui.WeightSemibold, "#1b2942")
		v.Wrap = true
		kids = append(kids, mgFactBox(f[0], v))
	}
	return factsBox(kids...)
}

// factsBox is .restore-facts around its mgFactBox facts.
func factsBox(kids ...ui.Widget) *ui.Box {
	g := newDxGrid(0, 17.5, 7)
	g.Cols = func(viewW float64) int {
		if viewW <= 900 {
			return 2
		}
		// auto-fit: a column for each fact, 130 px or wider.
		if fit := int((viewW - 78 + 11.2) / 141.2); len(kids) > fit {
			return fit
		}
		return len(kids)
	}
	g.Children = kids
	b := ui.VBox(0, g)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#fbfcfe"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Radius: 9, Padding: ui.Insets{Top: 1 + 12*sp, Right: 1 + 14*sp, Bottom: 1 + 12*sp, Left: 1 + 14*sp}}
	}
	return b
}

// buildSummary is renderRestoreSummary, buildRestoreBundle and
// buildRestoreComponents.
func (r *Restore) buildSummary(sc *RsScan) {
	rs := r.rs()
	target := sc.CurrentComputer
	if target == "" && rs != nil {
		target = rs.Target
	}
	if target == "" {
		target = "This server"
	}
	integrity := "Not verified"
	if sc.ManifestVerified {
		integrity = "Verified"
	}
	kids := []ui.Widget{rsFacts([][2]string{{"Source server", firstNonEmpty(sc.SourceComputer, "Unknown")}, {"Collected", firstNonEmpty(sc.CollectedAt, "Unknown")}, {"Restoring onto", target}, {"Package integrity", integrity}})}
	if !sc.SameComputer {
		kids = append(kids, rsDangerLead("Different server.", "This package came from "+firstNonEmpty(sc.SourceComputer, "another server")+"; you are restoring onto "+firstNonEmpty(sc.CurrentComputer, "this server")+". Check that every item applies to that server."))
	}
	if sc.ManifestMessage != "" {
		if sc.ManifestVerified {
			kids = append(kids, rsNote(sc.ManifestMessage))
		} else {
			kids = append(kids, warnAlert(sc.ManifestMessage))
		}
	}
	if !sc.IsAdministrator {
		if rs != nil && (rs.Live || rs.Remote) && rs.Target != "" {
			again := "Scan again with an administrator account of " + rs.Target + "."
			if rs.Live {
				again = "Read and copy again with an administrator of the new server."
			}
			kids = append(kids, dangerAlert("The account used for "+rs.Target+" is not an administrator there. "+again))
		} else {
			kids = append(kids, dangerAlert("Run the application as administrator to restore. You can review the package, but restoring configuration needs administrator rights."))
		}
	}
	if sc.Bundle.Present {
		kids = append(kids, r.buildBundle(sc))
	}
	r.components.Children = nil
	r.compChecks, r.compLinks = map[string]*ui.Checkbox{}, map[string]*ui.LinkButton{}
	if len(sc.Components) == 0 {
		r.components.Children = append(r.components.Children, formHelp("This package has no configuration exports that can be restored. Run a collection with the matching exports selected first."))
	}
	for _, c := range sc.Components {
		r.components.Children = append(r.components.Children, r.componentCard(c))
	}
	kids = append(kids, r.components)
	r.summary.Children = kids
}

// rsNote is the page's .restore-alert.ok box.
func rsNote(text string) ui.Widget {
	nb := &NoteBox{Fill: ui.Hex("#effaf3"), Line: ui.Hex("#a9ddbf"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{bodyText(text, 12, ui.WeightNormal, "#1d6b43")}
	return nb
}

// rsDangerLead is dangerAlert with its first words in bold.
func rsDangerLead(lead, text string) ui.Widget {
	nb := dangerAlert("").(*NoteBox)
	nb.Children = []ui.Widget{mvRich(lead, "#8c2626", text, "#8c2626", nil)}
	return nb
}

// buildBundle is buildRestoreBundle: the migration bundle's state, the
// unlock row, the Changes for the new server, the passwords and notes.
func (r *Restore) buildBundle(sc *RsScan) ui.Widget {
	r.mapSels, r.unlockB, r.unlockF = nil, nil, nil
	b := sc.Bundle
	ok := b.Passphrase == "ok"
	stateText := strings.TrimSpace(map[bool]string{true: "Made " + b.CreatedAt + ". ", false: ""}[b.CreatedAt != ""] + b.Message)
	ink, weight := "#52647c", ui.WeightNormal
	if ok {
		ink, weight = "#1d6b43", ui.WeightSemibold
	} else if b.Passphrase == "wrong" || b.Passphrase == "damaged" {
		ink, weight = "#8c2626", ui.WeightSemibold
	}
	st := bodyText(stateText, 12, weight, ink)
	st.Wrap = true
	head := ui.HBox(8.4, bodyText("Migration bundle", 13, ui.WeightBold, "#1b2942"), grow(st))
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head}
	if !ok {
		pass := formInput("", 280)
		pass.Password = true
		unlock := func() {
			p := pass.Value
			if p == "" {
				return
			}
			pass.SetValue("")
			r.rescan(p)
		}
		pass.OnEnter = unlock
		ub := ui.SecondaryButton("Unlock", "", unlock)
		ub.Disabled, pass.Disabled = r.locked(), r.locked()
		r.unlockB, r.unlockF = ub, pass
		row := ui.HBox(8, rlField("Bundle passphrase", pass), ub)
		row.Align = ui.AlignEnd
		kids = append(kids, ui.HBox(0, row, ui.Spacer()))
	}
	if len(sc.Mappings) > 0 {
		var rows [][]any
		for _, m := range sc.Mappings {
			m := m
			kind := "path"
			if m.Kind == "ip" {
				kind = "ip"
			}
			var opts []ui.Option
			for _, o := range m.Options {
				t := o
				if o == "*" {
					t = "All addresses (*)"
				}
				opts = append(opts, ui.Option{Value: o, Text: t})
			}
			sel := pageSelect(opts, m.To)
			sel.Disabled = r.locked()
			r.mapSels = append(r.mapSels, sel)
			sel.OnChange = func(v string) { r.changes[kind][m.From] = v; r.rescan("") }
			why := "Suggested: " + m.Why
			if m.To != m.Suggested {
				sg := m.Suggested
				if sg == "*" {
					sg = "All addresses"
				}
				why = "Set by you. Suggested: " + sg + "."
			}
			from := bodyText(m.From, 12, ui.WeightNormal, "#1b2333")
			from.Mono, from.Wrap = true, true
			used := bodyText(strings.Join(m.UsedBy, ", "), 12, ui.WeightNormal, "#1b2333")
			used.Wrap = true
			w := bodyText(why, 12, ui.WeightNormal, "#596b80")
			w.Wrap = true
			rows = append(rows, []any{from, sel, used, w})
		}
		t := vmTable([]string{"Old server", "New server", "Used by", "Why this choice"}, rows).tall()
		t.Cols.Key = "restoreMap"
		kids = append(kids, ui.VBox(3, bodyText("Changes for the new server", 12.5, ui.WeightBold, "#23334b"),
			formHelpWrap("Addresses and drives the old server used that the new server does not have. Each is filled in with the closest match on the new server; change any of them and the package is checked again."), mvTopPx(3, t)))
	}
	kids = append(kids, r.passBox)
	if len(sc.NotMovable) > 0 {
		in := ui.VBox(1.4, bodyText("Not moved by a package:", 12, ui.WeightBold, "#1f4f86"))
		for _, n := range sc.NotMovable {
			in.Children = append(in.Children, rsBullet(n.Role+": "+n.Guidance))
		}
		nb := rsInfo("").(*NoteBox)
		nb.Children = []ui.Widget{in}
		kids = append(kids, nb)
	}
	if w := b.Warnings; len(w) > 0 {
		t := plural(len(w), "note") + " from when the bundle was made"
		if len(w) == 1 {
			t = "1 note from when the bundle was made"
		}
		kids = append(kids, rsIn(ui.HBox(0, foldText(t, 12, true, "#1f5fbf", func() { r.openList(t, w) }), ui.Spacer())))
	}
	box := ui.VBox(7, kids...)
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#f7fbff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#b9d3f2"), ui.TwinFill), Radius: 10, Padding: ui.Insets{Top: 1 + 11*sp, Right: 1 + 12*sp, Bottom: 1 + 11*sp, Left: 1 + 12*sp}}
	}
	return box
}

// rsIn indents w as far as a component's title.
func rsIn(w ui.Widget) ui.Widget {
	b := ui.VBox(0, w)
	b.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Padding: ui.Insets{Left: 25 * x.Sp()}} }
	return b
}

// rsBullet is one line of .restore-warnings, in from its dot.
func rsBullet(text string) ui.Widget {
	t := bodyText(text, 12, ui.WeightNormal, "#74551f")
	t.Wrap = true
	row := ui.HBox(5, bodyText("•", 12, ui.WeightNormal, "#74551f"), grow(t))
	b := ui.VBox(0, row)
	b.Style.Padding = ui.Insets{Left: 8}
	return b
}

// rsInfo is the page's .restore-alert.info box.
func rsInfo(text string) ui.Widget {
	nb := &NoteBox{Fill: ui.Hex("#f1f7ff"), Line: ui.Hex("#b9d3f2"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{bodyText(text, 12, ui.WeightNormal, "#1f4f86")}
	return nb
}

// openList shows lines in a right-side drawer (rule 330).
func (r *Restore) openList(title string, lines []string) {
	if r.ctx == nil {
		return
	}
	body := ui.VBox(6)
	for _, l := range lines {
		t := ui.Text("•  "+l, 12.5, ui.WeightNormal, ui.ToneText)
		t.Wrap = true
		body.Children = append(body.Children, t)
	}
	dr := ui.NewDrawer(title, body)
	dr.Kind = ui.DrawerFold
	dr.Open(r.ctx)
}

// componentCard is one .restore-component: its tick, title, impact,
// description, why it is off, warnings and its items in a drawer.
func (r *Restore) componentCard(c RsComponent) ui.Widget {
	ink := "#1b2942"
	if !c.Available {
		ink = "#5d6b7d"
	}
	box := ui.NewCheckbox(c.Title, false, func(on bool) { r.setComponent(c, on); r.syncChecks(); r.relayout() })
	box.FontSize, box.FzMin, box.Weight, box.Wrap = 13, 10.5, ui.WeightBold, true
	box.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ui.Hex(ink), ui.TwinText) }
	box.Disabled = !c.Available || rsOneByOne(c)
	r.compChecks[c.ID] = box
	head := ui.HBox(6.3, grow(box))
	if chip := rsImpactChip(c.Impact); chip != nil {
		head.Children = append(head.Children, chip)
	}
	kids := []ui.Widget{head}
	if c.Description != "" {
		d := bodyText(c.Description, 12, ui.WeightNormal, "#52647c")
		d.Wrap = true
		kids = append(kids, rsIn(d))
	}
	if !c.Available && c.BlockedReason != "" {
		b := bodyText(c.BlockedReason, 12, ui.WeightSemibold, "#8c2626")
		b.Wrap = true
		kids = append(kids, rsIn(b))
	}
	if len(c.Warnings) > 0 {
		ws := ui.VBox(1.4)
		for _, w := range c.Warnings {
			ws.Children = append(ws.Children, rsBullet(w))
		}
		kids = append(kids, rsIn(ws))
	}
	if len(c.Items) > 1 || (rsOneByOne(c) && len(c.Items) > 0) {
		link := foldText("", 12, true, "#1f5fbf", func() { r.openComponentItems(c) })
		r.compLinks[c.ID] = link
		kids = append(kids, rsIn(ui.HBox(0, link, ui.Spacer())))
	}
	card := ui.VBox(5.6, kids...)
	id := c.ID
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		sp, fill, line := x.Sp(), "#ffffff", "#dbe3ed"
		switch {
		case !c.Available:
			fill = "#f8fafc"
		case len(r.sel[id]) > 0:
			fill, line = "#f7faff", "#a6c3f1"
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex(fill), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex(line), ui.TwinFill), Radius: 10, Padding: ui.Insets{Top: 1 + 11*sp, Right: 1 + 12*sp, Bottom: 1 + 11*sp, Left: 1 + 12*sp}}
	}
	return card
}

// openComponentItems is the component's Items fold as a right-side
// drawer: one tick per item, with its detail and why it is off.
func (r *Restore) openComponentItems(c RsComponent) {
	if r.ctx == nil {
		return
	}
	body := ui.VBox(8)
	locked := r.locked()
	for _, it := range c.Items {
		it := it
		cb := &ui.Checkbox{Text: it.Title, Wrap: true, Checked: r.sel[c.ID][it.ID]}
		cb.Disabled = !c.Available || !it.Available || locked
		cb.OnChange = func(on bool) { r.setItem(c.ID, it.ID, on); r.syncChecks(); r.relayout() }
		kids := []ui.Widget{cb}
		if it.Detail != "" {
			kids = append(kids, rsIndent(formHelp(it.Detail)))
		}
		if !it.Available && it.BlockedReason != "" {
			kids = append(kids, rsIndent(ui.Text(it.BlockedReason, 12, ui.WeightNormal, ui.ToneBad)))
		}
		body.Children = append(body.Children, ui.VBox(2, kids...))
	}
	dr := ui.NewDrawer(c.Title, body)
	dr.Kind = ui.DrawerFold
	dr.Open(r.ctx)
}

func rsIndent(l *ui.Label) ui.Widget {
	l.Wrap = true
	b := ui.VBox(0, l)
	b.Style.Padding = ui.Insets{Left: 25}
	return b
}

// syncChecks is syncRestoreChecks and updateRestoreButtons.
func (r *Restore) syncChecks() {
	sc, locked := r.scan(), r.locked()
	if sc != nil {
		for _, c := range sc.Components {
			box := r.compChecks[c.ID]
			if box == nil {
				continue
			}
			on, avail := 0, 0
			for _, it := range rsItemsOf(c) {
				if it.Available {
					avail++
					if r.sel[c.ID][it.ID] {
						on++
					}
				}
			}
			box.Checked = on > 0
			box.Disabled = !c.Available || locked || rsOneByOne(c)
			if l := r.compLinks[c.ID]; l != nil {
				l.Text = fmt.Sprintf("%d of %d items selected", on, len(rsItemsOf(c)))
			}
		}
	}
	pl := r.plan()
	r.renderPasswords(sc, pl)
	r.syncCats()
	r.syncButtons()
}

// footText is restoreFootText, what the footer says about the picks: the live
// move counts its own, and a package without a check of its own says which step
// is missing (rule 576).
func (r *Restore) footText() string {
	if sc := r.scan(); sc != nil && r.rs().Live == r.live {
		pl, count := r.plan(), 0
		for _, e := range pl {
			count += len(e.Items)
		}
		if count > 0 {
			return plural(count, "item") + " in " + plural(len(pl), "component") + " selected."
		}
		return "No items selected."
	}
	if r.live {
		if n := r.liveUI.total(); n > 0 {
			return plural(n, "item") + " picked."
		}
		return "No items selected."
	}
	ticked := false
	for _, k := range rsCatIDs {
		ticked = ticked || r.cats[k].box.Checked
	}
	switch {
	case !ticked:
		return "No items selected."
	case r.unchecked() != "" || r.scan() != nil:
		return "Check the package again to use what you ticked."
	}
	return "Choose a package to use what you ticked."
}

// syncCats is syncRestoreCats for a package; restore_live.go has the live
// move's.
func (r *Restore) syncCats() {
	defer func() { r.selSummary.Text = r.footText() }()
	r.whatHead.Text = "What to restore"
	if r.live {
		r.whatHead.Text = "What to move"
		r.liveUI.syncCats()
		return
	}
	sc, locked := r.scan(), r.locked()
	type tally struct{ avail, on int }
	t := map[string]*tally{}
	for _, k := range rsCatIDs {
		t[k] = &tally{}
	}
	if sc != nil {
		for _, c := range sc.Components {
			for _, it := range rsItemsOf(c) {
				if !c.Available || !it.Available {
					continue
				}
				x := t[rsCatOf(c, it)]
				if x == nil {
					continue // scheduled tasks: in no category
				}
				x.avail++
				if r.sel[c.ID][it.ID] {
					x.on++
				}
			}
		}
	}
	for _, k := range rsCatIDs {
		c, x := r.cats[k], t[k]
		c.items.Hidden = true
		for _, w := range c.limRow {
			w.Base().Hidden = true
		}
		switch {
		case sc != nil && x.avail > 0:
			c.box.Checked, c.box.Disabled = x.on > 0, locked
			c.count.Text = fmt.Sprintf("%d of %d chosen", x.on, x.avail)
		case sc != nil:
			c.box.Checked, c.box.Disabled = false, true
			c.count.Text = "None in this package"
		default:
			c.box.Checked, c.box.Disabled = r.want[k], locked
			c.count.Text = ""
		}
		c.count.Hidden = c.count.Text == ""
	}
	r.catsAll.Disabled, r.catsNone.Disabled = locked, locked
}

// renderPasswords is renderRestorePasswords: one field per account the
// picked items need, rebuilt only when that list changes.
func (r *Restore) renderPasswords(sc *RsScan, pl []RsPlanEntry) {
	type need struct {
		key, label string
		optional   bool
	}
	var needs []*need
	seen := map[string]*need{}
	if sc != nil {
		for _, e := range pl {
			picked := map[string]bool{}
			for _, id := range e.Items {
				picked[id] = true
			}
			for _, it := range e.C.Items {
				if it.NeedsSecret == "" || !picked[it.ID] {
					continue
				}
				if n := seen[it.NeedsSecret]; n != nil {
					if !it.SecretOptional {
						n.optional = false
					}
					continue
				}
				n := &need{key: it.NeedsSecret, label: firstNonEmpty(it.SecretLabel, it.NeedsSecret), optional: it.SecretOptional}
				seen[it.NeedsSecret] = n
				needs = append(needs, n)
			}
		}
	}
	var keys []string
	for _, n := range needs {
		keys = append(keys, fmt.Sprintf("%s|%s|%v", n.key, n.label, n.optional))
	}
	key := strings.Join(keys, ";")
	if key == r.pwKey {
		return
	}
	r.pwKey = key
	r.passBox.Children = nil
	r.passFields = map[string]*ui.TextField{}
	if len(needs) == 0 {
		return
	}
	r.passBox.Children = append(r.passBox.Children, sqHeading("Passwords for the selected items"))
	for _, n := range needs {
		n := n
		f := formInput("", 260)
		f.Password = true
		f.SetValue(r.passwords[n.key])
		f.OnChange = func(v string) { r.passwords[n.key] = v }
		r.passFields[n.key] = f
		why := "Needed: Windows asks for it to run the task as that account."
		if n.optional {
			why = "Optional: leave it empty and the account is created turned off with a random password."
		}
		row := ui.HBox(10, formField(n.label, f), grow(formHelpWrap(why)))
		row.Align = ui.AlignEnd
		r.passBox.Children = append(r.passBox.Children, row)
	}
}

// reviewWhy is the Review restore button's title: why it is off.
func (r *Restore) reviewWhy() string {
	rs, sc := r.rs(), r.scan()
	switch {
	case r.unchecked() != "":
		return "Check the package first."
	case sc == nil:
		return "Choose an inventory package first."
	case !sc.IsAdministrator:
		return "Run the application as administrator to restore."
	case r.state != nil && r.state.Running:
		return "Wait for the collection to finish first."
	case r.state != nil && r.state.Migrate.Running:
		return "Wait for the file migration step to finish first."
	case r.state != nil && r.state.VMware.PlanCopy != nil && r.state.VMware.PlanCopy != false:
		return "A migration plan is copying. Wait for it to finish first."
	case r.state != nil && r.state.VMware.Running:
		return "Another step is running: " + vmBusyName(r.state.VMware.Action) + ". Wait for it to finish first."
	case r.state != nil && r.state.Convert.Running:
		return "Wait for the disk conversion to finish first."
	case r.targetMoved() && r.live:
		return "Copy again for the server you chose."
	case r.targetMoved():
		return "Check the package again for the server you chose."
	case r.scanOther(), len(r.plan()) == 0, rsRunning(rs), r.busy, rs != nil && rs.Status == "scanning":
		return " "
	}
	return ""
}

// syncButtons is updateRestoreButtons.
func (r *Restore) syncButtons() {
	rs := r.rs()
	if rs == nil {
		rs = &RsRestore{}
	}
	progressView := !r.progress.Hidden
	locked := r.locked()
	running := rsRunning(rs)
	r.reviewB.Hidden = progressView
	why := r.reviewWhy()
	r.reviewB.Disabled = why != ""
	r.reviewB.Tooltip = strings.TrimSpace(why)
	r.useLatest.Disabled = locked || rs.Packages.LastCollection == ""
	r.useLoaded.Disabled = locked || rs.Packages.LoadedReport == ""
	r.browseB.Disabled = locked
	r.useLatest.Tooltip = firstNonEmpty(rs.Packages.LastCollection, "No collection has finished yet.")
	r.useLoaded.Tooltip = firstNonEmpty(rs.Packages.LoadedReport, "Load a report in the Report Viewer first.")
	r.cancelB.Hidden = !running
	r.cancelB.Disabled = rs.CancelRequested || r.busy
	r.cancelB.Text = "Stop after current item"
	if rs.CancelRequested {
		r.cancelB.Text = "Stopping after current item…"
	}
	r.rollbackB.Hidden = !(rs.RollbackPath != "" && !running && progressView)
	r.openJobsB.Hidden = !(r.OpenJobs != nil && progressView && (running || rsFinished(rs)))
	r.againB.Hidden = !(progressView && rsFinished(rs))
	r.remServer.Disabled, r.remUser.Disabled, r.remPass.Disabled = locked, locked, locked
	for _, f := range r.passFields {
		f.Disabled = locked
	}
	for _, sel := range r.mapSels {
		sel.Disabled = locked
	}
	if r.unlockB != nil {
		r.unlockB.Disabled, r.unlockF.Disabled = locked, locked
	}
}

func (r *Restore) remote() bool { return r.tRem.On }

// changesBody is restoreChangesBody.
func (r *Restore) changesBody() map[string]any {
	return map[string]any{"ip": r.changes["ip"], "path": r.changes["path"]}
}

// scanPackage is scanRestorePackage.
func (r *Restore) scanPackage(path string) {
	if path == "" || r.locked() {
		return
	}
	remote := r.remote()
	srv := strings.TrimSpace(r.remServer.Value)
	if remote && srv == "" {
		r.say("Type the destination Windows server name or address.", true)
		r.relayout()
		return
	}
	r.localPath = path
	r.chooser = true
	msg := "Reading the package…"
	if remote {
		msg = "Copying the package to " + srv + " and checking what can be restored there…"
	}
	r.pathL.Text = path
	changes := map[string]any{"ip": map[string]string{}, "path": map[string]string{}}
	if path == r.packageKey {
		changes = r.changesBody()
	} else {
		r.changes = map[string]map[string]string{"ip": {}, "path": {}}
	}
	body := map[string]any{"packagePath": path, "changes": changes}
	if remote {
		body["targetServer"], body["targetUser"], body["targetPassword"] = srv, strings.TrimSpace(r.remUser.Value), r.remPass.Value
		r.remPass.SetValue("")
	}
	r.request("/api/restore/scan", body, msg)
}

// rescan is rescanRestorePackage: the same package with a passphrase or
// changed mappings.
func (r *Restore) rescan(passphrase string) {
	rs, sc := r.rs(), r.scan()
	path := ""
	if rs != nil {
		path = rs.PackagePath
	}
	if path == "" && sc != nil {
		path = sc.PackagePath
	}
	if path == "" || r.locked() {
		return
	}
	remote := rs != nil && !rs.Live && r.remote()
	use := path
	if rs != nil && !rs.Live {
		use = firstNonEmpty(r.localPath, rs.SourcePath, path)
	}
	body := map[string]any{"packagePath": use, "passphrase": passphrase, "changes": r.changesBody()}
	if rs != nil && rs.Live {
		body["live"] = true
	}
	if remote {
		srv := strings.TrimSpace(r.remServer.Value)
		if srv == "" && rs != nil {
			srv = rs.Target
		}
		if srv == "" {
			r.say("Type the destination Windows server name or address.", true)
			r.relayout()
			return
		}
		body["targetServer"], body["targetUser"], body["targetPassword"] = srv, strings.TrimSpace(r.remUser.Value), r.remPass.Value
		r.remPass.SetValue("")
	}
	msg := "Checking the package with these changes…"
	if passphrase != "" {
		msg = "Checking the passphrase…"
	}
	r.request("/api/restore/scan", body, msg)
}

// request posts one scan or browse at a time; its refusal shows in the
// status line.
func (r *Restore) request(path string, body any, msg string) {
	if r.busy {
		return
	}
	r.busy = true
	r.say(msg, false)
	r.syncButtons()
	r.relayout()
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		err := api.Post(ctx, path, body, nil)
		r.onUI(func() {
			r.busy = false
			if err != nil {
				r.say(err.Error(), true)
			} else {
				r.say("", false)
			}
			r.render()
			r.relayout()
		})
		r.load()
	}()
}

// postPlain posts and shows a refusal in the notice.
func (r *Restore) postPlain(path string, body any) { r.postSay(path, body, "") }

// postSay is postPlain with a short notice, done, once it worked.
func (r *Restore) postSay(path string, body any, done string) {
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		err := api.Post(ctx, path, body, nil)
		r.onUI(func() {
			r.notice.Text, r.notice.Hidden = "", true
			if err != nil {
				r.notice.Text, r.notice.Hidden = err.Error(), false
			} else if done != "" && r.ctx != nil {
				r.ctx.UI.Notice(done, false)
			}
			r.relayout()
		})
		r.load()
	}()
}

// browse is browseRestorePackage: Windows' folder picker, then a scan.
func (r *Restore) browse() {
	if r.locked() {
		return
	}
	r.busy = true
	r.syncButtons()
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Minute)
		defer c()
		var out struct {
			Selected bool   `json:"selected"`
			Path     string `json:"path"`
		}
		err := api.Post(ctx, "/api/restore/browse", map[string]any{}, &out)
		r.onUI(func() {
			r.busy = false
			if err != nil {
				r.say(err.Error(), true)
			} else if out.Selected && out.Path != "" {
				r.scanPackage(out.Path)
			}
			r.syncButtons()
			r.relayout()
		})
	}()
}

// doCancel is Stop after current item.
func (r *Restore) doCancel() {
	r.cancelB.Disabled = true
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		err := api.Post(ctx, "/api/restore/cancel", map[string]any{}, nil)
		r.onUI(func() {
			if err != nil {
				r.cancelB.Disabled = false
				r.notice.Text, r.notice.Hidden = err.Error(), false
			} else if rs := r.rs(); rs != nil {
				rs.CancelRequested = true
			}
			r.syncButtons()
			r.relayout()
		})
	}()
}

// openReview is openRestoreDialog as a right-side drawer: what changes, in
// order, the warnings and the confirmation (Help > Settings, rule 55). The
// review always opens.
func (r *Restore) openReview() {
	sc, pl := r.scan(), r.plan()
	if sc == nil || len(pl) == 0 || r.reviewB.Disabled || r.ctx == nil {
		return
	}
	rs := r.rs()
	kids := []ui.Widget{dangerAlert("Server configuration restore: applies changes to the destination server. Saves each item's current state to a local rollback folder before changing it, runs in fixed order, and stops immediately on the first failure.")}
	if !sc.SameComputer {
		kids = append(kids, dangerAlert("This package came from "+firstNonEmpty(sc.SourceComputer, "another server")+"; you are restoring onto "+firstNonEmpty(sc.CurrentComputer, "this server")+"."))
	}
	kids = append(kids, ui.Text("These items will be restored onto the destination server, in this order:", 12.5, ui.WeightSemibold, ui.ToneText))
	seen := map[string]bool{}
	var warns []string
	for _, e := range pl {
		t := e.C.Title
		if len(e.C.Items) > 1 {
			picked := map[string]bool{}
			for _, id := range e.Items {
				picked[id] = true
			}
			var names []string
			for _, it := range e.C.Items {
				if picked[it.ID] {
					names = append(names, it.Title)
				}
			}
			t += ": " + strings.Join(names, ", ")
		}
		l := ui.Text("•  "+t, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		row := ui.HBox(8, grow(l))
		row.Align = ui.AlignStart
		if chip := rsImpactChip(e.C.Impact); chip != nil {
			row.Children = append(row.Children, chip)
		}
		kids = append(kids, row)
		for _, w := range e.C.Warnings {
			if !seen[w] {
				seen[w] = true
				warns = append(warns, w)
			}
		}
	}
	var moved []string
	for _, m := range sc.Mappings {
		if m.From != m.To {
			to := m.To
			if to == "*" {
				to = "all addresses"
			}
			moved = append(moved, m.From+" → "+to)
		}
	}
	if len(moved) > 0 {
		l := ui.Text("•  Changes for the new server: "+strings.Join(moved, ", "), 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		kids = append(kids, l)
	}
	if len(warns) > 0 {
		kids = append(kids, ui.Text("Read these warnings first:", 12.5, ui.WeightSemibold, ui.ToneText))
		for _, w := range warns {
			l := ui.Text("•  "+w, 12.5, ui.WeightNormal, ui.ToneWarn)
			l.Wrap = true
			kids = append(kids, l)
		}
	}
	kids = append(kids, formHelpWrap("Before each item, the current configuration is saved to a rollback folder so you can undo it."))
	target := firstNonEmpty(sc.CurrentComputer, "this server")
	label := "Type this server's name to confirm: " + sc.CurrentComputer
	if rs != nil && rs.Remote && !rs.Live {
		label = "Type that server's name to confirm: " + sc.CurrentComputer
	}
	tick := ui.NewConfirmTick("I understand these items will be changed on "+target+" now", nil)
	typedAs(tick, sc.CurrentComputer, label)
	tick.Hidden = ui.ConfirmStyle == "none" || ui.ConfirmStyle == "prompt"
	r.dialog = tick
	status := ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	status.Wrap, status.Hidden = true, true
	r.dialogStatus = status
	kids = append(kids, tick, status)
	run := ui.PrimaryButton("Restore now", nil)
	run.Kind = ui.BtnDanger
	cancel := ui.SecondaryButton("Cancel", "", nil)
	d := ui.NewDrawer("Review restore", ui.VBox(10, kids...), run, cancel).Confirm(640)
	sync := func() {
		run.Disabled = !r.confirmOk() || r.busy
		r.relayout()
	}
	tick.OnChange = func(bool) { sync() }
	sync()
	cl := d.Open(r.ctx)
	cancel.OnClick = func() {
		if !r.busy {
			cl()
		}
	}
	run.OnClick = func() { r.start(cl, sync) }
}

// confirmOk is restoreConfirmMatches.
func (r *Restore) confirmOk() bool {
	sc := r.scan()
	if sc == nil || sc.CurrentComputer == "" || r.dialog == nil {
		return false
	}
	return cfmOk(r.dialog)
}

// start is startRestore.
func (r *Restore) start(closeFn, sync func()) {
	sc, pl, rs := r.scan(), r.plan(), r.rs()
	if sc == nil || r.scanOther() || len(pl) == 0 || !r.confirmOk() || r.busy || r.locked() {
		return
	}
	path := sc.PackagePath
	if rs != nil && rs.PackagePath != "" {
		path = rs.PackagePath
	}
	var comps []map[string]any
	for _, e := range pl {
		comps = append(comps, map[string]any{"id": e.C.ID, "items": e.Items})
	}
	confirm := sc.CurrentComputer
	if ui.ConfirmStyle == "typed" {
		confirm = strings.TrimSpace(r.dialog.TypedValue())
	}
	pw := map[string]string{}
	keys := make([]string, 0, len(r.passwords))
	for k := range r.passwords {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if r.passFields[k] != nil && r.passwords[k] != "" {
			pw[k] = r.passwords[k]
		}
	}
	// The program refuses a server other than that of the last check.
	target, _ := r.chosenTarget()
	body := map[string]any{"targetServer": target, "packagePath": path, "components": comps, "confirmComputerName": confirm, "changes": r.changesBody(), "passwords": pw}
	r.busy = true
	sync()
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 5*time.Minute)
		defer c()
		err := api.Post(ctx, "/api/restore/start", body, nil)
		r.onUI(func() {
			r.busy = false
			if err != nil {
				r.dialogStatus.Text, r.dialogStatus.Hidden = err.Error(), false
				sync()
				return
			}
			closeFn()
			r.chooser = false
			r.runKey, r.logCount = "", -1
			r.passwords = map[string]string{}
			r.pwKey = "-"
			if rs := r.rs(); rs != nil {
				rs.Status, rs.Items, rs.Logs, rs.Message = "running", nil, nil, "Starting the restore…"
			}
			r.render()
			r.relayout()
		})
		r.load()
	}()
}

// renderProgress is renderRestoreProgress.
func (r *Restore) renderProgress(rs *RsRestore) {
	b, _ := json.Marshal(rs.Items)
	if key := string(b); key != r.runKey {
		r.runKey = key
		r.runItems.Children = nil
		if len(rs.Items) == 0 {
			r.runItems.Children = append(r.runItems.Children, formHelp("Preparing the restore…"))
		}
		for _, it := range rs.Items {
			cls := it.Status
			switch cls {
			case "snapshot":
				cls = "restoring"
			case "skipped":
				cls = "canceled"
			}
			label := firstNonEmpty(rsStatusLabels[it.Status], it.Status)
			title := bodyText(it.Title, 12, ui.WeightSemibold, "#23334b")
			msg := bodyText(it.Message, 12, ui.WeightNormal, "#596b80")
			msg.Wrap = true
			row := ui.HBox(8.4, runChip(label, "run-"+cls), title, grow(msg))
			row.Align = ui.AlignCenter
			r.runItems.Children = append(r.runItems.Children, row)
		}
	}
	titles := map[string]string{"running": "Restoring configuration", "succeeded": "Restore complete", "failed": "Restore finished with failures", "canceled": "Restore stopped"}
	r.runTitle.Text = firstNonEmpty(titles[rs.Status], "Restore")
	r.runMsg.Text, r.runMsg.Hidden = rs.Message, rs.Message == ""
	r.runDot.State = runDot(rs.Status)
	r.elapsed.Text = "00:00:00"
	if rs.StartedAtUnixMs > 0 {
		end := rs.EndedAtUnixMs
		if end == 0 {
			end = r.Now().UnixNano() / 1e6
		}
		r.elapsed.Text = rsClock(end - rs.StartedAtUnixMs)
	}
	if len(rs.Logs) != r.logCount {
		r.logCount = len(rs.Logs)
		var lines []string
		for _, l := range rs.Logs {
			lines = append(lines, l.Text)
		}
		if len(lines) == 0 {
			lines = []string{"No restore messages yet."}
		}
		r.runLog.set(lines)
	}
}

// rsClock is formatElapsed's 00:00:00.
func rsClock(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	s := ms / 1000
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

func (r *Restore) openAbout() {
	if r.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Restore and move roles", aboutBox("restore",
		formHelpWrap("Restore configuration exports from an inventory package onto this server or another Windows server, or move a server's roles live from an old server to a new one. Nothing changes until you review and confirm.")))
	dr.Kind = ui.DrawerFold
	dr.Open(r.ctx)
}

// AboutScreen is the app menu's About this screen.
func (r *Restore) AboutScreen() bool { r.openAbout(); return true }

func (r *Restore) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (r *Restore) Layout(x *ui.Ctx, rc ui.Rect) {
	r.ctx = x
	r.Bounds = rc
	r.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (r *Restore) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &r.Node) }

func (r *Restore) Event(*ui.Ctx, *ui.Event) bool { return false }
