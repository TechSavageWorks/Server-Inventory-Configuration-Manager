package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Every migration plan keeps the networks of its own VMs (rule 586). The
// network map of Plan and runbook is one per source server and changes with
// each new migration, so a plan that read it at its cutover got the choices
// of a plan made later.

// vmNICNetwork is the network map entry an adapter belongs to (vmNicNetwork
// in index.html).
func vmNICNetwork(nic vmNIC) string {
	if nic.NotConnecting {
		return vmUnconnectedNetwork
	}
	return nic.Network
}

// vmCheckNetworkMap refuses switch names and VLANs that Hyper-V cannot use.
func vmCheckNetworkMap(items []vmNetworkMap) error {
	for _, item := range items {
		if len(item.TargetName) > 128 || strings.ContainsAny(item.TargetName, "\x00\r\n") {
			return fmt.Errorf("The target network name for %s is not valid.", item.Source)
		}
		vlan := strings.TrimSpace(item.TargetVLAN)
		if !vmVLANPattern.MatchString(vlan) {
			return fmt.Errorf("The target VLAN for %s must be a number from 1 to 4094, or empty for none.", item.Source)
		}
		if vlan != "" {
			number := 0
			fmt.Sscanf(vlan, "%d", &number)
			if number < 1 || number > 4094 {
				return fmt.Errorf("The target VLAN for %s must be a number from 1 to 4094, or empty for none.", item.Source)
			}
		}
	}
	return nil
}

func vmFindNetworkMap(items []vmNetworkMap, source string) *vmNetworkMap {
	for index := range items {
		if strings.EqualFold(items[index].Source, source) {
			return &items[index]
		}
	}
	return nil
}

func vmSameNetworkChoice(a, b vmNetworkMap) bool {
	return strings.TrimSpace(a.TargetName) == strings.TrimSpace(b.TargetName) && strings.TrimSpace(a.TargetVLAN) == strings.TrimSpace(b.TargetVLAN) && a.NotConnected == b.NotConnected
}

// mbNetworksFor is the part of a network map that the given VMs use, also
// for networks where nothing was chosen, so a later choice elsewhere never
// fills them in.
func mbNetworksFor(shared []vmNetworkMap, inventory *vmInventory, ids []string) []vmNetworkMap {
	out := []vmNetworkMap{}
	if inventory == nil {
		return out
	}
	chosen, used := map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		chosen[id] = true
	}
	for _, vm := range inventory.VMs {
		if !chosen[vm.ID] {
			continue
		}
		for _, nic := range vm.NICs {
			if name := vmNICNetwork(nic); name != "" {
				used[strings.ToLower(name)] = true
			}
		}
	}
	for _, item := range shared {
		if used[strings.ToLower(item.Source)] {
			out = append(out, item)
		}
	}
	return out
}

// mbNetworkPlan is the network map a plan's VMs move with: the plan's own
// networks, and the server's map for a network the plan does not hold (a VM
// put on another network after the plan was made).
func mbNetworkPlan(plan *mbPlan, shared *vmPlan) *vmPlan {
	if len(plan.Networks) == 0 {
		return shared
	}
	out := &vmPlan{Networks: append([]vmNetworkMap(nil), plan.Networks...)}
	if shared != nil {
		for _, item := range shared.Networks {
			if vmFindNetworkMap(plan.Networks, item.Source) == nil {
				out.Networks = append(out.Networks, item)
			}
		}
	}
	return out
}

// mbOffNetwork reports whether every adapter of a VM stays off the network
// after the cutover: not connected on the old host, or set to Not connected.
func mbOffNetwork(networks *vmPlan, vm vmMachine) bool {
	if networks == nil || len(vm.NICs) == 0 {
		return false
	}
	for _, nic := range vm.NICs {
		if _, target := (vmPlan{Networks: networks.Networks}).adapterNetwork("", nic); target != "not connected" {
			return false
		}
	}
	return true
}

// KeepNetworks runs before the network map of server changes from old to
// next. A plan made by an earlier version gets its own copy of old, and the
// names of the unfinished plans that do not follow the change come back.
func (r *mbRunner) KeepNetworks(server string, old, next []vmNetworkMap, inventory *vmInventory) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept, changed := []string{}, false
	for _, plan := range r.plans {
		if !strings.EqualFold(plan.Server, server) || !mbPlanHasOpenVM(plan) {
			continue
		}
		if len(plan.Networks) == 0 {
			ids := []string{}
			for _, vm := range plan.VMs {
				ids = append(ids, vm.ID)
			}
			plan.Networks = mbNetworksFor(old, inventory, ids)
			changed = changed || len(plan.Networks) > 0
		}
		for _, item := range plan.Networks {
			before, after := vmFindNetworkMap(old, item.Source), vmFindNetworkMap(next, item.Source)
			if before != nil && after != nil && !vmSameNetworkChoice(*before, *after) && !vmSameNetworkChoice(item, *after) {
				kept = append(kept, plan.Name)
				break
			}
		}
	}
	sort.Strings(kept)
	if !changed {
		return kept, nil
	}
	return kept, r.saveLocked()
}

// SetNetworks changes where a plan connects its VMs' adapters. VMs already
// cut over, and a cutover that runs now, keep what they have.
func (r *mbRunner) SetNetworks(id string, items []vmNetworkMap) error {
	if err := vmCheckNetworkMap(items); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return err
	}
	// A new list: a cutover that runs now reads the old one.
	networks := append([]vmNetworkMap(nil), plan.Networks...)
	for _, item := range items {
		if strings.TrimSpace(item.Source) == "" {
			return errors.New("a network has no name")
		}
		item.TargetName, item.TargetVLAN = strings.TrimSpace(item.TargetName), strings.TrimSpace(item.TargetVLAN)
		if item.TargetName != "" {
			item.NotConnected = false
		}
		if found := vmFindNetworkMap(networks, item.Source); found != nil {
			*found = item
		} else {
			networks = append(networks, item)
		}
	}
	plan.Networks = networks
	return r.saveLocked()
}

// PlanNetworks gives the networks of every VM of server that waits in a plan
// with its own, for the runbook.
func (r *mbRunner) PlanNetworks(server string) map[string][]vmNetworkMap {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string][]vmNetworkMap{}
	for _, plan := range r.plans {
		if !strings.EqualFold(plan.Server, server) || len(plan.Networks) == 0 {
			continue
		}
		for _, vm := range plan.VMs {
			if vm.State != mbDone {
				out[vm.ID] = plan.Networks
			}
		}
	}
	return out
}
