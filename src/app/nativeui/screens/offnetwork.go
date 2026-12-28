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

// offNetworkText is vmOffNetworkText: the cutover window's sentence about
// the VMs that no adapter puts on a network.
func (v *NwInventory) offNetworkText(ids []string) string {
	if v == nil || v.Inventory == nil {
		return ""
	}
	var nets []NetMap
	if v.Plan != nil {
		nets = v.Plan.Networks
	}
	var names []string
	for _, id := range ids {
		for _, vm := range v.Inventory.VMs {
			if vm.ID != id {
				continue
			}
			off := len(vm.NICs) > 0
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
	return strings.Join(names, ", ") + more + " won't be on a network after the cutover: " + adapters + " not connected on the old host or set to Not connected in the network map. Connect " + it + " in Hyper-V Manager when needed."
}

// readOffNetwork reads the inventory as it is now and gives say the
// sentence, on the window's own thread; nothing when there is none.
func readOffNetwork(api API, onUI func(func()), ids []string, say func(string)) {
	go func() {
		ctx, c := context.WithTimeout(context.Background(), 30*time.Second)
		defer c()
		var inv NwInventory
		if api.Get(ctx, "/api/vmware/inventory", &inv) != nil {
			return
		}
		if t := inv.offNetworkText(ids); t != "" {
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
