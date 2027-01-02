package screens

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// VmPlatforms is Discovery > Virtualization Platforms (#tabVmware, the
// 'env' view of vmToolId 'environment'): the target platform at the top
// right, one tab per open connection grouped by platform (vmConnTabs), the
// sign-in sections that fold into one read bar once an inventory is open
// (syncVmReadPanels), the readiness tiles (renderVmSummary) and the
// inventory: a tree with four views at the left and the selected object's
// page with tabs and its Tasks column at the right (renderVmDrawer). The
// inventory's VMs tab is the readiness list with its picks (renderVmTable).
// The model is in disc_vmrel.go, the page builders in disc_vmpages.go, the
// sign-in sections in disc_vmread.go and the inventory in disc_vminv.go.
type VmPlatforms struct {
	ui.Node
	// fast is set on the UI thread while a read runs; the poll goroutine
	// reads it to choose its interval.
	fast atomic.Bool
	// The live utilization watch (disc_vmlive.go): liveWant and liveQuick
	// are set on the UI thread and read by its poll goroutine, with the
	// path and server key it reads.
	liveWant, liveQuick atomic.Bool
	livePath, liveKeyA  atomic.Value
	liveView            jv
	liveViewKey         string
	liveAsked           bool
	liveItems           []*vmLiveItem
	util                vmUtil
	api                 API
	Post                func(func())
	Relayout            func()
	Now                 func() time.Time
	Places              *Places

	// MigrateVMs opens New migration with the VMs ticked (nwStartWithVMs).
	MigrateVMs func(ids []string)
	// ReadServers reads the Windows VMs in Servers (rdReadVMs); nil ids
	// reads every Windows VM that is on.
	ReadServers func(names []string)
	// MoveVMs opens Build & Move's Move VMs tool for a VM.
	MoveVMs func(id string)
	// PrepareVMs opens it for the selected VMs, at their Prepare panel.
	PrepareVMs func(ids []string)
	// SetWave opens Plan and runbook with this VM ticked ("Set its wave").
	SetWave func(id string)
	// Consoles is the app's console window (Jobs.Consoles); unset, the
	// VM page offers no Console.
	Consoles func() *Consoles
	// OpenJobs is asOpenFor: Jobs with a plan's row picked.
	OpenJobs func(plan, planName, key string)
	// OpenVMLog opens a VM's own log window (vmLogButton).
	OpenVMLog func(name string)
	// ToPlans is vmBulkToPlans: Migration plans' new plan with the VMs
	// picked and its name filled; unset, Add to a migration plan is not
	// offered.
	ToPlans func(ids []string, name string)
	// computer and account are /api/state's computerName and
	// signedInAccount (the SQL and DC checks' sign-in).
	computer, account string
	// OpenTidy opens Help > Settings' Move earlier output here.
	OpenTidy func()

	// A finding's ways out (disc_vmways.go): OpenReplicate opens Replicate
	// servers, PrepareVM Move VMs at the VM's Prepare section, GuestFor
	// Prepare and fix up on a VM over the network and OpenConvert Convert
	// disk images on a disk.
	OpenReplicate func()
	PrepareVM     func(id string)
	GuestFor      func(vm, computer string)
	OpenConvert   func(path string)

	// OpenGuest opens Prepare and fix up for a new VM, OpenTool another
	// tool, SignIn the Sign in window and Jobs is the screen whose after-
	// cutover checklist and Roll back this one shows (Move VMs).
	OpenGuest func(vm, host string)
	OpenTool  func(tool string)
	SignIn    func(server, kind string, again, choose bool, done func())
	Jobs      *Jobs
	planSig   string

	// moving is Move VMs (NewMoveVMs, disc_vmmovemode.go).
	moving      bool
	mv          *vmMoveTab
	head        *vmMoveHead
	log         *vmToolLog
	other       vmOtherRuns
	pendingPrep bool

	ctx  *ui.Ctx
	stop chan struct{}

	// roleDetect is /api/state's roleDetect (renderVmServerRoles); vmPf
	// the checks' panel of the VM page shown (renderVmPreflight).
	roleDetect jv
	vmPf       *PreflightPanel
	vmPfID     string
	// st is /api/state's vmware; outRoot its output folder.
	st      jv
	outRoot string
	serial  float64
	loaded  float64
	loading bool
	m       *vmModel
	pg      *vmPg
	invKey  string
	// busy is vmBusy: a post of this screen is on its way.
	busy bool
	// targetLocal is vmTargetLocal (no plan yet).
	targetLocal string

	// The read sections (disc_vmread.go).
	readOpen         bool
	addKind, addFrom string
	switching        bool
	closing          string
	kvmPending       map[string]string
	read             *vmReadUI
	conn             *vmConnTabs
	errLine          *ui.Label
	// asked is a VM another tool asked to show before the inventory was read.
	asked       *vmAsk
	pendingSel  []string
	message     *ui.Label
	readNotice  *vmNotice
	readBar     *ui.Box
	readTop     *ui.Box // the two of them, one under the other
	readBarText *ui.Label
	readToggle  *ui.Button
	result      *ui.Box
	countsTitle *ui.Label
	countsNote  *ui.Label
	counts      *vmCountsW
	target      *ui.Select
	body        *ui.Box
	scroll      *ui.Scroll
	card        *ui.ToolCard
	inv         *vmInv
	emptyNote   *ui.Label
	lastStatus  string
	lastRunning bool
	tidyN       int
	tidyText    *ui.Label
	tidyBtn     *ui.Button
	tidyAsked   bool
}

// NewVmPlatforms builds the screen; Start begins reading.
func NewVmPlatforms(api API) *VmPlatforms { return newVmPlatforms(api, false) }

func newVmPlatforms(api API, moving bool) *VmPlatforms {
	s := &VmPlatforms{api: api, moving: moving, Now: time.Now, targetLocal: "hyperv", kvmPending: map[string]string{}}
	s.m = &vmModel{now: func() time.Time { return s.Now() }, picked: map[string]bool{}}
	s.pg = &vmPg{m: s.m}
	s.pg.live = s.liveCard
	s.pg.ways = s.waysOut
	s.pg.again = s.readClusterAgain
	s.pg.convert = s.convertLink
	s.pg.utilFn = s.utilization
	s.pg.readyMore = s.readyMore
	s.errLine = discError()
	s.target = vmTargetSelect(func(v string) { s.changeTarget(v) })
	tgt := movingToRow(s.target)

	s.conn = newVmConnTabs(s)
	s.message = discHelp("")
	s.readNotice = vmBusyNotice(false)
	s.readBarText = inked(vmText("", 12, ui.WeightNormal, ui.ToneText), "#3d5170")
	s.readBarText.Wrap, s.readBarText.Shrink = true, true
	s.readToggle = ui.SecondaryButton("Change or read again", "", func() {
		s.readOpen = !s.readOpen
		s.render()
	})
	s.readBar = ui.HBox(12, grow(s.readBarText), s.readToggle)
	s.readBar.Align = ui.AlignCenter
	s.readBar.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), Background: x.Theme.Themed(ui.Hex("#f7f9fc"), ui.TwinFill), Padding: ui.Sym(1+6*x.Sp(), 1+10*x.Sp())}
	}
	s.read = newVmReadUI(s)

	s.countsTitle = inked(vmText("Readiness", 13, ui.WeightBold, ui.ToneText), "#1b2942")
	s.countsNote = vmText("", 12, ui.WeightNormal, ui.ToneMuted)
	s.countsNote.Shrink = true
	ch := ui.HBox(10, s.countsTitle, s.countsNote)
	ch.Align = ui.AlignEnd
	ch.Gap = 7
	s.counts = newVmCounts(s)
	s.inv = newVmInv(s)
	s.result = ui.VBox(0, ch, s.counts, s.inv)
	s.result.GapFn = func(x *ui.Ctx, w ui.Widget) float64 {
		if w == s.counts {
			return 10 * x.Sp()
		}
		return 12 * x.Sp()
	}
	s.result.Hidden = true
	s.emptyNote = discHelp("")
	s.emptyNote.Hidden = true

	s.log = newVMToolLog(s.api, s.onUI, s.relayout, func() *ui.Ctx { return s.ctx })
	s.log.OpenWhole = func() {
		if s.OpenVMLog != nil {
			s.OpenVMLog("")
		}
	}
	s.readTop = ui.VBox(0, s.readNotice, s.readBar)
	s.body = ui.VBox(8, s.conn, s.message, s.readTop, s.read.box, s.result, s.log.Link)
	s.body.GapFn = func(x *ui.Ctx, w ui.Widget) float64 {
		switch {
		case w == s.readTop:
			return 0
		case w == s.result:
			return 12 * x.Sp()
		}
		return 8 * x.Sp()
	}
	s.scroll = ui.NewScroll(s.body)
	if moving {
		s.head = s.buildMoveHead()
		s.body.Children = []ui.Widget{s.message, s.head.busy, s.head.intro, s.result, s.head.log.Link}
		s.card = ui.NewToolCard("Move VMs", s.openMoveAbout, s.errLine, s.scroll)
	} else {
		s.card = ui.NewToolCard("Virtualization Platforms", s.openAbout, s.errLine, s.scroll)
	}
	s.card.SetFoot(s.log.Bar)
	s.card.AddHead(tgt)
	s.card.Grow = 1
	s.Children = []ui.Widget{s.card}
	s.Grow = 1

	s.pg.open = func(ref vmRef, tab string) { s.inv.openRef(ref, tab, true) }
	s.pg.tab = func(id string) { s.inv.showTab(id) }
	s.pg.fold = func(title string, body ui.Widget) { s.openFold(title, body) }
	s.pg.list = func() ui.Widget { return s.inv.list }
	s.pg.target = func(t string) { s.target.Value = t; s.changeTarget(t) }
	s.render()
	return s
}

func (s *VmPlatforms) onUI(fn func()) {
	if s.Post != nil {
		s.Post(fn)
	} else {
		fn()
	}
}

func (s *VmPlatforms) relayout() {
	if s.Relayout != nil {
		s.Relayout()
	} else if s.ctx != nil && s.ctx.UI != nil {
		s.ctx.UI.Layout()
	}
}

// Start reads the state now and every 5 s, or every 1.5 s while a read
// runs; a new inventory serial reads the inventory.
func (s *VmPlatforms) Start() {
	if s.stop != nil {
		return
	}
	s.stop = make(chan struct{})
	discLoop(s.stop, func() time.Duration {
		if s.fast.Load() {
			return 1500 * time.Millisecond
		}
		return 5 * time.Second
	}, s.load)
	discLoop(s.stop, s.liveEvery, s.liveLoop)
	if s.moving {
		s.startMove()
		return
	}
	if !s.tidyAsked {
		s.tidyAsked = true
		go s.loadTidy()
	}
}

// Know reads the inventory once for a screen that asks what is in it, when
// this one was never opened.
func (s *VmPlatforms) Know() {
	if s.st == nil {
		go s.load()
	}
}

// Stop ends the reading.
func (s *VmPlatforms) Stop() {
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
		s.stopMove()
	}
}

type vmStateOut struct {
	Vmware            json.RawMessage `json:"vmware"`
	DefaultOutputRoot string          `json:"defaultOutputRoot"`
	ComputerName      string          `json:"computerName"`
	SignedInAccount   string          `json:"signedInAccount"`
	RoleDetect        json.RawMessage `json:"roleDetect"`
	vmOtherRuns
}

func (s *VmPlatforms) load() {
	var out vmStateOut
	err := discGet(s.api, "/api/state", &out)
	s.onUI(func() {
		if err != nil {
			discSay(s.errLine, err.Error())
		} else {
			discSay(s.errLine, "")
			s.computer, s.account = out.ComputerName, out.SignedInAccount
			s.other = out.vmOtherRuns
			if h := s.read.hvSign; h.st.SignedInAccount != s.account || h.st.ComputerName != s.computer {
				h.st = SignInState{ComputerName: s.computer, SignedInAccount: s.account}
				h.apply()
			}
			s.roleDetect = jvParse(out.RoleDetect)
			if s.vmPf != nil {
				s.vmPf.Update()
			}
			s.applyState(jvParse(out.Vmware), out.DefaultOutputRoot)
			if s.inv != nil && s.inv.pf != nil {
				s.inv.pf.Update()
			}
		}
		s.relayout()
	})
}

// applyState is renderVMware's part for this view.
func (s *VmPlatforms) applyState(v jv, root string) {
	if v == nil {
		v = jv{}
	}
	s.st, s.m.state, s.m.records = v, v, nil
	if root != "" {
		s.outRoot = root
		s.read.setRoot(root)
	}
	serial := v.n("inventorySerial")
	if serial != s.loaded && !s.loading {
		s.loadInventory(serial)
	}
	// A read that ended reads the tidy count again (it may have written).
	running := v.b("running")
	if s.lastRunning && !running && !s.moving {
		go s.loadTidy()
	}
	s.lastRunning = running
	s.render()
}

// loadInventory is loadVmInventory.
func (s *VmPlatforms) loadInventory(serial float64) {
	s.loading = true
	go func() {
		var raw json.RawMessage
		err := discGet(s.api, "/api/vmware/inventory", &raw)
		s.onUI(func() {
			s.loading = false
			s.loaded = serial
			if err != nil {
				discSay(s.errLine, err.Error())
				s.relayout()
				return
			}
			d := jvParse(raw)
			if d.has("serial") {
				s.loaded = d.n("serial")
			}
			s.setInventory(d.o("inventory"), d.o("plan"), d.sa("attention"))
			s.relayout()
		})
	}()
}

// setInventory takes a newly read inventory (vmInvRefresh).
func (s *VmPlatforms) setInventory(inv, plan jv, attention []string) {
	m := s.m
	m.inv, m.plan, m.attention, m.rel = inv, plan, attention, nil
	if plan != nil && plan.s("target") != "" {
		s.targetLocal = plan.s("target")
	}
	m.target = s.targetLocal
	key := ""
	if inv != nil {
		key = strings.Join([]string{inv.s("server"), inv.s("serverType"), inv.s("collectedAt")}, "|")
	}
	fresh := key != s.invKey
	if fresh {
		s.invKey = key
		s.readOpen = false
		m.picked = map[string]bool{}
	}
	if inv != nil && m.plans == nil {
		s.ensurePlans()
	}
	s.inv.refresh(fresh)
	s.render()
	s.settleAsk(true)
	if s.pendingSel != nil && inv != nil {
		s.SelectVMs(s.pendingSel)
	}
}

// ensurePlans is vmEnsurePlans: the plans say which VMs were cut over.
func (s *VmPlatforms) ensurePlans() {
	go func() {
		var raw json.RawMessage
		if err := discGet(s.api, "/api/plans", &raw); err != nil {
			// PlansMoved asks again at Jobs' next read.
			s.onUI(func() { s.planSig = "" })
			return
		}
		s.onUI(func() {
			s.m.plans = jvParse(raw)
			if s.m.plans == nil {
				s.m.plans = jv{}
			}
			s.inv.refresh(false)
			s.relayout()
		})
	}()
}

// changeTarget is changeVmTarget: a plan keeps the target.
func (s *VmPlatforms) changeTarget(t string) {
	if t == s.m.tgt() {
		return
	}
	s.targetLocal, s.m.target = t, t
	if s.m.plan != nil {
		s.m.plan["target"] = t
		s.savePlan("Plan saved for " + vmTargetName(t) + ".")
	}
	s.inv.refresh(false)
	s.render()
}

// savePlan is saveVmPlan: the plan, then the server's sizing back.
func (s *VmPlatforms) savePlan(ok string) {
	plan := s.m.plan
	s.postTo("/api/vmware/plan", map[string]any{"plan": map[string]any(plan)}, s.inv.listMsg, func(err error, d jv) {
		if err != nil {
			return
		}
		if p := d.o("plan"); p != nil {
			s.m.plan = p
		}
		if w := d.s("warning"); w != "" {
			s.inv.say(w, true)
		} else {
			s.inv.say(ok, false)
		}
		s.inv.refresh(false)
		s.render()
	})
}

// postTo is vmPost: one post at a time, its error in status.
func (s *VmPlatforms) postTo(path string, body map[string]any, status *ui.Label, done func(err error, d jv)) {
	if s.busy {
		return
	}
	s.busy = true
	if status != nil {
		discSay(status, "")
	}
	s.render()
	go func() {
		var raw json.RawMessage
		err := discPost(s.api, path, body, &raw)
		s.onUI(func() {
			s.busy = false
			d := jvParse(raw)
			if err != nil {
				if eb, ok := err.(interface{ ErrBody() []byte }); ok && d == nil {
					d = jvParse(eb.ErrBody())
				}
				if status != nil {
					status.Tone = ui.ToneBad
					discSay(status, err.Error())
				}
			}
			if d == nil {
				d = jv{}
			}
			if done != nil {
				done(err, d)
			}
			s.render()
			s.relayout()
		})
	}()
}

// markRunning is vmMarkRunning: the read shows at once.
func (s *VmPlatforms) markRunning(action, status, message string) {
	if s.st == nil {
		s.st = jv{}
		s.m.state, s.m.records = s.st, nil
	}
	s.st["running"], s.st["action"], s.st["status"], s.st["message"] = true, action, status, message
	s.render()
}

func (s *VmPlatforms) running() bool { return s.st.b("running") }

// readAction is vmReadActions: the reads of this view.
func vmIsReadAction(a string) bool {
	return a == "connect" || a == "hyperv" || a == "kvmread" || a == "open"
}

// render is renderVMware's part for this view.
func (s *VmPlatforms) render() {
	v := s.st
	if v == nil {
		v = jv{}
	}
	s.fast.Store(v.b("running") || s.busy || s.loading)
	msg := v.s("message")
	s.message.Tone = ui.ToneMuted
	if v.s("status") == "connectfailed" {
		s.message.Tone = ui.ToneBad
	}
	discSay(s.message, msg)
	s.target.Disabled = s.busy || v.b("running")
	// Another VMware step that is not a read holds the reads.
	why, tool := "", ""
	if v.b("running") && !vmIsReadAction(v.s("action")) {
		why = "Another step is running: " + vmBusyName(v.s("action")) + ". Reading waits until it ends; Servers and the reports below stay available."
		tool = vmActionTool(v.s("action"))
	}
	open := s.OpenTool
	if tool == "environment" {
		open = nil
	}
	s.readNotice.show(why, "Open it", tool, open)
	if s.moving {
		s.renderSummary()
		s.renderMove()
		return
	}
	s.log.sync(v.b("running"), v.s("action"), v.b("cancelRequested"), vmLogLines(v))
	s.syncPanels()
	s.renderSummary()
	s.read.sync()
}

// syncPanels is syncVmReadPanels.
func (s *VmPlatforms) syncPanels() {
	v, inv := s.st, s.m.inv
	if v == nil {
		v = jv{}
	}
	conns := s.connList()
	var active jv
	for _, c := range conns {
		if c.b("active") {
			active = c
		}
	}
	if s.addKind != "" && (inv == nil || active != nil && active.s("server") != s.addFrom) {
		s.addKind = ""
	}
	must := inv == nil || v.b("running") && vmIsReadAction(v.s("action")) || v.o("certificate") != nil || v.s("status") == "connectfailed"
	open := must || s.readOpen || s.addKind != ""
	s.readBar.Hidden = inv == nil || must || s.addKind != ""
	s.read.box.Hidden = !open
	kind := s.addKind
	if kind == "" && inv != nil && active != nil {
		kind = active.s("kind")
	}
	switch {
	case v.o("certificate") != nil || v.s("status") == "connectfailed" || v.b("running") && v.s("action") == "connect":
		kind = ""
		if inv != nil {
			kind = "vsphere"
		}
	case v.b("running") && v.s("action") == "hyperv":
		kind = ""
		if inv != nil {
			kind = "hyperv"
		}
	case v.b("running") && v.s("action") == "kvmread":
		kind = ""
		if inv != nil {
			kind = "kvm"
		}
	}
	s.read.setKind(kind)
	if s.readOpen {
		s.readToggle.Text = "Hide"
	} else {
		s.readToggle.Text = "Change or read again"
	}
	if inv != nil {
		hv := inv.s("serverType") == "Hyper-V host"
		kt := ""
		if vmKvmTypes[inv.s("serverType")] {
			kt = inv.s("serverType") + " "
		}
		lead := kt
		if hv {
			lead = "Hyper-V host "
		}
		t := lead + inv.s("server")
		if v.s("account") != "" && !hv {
			t += " as " + v.s("account")
		}
		if w := s.m.readAt(); w != "" {
			t += ", read " + w
		}
		root := s.read.out.Value
		if root == "" {
			root = "the output folder"
		}
		s.readBarText.Text = t + ". Reports are saved in " + root + "."
	}
	s.conn.sync(conns)
}

var vmKvmTypes = map[string]bool{"Proxmox VE": true, "KVM host": true, "Nutanix AHV": true, "Scale HyperCore": true}

// connList is vmConnList.
func (s *VmPlatforms) connList() []jv {
	var list []jv
	for _, c := range s.st.a("connections") {
		if c.s("server") != "" {
			list = append(list, c)
		}
	}
	if len(list) == 0 && s.m.inv != nil {
		inv := s.m.inv
		kind := "vsphere"
		if inv.s("serverType") == "Hyper-V host" {
			kind = "hyperv"
		}
		list = []jv{{"server": inv.s("server"), "kind": kind, "serverType": inv.s("serverType"), "active": true, "vms": float64(len(inv.a("vms"))), "hosts": float64(len(inv.a("hosts")))}}
	}
	return list
}

// renderSummary is renderVmSummary: the tiles over the inventory.
func (s *VmPlatforms) renderSummary() {
	sum := s.st.o("summary")
	s.result.Hidden = sum == nil && s.m.inv == nil
	if s.result.Hidden {
		return
	}
	m := s.m
	c := map[string]int{}
	if m.inv != nil {
		c = m.statusCounts()
	} else {
		for _, x := range sum.a("readiness") {
			if x.s("target") == m.tgt() {
				c["ready"], c["review"], c["blocked"], c["skip"] = x.i("ready"), x.i("review"), x.i("blocked"), x.i("skip")
			}
		}
		c["all"] = c["ready"] + c["review"] + c["blocked"] + c["skip"]
	}
	hosts, clusters, lic := sum.i("hosts"), sum.i("clusters"), 0
	if m.inv != nil {
		hosts, clusters, lic = len(m.inv.a("hosts")), 0, len(m.inv.a("licenses"))
		for _, cl := range m.relations().clusters {
			if cl.cluster != nil {
				clusters++
			}
		}
	}
	s.countsTitle.Text = "Readiness for " + vmTargetName(m.tgt())
	s.countsNote.Text = ""
	if c["skip"] > 0 {
		stays := " VMware system VMs stay"
		if c["skip"] == 1 {
			stays = " VMware system VM stays"
		}
		s.countsNote.Text = vmPlural(c["all"]-c["skip"], "VM") + " to move; " + formatCount(c["skip"]) + stays + " behind."
	}
	sub := []string{}
	if clusters > 0 {
		sub = append(sub, vmPlural(clusters, "cluster"))
	}
	if lic > 0 {
		sub = append(sub, vmPlural(lic, "license"))
	}
	s.counts.hosts, s.counts.hostsSub, s.counts.c = hosts, strings.Join(sub, ", "), c
	s.counts.filter = s.inv.filter
	if s.target.Value != m.tgt() {
		s.target.Value = m.tgt()
	}
}

// loadTidy is outTidyLoad: earlier output outside the output folder.
func (s *VmPlatforms) loadTidy() {
	var v outTidyView
	err := discGet(s.api, "/api/output-root/tidy", &v)
	s.onUI(func() {
		if err != nil {
			s.read.tidyFailed()
		} else {
			s.tidyN = v.count()
			var places []string
			for _, f := range v.Folders {
				if len(f.Items) > 0 {
					places = append(places, tidyPlace(f.Folder))
				}
			}
			s.read.setTidy(s.tidyN, strings.Join(places, " and "))
		}
		s.relayout()
	})
}

func (s *VmPlatforms) openAbout() {
	if s.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	dr := ui.NewDrawer("About Virtualization Platforms", aboutBox("environment",
		discHelp("Reads vCenter Server, ESXi, Hyper-V hosts and clusters, Proxmox VE, KVM, Nutanix Prism Central and Scale HyperCore: hosts, clusters, storage, networks, licenses and every VM with its disks, adapters and snapshots, and checks each VM's readiness for the platform it moves to."),
		discHelp("Each connection opens in a tab of its own; switching tabs reads nothing again. Nothing on any platform is changed by reading it. The readiness and discovery reports are saved in the output folder, in a folder for each server."), s.rolesBox()), closeBtn)
	closeBtn.OnClick = dr.Open(s.ctx)
}

// openFold is a right-side drawer for a fold (rule 330).
func (s *VmPlatforms) openFold(title string, body ui.Widget) {
	if s.ctx == nil {
		return
	}
	closeBtn := ui.SecondaryButton("Close", "", nil)
	dr := ui.NewDrawer(title, body, closeBtn)
	closeBtn.OnClick = dr.Open(s.ctx)
}

// openKind is openKind: the server opens a report or folder.
func (s *VmPlatforms) openKind(kind string) {
	go func() {
		var raw json.RawMessage
		err := discPost(s.api, "/api/open", map[string]any{"kind": kind}, &raw)
		if err != nil {
			s.onUI(func() { discSay(s.errLine, err.Error()); s.relayout() })
		}
	}()
}

func (s *VmPlatforms) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (s *VmPlatforms) Layout(x *ui.Ctx, rc ui.Rect) {
	s.ctx = x
	s.Bounds = rc
	s.readTop.Hidden = s.readNotice.Hidden && s.readBar.Hidden
	// The page's card sits 8 px below the top bar and 7 px after the rail,
	// as every other tool's does (#tabVmware at 51,48).
	rc = rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7})
	s.card.Layout(x, rc)
}

func (s *VmPlatforms) Paint(x *ui.Ctx, c ui.Canvas) { ui.PaintChildren(x, c, &s.Node) }

func (s *VmPlatforms) Event(*ui.Ctx, *ui.Event) bool { return false }

// ---- The readiness tiles (.vm-counts).

type vmCountsW struct {
	ui.Node
	s        *VmPlatforms
	hosts    int
	hostsSub string
	c        map[string]int
	filter   string
	rects    []ui.Rect
	keys     []string
	hover    int
}

func newVmCounts(s *VmPlatforms) *vmCountsW {
	w := &vmCountsW{s: s, hover: -1, c: map[string]int{}}
	w.Focusable, w.Label = true, "Hosts, and VMs by readiness"
	return w
}

var vmCountTiles = [][3]string{{"all", "All VMs", ""}, {"blocked", "Blocked", "blocked"}, {"review", "Review first", "review"}, {"ready", "Ready", "ready"}, {"skip", "Not moved", "skip"}}

// TipAt is the title of the tile under p.
func (w *vmCountsW) TipAt(p ui.Point) string {
	for i, r := range w.rects {
		if r.Contains(p) {
			return map[string]string{"hosts": "Open every host with its hardware, licensing, network, storage and VMs", "skip": "vCenter, vCLS and other VMware system VMs stay behind"}[w.keys[i]]
		}
	}
	return ""
}

func (w *vmCountsW) tiles(x *ui.Ctx) ([]string, []float64) {
	keys := []string{"hosts"}
	f := x.Theme.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	sf := x.Theme.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	pad := 24*x.Sp() + 2
	hw := x.Measure(f, "Hosts").W + pad
	if w.hostsSub != "" {
		if sw := x.Measure(sf, w.hostsSub).W + pad; sw > hw {
			hw = sw
		}
	}
	if hw < 96 {
		hw = 96
	}
	ws := []float64{hw}
	for _, t := range vmCountTiles {
		if t[0] == "skip" && w.c["skip"] == 0 && w.filter != "skip" {
			continue
		}
		keys = append(keys, t[0])
		tw := x.Measure(f, t[1]).W + pad
		if tw < 96 {
			tw = 96
		}
		ws = append(ws, tw)
	}
	return keys, ws
}

func (w *vmCountsW) Measure(x *ui.Ctx, avail ui.Size) ui.Size {
	h := 2 + 12*x.Sp() + x.FzSize(18, 10.5)*1.2 + x.FzSize(12, 10.5)*1.45
	if w.hostsSub != "" {
		h += x.FzSize(11, 10.5) * 1.45
	}
	return ui.Size{W: avail.W, H: h}
}

func (w *vmCountsW) Layout(x *ui.Ctx, r ui.Rect) {
	w.Bounds = r
	keys, ws := w.tiles(x)
	w.keys, w.rects = keys, w.rects[:0]
	at := r.X
	for i, k := range keys {
		w.rects = append(w.rects, ui.Rect{X: at, Y: r.Y, W: ws[i], H: r.H})
		at += ws[i] + 8*x.Sp()
		if k == "hosts" {
			at += 10 * x.Sp()
		}
	}
}

var vmCountTone = map[string]ui.Color{"blocked": ui.Hex("#a33b3b"), "review": ui.Hex("#8a5612"), "ready": ui.Hex("#1d6b43"), "skip": ui.Hex("#596b80"), "all": ui.Hex("#1b2942"), "hosts": ui.Hex("#1d4ed8")}

func (w *vmCountsW) Paint(x *ui.Ctx, c ui.Canvas) {
	th := x.Theme
	f := th.SansFont(x.FzSize(12, 10.5), ui.WeightNormal)
	nf := th.SansFont(x.FzSize(18, 10.5), ui.WeightBold)
	sf := th.SansFont(x.FzSize(11, 10.5), ui.WeightNormal)
	for i, k := range w.keys {
		r := w.rects[i]
		fill, line := ui.Hex("#ffffff"), ui.Hex("#dbe3ed")
		if k == "hosts" {
			fill, line = ui.Hex("#f5f8fd"), ui.Hex("#c9d6ea")
		}
		on := k != "hosts" && (w.filter == k || w.filter == "" && k == "all")
		if i == w.hover {
			line = ui.Hex("#9fb4d4")
		}
		if on {
			fill = ui.Hex("#f7faff")
		}
		c.FillRoundRect(r, 9, th.Themed(fill, ui.TwinFill))
		if on {
			c.StrokeRoundRect(r, 9, 2, th.Themed(ui.Hex("#2563eb"), ui.TwinText))
		} else {
			c.StrokeRoundRect(r, 9, 1, th.Themed(line, ui.TwinFill))
		}
		n, label := 0, ""
		if k == "hosts" {
			n, label = w.hosts, "Hosts"
		} else {
			n = w.c[k]
			for _, t := range vmCountTiles {
				if t[0] == k {
					label = t[1]
				}
			}
		}
		col := vmCountTone[k]
		// A button's lines stand in its middle.
		px, nh, lh, sh := r.X+1+12*x.Sp(), nf.Size*1.2, f.Size*1.45, 0.0
		if k == "hosts" && w.hostsSub != "" {
			sh = sf.Size * 1.45
		}
		y := r.Y + (r.H-nh-lh-sh)/2
		ui.TextCentered(c, nf, th.Themed(col, ui.TwinText), px, ui.Rect{X: px, Y: y, W: r.W, H: nh}, formatCount(n))
		ui.TextCentered(c, f, th.Themed(ui.Hex("#52647c"), ui.TwinText), px, ui.Rect{X: px, Y: y + nh, W: r.W, H: lh}, label)
		if k == "hosts" { // the thin line before the VMs (.vm-count.hosts::after)
			c.FillRect(ui.Rect{X: r.Right() + 9, Y: r.Y + 7, W: 1, H: r.H - 14}, th.Themed(ui.Hex("#dbe3ed"), ui.TwinFill))
		}
		if k == "hosts" && w.hostsSub != "" {
			ui.TextCentered(c, sf, th.Themed(ui.Hex("#596b80"), ui.TwinText), px, ui.Rect{X: px, Y: y + nh + lh, W: r.W, H: sh}, w.hostsSub)
		}

	}
}

func (w *vmCountsW) at(p ui.Point) int {
	for i, r := range w.rects {
		if r.Contains(p) {
			return i
		}
	}
	return -1
}

func (w *vmCountsW) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		h := w.at(e.Pos)
		if h != w.hover {
			w.hover = h
			if h >= 0 {
				w.Cursor = ui.CursorHand
			} else {
				w.Cursor = 0
			}
			x.Invalidate()
		}
	case ui.MouseUp:
		if i := w.at(e.Pos); i >= 0 {
			w.pick(w.keys[i])
			return true
		}
	}
	return false
}

// pick is the tiles' click: Hosts opens the inventory's Hosts tab; a
// readiness tile filters the VM list and shows it.
func (w *vmCountsW) pick(k string) {
	inv := w.s.inv
	if k == "hosts" {
		inv.view = "hosts"
		inv.objTab["root"] = "hosts"
		inv.openRef(vmRef{kind: "root"}, "", true)
		return
	}
	if k == "all" {
		k = ""
	}
	inv.setFilter(k)
	inv.objTab["root"] = "vms"
	inv.openRef(vmRef{kind: "root"}, "vms", true)
}

// openOutputTidy is outTidyOpen from this tool's Move earlier output
// here…: Help > Settings' own window for it (Settings.openTidy), over this
// page, with a Settings built for it but not shown.
func (s *VmPlatforms) openOutputTidy() {
	x := s.ctx
	if x == nil || x.UI == nil {
		return
	}
	post := s.Post
	if post == nil {
		post = func(f func()) { f() }
	}
	st := &Settings{api: s.api, post: post, x: x, panels: map[string]*setPanel{}, gen: map[string]*ui.Select{}, genHint: map[string]*ui.Label{}}
	st.build()
	st.get("/api/output-root/tidy", func(raw json.RawMessage, err error) {
		if err != nil {
			discSay(s.read.outStatus, err.Error())
			s.relayout()
			return
		}
		v := &outTidyView{}
		_ = readJSON(raw, v)
		st.tidy = v
		st.tidyShow()
		st.openTidy()
	})
}

// InventoryID is the id of a VM in the inventory read here (vaInvVM): by its
// own id, else by its name or the id its cutover recorded. The old VM is
// renamed after a move, so the name alone does not find it. "" for none.
func (s *VmPlatforms) InventoryID(id, name, moved string) string {
	if s.m == nil || s.m.inv == nil {
		return ""
	}
	if id != "" {
		for _, v := range s.m.vms() {
			if v.s("id") == id {
				return id
			}
		}
	}
	for _, v := range s.m.vms() {
		if name != "" && strings.EqualFold(v.s("name"), name) || moved != "" && v.s("id") == moved {
			return v.s("id")
		}
	}
	return ""
}

// InventoryVM is the VM of the inventory read here with this id or name.
func (s *VmPlatforms) InventoryVM(name string) (jv, bool) {
	if s.m == nil || s.m.inv == nil || name == "" {
		return jv{}, false
	}
	for _, v := range s.m.vms() {
		if v.s("id") == name {
			return v, true
		}
	}
	for _, v := range s.m.vms() {
		if strings.EqualFold(v.s("name"), name) {
			return v, true
		}
	}
	return jv{}, false
}

// SourceConsole is the console of that VM; why says what keeps it from
// opening (consoleVmWhy), so its button shows grayed with the reason.
func (s *VmPlatforms) SourceConsole(name string) (t ConsoleTarget, why string, ok bool) {
	v, ok := s.InventoryVM(name)
	if !ok || v.b("template") {
		return ConsoleTarget{}, "", false
	}
	t = s.consoleTarget(v)
	if p := strings.ToLower(v.s("powerState")); p != "" && p != "poweredon" && p != "running" {
		on := "vmware"
		if v.s("source") == "hyperv" {
			on = "hyperv"
		}
		why = v.s("name") + " is not running, so it has no console. Start it on " + cnPlatformName(on) + " first."
	}
	return t, why, true
}

// vmAsk is a VM another tool asked to show, until the inventory is read.
type vmAsk struct{ id, name, tab string }

// OpenVMNamed shows a VM's page (Jobs' Open VM). name is the VM's own, where
// the caller knows it: an id can belong to another VM on another server.
func (s *VmPlatforms) OpenVMNamed(id, name string) { s.ask(vmAsk{id: id, name: name}) }

// ask opens the VM at once. One that the inventory here doesn't hold never
// leaves another VM's page open, with that VM's actions on it (rule 675); the
// state is read once more first, since a newer read may hold it.
func (s *VmPlatforms) ask(a vmAsk) {
	s.asked = &a
	if s.inv == nil || s.m.inv == nil || s.settleAsk(false) {
		return
	}
	s.inv.openRoot()
	s.relayout()
	go func() {
		s.load()
		s.onUI(func() { s.settleAsk(true) })
	}()
}

// settleAsk opens the VM asked for, or, with last, says that the read doesn't
// hold it. It reports whether nothing is asked any more.
func (s *VmPlatforms) settleAsk(last bool) bool {
	a := s.asked
	if a == nil || s.inv == nil || s.m.inv == nil {
		return a == nil
	}
	if vm := s.m.find(a.id); a.id != "" && vm != nil && (a.name == "" || vmSameName(vm, a.name)) {
		s.asked = nil
		s.inv.openRef(vmRef{kind: "vm", id: a.id}, a.tab, true)
		s.relayout()
		return true
	}
	if !last || s.loading {
		return false
	}
	s.asked = nil
	s.inv.openRoot()
	text := firstNonEmpty(a.name, "That VM") + " is not in the last read of " + firstNonEmpty(s.m.inv.s("server"), "this server") + ". Read the server it runs on now, then open it again."
	if s.ctx != nil && s.ctx.UI != nil && s.ctx.UI.Notice != nil {
		s.ctx.UI.Notice(text, true)
	} else {
		discSay(s.errLine, text)
	}
	s.relayout()
	return true
}

// vmSameName is vmSameName: the VM or its guest goes by name, also after it
// was renamed around it.
func vmSameName(vm jv, name string) bool {
	n := strings.ToLower(name)
	for _, k := range []string{"name", "guestHostName"} {
		if x := strings.ToLower(vm.s(k)); x != "" && (strings.Contains(x, n) || strings.Contains(n, x)) {
			return true
		}
	}
	return false
}

// OpenObject is vmDrawerOpen: shows an object's page in the inventory and
// reveals it in the tree (the command palette's Open VM and Open host).
func (s *VmPlatforms) OpenObject(ref vmRef) {
	if s.inv == nil || s.m.inv == nil {
		return
	}
	s.inv.openRef(ref, "", true)
	s.relayout()
}

// KeyParts are the counts.
func (w *vmCountsW) KeyParts() []ui.Rect { return w.rects }
