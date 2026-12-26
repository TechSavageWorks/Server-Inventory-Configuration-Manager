package screens

import (
	"encoding/json"

	ui "serverinventory/src/app/nativeui"
)

// vmToolHead is what the page's #tabVmware card shows above every tool it
// holds (Prepare and fix up, Receive and send disks, Start VMs from copies,
// Compare before and after): "Moving to" beside the title, the last read's
// message, and why the tool's buttons are off while something else runs.
type vmToolHead struct {
	api  API
	onUI func(func())
	// relayout lays the window out again.
	relayout func()
	tool     string
	// OpenTool shows the tool that holds things up.
	OpenTool func(tool string)
	// Held, when set, says whether what runs holds this tool back; nil
	// means that it always does.
	Held func() bool

	Target  *ui.Box
	Message *ui.Label
	Busy    *vmNotice

	sel     *ui.Select
	plan    jv
	loaded  bool
	loading bool
	saving  bool
	serial  float64
	saveErr string
}

func newVMToolHead(api API, tool string, onUI func(func()), relayout func()) *vmToolHead {
	h := &vmToolHead{api: api, tool: tool, onUI: onUI, relayout: relayout}
	h.sel = vmTargetSelect(h.pick)
	h.Target = movingToRow(h.sel)
	h.Message = bodyText("", 12, ui.WeightNormal, "#52647c")
	h.Message.Hidden = true
	h.Busy = vmBusyNotice(true)
	return h
}

// vmTargetSelect is #vmTargetSelect.
func vmTargetSelect(pick func(string)) *ui.Select {
	s := ui.NewSelect([]ui.Option{{Value: "hyperv", Text: "Hyper-V"}, {Value: "scale", Text: "Scale Computing HyperCore"}, {Value: "nutanix", Text: "Nutanix AHV"},
		{Value: "proxmox", Text: "Proxmox VE (KVM)"}, {Value: "azure", Text: "Microsoft Azure"}, {Value: "aws", Text: "Amazon EC2"}, {Value: "physical", Text: "Physical server (V2P)"}}, "hyperv", pick)
	s.FixedW, s.Height = 194, 28
	s.Label = "Moving to"
	return s
}

func movingToRow(s *ui.Select) *ui.Box {
	r := ui.HBox(4, vmText("Moving to", 11.5, ui.WeightSemibold, ui.ToneText), s)
	r.Align = ui.AlignCenter
	return r
}

// vmNotice is a .busy-notice: what runs, with Details when it is long, and
// the button that shows it.
type vmNotice struct {
	NoteBox
	// Full is the whole text; the line shows its first sentence (shortInto).
	Full string
	text *ui.Label
	more *ui.LinkButton
	open *ui.Button
	ctx  *ui.Ctx
}

func (n *vmNotice) Layout(x *ui.Ctx, r ui.Rect) {
	n.ctx = x
	n.NoteBox.Layout(x, r)
}

// vmBusyNotice is #vmBusyNotice (info, blue) or #vmReadNotice (yellow),
// hidden until something runs.
func vmBusyNotice(info bool) *vmNotice {
	n := &vmNotice{}
	fill, line, ink := "#fff9ea", "#f0cf8a", "#74551f"
	if info {
		fill, line, ink = "#f1f7ff", "#b9d3f2", "#1f4f86"
	}
	n.text = bodyText("", 12.5, ui.WeightNormal, ink)
	n.text.Shrink = true
	n.more = ui.NewLinkButton("Details", nil)
	n.open = ui.SecondaryButton("", "", nil)
	say := ui.HBox(4, n.text, n.more)
	say.Align, say.Shrink = ui.AlignCenter, true
	row := ui.HBox(10, grow(say), n.open)
	row.Align = ui.AlignCenter
	n.Fill, n.Line, n.Pad = ui.Hex(fill), ui.Hex(line), ui.Insets{Top: 7, Right: 8.4, Bottom: 7, Left: 8.4}
	n.Children = []ui.Widget{row}
	n.Hidden = true
	return n
}

// show is renderBusyNotice; an empty why hides the notice.
func (n *vmNotice) show(why, label, tool string, openTool func(string)) {
	n.Hidden, n.Full = why == "", why
	if why == "" {
		return
	}
	n.text.Text, n.more.Hidden = why, true
	if len([]rune(why)) > 120 {
		n.text.Text, n.more.Hidden = errHead(why), false
		n.more.OnClick = func() { openDetails(n.ctx, "Details", why) }
	}
	n.open.Text = label
	n.open.Hidden = openTool == nil || label == ""
	n.open.OnClick = func() { openTool(tool) }
}

// vmLater is what the VM tools add to the reason.
func vmLater(why string) string {
	if why == "" {
		return ""
	}
	return why + " Steps here that change VMs or this computer are available again when it finishes."
}

// vmBusyWhy is busyWhy: the first other operation that holds things up,
// what its button says and the tool that shows it.
func vmBusyWhy(v jv, other vmOtherRuns) (text, label, tool string) {
	switch {
	case other.Running:
		return "A collection of this server is running.", "Open Servers", "server"
	case other.Restore.Status == "running":
		return "A restore is running.", "Open Restore", "restore"
	case other.Migrate.Running:
		return "A file share migration step is running.", "Open Move file shares", "shares"
	case other.Convert.Running:
		return "A disk conversion is running.", "Open Convert disk images", "convert"
	case v.b("running"):
		return "A VMware step is running: " + vmBusyName(v.s("action")) + ".", "Open it", vmActionTool(v.s("action"))
	case v.o("planCopy") != nil:
		return vmPlanCopyText(v.o("planCopy")) + ".", "Open Migration plans", "servers"
	}
	return "", "", ""
}

// sync takes a whole GET /api/state read, on the UI thread. busy says that
// this tool has a request of its own on the way.
func (h *vmToolHead) sync(state json.RawMessage, busy bool) {
	var other vmOtherRuns
	var in struct {
		VMware json.RawMessage `json:"vmware"`
	}
	if json.Unmarshal(state, &in) != nil || json.Unmarshal(state, &other) != nil {
		return
	}
	v := jvParse(in.VMware)
	h.Message.Text = v.s("message")
	if h.saveErr != "" {
		h.Message.Text = h.saveErr
	}
	h.Message.Hidden = h.Message.Text == ""
	h.Message.Tone = ui.ToneMuted
	muted := ui.Hex("#52647c")
	h.Message.ColorFn = func(x *ui.Ctx) ui.Color { return x.Theme.Themed(muted, ui.TwinText) }
	if h.saveErr != "" || v.s("status") == "connectfailed" {
		h.Message.Tone, h.Message.ColorFn = ui.ToneBad, nil
	}
	why, label, tool := "", "", ""
	if !busy && !(v.b("running") && vmActionTool(v.s("action")) == h.tool) && (h.Held == nil || h.Held()) {
		why, label, tool = vmBusyWhy(v, other)
	}
	h.sel.Disabled = busy || h.saving || v.b("running")
	h.Busy.show(vmLater(why), label, tool, h.OpenTool)
	if n := v.n("inventorySerial"); !h.Target.Hidden && !h.loading && !h.saving && (!h.loaded || n != h.serial) {
		h.loadPlan(n)
	}
}

// loadPlan reads the open inventory's plan, which holds the platform.
func (h *vmToolHead) loadPlan(serial float64) {
	h.loading = true
	api := h.api
	go func() {
		var raw json.RawMessage
		err := discGet(api, "/api/vmware/inventory", &raw)
		h.onUI(func() {
			h.loading = false
			if err != nil {
				return
			}
			h.loaded, h.serial = true, serial
			h.plan = jvParse(raw).o("plan")
			if t := h.plan.s("target"); t != "" {
				h.sel.Value = t
			}
			h.relayout()
		})
	}()
}

// pick is changeVmTarget: the choice is kept in the open inventory's plan,
// read again first so that nothing another tool saved is lost.
func (h *vmToolHead) pick(target string) {
	if h.plan == nil {
		return
	}
	h.saving, h.saveErr = true, ""
	api := h.api
	go func() {
		var raw json.RawMessage
		err := discGet(api, "/api/vmware/inventory", &raw)
		plan := jvParse(raw).o("plan")
		if err == nil && plan != nil {
			plan["target"] = target
			var out json.RawMessage
			if err = discPost(api, "/api/vmware/plan", map[string]any{"plan": map[string]any(plan)}, &out); err == nil {
				if p := jvParse(out).o("plan"); p != nil {
					plan = p
				}
			}
		}
		h.onUI(func() {
			h.saving = false
			if err != nil {
				h.saveErr = err.Error()
				if t := h.plan.s("target"); t != "" {
					h.sel.Value = t
				}
				h.Message.Text, h.Message.Hidden = h.saveErr, false
				h.Message.Tone, h.Message.ColorFn = ui.ToneBad, nil
			} else if plan != nil {
				h.plan = plan
			}
			h.relayout()
		})
	}()
}
