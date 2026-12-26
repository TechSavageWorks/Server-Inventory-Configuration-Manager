package screens

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// NwBatch is vmware.target.batch (vmTargetBatchView).
type NwBatch struct {
	Action  string `json:"action"`
	Running bool   `json:"running"`
	Items   []struct {
		VMID    string `json:"vmId"`
		Name    string `json:"name"`
		State   string `json:"state"`
		Step    string `json:"step"`
		Message string `json:"message"`
	} `json:"items"`
}

// NwChoice is a platform's storage or network (vmTargetChoice).
type NwChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// NwMoveLast is vmware.move: the last Move VMs result.
type NwMoveLast struct {
	VM      string `json:"vm"`
	Cutover bool   `json:"cutover"`
	Error   string `json:"error"`
}

// nwTb is nw.tb: the settings every new VM on the platform gets.
type nwTb struct {
	Storage, Bus, NIC string
	KeepMac, Quiesce  bool
	Map               map[string]nwTbNet
}

type nwTbNet struct {
	Network string
	VLAN    int
}

// renderTaskHow is renderNwTaskHow for virtual machines.
func (m *NewMigration) renderTaskHow() {
	md := ModeByID(m.method)
	if m.method == "" {
		return
	}
	if m.platform() {
		m.renderQueue()
		return
	}
	name := m.method
	if md != nil {
		name = md.Name
	}
	t := m.st.VMware.Target
	label := vmTargetName(m.target)
	if info, ok := NwTargetInfo[m.target]; ok && m.target != "here" && m.target != "hvremote" {
		label = info[0]
	} else if m.target == "here" || m.target == "hvremote" {
		label = NwTargetInfo[m.target][0]
	}
	m.add(nwHeading("VMs in this plan"))
	m.add(formHelp("These VMs are added to one plan in Jobs using " + name + ". Copy and cut over each VM from Jobs (or open its Move VMs panel directly from its row)."))
	last := m.st.VMware.Move
	var rows [][]ui.Widget
	for _, vm := range m.pickedVMs() {
		st, tone := "Ready in Jobs", ui.ToneText
		if last != nil && last.VM == vm.Name {
			switch {
			case last.Error != "":
				st, tone = "Failed: "+last.Error, ui.ToneBad
			case last.Cutover:
				st = "Cut over"
			default:
				st = "Copied"
			}
		}
		_ = t
		rows = append(rows, []ui.Widget{cellText(vm.Name, ui.ToneText), cellText(label, ui.ToneText), cellText(st, tone)})
	}
	m.add(simpleTable([]string{"VM", "Target", "State"}, []float64{260, 260, 0}, rows))
}

func cellText(s string, tone ui.Tone) *ui.Label {
	l := ui.Text(s, 12.5, ui.WeightNormal, tone)
	l.Wrap = true
	return l
}

// simpleTable is the page's .vm-table: a header row and one line per row;
// a zero width grows.
func simpleTable(heads []string, widths []float64, rows [][]ui.Widget) ui.Widget {
	cell := func(w float64, kid ui.Widget) *ui.Box {
		b := ui.HBox(0, kid)
		b.Align = ui.AlignCenter
		if w > 0 {
			b.FixedW = w
		} else {
			b.Grow = 1
		}
		return b
	}
	var hs []ui.Widget
	for i, h := range heads {
		hs = append(hs, cell(widths[i], ui.Text(strings.ToUpper(h), 11, ui.WeightSemibold, ui.ToneMuted)))
	}
	out := []ui.Widget{ui.HBox(10, hs...)}
	for _, r := range rows {
		var cs []ui.Widget
		for i, w := range r {
			cs = append(cs, cell(widths[i], w))
		}
		out = append(out, ui.HBox(10, cs...))
	}
	t := ui.VBox(8, out...)
	t.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Radius: 8, Border: x.Theme.Line, Padding: ui.Uniform(10)}
	}
	return t
}

// tbRowState is nwTbRowState.
func (m *NewMigration) tbRowState(vm NwVM) (text, why string, bad, work bool) {
	t := m.st.VMware.Target
	made, hasMade := t.Created[vm.ID]
	rx, hasRx := t.Receivers[vm.ID]
	if b := t.Batch; b != nil {
		for _, it := range b.Items {
			if it.VMID != vm.ID {
				continue
			}
			switch it.State {
			case "running":
				s := it.Step
				if s == "" {
					s = "Working"
				}
				return s, "", false, true
			}
			if hasMade && bool(made.CutOver) {
				return "Cut over", "", false, false
			}
			switch it.State {
			case "failed":
				return "Failed", it.Message, true, false
			case "stopped":
				return "Stopped", it.Message, false, false
			case "skipped":
				return "Skipped", it.Message, false, false
			}
		}
	}
	switch {
	case hasMade && bool(made.CutOver):
		return "Cut over", "", false, false
	case hasRx:
		s := "Paired"
		if rx.Link.Address != "" {
			s += " (" + rx.Link.Address + ")"
		}
		return s, "", false, false
	case hasMade && made.PairingName != "":
		return "Created, pairs by itself", "", false, false
	case hasMade:
		return "Created", "", false, false
	}
	return "Not created yet", "", false, false
}

// batchText is vmTargetBatchText.
func batchText(b *NwBatch) string {
	n := map[string]int{}
	for _, it := range b.Items {
		n[it.State]++
	}
	parts := []string{strconv.Itoa(n["done"]) + " done"}
	for _, k := range []string{"failed", "stopped", "skipped"} {
		if n[k] > 0 {
			parts = append(parts, strconv.Itoa(n[k])+" "+k)
		}
	}
	act := map[string]string{"create": "Create and pair", "copy": "Copy", "cutover": "Cut over"}[b.Action]
	if act == "" {
		act = "Batch"
	}
	return act + ": " + strings.Join(parts, ", ") + "."
}

// renderQueue is renderNwQueue: the platform's one-by-one move.
func (m *NewMigration) renderQueue() {
	t := m.st.VMware.Target
	v := m.st.VMware
	label := vmTargetName(m.target)
	vms := m.pickedVMs()
	connected := t.Connected && t.Platform == m.target
	if m.tb == nil {
		m.tb = &nwTb{Bus: "virtio", NIC: "virtio", Quiesce: true, Map: map[string]nwTbNet{}}
	}
	m.add(nwHeading("Move these VMs to " + label))
	steps := []string{
		"Build the receiver media once (Windows ADK and its Windows PE add-on, with the VirtIO drivers), then upload it to " + label + ".",
		"Create and pair: each new VM starts from the receiver media with a pairing disc of its own, so it pairs with this computer by itself. Nothing is typed from its console. The disc is deleted at the cutover.",
		"Copy while the VMware VMs keep running, as often as you like; each copy sends only what changed.",
		"Cut over: each guest shuts down through VMware Tools, the last changes are copied and checked, and the new VM starts from its own disk.",
	}
	ol := ui.VBox(4)
	for i, s := range steps {
		n := ui.Text(strconv.Itoa(i+1)+".", 12.5, ui.WeightNormal, ui.ToneText)
		n.FixedW = 20
		l := ui.Text(s, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		ol.Children = append(ol.Children, ui.HBox(4, n, grow(l)))
	}
	m.add(ol)
	if t.ISO == "" || !connected {
		if !connected {
			m.add(formHelp("Connect to " + label + " above, then build and upload the receiver media from any VM's Move panel."))
		} else {
			m.add(formHelp("Upload the receiver media to " + label + " from any VM's Move panel (Open), then come back here."))
		}
	}
	m.add(m.drawerButton("Settings for the new VMs", m.tbSettings))

	var toCreate, toCopy []NwVM
	for _, vm := range vms {
		made, ok := t.Created[vm.ID]
		_, rx := t.Receivers[vm.ID]
		if !ok {
			toCreate = append(toCreate, vm)
		} else if !bool(made.CutOver) && (made.PairingName != "" || rx) {
			toCopy = append(toCopy, vm)
		}
	}
	busy := v.Running || (t.Batch != nil && t.Batch.Running)
	act := func(text string, list []NwVM, action, why string) *ui.Button {
		var b *ui.Button
		open := func() { m.tbOpen(action, list, label) }
		if action == "cutover" {
			b = ui.PrimaryButton(text+" ("+strconv.Itoa(len(list))+")…", open)
		} else {
			b = ui.SecondaryButton(text+" ("+strconv.Itoa(len(list))+")…", "", open)
		}
		b.Disabled = busy || len(list) == 0 || why != ""
		switch {
		case why != "":
			b.Tooltip = why
		case len(list) == 0 && action == "create":
			b.Tooltip = "Every VM here is created already."
		case len(list) == 0:
			b.Tooltip = "No VM here is created and paired yet. Create and pair them first."
		case busy:
			b.Tooltip = "Wait for the running step to finish."
		}
		return b
	}
	cwhy := ""
	if !connected {
		cwhy = "Connect to " + label + " first."
	} else if t.ISO == "" {
		cwhy = "Upload the receiver media first."
	}
	swhy := ""
	if !v.CanPrepare {
		swhy = "Sign in to vCenter or ESXi first."
	}
	row := ui.HBox(8, act("Create and pair", toCreate, "create", cwhy), act("Copy", toCopy, "copy", swhy), act("Cut over", toCopy, "cutover", swhy))
	if t.Batch != nil && t.Batch.Running {
		row.Children = append(row.Children, ui.SecondaryButton("Stop after this VM", "", func() {
			m.tbPost("/api/vmware/stop", map[string]any{}, nil)
		}))
	}
	row.Children = append(row.Children, ui.Spacer())
	row.Wrap = true
	m.add(row)
	msg := t.Message
	if t.Batch != nil && !t.Batch.Running {
		msg = batchText(t.Batch)
	}
	if m.tbMsg != "" {
		msg = m.tbMsg
	}
	if msg != "" {
		l := formHelp(msg)
		if t.Failed || m.tbMsgBad {
			l.Tone = ui.ToneBad
		}
		m.add(l)
	}

	last := v.Move
	var rows [][]ui.Widget
	for _, vm := range vms {
		made, hasMade := t.Created[vm.ID]
		text, why, bad, work := m.tbRowState(vm)
		name := vm.Name
		if hasMade && made.VM.Name != "" && made.VM.Name != vm.Name {
			name += " as " + made.VM.Name
		}
		tone := ui.ToneText
		if bad {
			tone = ui.ToneWarn
		}
		if work {
			tone = ui.ToneAccent
		}
		res := why
		if res == "" && last != nil && last.VM == vm.Name {
			switch {
			case last.Error != "":
				res = "Failed: " + last.Error
			case last.Cutover:
				res = "Cut over"
			default:
				res = "Copied"
			}
		}
		bt := "Open"
		if hasMade && bool(made.CutOver) {
			bt = "Show"
		}
		open := ui.SecondaryButton(bt, "", func() {
			// Each VM's Move panel lives in Move VMs.
			if m.OpenMoveVM != nil {
				m.OpenMoveVM(vm.ID)
			} else if m.OpenTool != nil {
				m.OpenTool("movevms")
			}
		})
		open.Tooltip = "Open " + vm.Name + "'s Move panel in Move VMs"
		rows = append(rows, []ui.Widget{cellText(name, ui.ToneText), cellText(text, tone), cellText(res, ui.ToneText), ui.HBox(0, open, ui.Spacer())})
	}
	m.add(simpleTable([]string{"VM", "State", "Last result", ""}, []float64{240, 220, 0, 90}, rows))
}

// tbSettings is the queue's "Settings for the new VMs" (a fold on the page,
// a right-side drawer here, rule 330).
func (m *NewMigration) tbSettings() ui.Widget {
	t := m.st.VMware.Target
	tb := m.tb
	var storages, networks []NwChoice
	if t.Inventory != nil {
		storages, networks = t.Inventory.Storages, t.Inventory.Networks
	}
	sel := func(choices []NwChoice, val string, on func(string)) *ui.Select {
		var opts []ui.Option
		for _, c := range choices {
			n := c.Name
			if n == "" {
				n = c.ID
			}
			opts = append(opts, ui.Option{Value: c.ID, Text: n})
		}
		s := pageSelect(opts, val)
		s.Grow = 1
		s.OnChange = on
		return s
	}
	var kids []ui.Widget
	if m.target == "proxmox" || m.target == "nutanix" {
		if len(storages) > 0 {
			first := "Choose storage"
			if m.target == "nutanix" {
				first = "Default container"
			}
			kids = append(kids, formField("Storage for the disks", sel(append([]NwChoice{{ID: "", Name: first}}, storages...), tb.Storage, func(x string) { tb.Storage = x })))
		} else {
			ph := "Container UUID"
			if m.target == "proxmox" {
				ph = "local-lvm"
			}
			f := formInput(ph, 0)
			f.Grow = 1
			f.SetValue(tb.Storage)
			f.OnChange = func(s string) { tb.Storage = strings.TrimSpace(s) }
			kids = append(kids, formField("Storage for the disks", f))
		}
	}
	kids = append(kids,
		formField("Disk bus", sel([]NwChoice{{"virtio", "VirtIO"}, {"scsi", "SCSI"}, {"sata", "SATA"}, {"ide", "IDE"}}, tb.Bus, func(x string) { tb.Bus = x })),
		formField("Network adapter", sel([]NwChoice{{"virtio", "VirtIO"}, {"e1000", "Intel E1000"}}, tb.NIC, func(x string) { tb.NIC = x })))
	nets := map[string]bool{}
	for _, vm := range m.pickedVMs() {
		for _, n := range vm.NICs {
			nets[n.Network] = true
		}
	}
	var names []string
	for n := range nets {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		n := n
		cur := tb.Map[n]
		shown := n
		if shown == "" {
			shown = "No network"
		}
		lab := shown + " goes to"
		if m.target == "scale" {
			lab = shown + ": VLAN"
		}
		if len(networks) > 0 {
			kids = append(kids, formField(lab, sel(append([]NwChoice{{ID: "", Name: "Choose a network"}}, networks...), cur.Network, func(x string) {
				c := tb.Map[n]
				c.Network = x
				tb.Map[n] = c
			})))
		} else {
			ph := "network"
			if m.target == "scale" {
				ph = "0"
			}
			f := formInput(ph, 0)
			f.Grow = 1
			f.SetValue(cur.Network)
			f.OnChange = func(s string) {
				c := tb.Map[n]
				c.Network = strings.TrimSpace(s)
				tb.Map[n] = c
			}
			kids = append(kids, formField(lab, f))
		}
		if m.target == "proxmox" {
			f := formInput("0", 0)
			f.Grow = 1
			f.SetValue(strconv.Itoa(cur.VLAN))
			f.OnChange = func(s string) {
				c := tb.Map[n]
				c.VLAN, _ = strconv.Atoi(strings.TrimSpace(s))
				tb.Map[n] = c
			}
			kids = append(kids, formField(shown+": VLAN tag", f))
		}
	}
	kids = append(kids,
		ui.NewCheckbox("Keep the VMware MAC addresses", tb.KeepMac, func(on bool) { tb.KeepMac = on }),
		ui.NewCheckbox("Quiesce each guest for its copies (VMware Tools, VSS in Windows)", tb.Quiesce, func(on bool) { tb.Quiesce = on }))
	return ui.VBox(10, kids...)
}

// tbOpen is nwTbOpen: the action's window, as a right-side drawer with a
// tick box (rule 55).
func (m *NewMigration) tbOpen(action string, vms []NwVM, label string) {
	if m.ctx == nil || len(vms) == 0 {
		return
	}
	n := len(vms)
	var names []string
	for _, vm := range vms {
		names = append(names, vm.Name)
	}
	body := m.tbBody(action, vms)
	var title, understand, button, alert, lead string
	var list []string
	switch action {
	case "create":
		title, understand, button = "Create and pair "+plural(n, "VM")+" on "+label, "I understand "+plural(n, "new VM")+" are created on "+label, "Create and pair"
		lead = "One VM after another, " + label + " will:"
		list = []string{"upload a pairing disc for each VM under its own pairing name", "create each VM with blank disks the size of its VMware disks (a VM name already used is left alone and reported)", "start each VM from the receiver media; its receiver pairs with this computer by itself"}
	case "copy":
		title, understand, button = "Copy "+plural(n, "VM"), "I understand each VM gets a temporary snapshot in vSphere while it copies", "Copy disks"
		lead = "The VMs keep running. One after another, vSphere will:"
		list = []string{"turn on changed block tracking for each VM, if it is off", `take a snapshot named "Server Inventory and Migration Manager replication" and remove it when the copy ends`, "send each disk to its new VM; later copies send only what changed"}
	default:
		title, understand, button = "Cut over "+plural(n, "VM"), "I understand "+plural(n, "VM")+" are shut down and moved now", "Shut down and cut over"
		alert = "Each VMware VM is shut down through VMware Tools and stays off. Users lose access to it until its new VM is running."
		lead = "One VM after another, in this order:"
		list = []string{"shut the guest down (never a hard power-off)", "copy the last changes and verify every disk", "turn off the new VM on " + label + ", empty its CD/DVD drives, start it from its first disk, and delete its pairing disc"}
	}
	var kids []ui.Widget
	if alert != "" {
		a := ui.Text(alert, 12.5, ui.WeightSemibold, ui.ToneBad)
		a.Wrap = true
		kids = append(kids, a)
	}
	vl := ui.Text(strings.Join(names, ", "), 12.5, ui.WeightSemibold, ui.ToneText)
	vl.Wrap = true
	kids = append(kids, vl, formHelp(lead))
	for _, s := range list {
		l := ui.Text("•  "+s, 12.5, ui.WeightNormal, ui.ToneText)
		l.Wrap = true
		kids = append(kids, l)
	}
	status := formHelp("")
	status.Hidden = true
	var run *ui.Button
	var closeFn func()
	tick := ui.NewConfirmTick(understand, func(on bool) { run.Disabled = !on })
	if exp := bodyExpected(body); exp != "" {
		typedAs(tick, exp, "Type the number of VMs to confirm: "+exp)
	}
	if action == "cutover" {
		run = ui.PrimaryButton(button, nil)
	} else {
		run = ui.PrimaryButton(button, nil)
	}
	run.Disabled = m.confirmStyle() != "none"
	tick.Hidden = m.confirmStyle() == "none"
	run.OnClick = func() {
		run.Disabled = true
		m.tbPost("/api/vmware/target/batch", body, func(err error) {
			if err != nil {
				status.Text, status.Hidden, status.Tone = err.Error(), false, ui.ToneBad
				run.Disabled = false
				return
			}
			m.tbMsg, m.tbMsgBad = "Working on "+plural(n, "VM")+".", false
			if closeFn != nil {
				closeFn()
			}
		})
	}
	kids = append(kids, tick, status)
	cancel := ui.SecondaryButton("Cancel", "", func() { closeFn() })
	d := ui.NewDrawer(title, ui.VBox(10, kids...), run, cancel).Confirm(640)
	closeFn = d.Open(m.ctx)
}

// tbBody is what nwTbOpen posts to /api/vmware/target/batch.
func (m *NewMigration) tbBody(action string, vms []NwVM) map[string]any {
	tb := m.tb
	var ids []string
	for _, vm := range vms {
		ids = append(ids, vm.ID)
	}
	nm := map[string]any{}
	for k, x := range tb.Map {
		nm[k] = map[string]any{"network": x.Network, "vlan": x.VLAN}
	}
	return map[string]any{"vmIds": ids, "action": action,
		"template":   map[string]any{"storage": tb.Storage, "bus": tb.Bus, "nicModel": tb.NIC, "keepMac": tb.KeepMac},
		"networkMap": nm, "quiesce": tb.Quiesce, "ejectMedia": true, "confirm": strconv.Itoa(len(vms))}
}

// tbPost posts a queue action and reads the state again.
func (m *NewMigration) tbPost(path string, body map[string]any, done func(error)) {
	api := m.api
	m.tbMsg, m.tbMsgBad = "", false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out map[string]any
		err := api.Post(ctx, path, body, &out)
		m.post(func() {
			if done != nil {
				done(err)
			} else if err != nil {
				m.tbMsg, m.tbMsgBad = err.Error(), true
			}
			m.load(false)
			m.rerender()
		})
	}()
}
