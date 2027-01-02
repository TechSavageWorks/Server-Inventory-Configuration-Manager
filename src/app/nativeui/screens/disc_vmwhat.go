package screens

import (
	ui "serverinventory/src/app/nativeui"
)

// "Which computer runs what?" in the About of Virtualization Platforms and
// Move VMs (renderVmRoles). The words mirror vmMoveRoles in
// vmware_roles.go, which opens the runbook with the same table.

// vmRole is one computer of a move and what it does.
type vmRole struct{ Key, Tag, Where, Does, Needs string }

func vmReceiverTarget(t string) bool {
	return t == "scale" || t == "nutanix" || t == "proxmox" || t == "physical"
}

func vmMachineWord(target string) string {
	switch target {
	case "physical":
		return "server"
	case "aws":
		return "instance"
	}
	return "VM"
}

// vmRoleRows is vmRoleRows.
func vmRoleRows(target string) []vmRole {
	name, word := vmTargetName(target), vmMachineWord(target)
	source := vmRole{"source", "Being moved", "The VMware VM being moved", "Nothing has to be installed or run in it. Its IP settings are recorded from vCenter before each copy. With BitLocker on, save its recovery keys from your admin computer over PowerShell remoting (Prepare and fix up) before the move.", "VMware Tools running, so the guest can be quiesced and shut down cleanly."}
	after := vmRole{"after", "After the move", "The new " + word + ", after it starts", "Nothing has to be installed in it either: Prepare and fix up reaches it from the Hyper-V host through PowerShell Direct, or over the network with PowerShell remoting, to put back the IP settings, remove VMware Tools and hidden old adapters and bring disks online. Running this application inside it still works as a fallback. Then collect again and compare (Compare before and after).", "Its network and storage drivers, installed before the move."}
	if target == "hyperv" {
		return []vmRole{{"console", "Runs the move", "The Hyper-V host that will run the VM", "Run this application here as administrator: read vCenter or ESXi (Discovery), plan, then Copy disks and Cut over in Move VMs. The disks are written here as VHDX files and the Hyper-V VM is created here. Or run it on your admin computer and connect to the Hyper-V host or failover cluster from Move VMs (PowerShell remoting): the disks are then written onto the chosen node and the VM is created there, highly available if asked.", "The Hyper-V role and its PowerShell module, HTTPS access to vCenter and the ESXi hosts, and room for the disks. From an admin computer instead: PowerShell remoting (WinRM) to the host and an account that is an administrator on it."}, source, after}
	}
	if !vmReceiverTarget(target) {
		tool := "Azure Migrate"
		if target == "aws" {
			tool = "AWS Application Migration Service"
		}
		return []vmRole{{"console", "Plans the move", "Your admin computer", "Run this application here to read vCenter or ESXi and plan. Copy the VM with " + tool + ".", "HTTPS access to vCenter."}, source, after}
	}
	connect, reach := "connect to "+name+", upload the media, create the VM, ", ", "+name
	recv := vmRole{"receiver", "Receives the disks", "The new VM on " + name + ", while it boots the receiver media", "Nothing to install or type: it starts from the receiver ISO, reads its own pairing disc, pairs with your admin computer by itself and writes each disk onto its own blank disk. The pairing disc is deleted at the cutover.", "Disks at least as large as the VMware disks (created for you) and a network that reaches your admin computer."}
	if target == "physical" {
		connect, reach = "", ""
		recv = vmRole{"receiver", "Receives the disks", "The new physical server, while it boots the receiver media", "Boot it from the receiver ISO (USB stick or virtual media). It shows its address, pairing code and certificate thumbprint on its console and writes each disk onto a blank disk.", "Blank disks at least as large as the VMware disks, and the storage and network drivers you added to the media."}
	}
	return []vmRole{{"console", "Runs the move", "Your admin computer or jump box (Windows)", "Run this application here: read vCenter or ESXi (Discovery), plan, build the receiver media, then (in Move VMs) " + connect + "check the receiver, Copy disks and Cut over. The disks pass through this computer on their way to the receiver.", "The Windows ADK and its Windows PE add-on (for the receiver media), HTTPS access to vCenter, the ESXi hosts" + reach + " and the receiver, and a fast link to both."}, source, recv, after}
}

// vmRolesText is the summary, what this computer is ("" when not known)
// and whether that needs a word of warning.
func vmRolesText(target string, st jv, computer string) (summary, here string, warn bool) {
	switch target {
	case "hyperv":
		summary = "Run this application on the Hyper-V host, or on your admin computer connected to the Hyper-V host or cluster. Nothing is installed in the VMware VM."
	case "physical":
		summary = "Run this application on your admin computer; the new server boots the receiver media. Nothing is installed in the VMware VM."
	case "azure":
		summary = "Plan here, then copy with Azure Migrate."
	case "aws":
		summary = "Plan here, then copy with AWS Application Migration Service."
	default:
		summary = "Run this application on your admin computer; the new VM on " + vmTargetName(target) + " boots the receiver media. Nothing is installed in the VMware VM."
	}
	on, known := st["hyperVHere"].(bool)
	if target != "hyperv" || !known {
		return summary, "", false
	}
	this := "This computer"
	if computer != "" {
		this += " (" + computer + ")"
	}
	h := st.o("hvRemote")
	switch {
	case on:
		return summary, this + " is a Hyper-V host.", false
	case h.b("connected"):
		host := h.o("info").s("computer")
		if host == "" {
			host = h.s("host")
		}
		return summary, this + " runs the move and is connected to Hyper-V host " + host + ".", false
	}
	return summary, this + " is not a Hyper-V host: you can read and plan here; run the move on the Hyper-V host, or connect to it from Move VMs (Another Hyper-V host or cluster).", true
}

// vmRolesFlow is where the disks travel.
func vmRolesFlow(target string) string {
	switch {
	case target == "hyperv":
		return "VMware datastore → HTTPS (a vSphere snapshot) → this application on the Hyper-V host → VHDX files → the new Hyper-V VM."
	case vmReceiverTarget(target):
		return "VMware datastore → HTTPS (a vSphere snapshot) → this application on your admin computer → HTTPS with the pairing code → the receiver on the new " + vmMachineWord(target) + " → its own disks."
	}
	return ""
}

// rolesBox is #vmRoles, open: About is where a person came to read it.
func (s *VmPlatforms) rolesBox() ui.Widget {
	target := s.m.tgt()
	summary, here, warn := vmRolesText(target, s.st, s.computer)
	kids := []ui.Widget{ui.Text("Which computer runs what?", 13, ui.WeightBold, ui.ToneText), bodyText(summary, 12, ui.WeightNormal, "#334156")}
	if here != "" {
		ink := "#1d4ed8"
		if warn {
			ink = "#9a4a07"
		}
		kids = append(kids, bodyText(here, 12, ui.WeightSemibold, ink))
	}
	for _, r := range vmRoleRows(target) {
		mine := r.Key == "console" && target == "hyperv" && s.st.b("hyperVHere")
		tags := ui.HBox(4, roleTag(r.Tag, false))
		if mine {
			tags.Children = append(tags.Children, roleTag("This computer", true))
		}
		card := ui.VBox(4, tags, bodyText(r.Where, 12.5, ui.WeightBold, "#1b2942"), bodyText(r.Does, 12, ui.WeightNormal, "#334156"), bodyText("Needs: "+r.Needs, 12, ui.WeightNormal, "#52647c"))
		card.StyleFn = func(x *ui.Ctx) ui.Style {
			st := ui.Style{Background: x.Theme.Panel, Border: x.Theme.Themed(ui.Hex("#d6e0ee"), ui.TwinFill), BorderW: 1, Radius: 8, Padding: ui.Sym(9, 10)}
			if mine {
				st.Border, st.BorderW = ui.Hex("#2563eb"), 2
			}
			return st
		}
		kids = append(kids, card)
	}
	if f := vmRolesFlow(target); f != "" {
		kids = append(kids, mvRich("Disks travel:", "#334156", f, "#334156", nil))
	}
	return ui.VBox(8, append(kids, bodyText("Moving a physical server, or a VM on a platform Discovery does not read? Use Replicate servers, or Send in Receive and send disks: the agent or Send runs on that machine, the receiver on the new host.", 12, ui.WeightNormal, "#334156"))...)
}

// roleTag is .vm-role-tag.
func roleTag(text string, you bool) ui.Widget {
	l := &ui.Label{Text: text, Size: 10.5, Weight: ui.WeightBold, FzMin: -1}
	l.ColorFn = func(x *ui.Ctx) ui.Color {
		if you {
			return ui.Hex("#ffffff")
		}
		return x.Theme.Themed(ui.Hex("#1d4ed8"), ui.TwinText)
	}
	b := ui.VBox(0, l)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		fill := x.Theme.Themed(ui.Hex("#e6eefb"), ui.TwinFill)
		if you {
			fill = ui.Hex("#2563eb")
		}
		return ui.Style{Background: fill, Radius: 8, Padding: ui.Sym(1, 7)}
	}
	return b
}
