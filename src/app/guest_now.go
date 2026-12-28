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
}

// hypervGuestNow returns the VM with the adapters and settings in report.
func hypervGuestNow(vm vmMachine, report hypervGuestReport) vmMachine {
	vm.PowerState = report.PowerState
	vm.NICs = make([]vmNIC, 0, len(report.NICs))
	for index, nic := range report.NICs {
		vm.NICs = append(vm.NICs, hypervNICFrom(nic, index))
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
	return vm, nil
}

// guestNowWhole says why settings read now can't replace the ones known
// before: a VM that is off or still starting reports nothing, or only a part.
func guestNowWhole(now, before vmMachine, kept guestKeptFile) error {
	if now.PowerState != string(types.VirtualMachinePowerStatePoweredOn) {
		return errors.New("the VM is not running")
	}
	known := map[string]bool{}
	for _, mac := range kept.MACs {
		known[mac] = true
	}
	for _, nic := range before.NICs {
		if nic.GuestKnown {
			known[guestMACKey(nic.MAC)] = true
		}
	}
	reported := 0
	for _, nic := range now.NICs {
		key := guestMACKey(nic.MAC)
		switch {
		case !nic.GuestKnown && key != "" && known[key]:
			return errors.New("the VM doesn't report the settings of " + vmNonEmpty(nic.Label, "an adapter") + " now")
		case nic.GuestKnown && !nic.DHCP && len(nic.StaticAddresses) == 0:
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
// own time.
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
	}
	return &vm, collected, fmt.Sprintf("%s's network settings could not be read now (%s). The ones from the last read of its host are used.", vm.Name, why)
}
