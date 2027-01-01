package main

// The network settings put back on the new VM are the ones the old VM has
// now, not the ones it had when its host was last read (rule 573). Until
// 3.6.105 every round saved the settings of the inventory again and gave them
// the current time, so a gateway or an address changed since then was put
// back in its old form (lab, 2026-12-28).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vmware/govmomi/property"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/types"
)

// guestReadLimit ends a read that hangs, so it never holds up a round.
const guestReadLimit = 90 * time.Second

// hypervGuestReport is what Move-HyperVVM.ps1 -Mode GuestNetwork returns.
type hypervGuestReport struct {
	PowerState string            `json:"powerState"`
	NICs       []hypervNICReport `json:"nics"`
	// The hardware the VM has now; 0 when the host did not say.
	CPUs          int               `json:"cpus"`
	MemoryMB      int64             `json:"memoryMB"`
	DynamicMemory bool              `json:"dynamicMemory"`
	MemoryMinMB   int64             `json:"memoryMinMB"`
	MemoryLimitMB int64             `json:"memoryLimitMB"`
	MemoryBuffer  int               `json:"memoryBuffer"`
	MemoryWeight  int               `json:"memoryWeight"`
	Kept          *hypervKeptReport `json:"kept"`
}

// hypervGuestNow returns the VM with the adapters and settings in report.
func hypervGuestNow(vm vmMachine, report hypervGuestReport) vmMachine {
	vm.PowerState = report.PowerState
	vm.NICs = make([]vmNIC, 0, len(report.NICs))
	for index, nic := range report.NICs {
		nic.GuestKnown = nic.GuestKnown && vmReportsGuest(vm)
		vm.NICs = append(vm.NICs, hypervNICFrom(nic, index))
	}
	if report.CPUs > 0 {
		vm.CPUs = report.CPUs
	}
	if report.MemoryMB > 0 {
		vm.MemoryMB, vm.DynamicMemory = report.MemoryMB, report.DynamicMemory
		vm.MemoryMinMB, vm.MemoryMaxMB = report.MemoryMinMB, report.MemoryLimitMB
		vm.MemoryBuffer, vm.MemoryWeight = report.MemoryBuffer, report.MemoryWeight
	}
	if report.Kept != nil {
		vm.Kept = report.Kept.kept()
	}
	return vm
}

// vmGuestNow reads what VMware Tools reports about the VM's adapters now.
func vmGuestNow(ctx context.Context, options vmConnectOptions, vm vmMachine) (vmMachine, error) {
	vsphere, err := openVSphereSession(ctx, options, func(string) {})
	if err != nil {
		return vm, err
	}
	defer vsphere.logout()
	var machine mo.VirtualMachine
	ref := types.ManagedObjectReference{Type: "VirtualMachine", Value: vm.ID}
	if err := property.DefaultCollector(vsphere.client).RetrieveOne(ctx, ref, []string{"name", "config", "summary", "guest", "runtime"}, &machine); err != nil {
		return vm, vmFriendlyConnectError(err, vsphere.host)
	}
	if machine.Name != vm.Name {
		return vm, fmt.Errorf("the VM with this ID is now called %q", machine.Name)
	}
	now := vmFromManagedObject(machine, vm.Datacenter, nil, nil, nil, nil, nil)
	vm.PowerState, vm.NICs = now.PowerState, now.NICs
	if now.CPUs > 0 && now.MemoryMB > 0 {
		vm.CPUs, vm.CoresPerSocket, vm.MemoryMB = now.CPUs, now.CoresPerSocket, now.MemoryMB
	}
	return vm, nil
}

// vmReportsGuest says whether Windows in the VM can report its network
// settings. For a VM that is off, Hyper-V answers "DHCP, no address" for every
// adapter, which says nothing about the VM (rule 582).
func vmReportsGuest(vm vmMachine) bool {
	return vm.PowerState == string(types.VirtualMachinePowerStatePoweredOn)
}

// guestNowWhole says why settings read now can't replace the ones known
// before: a VM that is off or still starting reports nothing, or only a part.
func guestNowWhole(now, before vmMachine, kept guestKeptFile) error {
	if !vmReportsGuest(now) {
		return errors.New("the VM is not running")
	}
	known, static := map[string]bool{}, len(kept.Static) > 0
	for _, mac := range kept.MACs {
		known[mac] = true
	}
	for _, nic := range before.NICs {
		if nic.GuestKnown {
			known[guestMACKey(nic.MAC)] = true
			static = static || len(nic.StaticAddresses) > 0
		}
	}
	reported := 0
	for _, nic := range now.NICs {
		key := guestMACKey(nic.MAC)
		switch {
		case !nic.GuestKnown && key != "" && known[key]:
			return errors.New("the VM doesn't report the settings of " + vmNonEmpty(nic.Label, "an adapter") + " now")
		case nic.GuestKnown && len(nic.StaticAddresses) == 0 && (!nic.DHCP || static && len(nic.IPAddresses) == 0):
			return errors.New("the VM reports no address for " + vmNonEmpty(nic.Label, "an adapter") + " now")
		case nic.GuestKnown:
			reported++
		}
	}
	if reported == 0 {
		return errors.New("the VM doesn't report its network settings now")
	}
	return nil
}

// guestRoundSettings chooses what a round records: the settings read now,
// with the current time; else nothing when a recording exists that is at
// least as new as the inventory; else the inventory's, with the inventory's
// own time. An inventory read while the VM was off, or did not report all of
// it, never replaces a recording, however old that is (rule 582).
func guestRoundSettings(vm, now vmMachine, readErr error, kept guestKeptFile, collected time.Time) (use *vmMachine, at time.Time, note string) {
	if readErr == nil {
		readErr = guestNowWhole(now, vm, kept)
	}
	if readErr == nil {
		return &now, time.Now(), ""
	}
	why := strings.TrimRight(readErr.Error(), ". ")
	if kept.Path != "" {
		at, err := time.Parse(time.RFC3339, kept.At)
		if err != nil || !collected.Truncate(time.Second).After(at) {
			return nil, at, fmt.Sprintf("%s's network settings could not be read now (%s). The ones recorded before are kept.", vm.Name, why)
		}
		if guestNowWhole(vm, vm, kept) != nil {
			return nil, at, fmt.Sprintf("%s's network settings could not be read now (%s), nor when its host was last read. The ones recorded at %s are kept.", vm.Name, why, uiWhen(at))
		}
	}
	if guestNowWhole(vm, vm, kept) != nil {
		return nil, collected, fmt.Sprintf("%s's network settings are not known: they could not be read now (%s), nor when its host was last read. The fix-up reads them from Windows on the new VM. To have them recorded before, start %s once and read its host again.", vm.Name, why, vm.Name)
	}
	return &vm, collected, fmt.Sprintf("%s's network settings could not be read now (%s). The ones from the last read of its host are used.", vm.Name, why)
}

// guestSameNICs returns before with the MAC address and port each adapter has
// now, in a new list, without the adapters the VM has no longer, and says in
// plain words what changed. They are facts of the host, so a VM that is off
// or doesn't report its settings has them too (rule 682). An adapter is known
// by its port in Hyper-V, else by its MAC address, else by being the only one
// left with its name or the only one left at all. One that can't be told
// apart stays as it was.
func guestSameNICs(before, now []vmNIC) ([]vmNIC, []string) {
	out := append([]vmNIC{}, before...)
	if len(now) == 0 {
		return out, nil
	}
	pair, used := make([]int, len(out)), make([]bool, len(now))
	for i := range pair {
		pair[i] = -1
	}
	match := func(same func(a, b vmNIC) bool) {
		for i := range out {
			found, others := -1, 0
			for j := range now {
				if pair[i] < 0 && !used[j] && same(out[i], now[j]) {
					found = j
					others++
				}
			}
			for k := range out {
				if k != i && found >= 0 && pair[k] < 0 && same(out[k], now[found]) {
					others++
				}
			}
			if others == 1 {
				pair[i], used[found] = found, true
			}
		}
	}
	match(func(a, b vmNIC) bool { return a.HostPort != "" && strings.EqualFold(a.HostPort, b.HostPort) })
	match(func(a, b vmNIC) bool { return guestMACKey(a.MAC) != "" && guestMACKey(a.MAC) == guestMACKey(b.MAC) })
	match(func(a, b vmNIC) bool { return strings.EqualFold(a.Label, b.Label) })
	match(func(a, b vmNIC) bool { return true })
	left := len(now)
	for _, is := range used {
		if is {
			left--
		}
	}
	kept, changes := []vmNIC{}, []string{}
	// Adapters named alike are told apart by their network (rule 684).
	alike := map[string]int{}
	for _, nic := range out {
		alike[strings.ToLower(nic.Label)]++
	}
	for i, nic := range out {
		name := vmNonEmpty(nic.Label, "an adapter")
		if alike[strings.ToLower(nic.Label)] > 1 && nic.Network != "" {
			name += " on " + nic.Network
		}
		if pair[i] < 0 {
			if left == 0 {
				changes = append(changes, "its adapter "+name+" was removed")
				continue
			}
			kept = append(kept, nic)
			continue
		}
		is := now[pair[i]]
		if is.HostPort != "" {
			nic.HostPort = is.HostPort
		}
		if key := guestMACKey(is.MAC); key != "" && key != guestMACKey(nic.MAC) {
			changes = append(changes, "its adapter "+name+" has the MAC address "+is.MAC)
			nic.MAC, nic.ManualMAC = is.MAC, is.ManualMAC
			if is.GuestKnown {
				nic.MACInGuest = is.MACInGuest
			}
		}
		kept = append(kept, nic)
	}
	return kept, changes
}

// guestAddedNICs returns the adapters in now that before does not have, each
// marked as added. An adapter is known by its port in Hyper-V or its MAC
// address; one that was only given another MAC address is not a new one, so
// there are never more than the VM has gained (rule 594).
func guestAddedNICs(before, now []vmNIC) []vmNIC {
	gained := len(now) - len(before)
	if gained <= 0 {
		return nil
	}
	ports, macs := map[string]bool{}, map[string]bool{}
	for _, nic := range before {
		ports[nic.HostPort] = nic.HostPort != ""
		macs[guestMACKey(nic.MAC)] = guestMACKey(nic.MAC) != ""
	}
	added := []vmNIC{}
	for _, nic := range now {
		if !ports[nic.HostPort] && !macs[guestMACKey(nic.MAC)] {
			nic.Added = true
			added = append(added, nic)
		}
	}
	if len(added) > gained {
		added = added[len(added)-gained:]
	}
	return added
}

// vmAddedNICNote is what the log and the notes say about such an adapter.
func vmAddedNICNote(label string) string {
	return "The old VM has an adapter (" + vmNonEmpty(label, "no name") + ") that was added after its host was last read. The new VM gets it without a network. Read the host again before the cutover to choose its network, or connect it in the new VM's settings afterwards."
}

// vmChangedNote is what the log and the notes say about such a change.
func vmChangedNote(name string, changes []string) string {
	return name + " was changed after its host was last read: " + strings.Join(changes, ", and ") + ". The new VM gets what it has now, unless the plan gives it another size."
}

// hardwareChanges says what changed on the old VM since its host was last
// read, in plain words; nothing when it is the same (rule 594).
func hardwareChanges(before, now vmMachine) []string {
	out := []string{}
	if now.MemoryMB > 0 && now.MemoryMB != before.MemoryMB {
		out = append(out, fmt.Sprintf("its memory is now %s, not %s", vmMemText(now.MemoryMB), vmMemText(before.MemoryMB)))
	}
	if now.CPUs > 0 && now.CPUs != before.CPUs {
		out = append(out, fmt.Sprintf("it now has %s, not %d", vmPlural(now.CPUs, "processor", "processors"), before.CPUs))
	}
	return out
}
