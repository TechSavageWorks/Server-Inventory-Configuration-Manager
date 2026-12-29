package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const keptReport = `{"startAction":4,"startDelay":45,"stopAction":4,"cpuReserve":10000,"cpuLimit":60000,"cpuWeight":150,"timeSyncOff":true,"diskLimits":true,"notes":"Moved by the migration plan Old in Server Inventory and Migration Manager.\r\n\r\nOwner: Ann O'Neil\r\nCall before a restart"}`

func keptVM(t *testing.T) vmMachine {
	t.Helper()
	var report hypervKeptReport
	if err := json.Unmarshal([]byte(keptReport), &report); err != nil {
		t.Fatal(err)
	}
	return vmMachine{Name: "APP01", ID: "11111111-2222-3333-4444-555555555555", Source: vmSourceHyperV, Firmware: "efi", Generation: 2, CPUs: 2, MemoryMB: 4096,
		Disks: []vmDisk{{Label: "Disk 1", CapacityBytes: 1 << 30}}, Kept: report.kept(),
		NICs: []vmNIC{{Label: "LAN", Network: "Lab", MAC: "00:15:5d:01:02:03", Kept: &hypervKeptPort{MACSpoofing: true, DHCPGuard: true, MaxBandwidth: 50000000, Trunk: true}}, {Label: "Backup", Network: "Lab"}}}
}

// A new VM got Hyper-V's defaults for all of these, and nothing said so.
func TestHyperVSettingsAreTakenOver(t *testing.T) {
	vm := keptVM(t)
	options := vmHyperVOptions{Disks: []string{`D:\VMs\app01.vhdx`}, Switches: map[string]string{"Lab": "Lab"}, Start: true, KeepSettings: true}
	plan, err := vmHyperVPlanFor(vm, nil, options)
	if err != nil {
		t.Fatal(err)
	}
	plan.Notes = "Moved by the migration plan New in Server Inventory and Migration Manager."
	script := plan.Script()
	for _, part := range []string{
		"-AutomaticStartAction Start -AutomaticStartDelay 45", "-AutomaticStopAction ShutDown", "-Reserve 10", "-Maximum 60", "-RelativeWeight 150",
		"Disable-VMIntegrationService", "-MacAddressSpoofing On", "-DhcpGuard On", "-MaximumBandwidth 50000000", "-Reserve 0",
		"(@('Moved by the migration plan New in Server Inventory and Migration Manager.', '', 'Owner: Ann O''Neil', 'Call before a restart') -join [Environment]::NewLine)",
	} {
		if !strings.Contains(script, part) {
			t.Errorf("the script lacks %s", part)
		}
	}
	if strings.Contains(script, "migration plan Old") || strings.Contains(script, "-RouterGuard") {
		t.Error("the script holds the note of an earlier move, or a setting the old VM doesn't have")
	}
	if strings.Index(script, "VM-KEPT start") > strings.Index(script, "Start-VM") {
		t.Error("the settings are made after the start")
	}
	if text := strings.Join(plan.Warnings, " "); !strings.Contains(text, "the speed limits of its disks, the VLAN trunk of LAN (Lab)") {
		t.Errorf("what is not taken over is not named: %s", text)
	}
	for _, item := range plan.Kept {
		switch item.Key {
		case "limit":
			plan.noteReport("VM-KEPT-FAILED limit access denied.")
		case "stop":
		default:
			plan.noteReport("VM-KEPT " + item.Key)
		}
	}
	plan.noteReport("VM-KEPT-FAILED reserve the new VM started only without it")
	notes := strings.Join(plan.KeptNotes(), "\n")
	for _, part := range []string{"Checked on the host, taken over from the old VM: automatic start always with a delay of 45 seconds, processor weight 150", "MAC address spoofing on LAN (Lab)",
		"Not taken over from the old VM: processor limit 60% (access denied)", "processor reserve 10% (the new VM started only without it)", "did not say whether the new VM has this setting of the old VM: automatic stop"} {
		if !strings.Contains(notes, part) {
			t.Errorf("the notes lack %q:\n%s", part, notes)
		}
	}

	// A test VM gets none of it, above all no automatic start.
	options.KeepSettings = false
	plan, err = vmHyperVPlanFor(vm, nil, options)
	if err != nil {
		t.Fatal(err)
	}
	if script = plan.Script(); strings.Contains(script, "AutomaticStart") || strings.Contains(script, "Owner: Ann") || len(plan.KeptNotes()) != 0 {
		t.Error("a test VM gets the old VM's settings")
	}
	// A cluster decides about the start of its VMs.
	options.KeepSettings, options.ClusterRole = true, true
	if plan, err = vmHyperVPlanFor(vm, nil, options); err != nil || strings.Contains(plan.Script(), "AutomaticStartAction") {
		t.Errorf("a clustered VM gets an automatic start: %v", err)
	}
}

func TestHyperVDefaultsNeedNothing(t *testing.T) {
	vm := vmMachine{Source: vmSourceHyperV, Kept: &hypervKept{StartAction: 3, StopAction: 3, CPULimit: 100000, CPUWeight: 100}, NICs: []vmNIC{{Label: "LAN", Kept: &hypervKeptPort{}}}}
	if items := hypervKeptItems(vm, false, false); len(items) != 0 {
		t.Errorf("defaults are set again: %+v", items)
	}
	vm.Cluster, vm.Kept.StartAction = "CLUSTER1", 2
	if items := hypervKeptItems(vm, false, false); len(items) != 0 {
		t.Errorf("what a cluster set is taken over: %+v", items)
	}
	vm.Kept, vm.NICs = nil, nil
	if hypervKeptItems(vm, false, false) != nil || hypervOwnerNotes(vm) != "" {
		t.Error("a host read by an older version gives settings")
	}
}

// The notes can hold anything, so they are never written to a saved inventory.
func TestOwnerNotesStayInMemory(t *testing.T) {
	data, err := json.Marshal(keptVM(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Neil") || !strings.Contains(string(data), `"startDelay":45`) {
		t.Errorf("saved: %s", data)
	}
}

func TestKeptSettingsAreReadTheSameTwice(t *testing.T) {
	block := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		from, to := strings.Index(text, "# kept settings: begin"), strings.Index(text, "# kept settings: end")
		if from < 0 || to < from || strings.Count(text, "Get-KeptSettings -Setting") != 1 || strings.Count(text, "Get-KeptPort -PortId") != 1 {
			t.Fatalf("%s does not read the settings", name)
		}
		return text[from:to]
	}
	if block("Read-HyperVHost.ps1") != block("Move-HyperVVM.ps1") {
		t.Error("the two scripts read the settings in different ways")
	}
}

// The settings read before the cutover reach the VM the plan is made from.
func TestKeptSettingsOfNowReplaceOlderOnes(t *testing.T) {
	old := keptVM(t)
	old.Kept, old.NICs[0].Kept = nil, nil
	var fields vmConnFields
	fields.inventory = &vmInventory{VMs: []vmMachine{old}}
	fields.setKept(old.ID, keptVM(t))
	got := fields.inventory.VMs[0]
	if got.Kept == nil || got.Kept.StartDelay != 45 || got.NICs[0].Kept == nil || !got.NICs[0].Kept.MACSpoofing || got.NICs[1].Kept != nil || len(got.NotCarried) != 2 || old.NICs[0].Kept != nil {
		t.Errorf("got %+v", got)
	}
}
