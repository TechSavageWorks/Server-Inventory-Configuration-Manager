package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The network map of a server changes with every new migration. A plan that
// exists keeps the networks it was made with (3.6.110): a VM that a new plan
// left not connected took the VMs of an older plan off the network too.
func TestPlanKeepsItsOwnNetworks(t *testing.T) {
	inventory := &vmInventory{Server: "hv-old", VMs: []vmMachine{
		{ID: "vm-app01", NICs: []vmNIC{{Network: "LAN"}}},
		{ID: "vm-app02", NICs: []vmNIC{{Network: "lan"}, {Network: "DMZ", NotConnecting: true}}},
	}}
	old := []vmNetworkMap{{Source: "LAN", TargetName: "External", TargetVLAN: "20"}, {Source: "DMZ", TargetName: "DMZ"}, {Source: vmUnconnectedNetwork, NotConnected: true}}
	runner, _ := mbTestRunner(t, &mbFakeTarget{})
	first, err := runner.Create("First", "HV-OLD", mbSettings{}, mbVMs("app01"), mbNetworksFor(old, inventory, []string{"vm-app01"})...)
	if err != nil {
		t.Fatal(err)
	}
	// A plan of an earlier version holds no networks.
	second, err := runner.Create("Second", "hv-old", mbSettings{}, []mbVM{{ID: "vm-app02", Name: "app02", Source: vmSourceHyperV}})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Networks) != 1 || first.Networks[0].TargetVLAN != "20" || len(second.Networks) != 0 || second.VMs[0].Source != vmSourceHyperV {
		t.Fatalf("networks %+v and %+v", first.Networks, second.Networks)
	}
	next := []vmNetworkMap{{Source: "LAN", NotConnected: true}, {Source: "DMZ", TargetName: "Isolated"}, {Source: vmUnconnectedNetwork, NotConnected: true}}
	kept, err := runner.KeepNetworks("hv-old", old, next, inventory)
	if err != nil || strings.Join(kept, ",") != "First,Second" {
		t.Fatalf("kept %v, %v", kept, err)
	}
	shared := &vmPlan{Networks: next}
	for _, plan := range []*mbPlan{first, second} {
		switches, networks := vmMoveNetworkMapForTest(mbNetworkPlan(plan, shared))
		if switches["LAN"] != "External" || networks["LAN"] != "20" {
			t.Errorf("%s now goes to %v, VLAN %v", plan.Name, switches, networks)
		}
	}
	// The adapter that is off is on its own entry, not on DMZ, so DMZ comes
	// from the shared map.
	if len(second.Networks) != 2 || mbNetworkPlan(second, shared).networkFor("DMZ").TargetName != "Isolated" {
		t.Fatalf("networks %+v", second.Networks)
	}
	if kept, _ = runner.KeepNetworks("hv-old", next, next, inventory); len(kept) != 0 {
		t.Fatalf("no change, but kept %v", kept)
	}

	if mbOffNetwork(mbNetworkPlan(first, shared), inventory.VMs[0]) || !mbOffNetwork(shared, inventory.VMs[0]) || mbOffNetwork(shared, vmMachine{}) {
		t.Fatal("the wrong VMs are said to be off the network")
	}

	// Plan settings change one plan only, and the choice survives a restart.
	if err := runner.SetNetworks(first.ID, []vmNetworkMap{{Source: "LAN", TargetName: " Servers ", NotConnected: true}}); err != nil {
		t.Fatal(err)
	}
	if err := runner.SetNetworks(first.ID, []vmNetworkMap{{Source: "LAN", TargetVLAN: "5000"}}); err == nil {
		t.Fatal("VLAN 5000 is accepted")
	}
	again := newMBRunner(runner.path, &mbFakeTarget{})
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	views, _, _ := again.View()
	if n := views[0].Networks; len(n) != 1 || n[0].TargetName != "Servers" || n[0].NotConnected {
		t.Fatalf("after a restart %+v", n)
	}
	if n := views[1].Networks; len(n) != 2 || n[0].TargetName != "External" {
		t.Fatalf("the other plan changed: %+v", n)
	}

	// The runbook names the plan's own networks.
	document := *shared
	document.ownNetworks = again.PlanNetworks("hv-old")
	if _, target := document.adapterNetwork("vm-app01", inventory.VMs[0].NICs[0]); target != "Servers" {
		t.Errorf("runbook of a VM in a plan: %q", target)
	}
	if _, target := document.adapterNetwork("vm-other", inventory.VMs[0].NICs[0]); target != "not connected" {
		t.Errorf("runbook of a VM without a plan: %q", target)
	}
}

// vmMoveNetworkMapForTest reads a map the way vmMoveNetworkMap does, which
// only builds on Windows.
func vmMoveNetworkMapForTest(plan *vmPlan) (map[string]string, map[string]string) {
	switches, vlans := map[string]string{}, map[string]string{}
	for _, item := range plan.Networks {
		if item.TargetName != "" || item.NotConnected {
			switches[item.Source] = item.TargetName
		}
		vlans[item.Source] = item.TargetVLAN
	}
	return switches, vlans
}

// Both places that save the server's network map settle the plans first.
func TestTheNetworkMapIsSavedAfterThePlansKeepTheirs(t *testing.T) {
	for _, file := range []string{"vmware.go", "hvbuild_windows.go"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		save := strings.Index(text, "saveErr := a.saveVMwarePlan(")
		if keep := strings.Index(text, "kept := a.keepPlanNetworks("); keep < 0 || keep > save {
			t.Errorf("%s saves the network map without keepPlanNetworks", file)
		}
	}
}

func TestHyperVBuildDoesNotChangeTheMapItCompares(t *testing.T) {
	before := vmPlan{Networks: []vmNetworkMap{{Source: "LAN", TargetName: "LAN"}}}
	after, changed := hvBuildApplyNetworkMap(hvBuildPlan{Networks: []hvBuildNetwork{{Portgroup: "LAN", Switch: "SETswitch", VLAN: "10"}}}, before)
	if changed != 1 || after.Networks[0].TargetName != "SETswitch" || before.Networks[0].TargetName != "LAN" {
		t.Fatalf("before %+v, after %+v", before.Networks, after.Networks)
	}
}

// An adapter added while the VM was off has MAC 000000000000. Hyper-V refuses
// it as a static address, and the cutover stopped with the old VM shut down
// (3.6.110, fault 185).
func TestAnAdapterWithoutAnAddressGetsItsOwn(t *testing.T) {
	if got := hypervMAC("000000000000"); got != "" {
		t.Fatalf("read as %q", got)
	}
	if got := hypervMAC("00-15-5D-00-00-01"); got != "00:15:5d:00:00:01" {
		t.Fatalf("read as %q", got)
	}
	for _, mac := range []string{"", "00:00:00:00:00:00"} {
		vm := vmMachine{Name: "APP01", Source: vmSourceHyperV, Disks: []vmDisk{{Label: "Hard disk 1"}}, NICs: []vmNIC{{Label: "a", MAC: "00:15:5d:00:00:01", Network: "LAN"}, {Label: "b", MAC: mac, Network: "LAN"}}}
		plan, err := vmHyperVPlanFor(vm, nil, vmHyperVOptions{Disks: []string{`D:\a.vhdx`}, Switches: map[string]string{"LAN": "External"}, KeepMAC: true})
		if err != nil {
			t.Fatal(err)
		}
		if plan.Adapters[0].MAC != "00155D000001" || plan.Adapters[1].MAC != "" || !strings.Contains(strings.Join(plan.Warnings, " "), "b (LAN) has no MAC address on the old host") {
			t.Fatalf("adapters %+v, warnings %v", plan.Adapters, plan.Warnings)
		}
		// The note comes before every step that can fail.
		script := plan.Script()
		if note, step := strings.Index(script, "Set-VM -VM $vm -Notes"), strings.Index(script, "Set-VMProcessor"); note < 0 || note > step {
			t.Fatalf("a VM made part way is not known as this application's:\n%s", script)
		}
	}
}

// Plans whose VMs were all taken out don't use up the limit (rule 632).
func TestEmptyPlansDoNotCountTowardTheLimit(t *testing.T) {
	runner, _ := mbTestRunner(t, &mbFakeTarget{})
	for i := 0; i < mbMaxPlans; i++ {
		vm := mbVM{ID: fmt.Sprintf("vm-%d", i), Name: fmt.Sprintf("app%d", i), Source: vmSourceHyperV}
		if _, err := runner.Create(fmt.Sprintf("Plan %d", i), "hv-old", mbSettings{}, []mbVM{vm}); err != nil {
			t.Fatal(err)
		}
	}
	extra := []mbVM{{ID: "vm-extra", Name: "extra", Source: vmSourceHyperV}}
	if _, err := runner.Create("Extra", "hv-old", mbSettings{}, extra); err == nil {
		t.Fatal("a plan above the limit is accepted")
	}
	runner.mu.Lock()
	runner.plans[3].VMs = nil
	runner.mu.Unlock()
	if _, err := runner.Create("Extra", "hv-old", mbSettings{}, extra); err != nil {
		t.Fatalf("an empty plan counts: %v", err)
	}
}
