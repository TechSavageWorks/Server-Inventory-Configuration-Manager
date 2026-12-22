package screens

import (
	"encoding/json"
	"regexp"
	"strings"

	ui "serverinventory/src/app/nativeui"
)

// Move VMs (showTool('movevms')): the inventory of Virtualization Platforms
// without its read sections, with the source picker at the top, a Move tab
// on every VM and the steps that change VMs. It is a VmPlatforms of its own,
// so its place in the inventory is kept apart from Discovery's.

// vmMoveHead is what the Move VMs card shows above the inventory.
type vmMoveHead struct {
	busy     *NoteBox
	busyText *ui.Label
	busyOpen *ui.Button
	intro    *NoteBox
	picker   *SourcePicker
	log      *vmToolLog
	batch    *mvLive
}

// NewMoveVMs builds the Move VMs screen; Start begins reading.
func NewMoveVMs(api API) *VmPlatforms {
	s := newVmPlatforms(api, true)
	s.mv = newVMMoveTab(s)
	s.pg.moveTab = s.mv.draw
	return s
}

func (s *VmPlatforms) buildMoveHead() *vmMoveHead {
	h := &vmMoveHead{}
	h.busyText = vmText("", 12.5, ui.WeightNormal, ui.ToneText)
	h.busyText.Wrap, h.busyText.Shrink = true, true
	ink := ui.Hex("#1f4f86")
	h.busyText.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(ink, ui.TwinText) }
	h.busyOpen = ui.SecondaryButton("", "", nil)
	row := ui.HBox(10, grow(h.busyText), h.busyOpen)
	row.Align = ui.AlignCenter
	h.busy = &NoteBox{Fill: ui.Hex("#f1f7ff"), Line: ui.Hex("#b9d3f2"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	h.busy.Children = []ui.Widget{row}
	h.busy.Hidden = true
	h.intro = &NoteBox{Fill: ui.Hex("#f5f8fd"), Line: ui.Hex("#c9d6ea"), Pad: ui.Insets{Top: 9, Right: 12, Bottom: 9, Left: 12}}
	h.intro.Hidden = true
	h.log = newVMToolLog(s.api, s.onUI, s.relayout, func() *ui.Ctx { return s.ctx })
	h.log.OpenWhole = func() {
		if s.OpenVMLog != nil {
			s.OpenVMLog("")
		}
	}
	h.batch = &mvLive{fill: s.batchPanel}
	h.batch.Axis, h.batch.Hidden = ui.AxisColumn, true
	return h
}

// startMove makes the source picker while the screen shows; stopMove ends
// its reads.
func (s *VmPlatforms) startMove() {
	if s.head == nil || s.head.picker != nil {
		return
	}
	stop := s.stop
	p := NewSourcePicker(s.api, s.onUI, "VMs from", "", nil)
	p.SignIn = func(server, kind string, again, choose bool, done func()) {
		if s.SignIn != nil {
			s.SignIn(server, kind, again, choose, done)
		}
	}
	p.Changed = func() { go s.load() }
	p.Relayout = s.relayout
	p.Live = func() bool { return s.stop != nil && s.stop == stop }
	s.head.picker = p
	// .src-picker is a box of its own inside the intro's.
	in := &NoteBox{Fill: ui.Hex("#fbfcfe"), Line: ui.Hex("#cfd8e4"), Pad: ui.Insets{Top: 10, Right: 12, Bottom: 10, Left: 12}}
	in.Children = []ui.Widget{p}
	s.head.intro.Children, s.head.intro.Hidden = []ui.Widget{in}, false
}

func (s *VmPlatforms) stopMove() {
	if s.head != nil && s.head.picker != nil {
		s.head.picker.Stop()
		s.head.picker = nil
		s.head.intro.Children, s.head.intro.Hidden = nil, true
	}
}

// vmOtherRuns are the runs outside VMware that hold this tool's steps
// (vmOtherBusy).
type vmOtherRuns struct {
	Running bool `json:"running"`
	Restore struct {
		Status string `json:"status"`
	} `json:"restore"`
	Migrate struct {
		Running bool `json:"running"`
	} `json:"migrate"`
	Convert struct {
		Running bool `json:"running"`
	} `json:"convert"`
}

func (o vmOtherRuns) any() bool {
	return o.Running || o.Restore.Status == "running" || o.Migrate.Running || o.Convert.Running
}

// locked is vmLocked: a step runs somewhere, so nothing that changes VMs or
// this computer may start.
func (s *VmPlatforms) locked() bool {
	return s.busy || s.st.b("running") || s.st.o("planCopy") != nil || s.other.any()
}

var vmActionTools = map[string]string{"connect": "environment", "hyperv": "environment", "open": "environment", "export": "plan", "compare": "compare", "prepare": "movevms", "move": "movevms",
	"hvmove": "movevms", "hvconnect": "movevms", "send": "diskcopy", "target-connect": "movevms", "media": "diskcopy", "upload": "movevms", "target-create": "movevms", "hvbuild": "hvbuild"}

func vmActionTool(a string) string {
	if t := vmActionTools[a]; t != "" {
		return t
	}
	if strings.HasPrefix(a, "guest-") {
		return "guest"
	}
	return "environment"
}

var vmActionNames = map[string]string{"connect": "reading vCenter or ESXi", "hyperv": "reading a Hyper-V host", "open": "opening a saved inventory", "export": "writing the runbook", "compare": "comparing packages",
	"prepare": "Prepare on VMware", "move": "Move VMs", "hvmove": "Move VMs to another Hyper-V host", "hvconnect": "connecting to a Hyper-V host", "send": "sending disks", "target-connect": "connecting to the target platform",
	"media": "building receiver media", "upload": "uploading receiver media", "target-create": "creating the target VM", "hvbuild": "Build Hyper-V hosts", "guest-load": "loading a guest recording"}

func vmBusyName(a string) string {
	if n := vmActionNames[a]; n != "" {
		return n
	}
	if strings.HasPrefix(a, "guest-") {
		return "Prepare and fix up"
	}
	if a == "" {
		return "a VMware step"
	}
	return a
}

// vmPlanCopyText says which migration plan is copying.
func vmPlanCopyText(c jv) string {
	plans := c.sa("plans")
	name := "A migration plan"
	if len(plans) == 1 {
		name = "Migration plan “" + plans[0] + "”"
	} else if len(plans) > 1 {
		name = "Migration plans " + strings.Join(plans, ", ")
	}
	verb := " is copying "
	if c.b("cutover") {
		verb = " is cutting over "
	}
	from := ""
	if l := c.sa("servers"); len(l) > 0 {
		from = " from " + strings.Join(l, ", ")
	}
	return name + verb + vmPlural(c.i("vms"), "VM") + from
}

// busyWhy names the first other operation that holds things up, and the
// tool that shows it.
func (s *VmPlatforms) busyWhy() (text, label, tool string) {
	v := s.st
	switch {
	case s.other.Running:
		return "A collection of this server is running.", "Open Servers", "server"
	case s.other.Restore.Status == "running":
		return "A restore is running.", "Open Restore", "restore"
	case s.other.Migrate.Running:
		return "A file share migration step is running.", "Open Move file shares", "shares"
	case s.other.Convert.Running:
		return "A disk conversion is running.", "Open Convert disk images", "convert"
	case v.b("running"):
		return "A VMware step is running: " + vmBusyName(v.s("action")) + ".", "Open it", vmActionTool(v.s("action"))
	case v.o("planCopy") != nil:
		return vmPlanCopyText(v.o("planCopy")) + ".", "Open Migration plans", "servers"
	}
	return "", "", ""
}

var mvReadMessage = regexp.MustCompile(`^Read \d+ VM`)

// renderMove is the page's parts of Move VMs around the inventory.
func (s *VmPlatforms) renderMove() {
	h, v := s.head, s.st
	if h == nil {
		return
	}
	if v.s("status") != "connectfailed" && mvReadMessage.MatchString(v.s("message")) {
		s.message.Hidden = true
	}
	why, label, tool := "", "", ""
	if !s.busy && s.locked() && !(v.b("running") && vmActionTool(v.s("action")) == "movevms") {
		why, label, tool = s.busyWhy()
	}
	h.busy.Hidden = why == ""
	if why != "" {
		h.busyText.Text = why + " Steps here that change VMs or this computer are available again when it finishes."
		h.busyOpen.Text = label
		h.busyOpen.Hidden = s.OpenTool == nil
		h.busyOpen.OnClick = func() { s.OpenTool(tool) }
	}
	var logs []VmLogLine
	raw, _ := json.Marshal(v["logs"])
	discJSON(raw, &logs)
	h.log.sync(v.b("running"), v.s("action"), v.b("cancelRequested"), logs)
	h.batch.refill(false)
	if s.mv != nil {
		s.mv.tick()
	}
}

// OpenMove shows a VM's page at its Move tab (Move this VM), once the
// inventory is read.
func (s *VmPlatforms) OpenMove(id string) {
	if s.m.inv == nil || s.m.find(id) == nil {
		s.pendingMove = id
		return
	}
	s.pendingMove = ""
	s.inv.openRef(vmRef{kind: "vm", id: id}, "move", true)
}

// goPrepare is vmGoPrepare: the VM's Move tab, at its Prepare section.
func (s *VmPlatforms) goPrepare(id string) {
	s.inv.openRef(vmRef{kind: "vm", id: id}, "move", true)
	s.inv.scroll.Offset = 0
	if s.ctx == nil || s.ctx.UI == nil || len(s.inv.body.Children) == 0 {
		return
	}
	if w := mvFirstInput(s.inv.body.Children[0]); w != nil {
		s.ctx.UI.SetFocus(w)
	}
}

func mvFirstInput(w ui.Widget) ui.Widget {
	n := w.Base()
	if n.Hidden {
		return nil
	}
	if n.Focusable {
		return w
	}
	for _, c := range n.Children {
		if f := mvFirstInput(c); f != nil {
			return f
		}
	}
	return nil
}

// ---- Prepare on VMware for the selected VMs (renderVmBulkPrepare).

var vmBulkSteps = [][3]string{{"snapshots", "Delete all snapshots", "has snapshots"}, {"shutdown", "Shut down the guest through VMware Tools", "is running"},
	{"removeTpm", "Remove the virtual TPM", "has a virtual TPM"}, {"decrypt", "Decrypt the VM and its disks", "has encrypted disks"}}

// bulkPlan is vmBulkPrepareFor: the ticked steps the VM needs, or why none.
func (t *vmMoveTab) bulkPlan(vm jv) (steps map[string]any, names []string, why string) {
	switch {
	case vm == nil:
		return nil, nil, "Not found when its server was last read."
	case vm.b("template"):
		return nil, nil, "A template: not prepared."
	case !mvVMware(vm):
		return nil, nil, "A Hyper-V VM: Prepare on VMware is for VMware VMs."
	case t.s.m.readiness(vm).s("status") == "skip":
		return nil, nil, "A VMware system VM: never changed."
	}
	need := map[string]bool{"snapshots": len(vm.a("snapshots")) > 0, "shutdown": vm.s("powerState") == "poweredOn", "removeTpm": vm.b("vtpm"), "decrypt": mvEncrypted(vm)}
	steps = map[string]any{}
	for _, st := range vmBulkSteps {
		on := t.bulk[st[0]] && need[st[0]]
		steps[st[0]] = on
		if on {
			names = append(names, strings.ToLower(st[1]))
		}
	}
	if len(names) == 0 {
		return nil, nil, "Nothing to do with the steps ticked."
	}
	return steps, names, ""
}

func (t *vmMoveTab) bulkPrepare(ids []string) ui.Widget {
	s, v := t.s, t.s.inv
	kids := []ui.Widget{vmText("Prepare the selected VMs on VMware", 13, ui.WeightBold, ui.ToneText)}
	if !s.st.b("canPrepare") {
		return ui.VBox(8, append(kids, t.signIn("This needs a live sign-in to vCenter or ESXi; a saved read opened from a folder cannot change anything."))...)
	}
	kids = append(kids, vmHelp("Each step runs only on the VMs that need it. vSphere prepares one VM after another, saving each VM's settings first; if one fails the others still run, and Stop takes effect between VMs."))
	for _, st := range vmBulkSteps {
		key := st[0]
		kids = append(kids, mvCheck(st[1]+" (on VMs that "+st[2]+")", t.bulk[key], func(on bool) {
			t.bulk[key] = on
			v.fillBulk()
			s.relayout()
		}))
	}
	var rows [][]any
	items, lines := []map[string]any{}, []string{}
	windows, running := false, 0
	for _, id := range ids {
		vm := s.m.find(id)
		name := id
		if vm != nil {
			name = vm.s("name")
		}
		steps, names, why := t.bulkPlan(vm)
		if steps == nil {
			rows = append(rows, []any{name, why})
			continue
		}
		rows = append(rows, []any{name, strings.Join(names, ", ")})
		items = append(items, map[string]any{"vmId": id, "steps": steps})
		lines = append(lines, name+": "+strings.Join(names, ", "))
		windows = windows || steps["removeTpm"] == true && mvWindows(vm)
		if steps["shutdown"] == true {
			running++
		}
	}
	label := vmPlural(len(items), "VM")
	button := "Nothing to prepare"
	if len(items) > 0 {
		button = "Prepare " + label + "…"
	}
	b := ui.PrimaryButton(button, func() {
		var alerts []string
		if running > 0 {
			alerts = append(alerts, vmPlural(running, "running VM")+" will be shut down: users lose access until they are started again or cut over.")
		}
		if windows {
			alerts = append(alerts, "Before removing a virtual TPM, save the BitLocker recovery keys and suspend BitLocker inside Windows (Prepare and fix up). Otherwise Windows asks for the recovery key at the next start.")
		}
		t.ask(migrateDialog{Title: "Prepare " + label + " on VMware", Understand: "I understand " + label + " are changed in vSphere now, one after another", Path: "/api/vmware/prepare", Body: map[string]any{"items": items},
			Expected: label, Label: "Type the number of VMs to confirm", Button: "Prepare " + label, Alert: strings.Join(alerts, " "),
			Paras: []string{"vSphere runs these steps on one VM after another. Each VM's current settings are saved first. If one VM fails, the others still run."}, List: lines,
			After: func() {
				v.closeBulk()
				s.markRunning("prepare", "preparing", "Preparing "+label+", one at a time.")
			}})
	})
	b.Disabled = len(items) == 0 || s.locked()
	return ui.VBox(8, append(kids, vmTable([]string{"VM", "What will happen"}, rows), vmRow(b, ui.Spacer()))...)
}

var vmBatchStates = map[string]string{"waiting": "Waiting", "running": "Running", "done": "Done", "failed": "Failed", "stopped": "Not started"}

// batchPanel is renderVmBulkBatch: a Prepare of several VMs, under the list.
func (s *VmPlatforms) batchPanel() []ui.Widget {
	list := s.st.a("prepareBatch")
	if len(list) == 0 || s.m.inv == nil {
		return nil
	}
	done, failed, whole := 0, 0, 0.0
	var li []ui.Widget
	for _, i := range list {
		state := i.s("state")
		text := i.s("vm") + ": " + state
		if n := vmBatchStates[state]; n != "" {
			text = i.s("vm") + ": " + n
		}
		tone := ""
		switch state {
		case "done":
			done, whole, tone = done+1, whole+1, "good"
		case "failed":
			failed, whole, tone = failed+1, whole+1, "warning"
		case "running":
			if p := i.n("percent"); p > 0 {
				whole += p / 100
			}
		case "waiting":
		default:
			whole++
		}
		if state == "done" || state == "failed" {
			if bits := append(i.sa("done"), i.sa("skipped")...); len(bits) > 0 {
				text += ". " + strings.Join(bits, " ")
			}
		}
		if e := i.s("error"); e != "" {
			text += ". " + e
		}
		if state != "running" {
			li = append(li, mvFind(tone, text))
			continue
		}
		if since := i.s("startedAt"); since != "" {
			text += " " + vmElapsedText(since, s.Now())
		}
		li = append(li, mvFind(tone, text, vmPrepareLive(i)))
	}
	head := "Prepare on VMware: " + itoa(done) + " of " + itoa(len(list)) + " done"
	if failed > 0 {
		head += ", " + itoa(failed) + " failed"
	}
	box := mvFrame("#d5dfec", "#f8fbff", 10, 12, 6, mvStrong(head), &mvBar{Pct: whole * 100 / float64(len(list)), H: 6, Flat: true}, vmFindings(li...))
	return []ui.Widget{box}
}

// vmDestructive is the page's dpIsDestructive.
var vmDestructive = regexp.MustCompile(`(?i)\b(delete|uninstall|remove|forget|take out)\b`)

// tasksAgain redraws the Tasks column alone.
func (v *vmInv) tasksAgain() {
	ref := v.current()
	if _, data, ok := v.m().resolve(ref); ok && v.m().inv != nil {
		v.renderTasks(ref, data)
	}
}

// moveActs are the VM page's tasks of Move VMs itself.
func (v *vmInv) moveActs(vm jv) []vmAct {
	s := v.s
	if s.m.readiness(vm).s("status") == "skip" || vm.b("template") || !mvVMware(vm) || v.curTab == "move" && s.st.b("canPrepare") {
		return nil
	}
	id := vm.s("id")
	return []vmAct{{label: "Prepare on VMware", tip: "Snapshots, virtual TPM and encryption for this VM", group: "Prepare", order: 35, fn: func() { s.goPrepare(id) }}}
}

// openMoveAbout is the tool's About.
func (s *VmPlatforms) openMoveAbout() {
	if s.ctx == nil {
		return
	}
	runs := mvRich("Runs on", "#334156", "the Hyper-V host when moving to Hyper-V, or your admin computer connected to it; your admin computer for HyperCore, Nutanix, Proxmox and physical servers.", "#52647c", nil)
	closeBtn := ui.SecondaryButton("Close", "", nil)
	dr := ui.NewDrawer("About Move VMs", ui.VBox(10,
		discHelp("Copy a VM from any platform Discovery reads while it runs, as often as you like, then cut over: the guest is shut down, the last changes are copied and verified, and the new VM is created. Nothing is installed in the VM."),
		runs), closeBtn)
	closeBtn.OnClick = dr.Open(s.ctx)
}
