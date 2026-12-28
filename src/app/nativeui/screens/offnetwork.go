package screens

import (
	"context"
	"fmt"
	"strings"
	"time"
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
	Server   string   `json:"server"`
	Networks []NetMap `json:"networks"`
	VMs      []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		State      string `json:"state"`
		OffNetwork bool   `json:"offNetwork"`
	} `json:"vms"`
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

// readOffNetwork reads the plans and the inventory as they are now and gives say the
// sentence, on the window's own thread; nothing when there is none.
func readOffNetwork(api API, onUI func(func()), ids []string, say func(string)) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		// Either one alone still says what it knows.
		var st struct {
			Plans []offPlan `json:"plans"`
		}
		api.Get(ctx, "/api/plans", &st)
		var inv NwInventory
		if api.Get(ctx, "/api/vmware/inventory", &inv) != nil {
			inv = NwInventory{}
		}
		if t := inv.offNetworkText(st.Plans, ids); t != "" {
			onUI(func() { say(t) })
		}
	}()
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
