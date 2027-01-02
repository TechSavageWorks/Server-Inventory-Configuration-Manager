package screens

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Build > Hyper-V hosts (the page's #tabHvBuild, hb*): plan a standalone
// Hyper-V host, a new failover cluster, a node joining a cluster or a
// cluster around a running host, then preview, apply and verify each step.
// The plan is kept as the page keeps it, a JSON object (map[string]any), so
// every field the page and the server know goes back on Save unchanged; the
// screen only touches the keys it shows. It reads GET /api/state
// (vmware.hvBuild) every 2 s while it shows and posts /api/hvbuild/*.

// JSON helpers for the plan object (the page's obj[key] with vmArr).
func hbObj(m map[string]any, k string) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	if v, ok := m[k].(map[string]any); ok {
		return v
	}
	v := map[string]any{}
	m[k] = v
	return v
}

func hbObjOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func hbArr(m map[string]any, k string) []any {
	if m == nil {
		return nil
	}
	return jvList(m[k])
}

func hbStr(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%f", v), "0"), ".")
	}
	return ""
}

func hbNum(m map[string]any, k string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	}
	return 0
}

func hbBool(m map[string]any, k string) bool {
	if m == nil {
		return false
	}
	b, _ := m[k].(bool)
	return b
}

func hbStrs(m map[string]any, k string) []string {
	var out []string
	for _, v := range hbArr(m, k) {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func hbClone(v any) any {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	var out any
	_ = readJSON(b, &out)
	return out
}

func hbMaps(m map[string]any, k string) []map[string]any {
	var out []map[string]any
	for _, v := range hbArr(m, k) {
		if o, ok := v.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

var hbSettingKeys = []string{"set:migrationAuth", "set:performance", "set:maxMigrations", "set:maxStorageMigrations", "set:enhancedSession", "set:numaSpanning", "set:powerPlan", "set:remoteDesktop"}

// hbBlankPlan is the page's hbBlankPlan.
func hbBlankPlan() map[string]any {
	sug := make([]any, len(hbSettingKeys))
	for i, k := range hbSettingKeys {
		sug[i] = k
	}
	return map[string]any{
		"name": "Hyper-V", "noVmware": true,
		"nodes":    []any{map[string]any{"name": "", "esxi": "", "switches": map[string]any{"SET-Converged": []any{}}, "hostIps": map[string]any{}, "storage": []any{}}},
		"switches": []any{map[string]any{"name": "SET-Converged", "from": []any{}, "managementOs": true, "managementVlan": "", "loadBalancing": "HyperVPort", "mtu": float64(1500)}},
		"hostNics": []any{}, "networks": []any{},
		"storage":       map[string]any{"kind": "none", "mpio": false, "portals": []any{}, "targetFilter": "", "jumbo": false, "arrays": []any{}, "disks": []any{}},
		"cluster":       map[string]any{"enabled": false, "name": "", "addresses": []any{}, "witness": "fileshare", "witnessShare": "", "cloudAccount": "", "storageTests": true},
		"settings":      map[string]any{"migrationAuth": "Kerberos", "maxMigrations": float64(2), "maxStorageMigrations": float64(2), "performance": "Compression", "vmPath": "", "vhdPath": "", "enhancedSession": "on", "numaSpanning": "on", "powerPlan": "high", "remoteDesktop": "on", "macBase": ""},
		"settingsHosts": []any{}, "sizing": []any{}, "notes": []any{}, "suggested": sug,
	}
}

// hbClusterPlan is hbClusterPlan.
func hbClusterPlan(plan map[string]any) bool {
	if plan == nil {
		return false
	}
	c := hbObjOf(plan["cluster"])
	return hbBool(c, "enabled") || hbBool(c, "join") || len(hbArr(plan, "nodes")) > 1
}

var hbPageNames = []string{"Start", "Servers", "Networking", "Storage", "Host settings", "Review and build", "Verify"}

// hbShortName is migrateShortName: the first label of a DNS name.
func hbShortName(n string) string { return strings.Split(strings.TrimSpace(n), ".")[0] }

// HvBuild is the screen.
type HvBuild struct {
	ui.Node
	api API
	// Post runs fn on the UI thread; Relayout lays the window out again.
	Post     func(func())
	Relayout func()
	Now      func() time.Time

	ctx  *ui.Ctx
	stop chan struct{}
	// valWin is the Cluster validation report window (hbValDialog).
	valWin *hbValWin
	busy   bool

	runs    appRuns
	vm      map[string]any // GET /api/state's vmware
	s       map[string]any // its hvBuild
	inv     map[string]any // GET /api/vmware/inventory's inventory
	invKey  string
	records []map[string]any // GET /api/hostarchive's records

	plan map[string]any
	whys hbWhys
	live []func()

	signSt          SignInState
	keptCheckpoints []map[string]any
	rolling         map[string]any
	openSteps       map[string]bool
	rbReading       map[string]bool
	rbAsked         map[string]bool
	rbErr           map[string]string
	fb              hbFirstBoot
	fbBody          *ui.Box
	readB           *ui.Button
	readWhy         *ui.Label
	acct            *installSignIn
	acctUser        *ui.TextField
	acctPass        *ui.TextField
	acctFields      *ui.Box

	// OpenTool switches to another tool (Migration plans); OpenCheckpoints
	// opens Review checkpoints.
	OpenTool        func(string)
	OpenCheckpoints func()

	form map[string]any
	// Places keeps place.info (the validation review ticks); info stands in
	// without it.
	Places                     *Places
	info                       map[string]bool
	review                     *ui.Box
	stepsBox                   *ui.Box
	buildTop                   *ui.Box
	conn                       *hbConn
	verifyBox                  *ui.Box
	valAgain                   *string
	fixPending                 *hbFixPend
	nodeFix                    *hbFixPend
	verifyMsg                  string
	reportMsg                  string
	lastNote                   string
	reportScope                string
	lmVM, lmNode               string
	lmVMTouched, lmNodeTouched bool
	lmStay                     bool
	watchDays, watchMins       string
	watchTouched               bool
	pendingField               *ui.TextField
	pendingChange              func()
	foldClose                  func()
	dirty                      bool
	serial                     float64
	mode                       string
	wgShut                     map[string]bool // nodes whose "Not in the domain yet?" was closed by hand
	modeGuess                  bool            // the choice was made before any state was read
	existName                  *string
	imp                        bool
	reuse                      bool
	sourceHost                 string
	cluster                    string
	fromArchive                *bool
	picks                      []string
	savedPick                  string
	page                       int
	showAll                    bool
	stepsKey                   string
	// since are the running changes' times, which go on between two draws of
	// the steps (the page's data-hb-since); ticking says that there are some.
	since   []hbSince
	ticking atomic.Bool

	notice     *ui.Label
	status     *ui.Label
	saveStatus *ui.Label
	stepper    *ui.Stepper
	editor     *ui.Box
	sections   []*ui.Box
	src        *SourcePicker
	back, save *ui.Button
	viewB      *ui.Button
	why        *ui.Label
	next       *ui.Button
	startSlot  *ui.Box
	logW       *logDrawer
	lastTick   *ui.ConfirmTick
	// modes is What are you building?'s cards, off while something runs.
	modes *ui.ChoiceGrid
}

// NewHvBuild makes the screen; Start reads the state.
func NewHvBuild(api API) *HvBuild {
	h := &HvBuild{api: api, Now: time.Now, serial: -1, wgShut: map[string]bool{}, whys: hbWhys{}, openSteps: map[string]bool{}, rbReading: map[string]bool{}, rbAsked: map[string]bool{}, rbErr: map[string]string{}}
	h.notice = ui.Text("", 12.5, ui.WeightNormal, ui.ToneBad)
	h.notice.Wrap, h.notice.Hidden = true, true
	h.stepper = ui.NewStepper(hbPageNames...)
	h.stepper.OnPick = func(i int) { h.showPage(i) }
	where := runsOn("Runs on this computer, your admin computer.", formHelp("Use an account with administrator access to the Windows servers. The app reads and configures them over Windows Remote Management (WinRM)."))
	h.status = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	h.status.Wrap, h.status.Hidden = true, true
	h.saveStatus = ui.Text("", 12.5, ui.WeightNormal, ui.ToneMuted)
	h.saveStatus.Wrap, h.saveStatus.Hidden = true, true
	h.editor = ui.VBox(18)
	logRow := logRow("Messages", h.openLog)
	body := ui.VBox(8, where, h.status, h.saveStatus, h.editor, logRow)
	sc := ui.NewScroll(body)
	sc.Grow = 1

	h.back = ui.SecondaryButton("Back", "", func() { h.showPage(h.page - 1) })
	h.save = ui.SecondaryButton("Save plan", "", func() { h.doSave(nil) })
	h.viewB = ui.SecondaryButton("Show all steps", "", func() {
		h.showAll = !h.showAll
		h.renderEditor()
		h.relayout()
	})
	h.why = formHelp("")
	h.why.Wrap = true
	h.next = ui.PrimaryButton("Next: Servers", func() { h.showPage(h.page + 1) })
	h.startSlot = ui.HBox(0)
	foot := ui.HBox(8, h.back, h.save, h.viewB, grow(h.why), h.startSlot, h.next)
	foot.Align = ui.AlignCenter
	foot.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.LineToken, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Insets{Top: 1 + 10*x.Sp()}}
	}
	card := ui.NewToolCard("Build Hyper-V hosts and clusters", h.openAbout, h.notice, h.stepper, sc, foot)
	card.Grow = 1
	h.Children = []ui.Widget{card}
	h.Grow = 1
	h.renderEditor()
	return h
}

func (h *HvBuild) onUI(fn func()) {
	if h.Post != nil {
		h.Post(fn)
	} else {
		fn()
	}
}

func (h *HvBuild) relayout() {
	if h.Relayout != nil {
		h.Relayout()
	} else if h.ctx != nil && h.ctx.UI != nil {
		h.ctx.UI.Layout()
	}
}

type hbSince struct {
	at   *ui.Label
	from time.Time
}

// tick brings the running changes' times up to now.
func (h *HvBuild) tick() {
	for _, s := range h.since {
		s.at.Text = hbAgo(h.Now().Sub(s.from))
	}
}

// Start reads the state now and every 2 seconds until Stop, and moves the
// running changes' times every second.
func (h *HvBuild) Start() {
	if h.stop != nil {
		return
	}
	h.stop = make(chan struct{})
	stop := h.stop
	go func() {
		for i := 0; ; i++ {
			if i%2 == 0 {
				h.load()
			} else if h.ticking.Load() {
				h.onUI(func() {
					h.tick()
					h.relayout()
				})
			}
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
			}
		}
	}()
}

// Stop ends the reading.
func (h *HvBuild) Stop() {
	if h.stop != nil {
		close(h.stop)
		h.stop = nil
	}
	if h.src != nil {
		h.src.Stop()
		h.src = nil
	}
}

func (h *HvBuild) load() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := h.api.Get(ctx, "/api/state", &raw); err != nil {
		return
	}
	var st struct {
		UI struct {
			ConfirmStyle string `json:"confirmStyle"`
		} `json:"ui"`
		VMware      map[string]any   `json:"vmware"`
		Checkpoints []map[string]any `json:"targetCheckpoints"`
	}
	var sign SignInState
	_ = readJSON(raw, &st)
	_ = readJSON(raw, &sign)
	// The VMware inventory is read again only when its read changed.
	key := ""
	if st.VMware != nil {
		key = hbStr(st.VMware, "server") + ":" + hbStr(st.VMware, "inventorySerial")
	}
	var inv, rolling map[string]any
	readInv := key != h.invKey
	if readInv {
		var r struct {
			Inventory map[string]any `json:"inventory"`
			Plan      map[string]any `json:"plan"`
		}
		if h.api.Get(ctx, "/api/vmware/inventory", &r) == nil {
			inv = r.Inventory
			rolling = hbObjOf(r.Plan["rolling"])
		}
	}
	h.onUI(func() {
		noteConfirmStyle(st.UI.ConfirmStyle)
		h.signSt = sign
		h.keptCheckpoints = nil
		for _, c := range st.Checkpoints {
			if s := hbStr(c, "state"); s == "kept" || s == "restored" {
				h.keptCheckpoints = append(h.keptCheckpoints, c)
			}
		}
		h.vm = st.VMware
		h.runs = readRuns(raw)
		if readInv {
			h.inv, h.invKey, h.rolling = inv, key, rolling
		}
		h.sync()
		h.relayout()
	})
}

// sync is the page's renderHvBuild: a new serial brings the saved plan in
// (unless the plan here has unsaved changes) and redraws.
func (h *HvBuild) sync() {
	s := hbObjOf(h.vm["hvBuild"])
	if s == nil {
		return
	}
	h.s = s
	redraw := false
	if sr := hbNum(s, "serial"); sr != h.serial {
		h.serial = sr
		if !h.dirty {
			h.plan = hbObjOf(hbClone(s["plan"]))
		}
		redraw = true
	}
	key := fmt.Sprint(hbNum(s, "serial"), hbStr(s, "revision"), hbBool(h.vm, "running"), h.locked(), h.dirty, hbNum(s, "liveSerial"), hbBool(s, "verifying"), hbStr(s, "verifyStep"))
	steps := false
	if key != h.stepsKey {
		h.stepsKey = key
		steps = true
	}
	if redraw {
		h.renderEditor()
	} else if steps {
		// Only the step list and Verify follow the state, so fields being
		// typed in keep their place and focus.
		h.renderSteps()
		h.renderVerifyBody()
	}
	h.tick()
	h.fixWatch()
	h.fixFollow()
	h.syncChrome()
	h.runPendingChange()
	if h.fb.live != nil {
		h.fb.live()
	}
	if h.logW != nil {
		h.logW.set(h.logLines())
	}
}

func (h *HvBuild) logLines() []string {
	var out []string
	for _, l := range hbMaps(h.vm, "logs") {
		out = append(out, hbStr(l, "text"))
	}
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	return out
}

// running is whether a Build Hyper-V hosts action runs now.
func (h *HvBuild) running() bool {
	return hbBool(h.vm, "running") && hbStr(h.vm, "action") == "hvbuild"
}

// locked is vmLocked: one request or VMware action at a time.
func (h *HvBuild) locked() bool { return h.busy || hbBool(h.vm, "running") || h.runs.any() }

// syncChrome is hbSync's buttons and status lines.
func (h *HvBuild) syncChrome() {
	s := h.s
	locked := h.locked()
	h.save.Disabled = locked || h.plan == nil
	if h.modes != nil {
		for _, c := range h.modes.Choices {
			c.Disabled = locked
		}
	}
	msg, bad := hbStr(s, "message"), hbBool(s, "failed")
	if h.running() {
		msg, bad = hbStr(h.vm, "message"), false
		if msg == "" {
			msg = "Working."
		}
	}
	h.status.Text, h.status.Hidden = msg, msg == ""
	h.status.Tone = ui.ToneMuted
	if bad {
		h.status.Tone = ui.ToneBad
	}
	h.updateGuide()
}

func (h *HvBuild) say(text string, bad bool) {
	h.saveStatus.Text, h.saveStatus.Hidden = text, text == ""
	h.saveStatus.Tone = ui.ToneMuted
	if bad {
		h.saveStatus.Tone = ui.ToneBad
	}
}

// post is vmPost: one request at a time; a refusal shows in the save status
// line; done gets the answer.
func (h *HvBuild) post(path string, body any, done func(err error, data map[string]any)) {
	if h.busy {
		return
	}
	h.busy = true
	h.say("", false)
	h.syncChrome()
	api := h.api
	// The body is encoded here, on the UI thread, so later edits of the
	// plan never race the request.
	raw, _ := json.Marshal(body)
	body = json.RawMessage(raw)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var data map[string]any
		err := api.Post(ctx, path, body, &data)
		h.onUI(func() {
			h.busy = false
			if err != nil {
				h.say(err.Error(), true)
			}
			if done != nil {
				done(err, data)
			}
			h.syncChrome()
			h.relayout()
		})
		h.load()
	}()
}

// markRunning is vmMarkRunning: the action shows as running until the next
// read says otherwise.
func (h *HvBuild) markRunning(message string) {
	if h.vm == nil {
		h.vm = map[string]any{}
	}
	h.vm["running"], h.vm["action"], h.vm["message"], h.vm["cancelRequested"] = true, "hvbuild", message, false
	h.syncChrome()
}

func (h *HvBuild) pageName(i int) string {
	if i == 4 && hbClusterPlan(h.plan) {
		return "High availability"
	}
	return hbPageNames[i]
}

// showPage is hbShowPage.
func (h *HvBuild) showPage(i int) {
	prev := h.page
	if h.plan == nil {
		i = 0
	}
	if i < 0 {
		i = 0
	}
	if i >= len(hbPageNames) {
		i = len(hbPageNames) - 1
	}
	h.page = i
	if prev != h.page && !h.showAll {
		h.renderEditor()
	}
	h.updateGuide()
	h.relayout()
}

// updateGuide is hbUpdateGuide: the step bar, which sections show, and the
// footer (Back, Save plan, the view switch, the reason line, then the
// start or draft button on Start before a plan exists, else Next).
func (h *HvBuild) updateGuide() {
	last := len(hbPageNames) - 1
	if h.plan == nil {
		h.page = 0
	}
	for i, st := range h.stepper.Steps {
		st.Name = h.pageName(i)
		switch {
		case i == h.page:
			st.State = ui.StepCurrent
		case i > 0 && h.plan == nil:
			st.State = ui.StepTodo
		case h.plan != nil && i < h.page:
			st.State = ui.StepDone
		default:
			st.State = ui.StepOpen
		}
	}
	h.stepper.Hidden = h.showAll
	for i, b := range h.sections {
		b.Hidden = !h.showAll && i != h.page || len(b.Children) == 0
		b.StyleFn = nil
		if h.showAll {
			b.StyleFn = hbSectionLook
		}
		hbHeadSize(b, map[bool]float64{true: 13, false: 14}[h.showAll])
		// The step bar has the numbers already.
		if n := hbSecNum(b); n != nil {
			n.Hidden = !h.showAll || n.Text == ""
		}
	}
	// Each section but the first brings 7 px over it, alone on its page too.
	h.editor.Gap, h.editor.Style.Padding.Top = 7, 0
	if !h.showAll && h.page > 0 {
		h.editor.Style.Padding.Top = 7
	}
	starting := h.plan == nil && len(h.startSlot.Children) > 0
	h.back.Hidden = h.showAll || h.page == 0
	h.save.Hidden = h.showAll || h.plan == nil || h.page == 5
	h.save.Text = "Save plan"
	h.next.Hidden = h.showAll || starting || h.page == last || h.plan == nil
	if h.page < last {
		h.next.Text = "Next: " + h.pageName(h.page+1)
	}
	h.startSlot.Hidden = !starting
	if h.showAll {
		h.viewB.Text = "Use guided setup"
	} else {
		h.viewB.Text = "Show all steps"
	}
	why := ""
	switch {
	case h.showAll:
		why = "Every section of the plan is open on one page."
	case h.plan == nil:
		why = h.startWhy()
	case h.dirty:
		why = "Changes not saved yet. Preview saves them first."
	}
	h.why.Text = why
}

func (h *HvBuild) existingMode() bool { return h.mode == "join" || h.mode == "takein" }

func (h *HvBuild) vmIsHyperV() bool {
	return h.inv != nil && hbStr(h.inv, "serverType") == "Hyper-V host"
}

func (h *HvBuild) archiveOn() bool {
	if h.fromArchive != nil {
		return *h.fromArchive
	}
	return !(h.inv != nil && !h.vmIsHyperV())
}

func (h *HvBuild) existingName() string {
	if h.existName == nil {
		return ""
	}
	return *h.existName
}

// draftAvailable is hbDraftAvailable.
func (h *HvBuild) draftAvailable() bool {
	if h.existingMode() {
		read := hbObjOf(h.s["existing"])
		var typed []string
		for _, x := range strings.FieldsFunc(strings.ToLower(strings.TrimSpace(h.existingName())), func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' }) {
			if x != "" {
				typed = append(typed, x)
			}
		}
		if read == nil || hbStr(read, "kind") != h.mode || len(typed) == 0 || strings.Join(typed, ",") != strings.ToLower(strings.Join(hbStrs(read, "names"), ",")) {
			return false
		}
	}
	if h.imp && h.archiveOn() {
		return len(h.picks) > 0 && (h.mode != "new" || len(h.picks) == 1)
	}
	return !h.imp || h.inv != nil && !h.vmIsHyperV() && (h.mode != "new" || h.sourceHost != "")
}

// startWhy is hbStartWhy: why the start button is off.
func (h *HvBuild) startWhy() string {
	if h.existingMode() && !h.draftAvailable() {
		read := hbObjOf(h.s["existing"])
		what := "hosts"
		if h.mode == "join" {
			what = "cluster"
		}
		if read != nil && hbStr(read, "kind") == h.mode {
			return "Read the " + what + " again: the names changed since the last read."
		}
		if h.mode == "join" {
			return "Type the cluster's name and read it first."
		}
		return "Type the Hyper-V hosts and read them first."
	}
	if h.imp && !h.draftAvailable() {
		if h.inv == nil || h.vmIsHyperV() {
			return "Choose the vCenter or ESXi to copy from (or sign in to one) above, or clear the VMware option."
		}
		return "Choose the ESXi host to copy settings from."
	}
	return ""
}

// section is hbSection: a numbered section with where it runs and its help.
func hbSectionBox(title, where, help string) *ui.Box {
	b := ui.VBox(8, hbSectionHead(title, where))
	b.GapFn = hbGapOf
	if help != "" {
		l := formHelp(help)
		l.Wrap = true
		b.Children[0] = ui.VBox(2.8, b.Children[0], l)
	}
	return b
}

// hbSectionHead is .hb-section-head.
func hbSectionHead(title, where string) *ui.Box {
	num := bodyText("", 14, ui.WeightBold, "#1b2942")
	name := bodyText(title, 14, ui.WeightBold, "#1b2942")
	if i := strings.Index(title, ". "); i == 1 {
		num.Text, name.Text = title[:2], title[3:]
	}
	num.Wrap, name.Wrap = false, false
	num.Hidden = num.Text == ""
	head := ui.HBox(7, ui.HBox(4, num, name))
	head.Align = ui.AlignCenter
	if where != "" {
		head.Children = append(head.Children, &mvPill{text: where, bg: "#e6eefb", ink: "#1d4ed8", weight: ui.WeightBold})
	}
	head.Children = append(head.Children, ui.Spacer())
	return head
}

// hbSectionLook is .hb-section while every step is on one page: a card.
// In the guided steps the section is the page itself.
func hbSectionLook(x *ui.Ctx) ui.Style {
	return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), BorderW: 1, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Radius: 10, Padding: ui.Uniform(1 + 12*x.Sp())}
}

// hbHeadSize sets a section title's size: 14 px as the page's own title in
// the guided steps, 13 px in a card.
func hbHeadSize(b *ui.Box, size float64) {
	for _, l := range hbHeadLabels(b) {
		l.Size = size
	}
}

// hbHeadLabels is a section title's number and name.
func hbHeadLabels(b *ui.Box) []*ui.Label {
	for i := 0; i < 5 && len(b.Children) > 0; i++ {
		if n, ok := b.Children[0].(*ui.Label); ok {
			if len(b.Children) == 2 {
				if t, ok := b.Children[1].(*ui.Label); ok {
					return []*ui.Label{n, t}
				}
			}
			return nil
		}
		in, ok := b.Children[0].(*ui.Box)
		if !ok {
			return nil
		}
		b = in
	}
	return nil
}

// hbSecNum is a section's number (.hb-sec-num), nil where it has none.
func hbSecNum(b *ui.Box) *ui.Label {
	if l := hbHeadLabels(b); l != nil {
		return l[0]
	}
	return nil
}

// renderEditor is hbRenderEditor.
// The field being typed in keeps the focus, its cursor and its text.
func (h *HvBuild) renderEditor() {
	if h.ctx == nil || h.ctx.UI == nil {
		h.buildEditor()
		return
	}
	from, to := h.ctx.UI.KeepField(func() ui.Widget { return h.editor }, h.buildEditor)
	if from != nil && from == h.pendingField {
		// Its change still waits for the field to lose the focus, and now
		// belongs to the field and the plan of this drawing.
		h.pendingField, h.pendingChange = nil, nil
		if to.OnChange != nil {
			dirty := h.dirty
			to.OnChange(to.Value)
			h.dirty = dirty
			h.syncChrome()
		}
	}
}

func (h *HvBuild) buildEditor() {
	h.sections = make([]*ui.Box, len(hbPageNames))
	h.live = nil
	h.startSlot.Children = nil
	h.sections[0] = h.renderStart()
	if h.plan != nil {
		h.normalizePlan()
		h.sections[1] = h.renderServers()
		h.sections[2] = h.renderNetworking()
		h.sections[3] = h.renderStorage()
		h.sections[4] = h.renderSettings()
	}
	h.sections[5] = h.renderBuild()
	h.sections[6] = h.renderVerify()
	h.editor.Children = nil
	for i, b := range h.sections {
		if b == nil {
			b = ui.VBox(0)
			b.Hidden = true
			h.sections[i] = b
		}
		h.editor.Children = append(h.editor.Children, b)
		if i == 4 && h.showAll {
			h.editor.Children = append(h.editor.Children, h.connectorsOpen())
		}
	}
	h.updateGuide()
}

// normalizePlan is the start of hbRenderEditor's plan part: missing lists
// and objects become empty ones.
func (h *HvBuild) normalizePlan() {
	p := h.plan
	for _, k := range []string{"nodes", "switches", "hostNics", "networks"} {
		if _, ok := p[k].([]any); !ok {
			p[k] = []any{}
		}
	}
	if _, ok := p["storage"].(map[string]any); !ok {
		p["storage"] = map[string]any{"kind": "none", "disks": []any{}}
	}
	hbObj(p, "cluster")
	hbObj(p, "settings")
}

var hbModes = [][3]string{
	{"new", "One standalone host", "Run virtual machines on one Windows server."},
	{"cluster", "A new failover cluster", "Use two or more servers so a VM can restart on another node if its host fails."},
	{"join", "Add a node to an existing cluster", "Read the cluster and match its network and storage settings."},
	{"takein", "Create a cluster around an existing host", "Use a running Hyper-V server as the first node."},
}

// renderStart is section 1, What are you building?
func (h *HvBuild) renderStart() *ui.Box {
	s := h.s
	start := hbSectionBox("1. What are you building?", "On this computer", "")
	p := h.plan
	// The choice settles once the state is here: before that there is no
	// plan to take it from.
	if h.mode == "" || h.modeGuess {
		h.modeGuess = s == nil
		c := hbObjOf(p["cluster"])
		switch {
		case p != nil && hbBool(c, "join"):
			h.mode = "join"
		case p != nil && p["existing"] != nil:
			h.mode = "takein"
		case hbClusterPlan(p):
			h.mode = "cluster"
		default:
			h.mode = "new"
		}
		h.imp = p != nil && !hbBool(p, "noVmware") && (hbStr(p, "source") != "" || len(hbArr(p, "layouts")) > 0 || func() bool {
			for _, n := range hbMaps(p, "nodes") {
				if hbStr(n, "esxi") != "" {
					return true
				}
			}
			return false
		}())
		h.reuse = p != nil && hbBool(p, "reuse")
	}
	modes := ui.NewChoiceGrid()
	h.modes = modes
	for i, m := range hbModes {
		modes.Choices = append(modes.Choices, &ui.Choice{Title: m[1], Desc: m[2], Disabled: h.locked()})
		if m[0] == h.mode {
			modes.Selected = i
		}
	}
	modes.OnPick = func(i int) {
		if hbModes[i][0] == h.mode {
			return
		}
		h.modeGuess = false
		h.mode, h.imp, h.reuse, h.existName = hbModes[i][0], false, false, nil
		h.renderEditor()
		h.relayout()
	}
	start.Children = append(start.Children, modes)
	existing := hbObjOf(s["existing"])
	if existing != nil && hbStr(existing, "kind") != h.mode {
		existing = nil
	}
	if h.existingMode() {
		if h.existName == nil {
			v := ""
			if existing != nil {
				v = strings.Join(hbStrs(existing, "names"), ", ")
			}
			h.existName = &v
		}
		label, ph := "Hyper-V hosts you already have (separate several with commas)", "HV-HOST01.example.com"
		if h.mode == "join" {
			label, ph = "The cluster's name, or one of its nodes", "HVCLU or HV-HOST01.example.com"
		}
		f := formInput(ph, 0)
		f.SetValue(*h.existName)
		f.OnChange = func(v string) {
			*h.existName = v
			h.updateGuide()
			h.relayout()
		}
		text := "Read the host"
		if h.mode == "join" {
			text = "Read the cluster"
		}
		if existing != nil {
			text = "Read again"
		}
		rb := ui.SecondaryButton(text, "", h.readExisting)
		rb.Disabled = h.locked()
		row := ui.HBox(10, grow(hbNamed(label, f)), rb)
		row.Align = ui.AlignEnd
		start.Children = append(start.Children, row)
		if existing != nil {
			start.Children = append(start.Children, h.existingSummary(existing))
		}
	}
	use := hbTick("Use settings from VMware, ESXi or a recorded host (optional)", h.imp, func(on bool) {
		h.imp = on
		h.renderEditor()
		h.relayout()
	})
	start.Children = append(start.Children, use)
	if h.imp {
		open := &radioOpt{Text: "vCenter or ESXi, read now or saved", On: !h.archiveOn()}
		arch := &radioOpt{Text: "Recorded hosts, including removed ones", On: h.archiveOn()}
		set := func(v bool) func() {
			return func() {
				h.fromArchive = &v
				h.renderEditor()
				h.relayout()
			}
		}
		open.OnPick, arch.OnPick = set(false), set(true)
		r := ui.HBox(16, bodyText("Take the settings from", 14, ui.WeightNormal, "#1b2333"), open, arch)
		r.Align, r.Wrap = ui.AlignCenter, true
		start.Children = append(start.Children, r)
	}
	if h.src != nil && !(h.imp && !h.archiveOn()) {
		h.src.Stop()
		h.src = nil
	}
	if h.imp && h.archiveOn() {
		start.Children = append(start.Children, h.archivePicker()...)
		pickedHv := false
		for _, r := range h.records {
			if hbStr(r, "platform") == "hyperv" && containsStr(h.picks, hbStr(r, "key")) {
				pickedHv = true
			}
		}
		if pickedHv {
			h.reuse = false
		} else {
			start.Children = append(start.Children, hbTick("Rebuild the ESXi hosts on the same hardware, one at a time", h.reuse, func(on bool) { h.reuse = on }))
		}
	} else if h.imp {
		if h.src == nil {
			h.src = NewSourcePicker(h.api, h.Post, "VMware server", "Choose the vCenter or ESXi to copy the settings from, or sign in to one. Clear the option above to enter the Windows servers yourself.", []string{"vsphere"})
			h.src.Relayout = h.relayout
			h.src.Changed = func() { h.invKey = ""; go h.load() }
		}
		start.Children = append(start.Children, h.src)
		if inv := h.inv; inv != nil && !h.vmIsHyperV() {
			one := h.mode == "new"
			var opts []ui.Option
			if one {
				opts = append(opts, ui.Option{Value: "", Text: "Choose an ESXi host"})
				for _, c := range hbMaps(inv, "hosts") {
					opts = append(opts, ui.Option{Value: hbStr(c, "name"), Text: hbStr(c, "name")})
				}
			} else {
				opts = append(opts, ui.Option{Value: "", Text: "All ESXi hosts in " + hbStr(inv, "server")})
				for _, c := range hbMaps(inv, "clusters") {
					opts = append(opts, ui.Option{Value: hbStr(c, "name"), Text: fmt.Sprintf("%s (%d hosts)", hbStr(c, "name"), int(hbNum(c, "hosts")))})
				}
			}
			val := h.cluster
			if one {
				val = h.sourceHost
			}
			found := false
			for _, o := range opts {
				if o.Value == val {
					found = true
				}
			}
			if !found {
				val = ""
			}
			if one {
				h.sourceHost = val
			} else {
				h.cluster = val
			}
			sel := ui.NewSelect(opts, val, func(v string) {
				if one {
					h.sourceHost = v
				} else {
					h.cluster = v
				}
				h.renderEditor()
				h.relayout()
			})
			sel.PageLook = true
			label := "VMware cluster to copy settings from"
			if one {
				label = "ESXi host to copy settings from"
			}
			start.Children = append(start.Children, over(0, dcThree(hbNamed(label, sel), ui.Spacer(), ui.Spacer())),
				hbTick("Rebuild the ESXi hosts on the same hardware, one at a time", h.reuse, func(on bool) { h.reuse = on }))
		}
	}
	var startButton *ui.Button
	if h.existingMode() || h.imp {
		label := "Draft plan from VMware"
		switch h.mode {
		case "join":
			label = "Draft plan to join the cluster"
			if existing != nil && hbObjOf(existing["cluster"]) != nil {
				label = "Draft plan to join " + hbStr(hbObjOf(existing["cluster"]), "name")
			}
		case "takein":
			label = "Draft plan with these hosts"
		}
		startButton = ui.PrimaryButton(label, func() { h.suggest(h.imp && h.reuse, !h.imp) })
		startButton.Disabled = !h.draftAvailable() || h.locked()
	} else {
		label := "Start host plan"
		if h.mode == "cluster" {
			label = "Start cluster plan"
		}
		startButton = ui.PrimaryButton(label, h.blankPlan)
		startButton.Disabled = h.locked()
	}
	row := ui.HBox(8)
	row.Align, row.Wrap = ui.AlignCenter, true
	saved := hbMaps(s, "savedPlans")
	if len(saved) == 0 {
		for _, n := range hbStrs(s, "saved") {
			saved = append(saved, map[string]any{"file": n, "name": n})
		}
	}
	if len(saved) > 0 {
		var opts []ui.Option
		for _, sp := range saved {
			opts = append(opts, ui.Option{Value: hbStr(sp, "file"), Text: h.savedText(sp)})
		}
		val := opts[0].Value
		for _, o := range opts {
			if o.Value == h.savedPick {
				val = o.Value
			}
		}
		sel := ui.NewSelect(opts, val, func(v string) { h.savedPick = v })
		sel.PageLook = true
		sel.FixedW = 480
		openB := ui.SecondaryButton("Open saved plan", "", func() {
			h.post("/api/hvbuild/open", map[string]any{"name": sel.Value}, func(err error, _ map[string]any) {
				if err == nil {
					h.dirty, h.serial, h.mode, h.page = false, -1, "", 1
				}
			})
		})
		openB.Disabled = h.locked()
		delB := ui.SecondaryButton("Delete saved plan…", "", func() {
			file := sel.Value
			sp := map[string]any{"file": file, "name": file}
			for _, x := range saved {
				if hbStr(x, "file") == file {
					sp = x
				}
			}
			name := hbStr(sp, "name")
			h.lastTick = openMigrateDialog(h.ctx, h.api, h.onUI, h.relayout, migrateDialog{Title: "Delete the saved plan " + name,
				Understand: "I understand the saved plan " + name + " is removed from this list", Path: "/api/hvbuild/delete", Body: map[string]any{"name": file},
				Expected: file, Label: "Type the plan's name to delete it", Button: "Delete saved plan",
				Paras: []string{"Only the saved plan is removed: " + h.savedText(sp) + ".", "Nothing changes on any Hyper-V host, cluster or ESXi host. The file is kept in the Deleted folder beside the saved plans."},
				After: func() { h.savedPick = ""; go h.load() }, Failed: func(e string) { h.say(e, true); h.relayout() }})
		})
		delB.Disabled = h.locked()
		row.Children = append(row.Children, dcLabel("Saved plans"), sel, openB, delB)
	}
	// Before a plan exists the start or draft button is the footer's primary
	// button; afterwards it stays in the step so a new plan can still start.
	if h.plan != nil {
		sb := ui.SecondaryButton(startButton.Text, "", startButton.OnClick)
		sb.Disabled = startButton.Disabled
		row.Children = append([]ui.Widget{sb}, row.Children...)
	} else {
		h.startSlot.Children = []ui.Widget{startButton}
	}
	if len(row.Children) > 0 {
		start.Children = append(start.Children, row)
	}
	if p != nil {
		if notes := hbStrs(p, "notes"); len(notes) > 0 {
			title := "What the VMware data says"
			switch {
			case hbBool(p, "noVmware"):
				title = "What the existing Hyper-V configuration shows"
			case p["existing"] != nil:
				title = "What the existing Hyper-V and VMware data says"
			}
			if h.showAll {
				list := ui.VBox(3, hbLine(title, ui.ToneText))
				for _, n := range notes {
					list.Children = append(list.Children, formHelpWrap("• "+n))
				}
				start.Children = append(start.Children, list)
			} else {
				start.Children = append(start.Children, ui.HBox(0, ui.NewLinkButton(title, func() { h.openList(title, notes) }), ui.Spacer()))
			}
		}
	}
	return start
}

// openList shows a list in a right-side drawer (the page's folds, rule 330).
func (h *HvBuild) openList(title string, items []string) {
	if h.ctx == nil {
		return
	}
	box := ui.VBox(8)
	for _, it := range items {
		l := ui.Text("•  "+it, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		box.Children = append(box.Children, l)
	}
	d := ui.NewDrawer(title, box)
	d.Width = ui.DrawerDefault
	d.Open(h.ctx)
}

// savedText is hbSavedText.
func (h *HvBuild) savedText(p map[string]any) string {
	name := hbStr(p, "name")
	if name == "" {
		name = hbStr(p, "file")
	}
	parts := []string{name}
	if pr := hbStr(p, "problem"); pr != "" {
		parts = append(parts, pr)
	} else {
		if k := hbStr(p, "kind"); k != "" {
			parts = append(parts, k)
		}
		if n := int(hbNum(p, "nodes")); n > 0 {
			parts = append(parts, plural(n, "node"))
		}
	}
	if w := FmtWhen(hbStr(p, "savedAt"), h.Now(), false); w != "" {
		parts = append(parts, "saved "+w)
	}
	return strings.Join(parts, " · ")
}

// blankPlan is the Start host plan or Start cluster plan button.
func (h *HvBuild) blankPlan() {
	p := hbBlankPlan()
	if h.mode == "cluster" {
		hbObj(p, "cluster")["enabled"] = true
		p["nodes"] = append(hbArr(p, "nodes"), hbClone(hbArr(p, "nodes")[0]))
	}
	names := map[string]bool{}
	for _, sp := range hbMaps(h.s, "savedPlans") {
		names[strings.ToLower(hbStr(sp, "name"))] = true
	}
	for _, n := range hbStrs(h.s, "saved") {
		names[strings.ToLower(n)] = true
	}
	base := "Hyper-V host"
	if h.mode == "cluster" {
		base = "Hyper-V cluster"
	}
	name, n := base, 1
	for names[strings.ToLower(name)] {
		n++
		name = fmt.Sprintf("%s %d", base, n)
	}
	p["name"] = name
	h.plan, h.dirty = p, true
	h.say("", false)
	h.page = 1
	h.renderEditor()
	h.relayout()
}

// readExisting is hbReadExisting.
func (h *HvBuild) readExisting() { h.readExistingSoon(0) }

// readExistingSoon: a press while an earlier request is still answered waits
// for it, up to 20 seconds, instead of doing nothing (rule 674). A redraw
// between press and release loses no press here: the button that was pressed
// gets the release itself.
func (h *HvBuild) readExistingSoon(waited int) {
	if h.busy && waited < 100 {
		if waited == 0 {
			h.say("Waiting for the last request to finish…", false)
			h.relayout()
		}
		time.AfterFunc(200*time.Millisecond, func() { h.onUI(func() { h.readExistingSoon(waited + 1) }) })
		return
	}
	name := strings.TrimSpace(h.existingName())
	if name == "" {
		if h.mode == "join" {
			h.say("Type the cluster's name, or one of its nodes, first.", true)
		} else {
			h.say("Type the Hyper-V host's name first.", true)
		}
		h.relayout()
		return
	}
	h.post("/api/hvbuild/readexisting", map[string]any{"name": name, "kind": h.mode}, func(err error, _ map[string]any) {
		if err == nil {
			h.markRunning("Reading " + name + ".")
		}
	})
}

// existingSummary is hbExistingSummary.
func (h *HvBuild) existingSummary(read map[string]any) ui.Widget {
	t, c := hbObjOf(read["template"]), hbObjOf(read["cluster"])
	title := hbStr(t, "computer")
	if title == "" {
		title = hbStr(read, "readFrom")
	}
	if c != nil {
		title = "Cluster " + hbStr(c, "name")
	}
	from := hbStr(read, "readFrom")
	if from == "" {
		from = hbStr(t, "computer")
	}
	at := FmtWhen(hbStr(read, "at"), h.Now(), true)
	head := ui.HBox(8, ui.Text(title, 12.5, ui.WeightBold, ui.ToneText), formHelp("read through "+from+" at "+at), ui.Spacer())
	head.Align = ui.AlignCenter
	box := ui.VBox(4, head)
	add := func(s string, tone ui.Tone) {
		l := ui.Text("•  "+s, 12.5, ui.WeightNormal, tone)
		l.Wrap = true
		box.Children = append(box.Children, l)
	}
	if c != nil {
		var nodes []string
		for _, n := range hbMaps(c, "nodes") {
			x := hbStr(n, "name")
			if st := hbStr(n, "state"); st != "" && st != "Up" {
				x += " (" + st + ")"
			}
			nodes = append(nodes, x)
		}
		line := "Nodes: " + strings.Join(nodes, ", ")
		if a := hbStrs(c, "addresses"); len(a) > 0 {
			line += ". Address " + strings.Join(a, ", ")
		}
		add(line+".", ui.ToneText)
		w := "No witness"
		if wt := hbStr(c, "witnessType"); wt != "" {
			w = wt
			if wp := hbStr(c, "witnessPath"); wp != "" {
				w += " " + wp
			}
		}
		csvs := hbMaps(c, "csvs")
		cs := plural(len(csvs), "Cluster Shared Volume")
		if len(csvs) > 0 {
			var parts []string
			for _, v := range csvs {
				parts = append(parts, hbStr(v, "name")+", "+BytesShort(hbNum(v, "freeBytes"))+" free")
			}
			cs += " (" + strings.Join(parts, "; ") + ")"
		}
		add(w+"; "+cs+"; "+plural(int(hbNum(c, "vms")), "VM")+".", ui.ToneText)
	} else if cl := hbStr(t, "cluster"); cl != "" {
		add("In cluster "+cl+", which could not be read from here.", ui.ToneWarn)
	}
	cap := hbStr(t, "caption")
	if cap == "" {
		cap = "Windows"
	}
	if b := hbStr(t, "build"); b != "" {
		cap += " (build " + b + ")"
	}
	if hbBool(t, "partOfDomain") {
		cap += ", domain " + hbStr(t, "domain")
	} else {
		cap += ", not in a domain"
	}
	if !hbBool(t, "hyperV") {
		cap += "; Hyper-V is not installed"
	}
	add(cap+".", ui.ToneText)
	for _, sw := range hbMaps(t, "switches") {
		line := "Switch " + hbStr(sw, "name") + " (" + strings.ToLower(hbStr(sw, "type"))
		if hbBool(sw, "embedded") {
			line += ", Switch Embedded Teaming"
		}
		ports := strings.Join(hbStrs(sw, "adapters"), ", ")
		if ports == "" {
			ports = "no ports"
		}
		line += "): " + ports
		var speeds []string
		for _, v := range hbArr(sw, "speedsMb") {
			if f, ok := v.(float64); ok {
				speeds = append(speeds, hbSpeedText(f))
			}
		}
		if len(speeds) > 0 {
			line += " at " + strings.Join(speeds, ", ")
		}
		if hbBool(sw, "jumbo") {
			line += ", jumbo frames"
		}
		add(line+".", ui.ToneText)
	}
	var nics []string
	for _, n := range hbMaps(t, "hostNics") {
		if hbStr(n, "gateway") != "" {
			continue
		}
		x := hbStr(n, "name")
		if v := hbStr(n, "vlan"); v != "" && v != "0" {
			x += " (VLAN " + v + ")"
		}
		if ips := hbStrs(n, "ips"); len(ips) > 0 {
			x += " " + ips[0]
		}
		nics = append(nics, x)
	}
	if len(nics) > 0 {
		add("Host adapters: "+strings.Join(nics, ", ")+".", ui.ToneText)
	}
	st := hbObjOf(t["storage"])
	switch {
	case len(hbStrs(st, "portals")) > 0:
		x := "iSCSI portals " + strings.Join(hbStrs(st, "portals"), ", ")
		if hbBool(st, "mpio") {
			x += ", with Multipath I/O"
		}
		add(x+".", ui.ToneText)
	case hbBool(st, "fc"):
		x := "Fibre Channel"
		if hbBool(st, "mpio") {
			x += " with Multipath I/O"
		}
		add(x+".", ui.ToneText)
	default:
		add("No iSCSI or Fibre Channel storage.", ui.ToneText)
	}
	for _, w := range hbStrs(t, "warnings") {
		add(w, ui.ToneWarn)
	}
	b := ui.VBox(0, box)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 8, Padding: ui.Uniform(10)}
	}
	return b
}

// hbSpeedText is hbSpeedText: a link speed in Mbps as Gbps or Mbps.
func hbSpeedText(mb float64) string {
	if mb >= 1000 {
		g := mb / 1000
		if g == float64(int(g)) {
			return fmt.Sprintf("%d Gbps", int(g))
		}
		return fixed(g, 1) + " Gbps"
	}
	return fmt.Sprintf("%d Mbps", int(mb))
}

// archivePicker is hbArchivePicker: the recorded hosts with adapters on
// record, one to pick for a standalone host or several of one server.
func (h *HvBuild) archivePicker() []ui.Widget {
	if h.records == nil {
		go func() {
			ctx, c := context.WithTimeout(context.Background(), 20*time.Second)
			defer c()
			var out struct {
				Records []map[string]any `json:"records"`
			}
			err := h.api.Get(ctx, "/api/hostarchive", &out)
			h.onUI(func() {
				if err != nil {
					h.say(err.Error(), true)
				} else {
					h.records = out.Records
					if h.records == nil {
						h.records = []map[string]any{}
					}
				}
				h.renderEditor()
				h.relayout()
			})
		}()
		return []ui.Widget{formHelp("Reading recorded hosts…")}
	}
	var usable []map[string]any
	skipped := 0
	for _, r := range h.records {
		if hbBool(r, "buildable") {
			usable = append(usable, r)
		} else if hbStr(r, "kind") == "host" {
			skipped++
		}
	}
	var keep []string
	for _, k := range h.picks {
		for _, r := range usable {
			if hbStr(r, "key") == k {
				keep = append(keep, k)
				break
			}
		}
	}
	h.picks = keep
	if len(usable) == 0 {
		l := formHelp("No recorded ESXi host has its network adapters on record yet. Read vCenter or ESXi in Discovery once; every host it lists is kept, even after it is removed.")
		l.Wrap = true
		return []ui.Widget{l}
	}
	one := h.mode == "new"
	server := ""
	if len(h.picks) > 0 {
		for _, r := range usable {
			if hbStr(r, "key") == h.picks[0] {
				server = hbStr(r, "server")
			}
		}
	}
	var rows [][]any
	statusText := map[string]string{"present": "Still listed", "offline": "Not answering", "removed": "Removed"}
	statusTone := map[string]ui.ChipTone{"present": ui.ChipGood, "offline": ui.ChipWarning, "removed": ui.ChipDanger}
	for _, r := range usable {
		r := r
		key := hbStr(r, "key")
		picked := containsStr(h.picks, key)
		pick := func() {
			switch {
			case one:
				h.picks = []string{key}
			case !picked:
				var same []string
				for _, k := range h.picks {
					for _, x := range usable {
						if hbStr(x, "key") == k && hbStr(x, "server") == hbStr(r, "server") {
							same = append(same, k)
						}
					}
				}
				h.picks = append(same, key)
			default:
				var rest []string
				for _, k := range h.picks {
					if k != key {
						rest = append(rest, k)
					}
				}
				h.picks = rest
			}
			h.renderEditor()
			h.relayout()
		}
		var mark ui.Widget
		if one {
			ro := &radioOpt{On: picked}
			ro.OnPick = pick
			mark = ro
		} else {
			mark = hbTick("", picked, func(bool) { pick() })
		}
		kind := "ESXi "
		if hbStr(r, "platform") == "hyperv" {
			kind = "Hyper-V "
		}
		if hbStr(r, "kind") == "cluster" {
			kind += "cluster"
		} else {
			kind += "host"
		}
		name := ui.VBox(0, bodyText(hbStr(r, "name"), 12, ui.WeightBold, "#23334b"), bodyText(kind, 11, ui.WeightNormal, "#596b80"))
		if ip := hbStr(r, "managementIp"); ip != "" {
			name.Children = append(name.Children, bodyText(IPMaskText(ip), 11, ui.WeightNormal, "#596b80"))
		}
		st := hbStr(r, "status")
		chip := ui.NewChip(statusText[st], statusTone[st])
		if statusText[st] == "" {
			chip = ui.NewChip(st, ui.ChipNeutral)
		}
		if server != "" && hbStr(r, "server") != server && !one {
			mark.Base().Tooltip = "Recorded from " + hbStr(r, "server") + "; ticking it starts a new choice from that server."
		}
		rows = append(rows, []any{mark, name, ui.HBox(0, chip, ui.Spacer()), hbStr(r, "server"), hbStr(r, "cluster"), fmt.Sprint(int(hbNum(r, "nics"))), FmtWhen(hbStr(r, "lastSeen"), h.Now(), false)})
	}
	t := vmTable([]string{"", "Recorded host", "Status", "Server", "Cluster", "Adapters", "Last seen"}, rows).tall()
	t.PickCol, t.Above = true, 5.6
	why := "Tick the hosts of one vCenter, ESXi or Hyper-V server. "
	if one {
		why = "Choose the host to draft from. "
	}
	if skipped > 0 {
		why += fmt.Sprintf("%s not listed because their network adapters were not read.", plural(skipped, "recorded ESXi host"))
		if skipped == 1 {
			why = strings.Replace(why, "their", "its", 1)
		}
	}
	w := formHelp(why)
	w.Wrap = true
	return []ui.Widget{t, w}
}

// suggest is hbSuggest: a draft from the read hosts, VMware or the
// recorded hosts, saved at once.
func (h *HvBuild) suggest(reuse, alone bool) {
	s := h.s
	ex := h.existingMode() && hbObjOf(s["existing"]) != nil && hbStr(hbObjOf(s["existing"]), "kind") == h.mode
	afterDraft := func(text string) func(error, map[string]any) {
		return func(err error, data map[string]any) {
			if err != nil {
				return
			}
			h.plan = hbObjOf(data["plan"])
			if h.plan == nil {
				return
			}
			if alone && ex {
				h.plan["noVmware"] = true
			}
			nodes := hbArr(h.plan, "nodes")
			if ex && h.mode == "takein" && len(nodes) == 1 {
				hbObj(h.plan, "cluster")["enabled"] = true
				h.plan["nodes"] = append(nodes, map[string]any{"name": "", "switches": map[string]any{}, "hostIps": map[string]any{}, "storage": []any{}})
			}
			if !ex && h.mode == "cluster" {
				hbObj(h.plan, "cluster")["enabled"] = true
				if len(nodes) == 1 {
					h.plan["nodes"] = append(nodes, map[string]any{"name": "", "switches": map[string]any{}, "hostIps": map[string]any{}, "storage": []any{}})
				}
			}
			h.dirty = true
			h.renderEditor()
			h.doSave(func(e error) {
				if e == nil {
					h.page = 1
					h.renderEditor()
					h.say(text, false)
				}
			})
		}
	}
	if ex {
		e := hbObjOf(s["existing"])
		what := "with " + strings.Join(hbStrs(e, "names"), ", ")
		if h.mode == "join" {
			cn := hbStr(hbObjOf(e["cluster"]), "name")
			if cn == "" {
				cn = "the cluster"
			}
			what = "to join " + cn
		}
		fromArchive := !alone && h.imp && h.archiveOn()
		body := map[string]any{"cluster": h.cluster, "reuse": reuse && !alone, "existing": true, "noVmware": alone || (h.inv == nil && !fromArchive)}
		if fromArchive {
			body["cluster"], body["archive"] = "", h.picks
		}
		h.post("/api/hvbuild/suggest", body, afterDraft("Drafted "+what+": its switches, VLANs, storage and live migration settings, and the values the reads give. Read nodes to fill in the rest; change anything you like."))
		return
	}
	single, arch := h.mode == "new", h.imp && h.archiveOn()
	var archNames []string
	for _, k := range h.picks {
		for _, r := range h.records {
			if hbStr(r, "key") == k {
				archNames = append(archNames, hbStr(r, "name"))
			}
		}
	}
	srcHost := h.sourceHost
	label := ""
	switch {
	case arch:
		if len(archNames) > 0 {
			srcHost = archNames[0]
		}
		if len(archNames) > 1 {
			label = "the recorded hosts " + strings.Join(archNames, ", ")
		} else {
			label = "the recorded host " + strings.Join(archNames, ", ")
		}
	case single:
		label = h.sourceHost
	case h.cluster != "":
		label = "VMware cluster " + h.cluster
	default:
		label = "the ESXi hosts"
	}
	body := map[string]any{"cluster": h.cluster, "host": "", "reuse": reuse}
	if single || arch {
		body["cluster"] = ""
	}
	if single {
		body["host"] = srcHost
	}
	if arch {
		body["archive"] = h.picks
	}
	text := "Drafted from " + label + ". Type the node names, then Read nodes: it ticks each switch's ports and fills in the rest."
	if reuse {
		text = "Drafted from " + label + " for a rolling conversion: one node per host in stage order, named after it, with its vMotion address. Check the names, then Read nodes: it ticks each switch's ports by MAC address and fills in the rest."
	}
	h.post("/api/hvbuild/suggest", body, afterDraft(text))
}

// doSave is hbSave.
func (h *HvBuild) doSave(done func(error)) {
	if h.plan == nil {
		return
	}
	sent, _ := json.Marshal(h.plan)
	h.post("/api/hvbuild/save", map[string]any{"plan": h.plan}, func(err error, data map[string]any) {
		if err == nil {
			// What was typed while the save ran stays, still to be saved.
			if now, _ := json.Marshal(h.plan); bytes.Equal(now, sent) {
				h.dirty = false
				if p := hbObjOf(data["plan"]); p != nil {
					h.plan = p
				}
			}
			w := hbStr(data, "warning")
			if w == "" {
				h.say("Saved.", false)
			} else {
				h.say(w, true)
			}
			h.renderEditor()
		}
		if done != nil {
			done(err)
		}
	})
}

func (h *HvBuild) openAbout() {
	if h.ctx == nil {
		return
	}
	d := ui.NewDrawer("About Build Hyper-V hosts", aboutBox("hvbuild", formHelp("Choose what to build, set up the servers, then preview each change before applying it.")))
	d.Kind = ui.DrawerFold
	d.Open(h.ctx)
}

// openLog is the Messages fold as a right-side drawer (rule 330).
func (h *HvBuild) openLog() {
	if h.ctx == nil {
		return
	}
	h.logW = openLogDrawer(h.ctx, "Messages", h.api, h.onUI, h.logLines(), func() { h.logW = nil })
}

func (h *HvBuild) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (h *HvBuild) Layout(x *ui.Ctx, rc ui.Rect) {
	h.ctx = x
	h.Bounds = rc
	h.Children[0].Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (h *HvBuild) Paint(x *ui.Ctx, cv ui.Canvas) { ui.PaintChildren(x, cv, &h.Node) }

func (h *HvBuild) Event(*ui.Ctx, *ui.Event) bool { return false }

// Ctx is the context of the last layout, for windows opened from the screen.
func (h *HvBuild) Ctx() *ui.Ctx { return h.ctx }

// BuildFrom is haBuildFrom: Discovered systems' "Build a Hyper-V host from
// it" opens the Start step with those recorded hosts picked (a cluster
// for more than one). The caller switches to this tool.
func (h *HvBuild) BuildFrom(keys []string) {
	h.modeGuess = false
	h.mode = "new"
	if len(keys) > 1 {
		h.mode = "cluster"
	}
	on := true
	h.imp, h.fromArchive, h.reuse = true, &on, false
	h.picks = append([]string(nil), keys...)
	h.renderEditor()
	h.showPage(0)
}

// BuildFromStages is Plan and runbook's "Build Hyper-V hosts from these
// stages": a cluster drafted from the hosts being reused, one node per
// host in stage order (hbMode cluster, import, reuse nodes, hbSuggest).
func (h *HvBuild) BuildFromStages(cluster string) {
	off := false
	h.modeGuess = false
	h.mode, h.imp, h.fromArchive, h.reuse, h.cluster = "cluster", true, &off, true, cluster
	h.renderEditor()
	h.showPage(0)
	h.suggest(true, false)
}
