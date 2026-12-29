package screens

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// VmPlan is Move VMs' Plan and runbook (#vmViewPlan, tool "plan"): the
// migration scenario, the new cluster's size, the rolling stages, the
// network and storage maps, the waves and the runbook. It reads
// /api/vmware/inventory (inventory, plan, sizing, rolling, scenarios),
// edits the plan in place as the page does, and saves it with
// POST /api/vmware/plan.
type VmPlan struct {
	ui.Node
	api      API
	Post     func(func())
	Relayout func()
	Now      func() time.Time
	// OpenTool opens another tool (plans, movevms).
	OpenTool func(tool string)
	// OpenVMLog opens the whole log window (openVmLog).
	OpenVMLog func(name string)
	busyBox   *vmNotice
	log       *vmToolLog
	// BuildFromStages opens Build Hyper-V hosts drafted from the stages.
	BuildFromStages func(cluster string)
	// AddToPlan is vmBulkToPlans: Migration plans with these VMs ticked
	// and the wave's name.
	AddToPlan func(ids []string, name string)
	// MoveVMs is "Prepare or move these VMs": Move VMs with them selected.
	MoveVMs func(ids []string)

	ctx  *ui.Ctx
	stop chan struct{}

	m         *vmModel
	sizing    jv
	rolling   jv
	scenarios []jv
	v         jv // /api/state's vmware
	running   bool
	serial    float64
	loaded    bool
	loading   bool
	dirty     bool
	busy      bool
	bulkMsg   string
	bulkBad   bool
	invKey    string
	pendingVM string

	target   *ui.Select
	card     *ui.ToolCard
	empty    *ui.Box
	content  *ui.Box
	scroll   *ui.Scroll
	errLine  *ui.Label
	message  *ui.Label // #vmwareMessage, the last read
	status   *ui.Label
	dirtyLbl *ui.Label

	scenarioBox *ui.Box
	capTitle    *ui.Label
	capHelp     *ui.Label
	capGrid     *dxGrid
	capFields   []*ui.TextField
	capAuto     *ui.Checkbox
	sizingBox   *ui.Box
	stagesSec   *ui.Box
	stagesBox   *ui.Box
	stagesSum   *ui.Label
	keepWaves   *ui.Checkbox
	rollingBox  *ui.Box
	mapsBox     *ui.Box
	waveSize    *ui.TextField
	waveReset   *ui.Checkbox
	waveSearch  *ui.TextField
	waveSum     *ui.Label
	bulkBox     *ui.Box
	board       *dxGrid
	stageHandle []*ui.ReorderHandle
	stageCards  []ui.Widget
	waveHandle  []*ui.ReorderHandle
	waveCards   []ui.Widget

	saveB, suggestB, runbookB *ui.Button
	openB                     []*ui.Button
	tableDr                   *ui.Drawer
}

var vmCapacityFields = []struct {
	key, label string
	whole      bool
}{
	{"nodes", "Nodes", true}, {"coresPerNode", "Cores per node", true}, {"memoryGbPerNode", "Memory per node (GB)", true},
	{"usableStorageTb", "Usable storage (TB)", false}, {"reserveNodes", "Nodes kept free", true}, {"maxVcpuPerCore", "Most vCPU per core", false},
	{"reservedMemoryGbPerNode", "Memory kept for the host (GB)", true},
}

var vmScenarioFallback = []jv{
	{"id": "new", "name": "New hardware", "when": "The new platform runs on servers that are not running the source today. Describe them in New cluster size.", "kinds": []any{"cluster", "cloud", "physical"}},
	{"id": "rolling", "name": "Reuse the existing hosts (rolling, one host at a time)", "when": "The source hosts themselves become the new platform. Each stage empties one host onto the others, rebuilds it and moves a wave of VMs onto the hosts rebuilt so far.", "kinds": []any{"cluster"}},
}

// vmTargetKind is vmTargetInfo(target).kind.
func vmTargetKind(t string) string {
	switch t {
	case "azure", "aws":
		return "cloud"
	case "physical":
		return "physical"
	}
	return "cluster"
}

// NewVmPlan builds the view.
func NewVmPlan(api API) *VmPlan {
	p := &VmPlan{api: api, Now: time.Now}
	p.m = &vmModel{now: func() time.Time { return p.Now() }, picked: map[string]bool{}, target: "hyperv"}
	p.build()
	return p
}

func (p *VmPlan) onUI(fn func()) {
	if p.Post != nil {
		p.Post(fn)
	} else {
		fn()
	}
}

func (p *VmPlan) relayout() {
	if p.Relayout != nil {
		p.Relayout()
	} else if p.ctx != nil && p.ctx.UI != nil {
		p.ctx.UI.Layout()
		p.ctx.Invalidate()
	}
}

// vpSection is .migrate-section: a bordered white section with its title.
func vpSection(title *ui.Label, kids ...ui.Widget) *ui.Box {
	head := ui.VBox(2.8, title)
	for len(kids) > 0 {
		l, ok := kids[0].(*ui.Label)
		if !ok {
			break // the lines of help belong to the title
		}
		head.Children, kids = append(head.Children, l), kids[1:]
	}
	b := ui.VBox(5.6, append([]ui.Widget{head}, kids...)...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		if x.ViewH() <= 720 {
			return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
		}
		return ui.Style{Background: x.Theme.Themed(ui.Hex("#ffffff"), ui.TwinFill), Border: x.Theme.Themed(ui.Hex("#dbe3ed"), ui.TwinFill), BorderW: 1, Radius: 10, Padding: ui.Insets{Top: 1 + 12*x.Sp(), Right: 1 + 14*x.Sp(), Bottom: 1 + 12*x.Sp(), Left: 1 + 14*x.Sp()}}
	}
	return b
}

func vpTitle(s string) *ui.Label {
	return inked(vmText(s, 14, ui.WeightBold, ui.ToneText), "#1b2942")
}

func vpHelp(s string) *ui.Label {
	l := vmText(s, 12, ui.WeightNormal, ui.ToneMuted)
	l.Wrap = true
	return l
}

func vpField(value, label string, w float64, onChange func(string)) *ui.TextField {
	f := ui.NewTextField("", nil)
	f.Search, f.Height, f.Label = false, 28, label
	if w > 0 {
		f.FixedW = w
	}
	f.SetValue(value)
	f.OnChange = onChange
	return f
}

func (p *VmPlan) build() {
	p.target = vmTargetSelect(func(v string) { p.changeTarget(v) })
	tgt := movingToRow(p.target)

	p.errLine = discError()
	p.message = bodyText("", 12, ui.WeightNormal, "#52647c")
	p.message.Hidden = true
	p.empty = dashedNote(dashedText("Read a vCenter or ESXi inventory, or open a saved one, to plan the move."))
	p.busyBox = vmBusyNotice(true)
	p.log = newVMToolLog(p.api, p.onUI, p.relayout, func() *ui.Ctx { return p.ctx })
	p.log.OpenWhole = func() {
		if p.OpenVMLog != nil {
			p.OpenVMLog("")
		}
	}

	// Migration scenario.
	p.scenarioBox = ui.VBox(8)
	scen := vpSection(vpTitle("Migration scenario"), vpHelp("How the move uses hardware. The rest of Build & Move follows this choice: the new cluster's size, Build Hyper-V hosts, the waves, Migration plans and the runbook."), p.scenarioBox)

	// New cluster size.
	p.capTitle = vpTitle("New cluster size")
	p.capHelp = vpHelp("")
	p.capGrid = newDxGrid(150, 8.4, 5.6)
	p.capGrid.Stretch = true
	for _, f := range vmCapacityFields {
		f := f
		in := vpField("", f.label, 0, func(string) {
			if r := p.rollingPlan(); r != nil && r.b("autoCapacity") {
				r["autoCapacity"] = false
				p.capAuto.Checked = false
			}
			p.markDirty()
		})
		p.capFields = append(p.capFields, in)
		lab := inked(vmText(f.label, 12, 650, ui.ToneText), "#334156")
		lab.Wrap = true
		p.capGrid.Children = append(p.capGrid.Children, ui.VBox(2.8, lab, ui.Spacer(), in))
	}
	p.capAuto = ui.NewCheckbox("Fill from the hosts being reused. One node per host with the smallest host's cores and memory, and the reused LUNs as storage. Typing a value turns this off.", false, func(on bool) {
		if !p.isRolling() {
			return
		}
		r := p.ensureRolling()
		r["autoCapacity"] = on
		if on {
			p.save(nil, "New cluster size filled from the hosts being reused.", nil)
		} else {
			p.markDirty()
		}
	})
	p.capAuto.Wrap = true
	p.sizingBox = ui.VBox(2.8)
	capSec := vpSection(p.capTitle, p.capHelp, p.capGrid, p.capAuto, p.sizingBox)

	// Stages (rolling).
	p.keepWaves = ui.NewCheckbox("Keep the waves I set", true, nil)
	p.keepWaves.ColorFn = tickInk("#334156")
	p.keepWaves.Weight = 650
	suggestStages := ui.SecondaryButton("Suggest stages", "", func() {
		p.save(map[string]any{"suggestStages": true, "keepWaves": p.keepWaves.Checked}, "Suggested one stage per host and the waves that fit. Change anything, then Save plan.", nil)
	})
	addStage := ui.SecondaryButton("Add stage", "", p.addStage)
	p.stagesSum = vmText("", 12, ui.WeightNormal, ui.ToneMuted)
	p.stagesSum.Wrap, p.stagesSum.Shrink = true, true
	tb := ui.HBox(8, suggestStages, p.keepWaves, addStage, grow(p.stagesSum))
	tb.Align = ui.AlignCenter
	p.stagesBox = ui.VBox(8)
	p.rollingBox = ui.VBox(8)
	p.stagesSec = vpSection(vpTitle("Stages: one host at a time"), vpHelp("Each stage empties one host onto the hosts still running the old platform, takes it out, rebuilds it as a node of the new cluster and moves a wave of VMs onto the nodes rebuilt so far. Both sides are checked at every stage, with a host kept free for a failure (N+1) where there are enough. Everything here can be changed: the order, the host each stage rebuilds, the wave it moves, whether the wave moves before the host is emptied, and stages that only move VMs. Change which VMs are in each wave in Waves below."),
		tb, p.stagesBox, p.rollingBox)

	// Networks and storage.
	p.mapsBox = ui.VBox(0)
	maps := vpSection(vpTitle("Networks and storage"), vpHelp("Name the network and VLAN each VMware network becomes, and where each datastore's disks go. The runbook and new migration plans use these names. A plan you already have keeps its own networks: change them in its Plan settings."), p.mapsBox)

	// Waves.
	what := richHelp("**What is a wave?** A group of VMs you move together in one maintenance window, for example wave 1 on Friday night and wave 2 the week after. Small waves keep each cutover short and let you test before moving the next group.")
	how := richHelp("**Suggest waves** is a starting point: powered-off, test and development VMs first, one domain controller early and the others last (never two together), each database server alone, servers of one application together, and VMware system and backup appliances left out. Each VM says why it was put where it is. Then change anything: drag VMs between waves, rename a wave, give it a planned date, move waves up or down, split or merge them. VMs you place by hand are kept when you suggest again.")
	p.waveSize = vpField("", "VMs per wave", 76, nil)
	p.waveSize.Placeholder = "Auto"
	p.waveSize.Tooltip = "Leave empty for Auto: about four waves of running servers, 2 to 10 VMs each"
	p.waveReset = ui.NewCheckbox("Also replace VMs I placed by hand", false, nil)
	p.waveReset.ColorFn = tickInk("#334156")
	p.waveReset.Weight = 650
	p.suggestB = ui.SecondaryButton("Suggest waves", "", p.suggestWaves)
	addWave := ui.SecondaryButton("New wave", "", p.newWave)
	p.waveSearch = ui.NewTextField("Search VMs", func(string) { p.renderBoard(); p.relayout() })
	p.waveSearch.Height, p.waveSearch.FixedW = 28, 320
	p.waveSum = vmText("", 12, ui.WeightNormal, ui.ToneMuted)
	p.waveSum.Wrap, p.waveSum.Shrink = true, true
	wt := ui.HBox(5.6, inked(vmText("VMs per wave", 12, 650, ui.ToneText), "#334156"), p.waveSize, p.waveReset, p.suggestB, addWave, p.waveSearch, grow(p.waveSum))
	wt.Align, wt.Wrap = ui.AlignCenter, true
	p.bulkBox = ui.VBox(6)
	p.board = newDxGrid(280, 7, 7)
	p.board.Stretch = true
	tableLink := ui.HBox(0, boldFold("All VMs in a table (notes, hold and exclude)", 12.5, "#1b2942", p.openTable), ui.Spacer())
	waves := vpSection(vpTitle("Waves"), what, how, wt, p.bulkBox, p.board, tableLink)

	// Save and the runbook.
	p.saveB = ui.PrimaryButton("Save plan", func() { p.save(nil, "Plan saved.", nil) })
	p.runbookB = ui.SecondaryButton("Write runbook", "", p.writeRunbook)
	row := ui.HBox(8, p.saveB, p.runbookB)
	for _, o := range [][2]string{{"Open runbook", "vmwarerunbook"}, {"Open in Word", "vmwarerunbookdocx"}, {"Open PDF", "vmwarerunbookpdf"}, {"Open plan CSV", "vmwareplancsv"}} {
		kind := o[1]
		b := ui.SecondaryButton(o[0], "", func() { p.openKind(kind) })
		b.Hidden = true
		p.openB = append(p.openB, b)
		row.Children = append(row.Children, b)
	}
	p.dirtyLbl = vmText("", 12, ui.WeightNormal, ui.ToneMuted)
	row.Children = append(row.Children, p.dirtyLbl)
	row.Align, row.Wrap = ui.AlignCenter, true
	p.status = vmText("", 12, ui.WeightNormal, ui.ToneMuted)
	p.status.Wrap, p.status.Hidden = true, true

	p.content = ui.VBox(8.4, scen, capSec, p.stagesSec, maps, waves, row, p.status)
	p.content.Hidden = true
	p.scroll = ui.NewScroll(ui.VBox(8, p.empty, p.content, p.log.Link))
	p.scroll.Grow = 1
	p.card = ui.NewToolCard("Plan and runbook", p.openAbout, p.errLine, p.message, p.busyBox, p.scroll)
	p.card.SetFoot(p.log.Bar)
	p.card.AddHead(tgt)
	p.card.Grow = 1
	p.Children = []ui.Widget{p.card}
}

func (p *VmPlan) openAbout() {
	if p.ctx == nil {
		return
	}
	dr := ui.NewDrawer("About Plan and runbook", aboutBox("plan",
		formHelp("Choose new hardware or reusing the existing hosts one at a time, size the new cluster, map each network and datastore, put VMs in waves and write the runbook (HTML and Word) from the inventory read in Discovery."),
		formHelp("Runs on your admin computer.")))
	dr.Kind = ui.DrawerFold
	dr.Open(p.ctx)
}

// Start reads the plan and keeps the state current while the view shows.
func (p *VmPlan) Start() {
	if p.stop != nil {
		return
	}
	p.stop = make(chan struct{})
	stop := p.stop
	p.loadState()
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Second):
				p.onUI(func() {
					if p.stop == stop {
						p.loadState()
					}
				})
			}
		}
	}()
}

// Stop ends the reads.
func (p *VmPlan) Stop() {
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
}

type vpStateOut struct {
	Running bool            `json:"running"`
	Vmware  json.RawMessage `json:"vmware"`
}

func (p *VmPlan) loadState() {
	api := p.api
	go func() {
		var out vpStateOut
		var other vmOtherRuns
		var raw json.RawMessage
		err := discGet(api, "/api/state", &raw)
		if err == nil {
			if err = readJSON(raw, &out); err == nil {
				err = readJSON(raw, &other)
			}
		}
		p.onUI(func() {
			if err != nil {
				discSay(p.errLine, err.Error())
				p.relayout()
				return
			}
			discSay(p.errLine, "")
			p.v, p.running = jvParse(out.Vmware), out.Running
			p.m.state, p.m.records = p.v, nil
			p.message.Text = p.v.s("message")
			p.message.Hidden = p.message.Text == ""
			p.syncBusy(other)
			serial := p.v.n("inventorySerial")
			// An unsaved plan is never replaced by a read in the background.
			if (!p.loaded || serial != p.serial) && !p.loading && !p.dirty {
				p.loadInventory()
			}
			p.syncButtons()
			p.relayout()
		})
	}()
}

// syncBusy is renderVmBusyNotice and renderVmLog: a migration plan's copy
// alone does not hold a save of the plan back.
func (p *VmPlan) syncBusy(other vmOtherRuns) {
	why, label, tool := "", "", ""
	if !p.busy && !(p.v.b("running") && vmActionTool(p.v.s("action")) == "plan") {
		if why, label, tool = vmBusyWhy(p.v, other); tool == "servers" && !p.v.b("running") {
			why = ""
		}
	}
	p.busyBox.show(vmLater(why), label, tool, p.OpenTool)
	p.log.sync(p.v.b("running"), p.v.s("action"), p.v.b("cancelRequested"), vmLogLines(p.v))
}

func (p *VmPlan) loadInventory() {
	p.loading = true
	api := p.api
	go func() {
		var raw json.RawMessage
		err := discGet(api, "/api/vmware/inventory", &raw)
		var plans json.RawMessage
		perr := discGet(api, "/api/plans", &plans)
		p.onUI(func() {
			p.loading = false
			if err != nil {
				discSay(p.errLine, err.Error())
				p.relayout()
				return
			}
			d := jvParse(raw)
			p.loaded, p.serial = true, d.n("serial")
			if perr == nil {
				p.m.plans = jvParse(plans)
			}
			p.take(d)
			p.relayout()
		})
	}()
}

// take is the inventory read's or a save's answer.
func (p *VmPlan) take(d jv) {
	if d.has("inventory") {
		p.m.inv = d.o("inventory")
		key := ""
		if p.m.inv != nil {
			key = strings.Join([]string{p.m.inv.s("server"), p.m.inv.s("serverType"), p.m.inv.s("collectedAt")}, "|")
		}
		if key != p.invKey {
			p.invKey = key
			p.m.picked = map[string]bool{}
		}
	}
	p.m.plan, p.sizing, p.rolling = d.o("plan"), d.o("sizing"), d.o("rolling")
	if d.has("scenarios") {
		p.scenarios = d.a("scenarios")
	}
	if p.m.plan == nil && p.m.inv != nil {
		p.m.plan = jv{}
	}
	p.m.rel = nil
	p.dirty = false
	if p.m.plan != nil && p.m.plan.s("target") != "" {
		p.m.target = p.m.plan.s("target")
	}
	p.render()
	p.applyPendingVM()
}

func (p *VmPlan) tgt() string { return p.m.tgt() }

func (p *VmPlan) isRolling() bool { return p.m.plan != nil && p.m.plan.s("scenario") == "rolling" }

func (p *VmPlan) rollingPlan() jv {
	if p.m.plan == nil {
		return nil
	}
	return p.m.plan.o("rolling")
}

func (p *VmPlan) ensureRolling() jv {
	r := p.rollingPlan()
	if r == nil {
		r = jv{"autoCapacity": true, "stages": []any{}, "sourceCluster": ""}
		p.m.plan["rolling"] = map[string]any(r)
	}
	return r
}

// locked is vmPlanLocked: a save waits for a read of the inventory.
func (p *VmPlan) locked() bool {
	return p.busy || (p.v.b("running") && vmIsReadAction(p.v.s("action")))
}

func (p *VmPlan) say(text string, bad bool) {
	p.status.Text, p.status.Hidden = text, text == ""
	p.status.Tone = ui.ToneMuted
	if bad {
		p.status.Tone = ui.ToneBad
	}
}

// markDirty is vmMarkPlanDirty.
func (p *VmPlan) markDirty() {
	p.dirty = true
	p.syncButtons()
	p.renderSizing()
	p.relayout()
}

// syncButtons is syncVmButtons' part for this view.
func (p *VmPlan) syncButtons() {
	has := p.m.plan != nil
	p.saveB.Disabled = p.locked() || !has
	p.target.Disabled = p.busy || p.v.b("running")
	p.suggestB.Disabled = p.locked() || !has
	p.runbookB.Disabled = p.busy || p.v.b("running") || p.running || !has
	for i, k := range []string{"runbookPath", "runbookDocxPath", "runbookDocxPath", "planCsvPath"} {
		p.openB[i].Hidden = p.v.s(k) == ""
	}
	p.dirtyLbl.Text = ""
	if p.dirty {
		p.dirtyLbl.Text = "Unsaved changes."
	}
}

// render is renderVmPlan.
func (p *VmPlan) render() {
	has := p.m.inv != nil && p.m.plan != nil
	p.empty.Hidden, p.content.Hidden = has, !has
	p.target.Value = p.tgt()
	kind := vmTargetKind(p.tgt())
	switch kind {
	case "cloud":
		p.capTitle.Text = "Cloud quota"
		p.capHelp.Text = "Each VM becomes its own instance, so there is no cluster to size. Check the totals below against your subscription or account quota."
	case "physical":
		p.capTitle.Text = "Servers needed"
		p.capHelp.Text = "Each VM moves to its own server. The runbook lists what each one needs."
	default:
		p.capTitle.Text = "New cluster size"
		p.capHelp.Text = "Describe the new cluster to check that the VMs you are moving fit, with room for a node to fail."
	}
	p.capGrid.Hidden = kind != "cluster"
	if !has {
		p.syncButtons()
		return
	}
	capacity := p.m.plan.o("capacity")
	for i, f := range vmCapacityFields {
		v := ""
		if capacity != nil && capacity.n(f.key) != 0 {
			v = capacity.s(f.key)
		}
		if p.ctx == nil || !p.ctx.Focused(p.capFields[i]) {
			p.capFields[i].SetValue(v)
		}
	}
	r := p.rollingPlan()
	p.capAuto.Hidden = !(p.isRolling() && kind == "cluster")
	p.capAuto.Checked = p.isRolling() && r != nil && r.b("autoCapacity")
	p.renderScenario()
	p.renderSizing()
	p.renderMaps()
	p.renderStages()
	p.renderWaves()
	p.syncButtons()
}

// renderScenario is renderVmScenario.
func (p *VmPlan) renderScenario() {
	list := p.scenarios
	if len(list) == 0 {
		list = vmScenarioFallback
	}
	kind := vmTargetKind(p.tgt())
	current := "new"
	if p.isRolling() {
		current = "rolling"
	}
	g := ui.NewChoiceGrid()
	g.Radio, g.Soft, g.Cols = true, true, 2
	g.Selected = -1
	g.DescInk, g.DescVar = ui.Hex("#596b80"), true
	for i, sc := range list {
		ok := false
		for _, k := range sc.sa("kinds") {
			if k == kind {
				ok = true
			}
		}
		on := sc.s("id") == current
		desc := sc.s("when")
		if !ok {
			desc = "Not for " + vmTargetName(p.tgt()) + ": it does not run on your own servers."
		}
		g.Choices = append(g.Choices, &ui.Choice{Title: sc.s("name"), Desc: desc, Disabled: !ok && !on, Faded: !ok})
		if on {
			g.Selected = i
		}
	}
	g.OnPick = func(i int) {
		if i >= 0 && i < len(list) {
			p.setScenario(list[i].s("id"))
		}
	}
	kids := []ui.Widget{g}
	if current == "rolling" && p.m.inv != nil {
		var names []string
		seen := map[string]bool{}
		for _, h := range p.m.inv.a("hosts") {
			if c := h.s("cluster"); c != "" && !seen[c] {
				seen[c] = true
				names = append(names, c)
			}
		}
		sort.Strings(names)
		hosts := p.m.inv.a("hosts")
		server := p.m.inv.s("server")
		if server == "" {
			server = "the inventory"
		}
		opts := []ui.Option{{Value: "", Text: "Every host in " + server + " (" + strconv.Itoa(len(hosts)) + ")"}}
		for _, n := range names {
			c := 0
			for _, h := range hosts {
				if h.s("cluster") == n {
					c++
				}
			}
			opts = append(opts, ui.Option{Value: n, Text: "Cluster " + n + " (" + strconv.Itoa(c) + " hosts)"})
		}
		want := ""
		if r := p.rollingPlan(); r != nil {
			want = r.s("sourceCluster")
		}
		sel := ui.NewSelect(opts, want, func(v string) {
			r := p.ensureRolling()
			if r.s("sourceCluster") == v {
				return
			}
			r["sourceCluster"], r["stages"] = v, []any{}
			what := "every host"
			if v != "" {
				what = "cluster " + v
			}
			p.save(nil, "Hosts being reused: "+what+". Suggest stages to draft the stages for them.", nil)
		})
		sel.Height, sel.FixedW = 28, 320
		note := ""
		if p.rolling != nil {
			src := "ESXi"
			if p.rolling.s("source") == "Hyper-V" {
				src = "Hyper-V"
			}
			note = vmPlural(len(p.rolling.a("hosts")), src+" host") + " become " + vmTargetName(p.tgt()) + " nodes, one at a time."
		}
		row := ui.HBox(10, formField("Hosts being reused", sel), vmText(note, 12, ui.WeightNormal, ui.ToneMuted))
		row.Align = ui.AlignEnd
		kids = append(kids, row)
	}
	p.scenarioBox.Children = kids
}

// setScenario is vmSetScenario.
func (p *VmPlan) setScenario(id string) {
	cur := p.m.plan.s("scenario")
	if cur == "" {
		cur = "new"
	}
	if p.m.plan == nil || p.locked() || cur == id {
		return
	}
	p.m.plan["scenario"] = id
	var extra map[string]any
	text := "New hardware: describe the new servers in New cluster size."
	if id == "rolling" {
		r := p.ensureRolling()
		if len(r.a("stages")) == 0 {
			extra = map[string]any{"suggestStages": true, "keepWaves": true}
		}
		text = "Reusing the existing hosts: the new cluster is filled from them and one stage per host is suggested. Change anything you like."
	}
	p.save(extra, text, nil)
}

// renderSizing is renderVmSizing.
func (p *VmPlan) renderSizing() {
	s := p.sizing
	p.sizingBox.Children = nil
	if s == nil {
		return
	}
	cls := map[string]string{"ok": "run-ready", "tight": "run-attention", "over": "run-failed", "quota": "run-attention"}[s.s("status")]
	text := map[string]string{"ok": "Fits", "tight": "Tight", "over": "Does not fit", "quota": "Check quota", "perserver": "One server each"}[s.s("status")]
	if text == "" {
		text = "Not described"
	}
	line := vmText("Moving "+vmPlural(s.i("vms"), "VM")+": "+formatCount(s.i("vcpus"))+" vCPU, "+formatBytesShort(s.n("memoryBytes"))+" memory, "+formatBytesShort(s.n("usedBytes"))+" used ("+formatBytesShort(s.n("provisionedBytes"))+" provisioned).", 12, ui.WeightNormal, ui.ToneText)
	inked(line, "#334156")
	line.Wrap, line.Shrink = true, true
	head := ui.HBox(7, runChip(text, cls), grow(line))
	head.Align = ui.AlignCenter
	p.sizingBox.Children = append(p.sizingBox.Children, head)
	if s.b("configured") {
		l := vmText("On "+vmPlural(s.i("usableNodes"), "usable node")+": "+strconv.FormatFloat(s.n("vcpuPerCore"), 'f', 1, 64)+" vCPU per core, memory "+strconv.Itoa(int(math.Round(s.n("memoryPercent"))))+"% used, storage "+strconv.Itoa(int(math.Round(s.n("storagePercent"))))+"% used ("+strconv.Itoa(int(math.Round(s.n("provisionedPercent"))))+"% if every disk fills).", 12, ui.WeightNormal, ui.ToneText)
		inked(l, "#334156")
		l.Wrap = true
		p.sizingBox.Children = append(p.sizingBox.Children, l)
	}
	for _, n := range s.sa("notes") {
		p.sizingBox.Children = append(p.sizingBox.Children, vmFinding("", n, ""))
	}
	if p.dirty {
		p.sizingBox.Children = append(p.sizingBox.Children, vpHelp("Save the plan to check the size again."))
	}
}

// renderMaps is renderVmMaps: the network and datastore maps.
func (p *VmPlan) renderMaps() {
	var netRows [][]any
	for _, n := range p.m.plan.a("networks") {
		n := n
		src := n.s("source")
		if n.s("sourceVlan") != "" {
			src += " (VLAN " + n.s("sourceVlan") + ")"
		}
		name := vpField(n.s("targetName"), "New network for "+n.s("source"), 0, func(v string) { netMapName(n, v); p.markDirty() })
		netMapHint(n, name)
		vlan := vpField(n.s("targetVlan"), "New VLAN for "+n.s("source"), 0, func(v string) { n["targetVlan"] = v; p.markDirty() })
		netRows = append(netRows, []any{src, name, vlan})
	}
	reuseOf := map[string]jv{}
	if p.isRolling() && p.rolling != nil {
		for _, d := range p.rolling.a("storage") {
			reuseOf[d.s("datastore")] = d
		}
	}
	var storeRows [][]any
	for _, s := range p.m.plan.a("storage") {
		s := s
		var src ui.Widget = vmLine(s.s("source"))
		if ru := reuseOf[s.s("source")]; ru != nil {
			sub := "Not reused"
			if ru.b("reuse") {
				sub = "Reused for the new cluster once empty"
			} else if ru.s("kind") == "local" {
				to := ru.s("localTo")
				if to == "" {
					to = "its host"
				}
				sub = "Erased when " + to + " is rebuilt"
			}
			src = ui.VBox(2, vmLine(s.s("source")), vmText(sub, 11, ui.WeightNormal, ui.ToneMuted))
		}
		f := vpField(s.s("target"), "New storage for "+s.s("source"), 0, func(v string) { s["target"] = v; p.markDirty() })
		storeRows = append(storeRows, []any{src, f})
	}
	net := vmTable([]string{"VMware network", "New network", "New VLAN"}, netRows)
	net.HeadInk = "#475467"
	if len(netRows) == 0 {
		net.empty.Text = "No networks."
	}
	store := vmTable([]string{"Datastore", "New storage"}, storeRows)
	if len(storeRows) == 0 {
		store.empty.Text = "No datastores."
	}
	store.HeadInk = "#475467"
	net.Cols.Key, store.Cols.Key = "vmNetBody", "vmStoreBody"
	net.tall()
	store.tall()
	e := newEqualCols(2, 7)
	e.Stretch = true
	e.Children = []ui.Widget{net, store}
	p.mapsBox.Children = []ui.Widget{e}
}

// save is saveVmPlan: the plan (with the capacity typed in), then the
// server's answer shown.
func (p *VmPlan) save(extra map[string]any, okText string, done func(error)) {
	if p.m.plan == nil || p.locked() {
		return
	}
	p.collectCapacity()
	body := map[string]any{"plan": map[string]any(p.m.plan)}
	for k, v := range extra {
		body[k] = v
	}
	p.busy = true
	p.say("Saving the plan…", false)
	p.syncButtons()
	api := p.api
	go func() {
		var raw json.RawMessage
		err := discPost(api, "/api/vmware/plan", body, &raw)
		p.onUI(func() {
			p.busy = false
			if err != nil {
				p.say(err.Error(), true)
				p.syncButtons()
				p.relayout()
				if done != nil {
					done(err)
				}
				return
			}
			d := jvParse(raw)
			p.take(jv{"plan": d["plan"], "sizing": d["sizing"], "rolling": d["rolling"], "scenarios": d["scenarios"]})
			kept := keptPlansText(map[string]any(d))
			if w := d.s("warning"); w != "" {
				p.say(w+kept, true)
			} else if okText != "" {
				p.say(okText+kept, false)
			} else {
				p.say("Plan saved."+kept, false)
			}
			p.relayout()
			if done != nil {
				done(nil)
			}
		})
	}()
}

// collectCapacity is vmCollectCapacity.
func (p *VmPlan) collectCapacity() {
	capacity := p.m.plan.o("capacity")
	if capacity == nil {
		capacity = jv{}
		p.m.plan["capacity"] = map[string]any(capacity)
	}
	for i, f := range vmCapacityFields {
		n, err := strconv.ParseFloat(strings.TrimSpace(p.capFields[i].Value), 64)
		if err != nil || n < 0 || math.IsNaN(n) {
			n = 0
		}
		if f.whole {
			n = math.Round(n)
		}
		capacity[f.key] = n
	}
}

// changeTarget is changeVmTarget.
func (p *VmPlan) changeTarget(t string) {
	if t == p.tgt() {
		return
	}
	p.m.target = t
	if p.m.plan != nil {
		p.m.plan["target"] = t
		p.save(nil, "Plan saved for "+vmTargetName(t)+".", nil)
	}
	p.render()
	p.relayout()
}

func (p *VmPlan) writeRunbook() {
	p.save(nil, "", func(err error) {
		if err != nil {
			return
		}
		p.busy = true
		p.syncButtons()
		api := p.api
		go func() {
			var raw json.RawMessage
			err := discPost(api, "/api/vmware/export-plan", map[string]any{}, &raw)
			p.onUI(func() {
				p.busy = false
				if err != nil {
					p.say(err.Error(), true)
				} else {
					p.say("Wrote the runbook and plan CSV.", false)
				}
				p.loadState()
				p.syncButtons()
				p.relayout()
			})
		}()
	})
}

func (p *VmPlan) openKind(kind string) {
	api := p.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var raw json.RawMessage
		if err := api.Post(ctx, "/api/open", map[string]any{"kind": kind}, &raw); err != nil {
			p.onUI(func() { p.say(err.Error(), true); p.relayout() })
		}
	}()
}

func (p *VmPlan) Measure(x *ui.Ctx, avail ui.Size) ui.Size { return avail }

func (p *VmPlan) Layout(x *ui.Ctx, rc ui.Rect) {
	p.ctx = x
	p.Bounds = rc
	p.card.Layout(x, rc.Inset(ui.Insets{Top: 8, Right: 8, Bottom: 7, Left: 7}))
}

func (p *VmPlan) Paint(x *ui.Ctx, c ui.Canvas)  { ui.PaintChildren(x, c, &p.Node) }
func (p *VmPlan) Event(*ui.Ctx, *ui.Event) bool { return false }
