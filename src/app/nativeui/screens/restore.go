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
	items  *ui.LinkButton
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
	pwKey      string
	runKey     string
	localPath  string
	localErr   bool
	dialog     *ui.ConfirmTick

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
	remServer    *ui.TextField
	remUser      *ui.TextField
	remPass      *ui.TextField
	whatHead     *ui.Label
	catsAll      *ui.Button
	catsNone     *ui.Button
	cats         map[string]*rsCat
	whatBox      *ui.Box
	status       *ui.Label
	summary      *ui.Box
	components   *ui.Box
	passBox      *ui.Box
	passFields   map[string]*ui.TextField
	chooserBox   *ui.Box
	progress     *ui.Box
	runTitle     *ui.Label
	runChip      *ui.Chip
	runMsg       *ui.Label
	elapsed      *ui.Label
	restart      ui.Widget
	runItems     *ui.Box
	runLog       *ui.TextArea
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
	sc := ui.NewScroll(body)
	sc.Grow = 1

	r.selSummary = ui.Text("No items selected.", 12.5, ui.WeightNormal, ui.ToneText)
	r.hint = ui.Text("The current configuration is saved to a rollback folder before each item.", 12, ui.WeightNormal, ui.ToneMuted)
	r.selSummary.Shrink, r.hint.Shrink = true, true
	r.hint.Wrap = true
	r.cancelB = ui.SecondaryButton("Stop after current item", "", r.doCancel)
	r.cancelB.Kind = ui.BtnDanger
	r.rollbackB = ui.SecondaryButton("Open rollback folder", "", func() { r.postPlain("/api/open", map[string]any{"kind": "restorerollback"}) })
	r.openJobsB = ui.SecondaryButton("Open in Jobs", "", func() {
		if r.OpenJobs != nil {
			r.OpenJobs("task:restore")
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

// scanOther is restoreScanOther: a check from the other source.
func (r *Restore) scanOther() bool {
	rs := r.rs()
	return r.scan() != nil && rs.Live != r.live
}

// locked is restoreLocked.
func (r *Restore) locked() bool {
	rs := r.rs()
	if r.busy || rsRunning(rs) || (rs != nil && rs.Status == "scanning") {
		return true
	}
	return r.state != nil && (r.state.Running || r.state.Migrate.Running)
}

func (r *Restore) build() {
	r.fromPkg = &radioOpt{Text: "A package folder", On: true}
	r.fromLive = &radioOpt{Text: "Another server, live (move it to a new server)"}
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
	r.pathL = formHelp("No package selected. Choose the inventory package folder that holds the configuration exports.")
	r.pathL.Wrap = true
	r.tHere = &radioOpt{Text: "Restore onto this computer", On: true}
	r.tRem = &radioOpt{Text: "Restore onto another Windows server over the network"}
	r.tHere.OnPick = func() { r.tHere.On, r.tRem.On = true, false; r.remBox.Hidden = true; r.relayout() }
	r.tRem.OnPick = func() { r.tHere.On, r.tRem.On = false, true; r.remBox.Hidden = false; r.relayout() }
	dest := ui.HBox(16, r.tHere, r.tRem)
	dest.Align, dest.Wrap = ui.AlignCenter, true
	r.remServer = formInput("web02.example.com", 0)
	r.remUser = formInput(`DOMAIN\admin`, 0)
	r.remPass = formInput("", 0)
	r.remPass.Password = true
	r.remBox = ui.VBox(8,
		newEqualCols(2, 12).box(formField("Destination Windows server", r.remServer), formField("User (blank keeps current sign-in)", r.remUser)),
		newEqualCols(2, 12).box(formField("Password", r.remPass), ui.Spacer()))
	r.remBox.Hidden = true
	pkgBtns := ui.HBox(8, r.useLatest, r.useLoaded, r.browseB)
	pkgBtns.Wrap = true
	r.pkgBox = ui.VBox(8, cvFieldLabel("Inventory package"), pkgBtns, r.pathL, dest, r.remBox)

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
	r.whatBox.StyleFn = func(x *ui.Ctx) ui.Style {
		sp := x.Sp()
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(ui.Hex("#e4e8ef"), ui.TwinFill), Radius: 10, Padding: ui.Insets{Top: 1 + 10*sp, Right: 1 + 12*sp, Bottom: 1 + 10*sp, Left: 1 + 12*sp}}
	}

	r.liveUI = newRsLive(r)
	r.status = formHelp("")
	r.status.Wrap, r.status.Hidden = true, true
	r.summary = ui.VBox(10)
	r.summary.Hidden = true
	r.components = ui.VBox(10)
	r.passBox = ui.VBox(8)
	r.chooserBox = ui.VBox(7, from, r.pkgBox, r.liveUI.box, r.whatBox, r.liveUI.after, r.status, r.summary)

	// The progress view.
	r.runTitle = ui.Text("Restoring configuration", 14, ui.WeightBold, ui.ToneText)
	r.runChip = ui.NewChip("Running", ui.ChipActive)
	r.runMsg = formHelp("")
	r.runMsg.Wrap = true
	r.elapsed = ui.Text("00:00:00", 13, ui.WeightSemibold, ui.ToneMuted)
	runHead := ui.HBox(10, r.runChip, ui.VBox(2, r.runTitle, r.runMsg), ui.Spacer(), r.elapsed)
	runHead.Align = ui.AlignCenter
	runHead.Base().Children[1].Base().Grow = 1
	r.restart = warnAlert("Restart this server to finish. Roles and features were installed that Windows completes at the next restart. Restart when it suits you, then check the restored roles.")
	r.runItems = ui.VBox(4)
	r.runLog = &ui.TextArea{ReadOnly: true, Mono: true, FontSize: 12, Radius: 8, Fill: logFill, Line: logLine, Ink: logInk}
	r.runLog.MinH, r.runLog.Rows = 220, 12
	r.progress = ui.VBox(12, runHead, r.restart, r.runItems, ui.Text("Restore log", 12.5, ui.WeightSemibold, ui.ToneText), r.runLog)
	r.progress.Hidden = true
}

func (r *Restore) newCat(id string) *rsCat {
	c := &rsCat{id: id}
	c.box = &ui.Checkbox{Text: rsCatNames[id], Wrap: true}
	c.box.OnChange = func(on bool) { r.setCat(id, on) }
	c.count = ui.Text("", 12, ui.WeightNormal, ui.ToneMuted)
	c.items = ui.NewLinkButton("Items", func() { r.liveUI.openItems(id) })
	line := ui.HBox(10, c.box, c.count)
	line.Align, line.Wrap, line.RowGap = ui.AlignCenter, true, 4
	if id == "webfiles" {
		c.limit = formInput("10", 70)
		c.limit.SetValue("10")
		c.limit.OnChange = func(string) { r.liveUI.sync() }
		up, gb := ui.Text("Up to", 12, ui.WeightNormal, ui.ToneMuted), ui.Text("GB", 12, ui.WeightNormal, ui.ToneMuted)
		c.limRow = []ui.Widget{up, c.limit, gb}
		line.Children = []ui.Widget{c.box, up, c.limit, gb, c.count}
	}
	line.Children = append(line.Children, c.items)
	c.row = ui.VBox(0, line)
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
	return out
}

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
	switch {
	case rs.Status == "scanning":
		r.say(firstNonEmpty(rs.Message, "Reading the package…"), false)
	case rs.Status == "scanfailed":
		r.say(firstNonEmpty(rs.Message, "The package could not be read."), true)
	case !r.busy && !r.localErr:
		r.say("", false)
	}
	if rs.PackagePath != "" {
		r.pathL.Text = rs.PackagePath
	}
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
				r.applyWants(sc)
			}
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
		r.sel = map[string]map[string]bool{}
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
	r.status.Text, r.status.Hidden = t, t == ""
	r.status.Tone = ui.ToneMuted
	if bad {
		r.status.Tone = ui.ToneBad
	}
	r.localErr = bad && t != ""
}

// impactChip is the page's impactChip.
func rsImpactChip(impact string) ui.Widget {
	switch impact {
	case "high":
		return ui.NewChip("High impact", ui.ChipDanger)
	case "domain":
		return ui.NewChip("Affects the whole domain", ui.ChipWarning)
	}
	return nil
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
	kids := []ui.Widget{kvGrid([][2]string{{"Source server", firstNonEmpty(sc.SourceComputer, "Unknown")}, {"Collected", firstNonEmpty(sc.CollectedAt, "Unknown")}, {"Restoring onto", target}, {"Package integrity", integrity}})}
	if !sc.SameComputer {
		kids = append(kids, dangerAlert("Different server. This package came from "+firstNonEmpty(sc.SourceComputer, "another server")+"; you are restoring onto "+firstNonEmpty(sc.CurrentComputer, "this server")+". Check that every item applies to that server."))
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
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	nb := &NoteBox{Fill: ui.Hex("#f2fbf5"), Line: ui.Hex("#a7d8b8"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{l}
	return nb
}

// buildBundle is buildRestoreBundle: the migration bundle's state, the
// unlock row, the Changes for the new server, the passwords and notes.
func (r *Restore) buildBundle(sc *RsScan) ui.Widget {
	b := sc.Bundle
	ok := b.Passphrase == "ok"
	stateText := strings.TrimSpace(map[bool]string{true: "Made " + b.CreatedAt + ". ", false: ""}[b.CreatedAt != ""] + b.Message)
	tone := ui.ToneMuted
	if ok {
		tone = ui.ToneGood
	} else if b.Passphrase == "wrong" || b.Passphrase == "damaged" {
		tone = ui.ToneBad
	}
	st := ui.Text(stateText, 12.5, ui.WeightNormal, tone)
	st.Wrap = true
	head := ui.HBox(10, bodyText("Migration bundle", 14, ui.WeightBold, "#1b2942"), grow(st))
	head.Align = ui.AlignCenter
	kids := []ui.Widget{head}
	if !ok {
		pass := formInput("", 260)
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
		ub.Disabled = r.locked()
		row := ui.HBox(8, formField("Bundle passphrase", pass), ub)
		row.Align = ui.AlignEnd
		kids = append(kids, ui.HBox(0, row, ui.Spacer()))
	}
	if len(sc.Mappings) > 0 {
		kids = append(kids, sqHeading("Changes for the new server"),
			formHelpWrap("Addresses and drives the old server used that the new server does not have. Each is filled in with the closest match on the new server; change any of them and the package is checked again."))
		hd := func(t string) ui.Widget { return ui.Text(t, 11, ui.WeightSemibold, ui.ToneMuted) }
		cols := func(ws ...ui.Widget) ui.Widget {
			e := newEqualCols(4, 12)
			e.Top = true
			e.Children = ws
			return e
		}
		kids = append(kids, cols(hd("Old server"), hd("New server"), hd("Used by"), hd("Why this choice")))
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
			sel.OnChange = func(v string) { r.changes[kind][m.From] = v; r.rescan("") }
			why := "Suggested: " + m.Why
			if m.To != m.Suggested {
				sg := m.Suggested
				if sg == "*" {
					sg = "All addresses"
				}
				why = "Set by you. Suggested: " + sg + "."
			}
			w := formHelp(why)
			w.Wrap = true
			used := formHelp(strings.Join(m.UsedBy, ", "))
			used.Wrap = true
			kids = append(kids, cols(ui.Text(m.From, 12.5, ui.WeightNormal, ui.ToneText), sel, used, w))
		}
	}
	kids = append(kids, r.passBox)
	if len(sc.NotMovable) > 0 {
		var lines []string
		for _, n := range sc.NotMovable {
			lines = append(lines, "•  "+n.Role+": "+n.Guidance)
		}
		kids = append(kids, rsInfo("Not moved by a package:\n"+strings.Join(lines, "\n")))
	}
	if w := b.Warnings; len(w) > 0 {
		t := plural(len(w), "note") + " from when the bundle was made"
		if len(w) == 1 {
			t = "1 note from when the bundle was made"
		}
		kids = append(kids, ui.HBox(0, ui.NewLinkButton(t, func() { r.openList(t, w) }), ui.Spacer()))
	}
	box := ui.VBox(10, kids...)
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 10, Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	}
	return box
}

// rsInfo is the page's .restore-alert.info box.
func rsInfo(text string) ui.Widget {
	l := ui.Text(text, 12.5, ui.WeightNormal, ui.ToneText)
	l.Wrap = true
	nb := &NoteBox{Fill: ui.Hex("#f5f8ff"), Line: ui.Hex("#b9cdf2"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	nb.Children = []ui.Widget{l}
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
	box := &ui.Checkbox{Text: c.Title}
	box.Disabled = !c.Available || rsOneByOne(c)
	box.OnChange = func(on bool) { r.setComponent(c, on); r.syncChecks(); r.relayout() }
	r.compChecks[c.ID] = box
	head := ui.HBox(10, box)
	head.Align = ui.AlignCenter
	if chip := rsImpactChip(c.Impact); chip != nil {
		head.Children = append(head.Children, chip)
	}
	kids := []ui.Widget{head}
	if c.Description != "" {
		d := formHelp(c.Description)
		d.Wrap = true
		kids = append(kids, d)
	}
	if !c.Available && c.BlockedReason != "" {
		b := ui.Text(c.BlockedReason, 12.5, ui.WeightNormal, ui.ToneBad)
		b.Wrap = true
		kids = append(kids, b)
	}
	for _, w := range c.Warnings {
		l := ui.Text("•  "+w, 12.5, ui.WeightNormal, ui.ToneWarn)
		l.Wrap = true
		kids = append(kids, l)
	}
	if len(c.Items) > 1 || (rsOneByOne(c) && len(c.Items) > 0) {
		link := ui.NewLinkButton("", func() { r.openComponentItems(c) })
		r.compLinks[c.ID] = link
		kids = append(kids, ui.HBox(0, link, ui.Spacer()))
	}
	card := ui.VBox(6, kids...)
	id := c.ID
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		line := x.Theme.Line
		if len(r.sel[id]) > 0 {
			line = x.Theme.Accent
		}
		return ui.Style{BorderW: 1, Border: line, Radius: 10, Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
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
	count := 0
	for _, e := range pl {
		count += len(e.Items)
	}
	if r.scanOther() {
		count = 0
	}
	if count > 0 {
		r.selSummary.Text = plural(count, "item") + " in " + plural(len(pl), "component") + " selected."
	} else {
		r.selSummary.Text = "No items selected."
	}
	r.syncButtons()
}

// syncCats is syncRestoreCats for a package; restore_live.go has the live
// move's.
func (r *Restore) syncCats() {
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
		return "A VMware step is running: " + vmBusyName(r.state.VMware.Action) + ". Wait for it to finish first."
	case r.state != nil && r.state.Convert.Running:
		return "Wait for the disk conversion to finish first."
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
	r.tHere.Disabled, r.tRem.Disabled = locked, locked
	r.remServer.Disabled, r.remUser.Disabled, r.remPass.Disabled = locked, locked, locked
	for _, f := range r.passFields {
		f.Disabled = locked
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
	remote := rs != nil && !rs.Live && (r.remote() || rs.Remote)
	use := path
	if remote && r.localPath != "" {
		use = r.localPath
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
func (r *Restore) postPlain(path string, body any) {
	api := r.api
	go func() {
		ctx, c := context.WithTimeout(context.Background(), time.Minute)
		defer c()
		err := api.Post(ctx, path, body, nil)
		r.onUI(func() {
			r.notice.Text, r.notice.Hidden = "", true
			if err != nil {
				r.notice.Text, r.notice.Hidden = err.Error(), false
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
	if sc == nil || len(pl) == 0 || !r.confirmOk() || r.busy || r.locked() {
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
	body := map[string]any{"packagePath": path, "components": comps, "confirmComputerName": confirm, "changes": r.changesBody(), "passwords": pw}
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
			tone := ui.ChipNeutral
			switch it.Status {
			case "succeeded":
				tone = ui.ChipGood
			case "failed":
				tone = ui.ChipDanger
			case "snapshot", "restoring":
				tone = ui.ChipActive
			case "canceled", "skipped":
				tone = ui.ChipWarning
			}
			label := rsStatusLabels[it.Status]
			if label == "" {
				label = it.Status
			}
			title := ui.Text(it.Title, 12.5, ui.WeightSemibold, ui.ToneText)
			row := ui.HBox(10, ui.NewChip(label, tone), title)
			if it.Message != "" {
				m := formHelp(it.Message)
				m.Wrap = true
				row.Children = append(row.Children, grow(m))
			} else {
				row.Children = append(row.Children, ui.Spacer())
			}
			row.Align = ui.AlignCenter
			r.runItems.Children = append(r.runItems.Children, row)
		}
	}
	titles := map[string]string{"running": "Restoring configuration", "succeeded": "Restore complete", "failed": "Restore finished with failures", "canceled": "Restore stopped"}
	r.runTitle.Text = firstNonEmpty(titles[rs.Status], "Restore")
	r.runMsg.Text, r.runMsg.Hidden = rs.Message, rs.Message == ""
	chip := map[string]struct {
		t    string
		tone ui.ChipTone
	}{"running": {"Running", ui.ChipActive}, "succeeded": {"Done", ui.ChipGood}, "failed": {"Failed", ui.ChipDanger}, "canceled": {"Stopped", ui.ChipWarning}}[rs.Status]
	if chip.t == "" {
		chip.t, chip.tone = "Restore", ui.ChipNeutral
	}
	r.runChip.Text, r.runChip.Colors = chip.t, ui.NewChip("", chip.tone).Colors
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
		r.runLog.SetValue(strings.Join(lines, "\n"))
		r.runLog.CaretToEnd()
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
