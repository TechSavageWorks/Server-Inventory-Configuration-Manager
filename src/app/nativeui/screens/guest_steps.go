package screens

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Prepare and fix up's last steps: Record settings and Check and fix for
// Windows (renderVmGuest and its buttons), and What to do for Linux over
// SSH (lxSync, lxRun, lxRenderRun).

func (g *GuestFix) buildRecord() *ui.Box {
	g.recordNote = formHelp("")
	g.recordNote.Hidden = true
	g.captureB = ui.PrimaryButton("Record settings", func() { g.run("capture", "Recording this VM's settings.") })
	g.loadB = ui.SecondaryButton("Load a recording…", "", func() {
		g.post("/api/vmware/guest-load", map[string]any{}, g.message, func(err error, raw json.RawMessage) {
			var out struct {
				Selected bool `json:"selected"`
			}
			if err == nil && json.Unmarshal(raw, &out) == nil && out.Selected {
				g.run("status", "Reading this VM's current state.")
			}
		})
	})
	g.openB = ui.SecondaryButton("Open work folder", "", func() { g.post("/api/open", map[string]any{"kind": "guestfolder"}, g.message, nil) })
	g.message = mgStatus()
	g.factComputer, g.factOn, g.factOS, g.factRecorded = mgFact(), mgFact(), mgFact(), mgFact()
	for _, l := range []*ui.Label{g.factComputer, g.factOn, g.factOS, g.factRecorded} {
		l.Wrap = true
	}
	fc := newEqualCols(4, 12)
	fc.Top = true
	fc.Children = []ui.Widget{mgFactBox("Computer", g.factComputer), mgFactBox("Running on", g.factOn), mgFactBox("Windows", g.factOS), mgFactBox("Recorded", g.factRecorded)}
	g.facts = ui.VBox(0, fc)
	g.facts.Hidden = true
	g.findings = ui.VBox(0)
	g.vcLink = ui.NewLinkButton("Record a VMware VM's IP settings from vCenter (no sign-in to the VM)", g.openVcenter)
	g.vcMsg = mgStatus()
	win := ui.VBox(10, gtHeading("Record its settings before the cutover (optional)"),
		formHelp("Reads IP settings, disks, drivers, running services and activation while the machine still runs on the old platform, so they can be put back after the move. It changes nothing. A VMware VM moved by this application has its IP settings recorded from vCenter already."),
		g.recordNote, mgRow2(g.captureB, g.loadB, g.openB), g.message, g.facts, g.findings, ui.HBox(0, g.vcLink, ui.Spacer()))

	// Linux: What to do.
	var modes []ui.Option
	for _, m := range gtLxModes {
		modes = append(modes, ui.Option{Value: m.value, Text: m.text})
	}
	g.lxMode = ui.NewSelect(modes, "check", func(string) { g.lxSync(); g.relayout() })
	g.lxMode.Height = 32
	g.lxDisk = formInput("/dev/sdb", 0)
	g.lxDisk.Height = 32
	g.lxDisk.OnChange = func(string) { g.lxSync(); g.relayout() }
	g.lxTools = ui.NewCheckbox("Remove VMware Tools (open-vm-tools) once it runs on Hyper-V", true, nil)
	g.lxDaemons = ui.NewCheckbox("Install the Hyper-V daemons from the distribution's repositories", true, nil)
	g.lxReboot = ui.NewCheckbox("Restart once when an adapter name or IP setting changes", true, nil)
	g.lxTrustText = formHelp("")
	g.lxTrust = &NoteBox{Fill: ui.Hex("#fff8e6"), Line: ui.Hex("#f0d08a"), Pad: ui.Insets{Top: 8, Right: 10, Bottom: 8, Left: 10}}
	g.lxTrust.Children = []ui.Widget{ui.VBox(8, g.lxTrustText, ui.HBox(0, ui.SecondaryButton("Trust this key and run", "", func() { g.lxRun(g.lxOffered) }), ui.Spacer()))}
	g.lxTrust.Hidden = true
	g.lxTick = ui.NewConfirmTick("", func(bool) { g.lxSync(); g.relayout() })
	g.lxForget = ui.SecondaryButton("Forget the account", "", func() {
		g.lxPostRaw(map[string]any{"action": "forget", "vm": g.lxVm.Value, "address": strings.TrimSpace(g.lxAddress.Value)}, func(err error, _ json.RawMessage) {
			if err != nil {
				mgSay(g.lxStatus, err.Error(), true)
			} else {
				mgSay(g.lxStatus, "The account was forgotten.", false)
			}
		})
	})
	g.lxLog = ui.SecondaryButton("Log", "", func() {
		if r := g.lxCurrentRun(); r != nil {
			n := r.VM
			if n == "" {
				n = r.Address
			}
			g.openLog(n)
		}
	})
	g.lxLog.Hidden = true
	g.lxStatus = mgStatus()
	g.lxRunBox = ui.VBox(8)
	two := newEqualCols(2, 12)
	two.Children = []ui.Widget{formField("What to do", g.lxMode), formField("Moved disk on the helper computer", g.lxDisk)}
	lx := ui.VBox(10, gtHeading("What to do"), two, g.lxTools, g.lxDaemons, g.lxReboot, g.lxTrust, g.lxTick, mgRow2(g.lxForget, g.lxLog), g.lxStatus, g.lxRunBox)
	g.winOnly = append(g.winOnly, win)
	g.lxOnly = append(g.lxOnly, lx)
	return ui.VBox(10, win, lx)
}

func (g *GuestFix) buildCheck() *ui.Box {
	g.empty = formHelp("Choose Check what needs fixing to see what to do on this machine.")
	g.ipText, g.ghostText, g.diskText, g.toolsText = formHelp(""), formHelp(""), formHelp(""), formHelp("")
	g.ipRows, g.ghostRows, g.diskRows, g.actText = ui.VBox(8), ui.VBox(6), ui.VBox(6), ui.VBox(4)
	g.bitlockerB = ui.SecondaryButton("Save keys and suspend…", "", g.askBitLocker)
	g.applyB = ui.SecondaryButton("Put back IP settings…", "", g.askApply)
	g.undoB = ui.SecondaryButton("Undo…", "", func() {
		g.confirm("undo", "Undo IP changes", "Undo changes", "Restoring the adapter settings saved before the change.", "", nil,
			[]string{"Puts back the adapter settings saved just before the last Put back IP settings."}, nil, nil)
	})
	g.ghostsB = ui.SecondaryButton("Remove selected…", "", g.askGhosts)
	g.disksB = ui.SecondaryButton("Bring online…", "", g.askDisks)
	g.key = formInput("XXXXX-XXXXX-XXXXX-XXXXX-XXXXX", 0)
	g.key.Height = 32
	g.key.OnChange = func(string) { g.syncButtons(); g.relayout() }
	g.avmaB = ui.SecondaryButton("Use the AVMA key", "", func() {
		if a := g.activation(); a != nil && a.AvmaKey != "" {
			g.key.SetValue(a.AvmaKey)
			g.syncButtons()
			g.relayout()
		}
	})
	g.activateB = ui.SecondaryButton("Activate…", "", g.askActivate)
	g.toolsB = ui.SecondaryButton("Remove VMware Tools…", "", g.askTools)
	row := func(kids ...ui.Widget) ui.Widget { return mgRow2(kids...) }
	// .migrate-card with its title wrapping in a narrow column.
	mgCard := func(title string, kids ...ui.Widget) ui.Widget {
		h := ui.Text(title, 13, ui.WeightSemibold, ui.ToneText)
		h.Wrap = true
		b := ui.VBox(8, append([]ui.Widget{h}, kids...)...)
		b.StyleFn = func(x *ui.Ctx) ui.Style {
			return ui.Style{BorderW: 1, Border: x.Theme.Line, Radius: 8, Padding: ui.Uniform(12)}
		}
		return b
	}
	c1 := mgCard("Before removing a virtual TPM: BitLocker keys", formHelp("Saves every BitLocker volume's recovery password to a file in your output folder and suspends BitLocker, so Windows starts without asking for the key after the virtual TPM is removed or the VM moves."), row(g.bitlockerB))
	c2 := mgCard("Put back IP settings", g.ipText, g.ipRows, row(g.applyB, g.undoB))
	c3 := mgCard("Remove hidden network adapters", g.ghostText, g.ghostRows, row(g.ghostsB))
	c4 := mgCard("Bring disks online", g.diskText, g.diskRows, row(g.disksB))
	c5 := mgCard("Activate Windows", g.actText, formField("Product key (optional; leave blank to activate with the key already installed)", g.key), row(g.avmaB, g.activateB))
	c6 := mgCard("Remove VMware Tools", g.toolsText, row(g.toolsB))
	r1, r2 := newEqualCols(3, 12), newEqualCols(3, 12)
	r1.Top, r2.Top = true, true
	r1.Children, r2.Children = []ui.Widget{c1, c2, c3}, []ui.Widget{c4, c5, c6}
	g.cards = ui.VBox(12, r1, r2)
	g.cards.Hidden = true
	g.afterNotes = ui.VBox(0)
	return ui.VBox(10, gtHeading("Check and fix the new machine"),
		formHelp("Once the machine runs on its new platform, the check compares it with the recording and lists what to fix. It changes nothing. Each fix asks you to confirm it first, and network changes save the current settings so you can undo them."),
		g.empty, g.cards, g.afterNotes)
}

func (g *GuestFix) activation() *struct {
	Severity    string `json:"Severity"`
	Message     string `json:"Message"`
	Licensed    *bool  `json:"Licensed"`
	Channel     string `json:"Channel"`
	Status      string `json:"Status"`
	Before      string `json:"Before"`
	AvmaKey     string `json:"AvmaKey"`
	AvmaEdition string `json:"AvmaEdition"`
	CanActivate bool   `json:"CanActivate"`
} {
	if g.result == nil {
		return nil
	}
	return g.result.Activation
}

// gtFind is one .vm-findings item with the page's severity words.
func gtFind(sev, msg string) ui.Widget {
	switch sev {
	case "warning", "good":
	default:
		sev = ""
	}
	return vmFinding(sev, msg, "")
}

// gtCheckRow is vmCheckRow: a tick box with its detail under it.
func gtCheckRow(label, detail string, on bool, change func(bool)) ui.Widget {
	c := ui.NewCheckbox(label, on, change)
	c.Wrap = true
	if detail == "" {
		return c
	}
	d := ui.VBox(0, formHelp(detail))
	d.Style.Padding = ui.Insets{Left: 24}
	return ui.VBox(2, c, d)
}

// renderResult is renderVmGuest.
func (g *GuestFix) renderResult() {
	r := g.result
	var state *GtMachine
	if r != nil {
		state = r.State
	}
	g.facts.Hidden, g.empty.Hidden, g.cards.Hidden = state == nil, state != nil, state == nil
	g.findings.Children = nil
	g.afterNotes.Children = nil
	if state == nil {
		g.syncButtons()
		return
	}
	cap := r.Capture
	dom := ""
	if state.Domain != "" {
		dom = " (" + state.Domain + ")"
	}
	g.factComputer.Text = state.ComputerName + dom
	g.factOn.Text = state.Platform.Name
	if g.factOn.Text == "" {
		g.factOn.Text = "Unknown"
	}
	osText := state.OperatingSystem
	if state.Firmware != "" {
		osText += ", " + state.Firmware
		if state.SecureBoot {
			osText += " with Secure Boot"
		}
	}
	g.factOS.Text = osText
	g.factRecorded.Text = "Not recorded yet"
	if cap != nil && cap.CapturedAt != "" {
		if w := FmtWhen(cap.CapturedAt, g.now(), false, false); w != "" {
			g.factRecorded.Text = w
		} else {
			g.factRecorded.Text = cap.CapturedAt
		}
	}
	var fl []ui.Widget
	if cap != nil {
		for _, f := range cap.Findings {
			fl = append(fl, gtFind(f.Severity, f.Message))
		}
	}
	// Driver checks for the chosen target only; the live state is newer.
	checks := r.TargetChecks
	if checks == nil && cap != nil {
		checks = cap.TargetChecks
	}
	target := "hyperv"
	if g.inv != nil && g.inv.Plan != nil && g.inv.Plan.Target != "" {
		target = g.inv.Plan.Target
	}
	tname := gtTargetNames[target]
	if tname == "" {
		tname = "Hyper-V"
	}
	for _, f := range checks {
		if f.Target == target {
			fl = append(fl, gtFind(f.Severity, "For "+tname+": "+f.Message))
		}
	}
	if len(fl) > 0 {
		g.findings.Children = []ui.Widget{vmFindings(fl...)}
	}

	// IP settings: pair each recorded static adapter with one that exists now.
	present := state.Adapters
	var old []GtAdapter
	if cap != nil && cap.State != nil {
		for _, a := range cap.State.Adapters {
			if a.Static {
				old = append(old, a)
			}
		}
	}
	missing := map[string]bool{}
	for _, a := range r.MissingAddresses {
		missing[a] = true
	}
	choices := map[string]*gtIPChoice{}
	g.ipRows.Children = nil
	for i, a := range old {
		mac := a.MacAddress
		done := true
		for _, x := range a.Addresses {
			if x.Origin == "Manual" && missing[x.Address] {
				done = false
			}
		}
		ch := g.ipChoices[mac]
		if ch == nil {
			idx := 0
			if !done {
				if i < len(present) {
					idx = present[i].InterfaceIndex
				} else if len(present) > 0 {
					idx = present[0].InterfaceIndex
				}
			}
			ch = &gtIPChoice{index: idx, rename: true}
		}
		choices[mac] = ch
		sub := gtAddressText(a)
		if len(a.Gateways) > 0 {
			sub += ", gateway " + a.Gateways[0].NextHop
		}
		if done {
			sub += ". Already on this VM."
		}
		opts := []ui.Option{{Value: "0", Text: "Leave as it is"}}
		for _, p := range present {
			t := p.Name + " - " + p.Description
			if at := gtAddressText(p); at != "" {
				t += " (" + at + ")"
			}
			opts = append(opts, ui.Option{Value: strconv.Itoa(p.InterfaceIndex), Text: t})
		}
		val := strconv.Itoa(ch.index)
		if !dkHasOption(opts, val) {
			val, ch.index = "0", 0
		}
		c := ch
		sel := ui.NewSelect(opts, val, func(v string) {
			c.index, _ = strconv.Atoi(v)
			g.syncButtons()
			g.relayout()
		})
		sel.Height = 30
		head := ui.Text(a.Name+" ("+mac+")", 12.5, ui.WeightSemibold, ui.ToneText)
		head.Wrap = true
		g.ipRows.Children = append(g.ipRows.Children, ui.VBox(4, head, formHelp(sub), sel,
			gtCheckRow("Give it the old name, "+a.Name, "", c.rename, func(on bool) { c.rename = on; g.syncButtons() })))
	}
	g.ipChoices = choices
	switch {
	case cap == nil:
		g.ipText.Text = "No recording yet. Move VMs records a VMware VM's IP settings from vCenter at each copy; or use Record settings before the cutover."
	case len(old) > 0:
		g.ipText.Text = "Choose the new adapter that takes each old adapter's settings."
	default:
		g.ipText.Text = "No static IP settings were recorded."
	}

	// Hidden adapters: VMware ones are ticked at first.
	ghosts := map[string]bool{}
	g.ghostRows.Children = nil
	for _, x := range r.Ghosts {
		on, seen := g.ghostChoices[x.InstanceId]
		if !seen {
			on = x.Vmware
		}
		ghosts[x.InstanceId] = on
		id := x.InstanceId
		d := x.Description
		if d == "" {
			d = "Network adapter"
		}
		g.ghostRows.Children = append(g.ghostRows.Children, gtCheckRow(d, id, on, func(v bool) { g.ghostChoices[id] = v; g.syncButtons(); g.relayout() }))
	}
	g.ghostChoices = ghosts
	g.ghostText.Text = "No hidden network adapters."
	if len(r.Ghosts) > 0 {
		g.ghostText.Text = "Adapters left behind by the old hardware. Their old IP addresses can block putting the settings back."
	}

	// Offline disks, never the boot or system disk.
	disks := map[string]bool{}
	g.diskRows.Children = nil
	n := 0
	for _, d := range state.Disks {
		if !(d.IsOffline || d.IsReadOnly) || d.IsBoot || d.IsSystem {
			continue
		}
		n++
		k := strconv.Itoa(d.Number)
		on, seen := g.diskChoices[k]
		if !seen {
			on = true
		}
		disks[k] = on
		det := formatBytesShort(d.SizeBytes)
		if d.IsOffline {
			det += ", offline"
		}
		if d.IsReadOnly {
			det += ", read-only"
		}
		if d.OfflineReason != "" {
			det += " (" + d.OfflineReason + ")"
		}
		g.diskRows.Children = append(g.diskRows.Children, gtCheckRow("Disk "+k+" "+d.FriendlyName, det, on, func(v bool) { g.diskChoices[k] = v; g.syncButtons(); g.relayout() }))
	}
	g.diskChoices = disks
	g.diskText.Text = "Every disk is online."
	if n > 0 {
		g.diskText.Text = "These disks are offline or read-only, so their drive letters are missing."
	}

	tools := state.VmwareTools
	switch {
	case !tools.Installed && len(tools.Running) > 0:
		g.toolsText.Text = "VMware Tools was uninstalled but left " + strings.Join(tools.Running, ", ") + " behind. Remove VMware Tools turns them off and removes them."
	case !tools.Installed:
		g.toolsText.Text = "VMware Tools is not installed."
	case tools.TurnedOff:
		g.toolsText.Text = "VMware Tools " + tools.Version + " is turned off but still listed in Programs and Features. Remove VMware Tools removes what is left: its services, drivers, driver packages, registry entries and folder."
	case state.Platform.Name == "VMware":
		g.toolsText.Text = "VMware Tools " + tools.Version + " is installed. Remove it after cutover, once the VM runs on the new platform."
	default:
		g.toolsText.Text = "VMware Tools " + tools.Version + " is still installed. Remove it now that the VM no longer runs on VMware."
	}

	g.actText.Children = nil
	if a := r.Activation; a != nil {
		tone := ui.ToneText
		switch a.Severity {
		case "good":
			tone = ui.ToneGood
		case "warning":
			tone = ui.ToneWarn
		}
		m := ui.Text(a.Message, 12.5, ui.WeightSemibold, tone)
		m.Wrap = true
		g.actText.Children = append(g.actText.Children, m)
		if a.Licensed != nil && !*a.Licensed && a.Channel != "" {
			st := a.Status
			if st == "" {
				st = "not activated"
			}
			t := "Status: " + st + ". Channel: " + a.Channel
			if a.Before != "" && a.Before != a.Channel {
				t += " (was " + a.Before + ")"
			}
			g.actText.Children = append(g.actText.Children, formHelp(t+"."))
		}
	} else {
		g.actText.Children = []ui.Widget{formHelp("Choose Check what needs fixing to read Windows activation.")}
	}
	g.avmaB.Hidden = r.Activation == nil || r.Activation.AvmaKey == ""
	if !g.avmaB.Hidden {
		g.avmaB.Tooltip = "AVMA key for Windows Server " + r.Activation.AvmaEdition
	}

	var notes []ui.Widget
	if len(r.MissingAutoServices) > 0 {
		notes = append(notes, gtFind("warning", "Running before the move but not now: "+strings.Join(r.MissingAutoServices, ", ")+"."))
	}
	if len(r.MissingAddresses) > 0 {
		notes = append(notes, gtFind("warning", "Recorded addresses not on any adapter yet: "+strings.Join(r.MissingAddresses, ", ")+"."))
	}
	if cap != nil && len(r.MissingAutoServices) == 0 && len(r.MissingAddresses) == 0 && state.Platform.Name != "VMware" {
		notes = append(notes, gtFind("good", "Every recorded address and running service is back."))
	}
	if len(notes) > 0 {
		g.afterNotes.Children = []ui.Widget{vmFindings(notes...)}
	}
	g.syncButtons()
}

// applyItems is vmGuestApplyItems, in a steady order.
func (g *GuestFix) applyItems() []map[string]any {
	var macs []string
	for mac, c := range g.ipChoices {
		if c.index > 0 {
			macs = append(macs, mac)
		}
	}
	sort.Strings(macs)
	var out []map[string]any
	for _, mac := range macs {
		c := g.ipChoices[mac]
		out = append(out, map[string]any{"capture": mac, "interfaceIndex": c.index, "rename": c.rename})
	}
	return out
}

func gtChosen(m map[string]bool) []string {
	var out []string
	for k, on := range m {
		if on {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// syncButtons is syncVmGuestButtons, with the footer's and the record
// step's own buttons (syncVmButtons' part for this tool).
func (g *GuestFix) syncButtons() {
	r := g.result
	var state *GtMachine
	if r != nil {
		state = r.State
	}
	locked := g.locked("") || (g.needsAdmin() && !g.admin())
	g.applyB.Disabled = locked || len(g.applyItems()) == 0
	g.undoB.Hidden = r == nil || !r.RollbackAvailable
	g.undoB.Disabled = locked
	g.ghostsB.Disabled = locked || len(gtChosen(g.ghostChoices)) == 0
	g.disksB.Disabled = locked || len(gtChosen(g.diskChoices)) == 0
	g.bitlockerB.Disabled = locked
	toolsOK := false
	if state != nil {
		toolsOK = (state.VmwareTools.Installed || len(state.VmwareTools.Running) > 0) && state.Platform.Name != "VMware"
	}
	g.toolsB.Disabled = locked || !toolsOK
	a := g.activation()
	key := strings.TrimSpace(g.key.Value)
	g.activateB.Disabled = locked || a == nil || (!a.CanActivate && key == "") || (key != "" && !gtProductKey.MatchString(key))
	g.avmaB.Disabled = locked
	g.captureB.Disabled = g.locked("") || (g.needsAdmin() && !g.admin())
	g.loadB.Disabled = g.locked("")
	g.forgetB.Disabled = g.locked(g.mode())
	v := g.vm()
	if g.st != nil && !g.busy {
		if v.GuestMessage != "" || g.message.Tone != ui.ToneBad {
			mgSay(g.message, v.GuestMessage, v.GuestError)
		}
	}
}

// confirm is vmGuestConfirm: the shared confirmation drawer with the
// machine's name (rule 55), then the step shows running.
func (g *GuestFix) confirm(action, title, button, running, alert string, items []map[string]any, paras, list []string, after func()) {
	if g.ctx == nil {
		return
	}
	t := g.target()
	computer := g.computerName()
	label := "Type this computer's name to confirm"
	if t.Mode != "" && t.Mode != "local" {
		computer = t.Label
		label = "Type the machine's name, " + computer + ", to confirm"
	}
	who := computer
	if who == "" {
		who = "this machine"
	}
	if items == nil {
		items = []map[string]any{}
	}
	openMigrateDialog(g.ctx, g.api, g.onUI, g.relayout, migrateDialog{
		Title: title, Path: "/api/vmware/guest/" + action, Field: "confirm", Expected: computer, Label: label, Button: button,
		Understand: "I understand " + who + " is changed now", Body: map[string]any{"items": items}, Alert: alert, Paras: paras, List: list,
		After: func() {
			g.markRunning("guest-"+action, running)
			if after != nil {
				after()
			}
		},
		Failed: func(e string) { mgSay(g.message, e, true); g.relayout() },
	})
}

func (g *GuestFix) askApply() {
	items := g.applyItems()
	if len(items) == 0 {
		return
	}
	present := map[int]string{}
	if g.result != nil && g.result.State != nil {
		for _, p := range g.result.State.Adapters {
			present[p.InterfaceIndex] = p.Name
		}
	}
	var list []string
	for _, it := range items {
		idx := it["interfaceIndex"].(int)
		to := present[idx]
		if to == "" {
			to = "adapter " + strconv.Itoa(idx)
		}
		l := it["capture"].(string) + " → " + to
		if it["rename"].(bool) {
			l += " (renamed)"
		}
		list = append(list, l)
	}
	g.confirm("apply", "Put back IP settings", "Put back settings", "Putting back the IP settings.", "", items,
		[]string{"The recorded addresses, gateways, DNS servers and DNS suffix are applied to these adapters. Their current settings are saved first so Undo can put them back. If you are connected over the network, you may lose the connection while the address changes."}, list, nil)
}

func (g *GuestFix) askGhosts() {
	ids := gtChosen(g.ghostChoices)
	names := map[string]string{}
	if g.result != nil {
		for _, x := range g.result.Ghosts {
			names[x.InstanceId] = x.Description
		}
	}
	var items []map[string]any
	var list []string
	for _, id := range ids {
		items = append(items, map[string]any{"instanceId": id})
		n := names[id]
		if n == "" {
			n = "Adapter"
		}
		list = append(list, n+" ("+id+")")
	}
	g.confirm("remove-ghosts", "Remove hidden network adapters", "Remove adapters", "Removing hidden network adapters.", "", items,
		[]string{"These adapters are not connected to this VM any more. Removing them frees their IP addresses. Windows adds an adapter again if the hardware comes back."}, list, nil)
}

func (g *GuestFix) askBitLocker() {
	g.confirm("bitlocker", "Save BitLocker keys and suspend BitLocker", "Save keys and suspend", "Saving the BitLocker recovery keys and suspending BitLocker.",
		"The recovery key file unlocks that machine's drives. Keep it somewhere safe and delete it after the move. BitLocker stays suspended until you resume it (manage-bde -protectors -enable C:).", nil,
		[]string{"Do this before removing the VM's virtual TPM or moving it. Windows then starts on the new platform without the recovery screen."}, nil, nil)
}

func (g *GuestFix) askDisks() {
	nums := gtChosen(g.diskChoices)
	sort.Slice(nums, func(i, j int) bool { a, _ := strconv.Atoi(nums[i]); b, _ := strconv.Atoi(nums[j]); return a < b })
	var items []map[string]any
	var list []string
	for _, n := range nums {
		v, _ := strconv.Atoi(n)
		items = append(items, map[string]any{"number": v})
		list = append(list, "Disk "+n)
	}
	g.confirm("online-disks", "Bring disks online", "Bring online", "Bringing disks online.", "", items,
		[]string{"These disks are brought online and made writable. The boot and system disks are never changed."}, list, nil)
}

func (g *GuestFix) askActivate() {
	key := strings.ToUpper(strings.TrimSpace(g.key.Value))
	a := g.activation()
	if a == nil {
		return
	}
	avma := a.AvmaKey != "" && key == a.AvmaKey
	alert := ""
	if a.Channel == "MAK" && key == "" {
		alert = "This uses one activation from the MAK's count. Do not activate a test VM."
	} else if avma {
		alert = "AVMA works only on a Hyper-V host running an activated Windows Server Datacenter, with the Data Exchange integration service on for this VM."
	}
	button := "Activate"
	var items []map[string]any
	ch := a.Channel
	if ch == "" {
		ch = "unknown"
	}
	para := "Asks Windows to activate now with the key already installed (" + ch + " channel)."
	if key != "" {
		button = "Install the key and activate"
		items = []map[string]any{{"productKey": key}}
		para = "Installs the product key ending in " + key[len(key)-5:] + " and asks Windows to activate. The key replaces the one installed now."
	}
	g.confirm("activate", "Activate Windows", button, "Activating Windows.", alert, items, []string{para}, nil, func() {
		g.key.SetValue("")
		g.syncButtons()
	})
}

func (g *GuestFix) askTools() {
	ver := ""
	if g.result != nil && g.result.State != nil {
		ver = g.result.State.VmwareTools.Version
	}
	g.confirm("remove-tools", "Remove VMware Tools", "Remove VMware Tools", "Removing VMware Tools. This can take a few minutes.",
		"The VM may need a restart afterwards. Do this only after the VM runs on the new platform.", nil,
		[]string{"VMware Tools " + ver + " is removed with its own uninstaller first. Its uninstaller refuses to run outside VMware, so then it is removed by hand: its services and drivers are turned off and deleted, taken out of device filter lists, and its driver packages, hidden VMware devices, Windows Installer and Programs and Features entries, VMware registry key and Program Files folder are removed. Every key is exported to the work folder first. Storage and network drivers, Hyper-V's own services and Windows' mouse drivers are left alone. Restart the VM afterwards."}, nil, nil)
}

// openVcenter is the Record from vCenter fold, as a right-side drawer
// (rule 330).
func (g *GuestFix) openVcenter() {
	if g.ctx == nil {
		return
	}
	var opts []ui.Option
	for _, m := range g.vmwareVMs() {
		t := m.Name
		known := false
		for _, n := range m.NICs {
			known = known || n.GuestKnown
		}
		if !known {
			t += " (VMware Tools did not report its network)"
		}
		opts = append(opts, ui.Option{Value: m.ID, Text: t})
	}
	val := g.vcPicked
	if !dkHasOption(opts, val) && len(opts) > 0 {
		val = opts[0].Value
	}
	var rec *ui.Button
	sel := ui.NewSelect(opts, val, func(v string) {
		g.vcPicked = v
		rec.Disabled = g.locked("") || v == ""
		g.relayout()
	})
	sel.Height = 32
	g.vcPicked = val
	rec = ui.SecondaryButton("Record from vCenter", "", func() {
		if sel.Value == "" {
			return
		}
		g.post("/api/vmware/guest-target/vcenter", map[string]any{"vmId": sel.Value}, g.vcMsg, func(err error, raw json.RawMessage) {
			if err != nil {
				return
			}
			var out struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(raw, &out)
			if out.Message == "" {
				out.Message = "Recorded."
			}
			mgSay(g.vcMsg, out.Message, false)
		})
	})
	rec.Disabled = g.locked("") || val == ""
	mgSay(g.vcMsg, "", false)
	dr := ui.NewDrawer("Record IP settings from vCenter", ui.VBox(10,
		formHelp("VMware Tools reports each adapter's addresses, gateway and DNS servers to vCenter. Move VMs records them by itself before every copy; this records them now. Nothing runs inside the VM. Services, disks, BitLocker and activation are read on the new VM instead."),
		formField("VMware VM", sel), ui.HBox(0, rec, ui.Spacer()), g.vcMsg))
	dr.Kind = ui.DrawerFold
	dr.Width = ui.DrawerNarrow
	dr.Open(g.ctx)
}

// ---- Linux over SSH ----

func (g *GuestFix) lxState() (accounts []GtLxAccount, runs []GtLxRun) {
	v := g.vm()
	return v.LinuxFix.Accounts, v.LinuxFix.Runs
}

// lxKey is the machine's key: its VM, or its address.
func (g *GuestFix) lxKey() string {
	if g.lxVm.Value != "" {
		return "vm:" + strings.ToLower(g.lxVm.Value)
	}
	return "host:" + strings.ToLower(strings.TrimSpace(g.lxAddress.Value))
}

func (g *GuestFix) lxExpected() string {
	if g.lxVm.Value != "" {
		return g.lxVm.Value
	}
	return strings.TrimSpace(g.lxAddress.Value)
}

func (g *GuestFix) lxHeld() *GtLxAccount {
	accounts, _ := g.lxState()
	key := g.lxKey()
	var held *GtLxAccount
	for i := range accounts {
		if accounts[i].Key == key {
			held = &accounts[i]
		}
	}
	return held
}

func (g *GuestFix) lxCurrentRun() *GtLxRun {
	_, runs := g.lxState()
	key := g.lxKey()
	for i := range runs {
		if runs[i].Key == key {
			return &runs[i]
		}
	}
	return nil
}

// renderLxVMs is lxRenderVMs.
func (g *GuestFix) renderLxVMs() {
	vms := gtLinuxVMs(g.inv)
	first := "No Linux VM in the server shown in Discovery"
	if len(vms) > 0 {
		first = "None: type the address"
	}
	opts := []ui.Option{{Value: "", Text: first}}
	for _, m := range vms {
		t := m.Name
		os := m.GuestOSRunning
		if os == "" {
			os = m.GuestOS
		}
		if os != "" {
			t += " (" + os + ")"
		}
		opts = append(opts, ui.Option{Value: m.Name, Text: t})
	}
	keep := g.lxVm.Value
	g.lxVm.Options = opts
	if !dkHasOption(opts, keep) {
		g.lxVm.Value = ""
	}
}

// lxVmChanged is #lxVm's change: its address and the account held for it.
func (g *GuestFix) lxVmChanged() {
	for _, m := range gtLinuxVMs(g.inv) {
		if m.Name == g.lxVm.Value {
			m := m
			if a := gtVMAddress(&m); a != "" {
				g.lxAddress.SetValue(a)
			}
		}
	}
	if h := g.lxHeld(); h != nil {
		g.lxUser.SetValue(h.User)
		if h.Address != "" {
			g.lxAddress.SetValue(h.Address)
		}
	}
	g.lxSync()
	g.relayout()
}

// lxSignWhy is pfLxSignWhy.
func (g *GuestFix) lxSignWhy() string {
	held := g.lxHeld()
	switch {
	case strings.TrimSpace(g.lxAddress.Value) == "":
		return "Type the address."
	case strings.TrimSpace(g.lxUser.Value) == "":
		return "Type the Linux account."
	case g.lxPass.Value == "" && !(held != nil && held.User == strings.TrimSpace(g.lxUser.Value)):
		return "Type the account's password."
	}
	return ""
}

// lxSync is lxSync, and the step's footer.
func (g *GuestFix) lxSync() {
	g.lxSyncQuiet()
	g.render()
}

// lxSyncQuiet is lxSync without drawing the wizard again (render calls it).
func (g *GuestFix) lxSyncQuiet() {
	mode := g.lxMode.Value
	changes := mode != "check"
	fix := mode == "fixup" || mode == "offline"
	g.lxDisk.Disabled = mode != "offline"
	g.lxTools.Disabled = !fix
	g.lxDaemons.Disabled, g.lxReboot.Disabled = mode != "fixup", mode != "fixup"
	g.lxAddressL.Text = "Address of the machine (DNS name or IP address)"
	if mode == "offline" {
		g.lxAddressL.Text = "Address of the Linux helper computer (DNS name or IP address)"
	}
	exp := g.lxExpected()
	who := exp
	if who == "" {
		who = "this machine"
	}
	tickKey := mode + "|" + g.lxKey()
	if g.lxTickKey != tickKey {
		g.lxTickKey = tickKey
		g.lxTick.Checked = false
	}
	g.lxTick.Text = "I understand the fix-up changes " + who + " (every file is saved first)"
	typedAs(g.lxTick, exp, "Type the VM's name (or the address) to confirm: "+exp)
	g.lxTick.Hidden = !changes || ui.ConfirmStyle == "prompt" || ui.ConfirmStyle == "none"
	held := g.lxHeld()
	g.lxPass.Placeholder = ""
	if held != nil && held.User != "" && held.User == strings.TrimSpace(g.lxUser.Value) {
		g.lxPass.Placeholder = "Held for " + held.User + " (leave empty)"
	}
	g.lxForget.Disabled = held == nil
	run := g.lxCurrentRun()
	busy := run != nil && (run.State == "running" || run.State == "waiting")
	why := ""
	switch {
	case busy:
		why = "This machine's fix-up is running."
	case g.lxSignWhy() != "":
		why = g.lxSignWhy()
	case mode == "offline" && !strings.HasPrefix(strings.TrimSpace(g.lxDisk.Value), "/dev/"):
		why = "Name the moved disk, such as /dev/sdb."
	case changes && !g.lxTick.Hidden && !cfmOk(g.lxTick):
		if ui.ConfirmStyle == "typed" {
			why = "Type " + exp + " to confirm."
		} else {
			why = "Tick the box to confirm."
		}
	}
	g.lxWhy = why
	g.runB.Disabled = why != ""
	if g.step == 2 && g.os == "linux" {
		g.why.Text, g.why.Tone = why, ui.ToneMuted
	}
	g.lxRenderRun(run)
}

// lxRenderRun is lxRenderRun: the machine's last run with its bar while it
// runs, its message and its steps (in a right-side drawer, rule 330).
func (g *GuestFix) lxRenderRun(run *GtLxRun) {
	g.lxLog.Hidden = run == nil || (g.OpenLog == nil && g.Jobs == nil)
	sig := ""
	if run != nil {
		b, _ := json.Marshal([]any{run.Key, run.State, run.Message, len(run.Steps), run.Finished, run.Started})
		sig = string(b)
	}
	live := run != nil && (run.State == "running" || run.State == "waiting")
	if sig == g.lxRunSig && !live {
		return
	}
	g.lxRunSig = sig
	g.lxRunBox.Children = nil
	if run == nil {
		return
	}
	title := run.ModeTitle
	if title == "" {
		title = run.Mode
	}
	where := run.Address
	if run.VM != "" {
		where = run.VM + " at " + run.Address
	}
	head := ui.HBox(8, ui.Text(title, 12.5, ui.WeightBold, ui.ToneText), formHelp(where))
	head.Align, head.Wrap = ui.AlignCenter, true
	if live {
		head.Children = append(head.Children, formHelp(gtElapsed(run.Started, g.now())))
	}
	kids := []ui.Widget{head}
	if live {
		pct := math.Min(95, float64(8+len(run.Steps)*10))
		kids = append(kids, &progressBar{Pct: int(pct)})
	}
	msg := formHelp(run.Message)
	if run.State == "failed" {
		msg.Tone = ui.ToneBad
	}
	kids = append(kids, msg)
	if len(run.Steps) > 0 {
		check := 0
		for _, s := range run.Steps {
			if s.Status == "warning" || s.Status == "failed" {
				check++
			}
		}
		label := plural(len(run.Steps), "step")
		if check > 0 {
			label += " · " + itoa(check) + " to check"
		}
		steps := run.Steps
		name := where
		kids = append(kids, ui.HBox(0, ui.NewLinkButton(label, func() {
			if g.ctx == nil {
				return
			}
			var fl []ui.Widget
			for _, s := range steps {
				sev := "good"
				switch s.Status {
				case "failed", "warning":
					sev = "warning"
				case "note", "skipped":
					sev = "note"
				}
				fl = append(fl, vmFinding(sev, s.Step+": "+s.Message, ""))
			}
			dr := ui.NewDrawer(title+": "+name, vmFindings(fl...))
			dr.Kind = ui.DrawerFold
			dr.Open(g.ctx)
		}), ui.Spacer()))
	}
	box := ui.VBox(6, kids...)
	line := ui.Hex("#d6dde8")
	switch run.State {
	case "failed":
		line = ui.Hex("#f1b3ad")
	case "done":
		line = ui.Hex("#b7dcc6")
	}
	box.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{BorderW: 1, Border: x.Theme.Themed(line, ui.TwinFill), Radius: 8, Padding: ui.Sym(8, 10)}
	}
	g.lxRunBox.Children = []ui.Widget{box}
}

// gtElapsed is vmElapsedText.
func gtElapsed(since string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, since)
	if err != nil {
		return ""
	}
	sec := int(math.Max(1, math.Round(now.Sub(t).Seconds())))
	if sec < 60 {
		return fmt.Sprintf("%d s", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%d min %d s", sec/60, sec%60)
	}
	return mpDuration(float64(sec))
}

func (g *GuestFix) lxPostRaw(body map[string]any, done func(error, json.RawMessage)) {
	api := g.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var raw json.RawMessage
		err := api.Post(ctx, "/api/linuxfix", body, &raw)
		g.onUI(func() {
			done(err, raw)
			g.lxSync()
			g.relayout()
		})
		g.load()
	}()
}

// lxRun is lxRun: Check runs at once; a change asks first (Help >
// Settings' prompt style) and sends the confirmation.
func (g *GuestFix) lxRun(trust string) {
	mode := g.lxMode.Value
	exp := g.lxExpected()
	port, _ := strconv.Atoi(strings.TrimSpace(g.lxPort.Value))
	if strings.TrimSpace(g.lxPort.Value) == "" {
		port = 22
	}
	confirm := ""
	if mode != "check" {
		confirm = exp
		if ui.ConfirmStyle == "typed" {
			confirm = cfmVal(g.lxTick)
		}
	}
	addr := strings.TrimSpace(g.lxAddress.Value)
	body := map[string]any{"action": "run", "vm": g.lxVm.Value, "address": addr, "port": port, "user": strings.TrimSpace(g.lxUser.Value),
		"password": g.lxPass.Value, "hostKey": trust, "mode": mode, "disk": strings.TrimSpace(g.lxDisk.Value),
		"removeTools": g.lxTools.Checked, "installDaemons": g.lxDaemons.Checked, "restart": g.lxReboot.Checked, "confirm": confirm}
	goRun := func() {
		mgSay(g.lxStatus, "Connecting to "+addr+".", false)
		g.relayout()
		g.lxPostRaw(body, func(err error, raw json.RawMessage) {
			g.lxTrust.Hidden = true
			if err != nil {
				mgSay(g.lxStatus, err.Error(), true)
				return
			}
			var out struct {
				OK      *bool  `json:"ok"`
				Error   string `json:"error"`
				HostKey string `json:"hostKey"`
				Changed bool   `json:"changed"`
			}
			_ = json.Unmarshal(raw, &out)
			if out.HostKey != "" {
				g.lxOffered = out.HostKey
				lead := "The SSH host key of " + addr + " is not trusted yet: "
				if out.Changed {
					lead = "The SSH host key of " + addr + " changed: "
				}
				g.lxTrustText.Text = lead + out.HostKey + ". Check it on the machine (ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub) before trusting it."
				g.lxTrust.Hidden = false
				mgSay(g.lxStatus, "", false)
				return
			}
			if out.OK != nil && !*out.OK {
				e := out.Error
				if e == "" {
					e = "The fix-up did not start."
				}
				mgSay(g.lxStatus, e, true)
				return
			}
			g.lxPass.SetValue("")
			mgSay(g.lxStatus, gtLxModeName(mode)+" started on "+addr+".", false)
			if mode != "check" {
				g.lxTick.Checked = false
			}
		})
	}
	if mode == "check" {
		goRun()
		return
	}
	text := "Changes " + exp + " as listed above; every file is saved first so Undo can put it back."
	if mode == "undo" {
		text = "Puts back every file the last fix-up of " + exp + " changed and rebuilds its initramfs."
	}
	cfmAsk(g.ctx, gtLxModeName(mode)+"?", []string{text}, "Run", goRun)
}
