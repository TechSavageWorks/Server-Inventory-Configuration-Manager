package screens

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// Adapters that are off on the old host stay off (rule 568).

// vmUnconnectedNet is the network map's entry for adapters that are not
// connected on the old host (vmUnconnectedNetwork in vmware_plan.go).
const vmUnconnectedNet = "Adapters that are not connected"

// nicNetwork is vmNicNetwork: the network map entry an adapter follows.
func nicNetwork(network string, off bool) string {
	if off {
		return vmUnconnectedNet
	}
	return network
}

// nicOff is vmNicOff: the adapter gets no switch, because it is off on the
// old host or its network is set to Not connected, and no switch is named.
func nicOff(network string, off bool, nets []NetMap) bool {
	name := nicNetwork(network, off)
	if name == "" {
		return false
	}
	for _, n := range nets {
		if n.Source == name {
			return strings.TrimSpace(n.TargetName) == "" && (off || n.NotConnected)
		}
	}
	return off
}

// offPlan is what a cutover window reads of a migration plan: the networks
// it keeps for its VMs, and which of them will be on none (rule 586).
type offPlan struct {
	ID       string   `json:"id"`
	Server   string   `json:"server"`
	Networks []NetMap `json:"networks"`
	VMs      []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		State      string `json:"state"`
		OffNetwork bool   `json:"offNetwork"`
		// How its last round read the disks (wholeText).
		Source   string `json:"source"`
		LastMode string `json:"lastMode"`
		LastWhy  string `json:"lastWhy"`
		Rounds   int    `json:"rounds"`
		// Overrides are the VM's own settings, before the plan's.
		Overrides map[string]any `json:"overrides"`
	} `json:"vms"`
	Settings map[string]any `json:"settings"`
}

// moveNetworks is vmMoveNetworks: the networks a VM moves with, its plan's
// own first and then the shared network map.
func (v *NwInventory) moveNetworks(plans []offPlan, id string) []NetMap {
	var out []NetMap
	server := v.Inventory.Server
own:
	for _, p := range plans {
		if server != "" && !strings.EqualFold(p.Server, server) {
			continue
		}
		for _, x := range p.VMs {
			if x.ID == id && x.State != "done" {
				out = append(out, p.Networks...)
				break own
			}
		}
	}
	if v.Plan != nil {
		for _, n := range v.Plan.Networks {
			if !hasNet(out, n.Source) {
				out = append(out, n)
			}
		}
	}
	return out
}

// offNetworkText is vmOffNetworkText: the cutover window's sentence about
// the VMs that no adapter puts on a network. The plan itself says it, also
// while another server is shown in Discovery.
func (v *NwInventory) offNetworkText(plans []offPlan, ids []string) string {
	var names []string
	for _, id := range ids {
		if n := planOffName(plans, id); n != "" {
			names = append(names, n)
			continue
		}
		if v == nil || v.Inventory == nil {
			continue
		}
		for _, vm := range v.Inventory.VMs {
			if vm.ID != id {
				continue
			}
			nets, off := v.moveNetworks(plans, id), len(vm.NICs) > 0
			for _, n := range vm.NICs {
				off = off && nicOff(n.Network, n.NotConnecting, nets)
			}
			if off {
				names = append(names, vm.Name)
			}
			break
		}
	}
	if len(names) == 0 {
		return ""
	}
	adapters, it, more := "their adapters are", "them", ""
	if len(names) == 1 {
		adapters, it = "its adapters are", "it"
	}
	if len(names) > 6 {
		names, more = names[:6], fmt.Sprintf(" and %d more", len(names)-6)
	}
	return strings.Join(names, ", ") + more + " won't be on a network after the cutover: " + adapters + " not connected on the old host or set to Not connected in the plan. Connect " + it + " in Hyper-V Manager when needed."
}

func planOffName(plans []offPlan, id string) string {
	for _, p := range plans {
		for _, x := range p.VMs {
			if x.ID == id && x.OffNetwork {
				return x.Name
			}
		}
	}
	return ""
}

// noFixText is vmNoFixText: the cutover window's sentence about the VMs that
// no fix-up runs on, because no guest account is held and the plan doesn't fix
// up from the host (rule 590).
func noFixText(plans []offPlan, ids []string) string {
	var names []string
	for _, p := range plans {
		for _, v := range p.VMs {
			if !containsStr(ids, v.ID) || v.State == "done" || containsStr(names, v.Name) {
				continue
			}
			on := func(k string) bool {
				x, own := v.Overrides[k]
				if !own {
					x = p.Settings[k]
				}
				return x == true
			}
			if on("fixUp") && on("startVms") && !on("fixUpOffline") {
				names = append(names, v.Name)
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	their, self, more := "their", "themselves", ""
	if len(names) == 1 {
		their, self = "its", "itself"
	}
	if len(names) > 6 {
		names, more = names[:6], fmt.Sprintf(" and %d more", len(names)-6)
	}
	return strings.Join(names, ", ") + more + " won't get " + their + " IP settings back by " + self + ": no guest administrator account is held, and the plan does not fix up from the Hyper-V host. Turn that on in Plan settings, New VMs, or enter an account."
}

// wholeText is vmWholeText: the cutover window's sentence about the VMs whose
// final copy reads the whole disks (readsWhole in dryrun.go).
func wholeText(plans []offPlan, ids []string) string {
	var names []string
	for _, p := range plans {
		for _, v := range p.VMs {
			if containsStr(ids, v.ID) && !containsStr(names, v.Name) && v.Source == "hyperv" &&
				(strings.Contains(v.LastWhy, "configuration version") || v.LastMode == "full" && v.Rounds >= 2) {
				names = append(names, v.Name)
			}
		}
	}
	if len(names) == 0 {
		return ""
	}
	it, more := "them", ""
	if len(names) == 1 {
		it = "it"
	}
	if len(names) > 6 {
		names, more = names[:6], fmt.Sprintf(" and %d more", len(names)-6)
	}
	return strings.Join(names, ", ") + more + ": the final copy reads the whole disks while the VM is off, because Hyper-V keeps no change tracking for " + it + ". Allow at least as long as the last sync took."
}

var tpmLinux = regexp.MustCompile(`(?i)linux|ubuntu|debian|centos|rhel|suse|sles|oracle`)

// hasTPM: the new VM gets a new virtual TPM, so BitLocker inside asks for its
// recovery key once.
func hasTPM(vm NwVM) bool {
	f := strings.ToLower(vm.Firmware)
	return vm.VTPM && (f == "efi" || f == "uefi") && !tpmLinux.MatchString(vm.GuestID+" "+vm.GuestOS)
}

// tpmText is vmTPMText, said in Review and before the cutover: the details of
// the VM alone are easy to miss (rule 642).
func tpmText(vms []NwVM, cutting bool) string {
	var names []string
	for _, vm := range vms {
		if hasTPM(vm) {
			names = append(names, vm.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	t := "have a virtual TPM, and the new VMs get new ones"
	if len(names) == 1 {
		t = "has a virtual TPM, and the new VM gets a new one"
	}
	t = sixNames(names) + " " + t + ". If BitLocker is on inside, Windows asks for its recovery key at the first start"
	if cutting {
		return t + ": have it at hand."
	}
	return t + ". Save the keys and suspend BitLocker first (Prepare and fix up), or have them at hand."
}

// sixNames lists at most six names and how many more there are.
func sixNames(names []string) string {
	if len(names) > 6 {
		return strings.Join(names[:6], ", ") + fmt.Sprintf(" and %d more", len(names)-6)
	}
	return strings.Join(names, ", ")
}

// tpmText is the cutover question's sentence about ids.
func (v *NwInventory) tpmText(ids []string) string {
	if v.Inventory == nil {
		return ""
	}
	var vms []NwVM
	for _, id := range ids {
		for _, vm := range v.Inventory.VMs {
			if vm.ID == id {
				vms = append(vms, vm)
				break
			}
		}
	}
	return tpmText(vms, true)
}

// readCutNotes is vmCutNotes: it reads the plans, the inventory and the guest
// account as they are now and gives say the sentences about the chosen VMs, on
// the window's own thread; nothing when there is none. The new host's free
// space follows, read again while open says that the window still is; without
// open it is read once.
func readCutNotes(api API, onUI func(func()), ids []string, open func() bool, say func([]string)) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		// Any one alone still says what it knows.
		var st struct {
			Plans []offPlan `json:"plans"`
		}
		api.Get(ctx, "/api/plans", &st)
		var inv NwInventory
		if api.Get(ctx, "/api/vmware/inventory", &inv) != nil {
			inv = NwInventory{}
		}
		fix := noFixText(st.Plans, ids)
		if fix != "" {
			var now struct {
				VMware struct {
					GuestAuto GuestAutoState `json:"guestAuto"`
				} `json:"vmware"`
			}
			if api.Get(ctx, "/api/state", &now) != nil || now.VMware.GuestAuto.HasPassword {
				fix = ""
			}
		}
		t := cutParas(inv.offNetworkText(st.Plans, ids), fix, wholeText(st.Plans, ids), inv.tpmText(ids))
		if len(t) > 0 {
			onUI(func() { say(t) })
		}
		said := ""
		for {
			if now := readCutSpace(api, st.Plans, ids); now != said {
				said = now
				onUI(func() { say(cutParas(append(t[:len(t):len(t)], now)...)) })
			}
			if open == nil {
				return
			}
			time.Sleep(cutSpaceEvery)
			if !stillOpen(onUI, open) {
				return
			}
		}
	}()
}

// cutNotesBox is vmCutNotes for a question that is one or more paragraphs: it
// takes no room until the notes of ids are read.
func (j *Jobs) cutNotesBox(ids []string) *ui.Box {
	b := ui.VBox(12)
	b.Hidden = true
	if len(ids) > 0 {
		readCutNotes(j.api, j.onUI, ids, nil, func(t []string) {
			b.Children = nil
			for _, p := range t {
				b.Children = append(b.Children, formHelp(p))
			}
			b.Hidden = false
			j.relayout()
		})
	}
	return b
}

// cutParas are a cutover question's paragraphs without the empty ones.
func cutParas(paras ...string) []string {
	var out []string
	for _, p := range paras {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
