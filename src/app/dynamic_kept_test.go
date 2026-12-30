package main

import (
	"strings"
	"testing"
	"time"
)

func keptDynamicVM() vmMachine {
	return vmMachine{ID: "a", Name: "WEB01", Source: vmSourceHyperV, Firmware: "efi", CPUs: 2, MemoryMB: 1024, DynamicMemory: true, MemoryMinMB: 512, MemoryMaxMB: 8192, MemoryBuffer: 35, MemoryWeight: 8000, Disks: []vmDisk{{Label: "disk0"}}}
}

// A Hyper-V VM keeps its Dynamic Memory unless the plan chose another memory
// size; it got its startup memory as a fixed amount (rule 629).
func TestAHyperVVMKeepsItsDynamicMemory(t *testing.T) {
	const kept = "-DynamicMemoryEnabled $true -MinimumBytes 536870912 -StartupBytes 1073741824 -MaximumBytes 8589934592"
	fixed := keptDynamicVM()
	fixed.DynamicMemory = false
	unread := keptDynamicVM()
	unread.MemoryMinMB, unread.MemoryMaxMB = 0, 0
	vmware := keptDynamicVM()
	vmware.Source = ""
	for name, c := range map[string]struct {
		vm   vmMachine
		size *mbSize
		want string
	}{
		"nothing chosen":        {keptDynamicVM(), nil, kept},
		"only processors":       {keptDynamicVM(), &mbSize{CPUs: 4}, kept},
		"a fixed amount":        {keptDynamicVM(), &mbSize{MemoryMB: 1024}, "-DynamicMemoryEnabled $false"},
		"another range":         {keptDynamicVM(), &mbSize{MemoryMB: 2048, Dynamic: true, MinMB: 1024, MaxMB: 4096}, "-MinimumBytes 1073741824 -StartupBytes 2147483648 -MaximumBytes 4294967296"},
		"fixed on the old host": {fixed, nil, "-DynamicMemoryEnabled $false"},
		"range not read":        {unread, nil, "-DynamicMemoryEnabled $false"},
		"not from Hyper-V":      {vmware, nil, "-DynamicMemoryEnabled $false"},
	} {
		plan, err := mbHyperVPlanFor(c.vm, &mbVM{Size: c.size}, nil, vmHyperVOptions{Disks: []string{`D:\a.vhdx`}})
		if err != nil {
			t.Fatal(name, err)
		}
		script := plan.Script()
		if !strings.Contains(script, c.want) {
			t.Errorf("%s: no %q in\n%s", name, c.want, script)
		}
		if dynamic := strings.Contains(c.want, "Minimum"); dynamic != strings.Contains(script, "-Buffer 35") {
			t.Errorf("%s: buffer in\n%s", name, script)
		}
		// The weight counts for fixed memory too.
		if fromHyperV := c.vm.Source == vmSourceHyperV; fromHyperV != strings.Contains(script, "-Priority 80") {
			t.Errorf("%s: weight in\n%s", name, script)
		}
	}
	// A move without a plan goes the same way.
	plan, err := vmHyperVPlanFor(keptDynamicVM(), nil, vmHyperVOptions{Disks: []string{`D:\a.vhdx`}})
	if err != nil || !strings.Contains(plan.Script(), kept) {
		t.Errorf("without a plan: %v\n%s", err, plan.Script())
	}
	// What the host made is compared with the old VM when no size was chosen.
	made := &vmHyperVPlan{}
	made.noteReport(vmSizeMade + " 1073741824 2 0 536870912 1099511627776")
	if notes := strings.Join(mbSizeCheck(keptDynamicVM(), nil, made), ""); !strings.Contains(notes, "the old VM has 1.0 GB of memory at startup (dynamic, 512 MB to 8.0 GB) and 2 processors, but it has 1.0 GB") {
		t.Errorf("notes %q", notes)
	}
	// Every round reads it again.
	now := hypervGuestNow(fixed, hypervGuestReport{CPUs: 2, MemoryMB: 1024, DynamicMemory: true, MemoryMinMB: 256, MemoryLimitMB: 4096})
	if own := vmSourceDynamic(now); own == nil || own.MinMB != 256 || own.MaxMB != 4096 {
		t.Errorf("the range of now: %+v", own)
	}
}

// Hyper-V keeps no change tracking for a VM below configuration version 6.2,
// so the estimate counts whole reads (rule 628).
func TestTheEstimateCountsWholeReads(t *testing.T) {
	gib := int64(1 << 30)
	estimate := func(source, version string) drResult {
		in := drInput{VMIDs: []string{"vm-1"}, SyncMinutes: 60, Concurrency: 1}
		inventory := drSampleInventory()
		inventory.VMs[0].Source, inventory.VMs[0].ConfigVersion = source, version
		r, err := drEstimate(in, inventory, drHistory{change: map[string]int64{}}, -1, vmThrottleSchedule{}, defaultPGSettings())
		if err != nil {
			t.Fatal(err)
		}
		if r.CutoverEstimate == nil || r.CutoverEstimate.TotalSeconds != r.LongestCutover {
			t.Errorf("version %q: longest cutover %d, breakdown %+v", version, r.LongestCutover, r.CutoverEstimate)
		}
		return r
	}
	old, current := estimate(vmSourceHyperV, "5.0"), estimate(vmSourceHyperV, "9.0")
	if !old.VMs[0].WholeReads || old.VMs[0].SyncBytes != 100*gib || old.SyncBytesPerDay != 2400*gib || len(old.Warnings) != 1 || !strings.Contains(old.Warnings[0], "APP01: Hyper-V keeps no change tracking") {
		t.Errorf("5.0: %+v %v", old.VMs[0], old.Warnings)
	}
	if want := drSeconds(100*gib, drAssumedRate); old.CutoverEstimate.Phases[0].Seconds != want {
		t.Errorf("the final copy counts %d s, want %d", old.CutoverEstimate.Phases[0].Seconds, want)
	}
	if current.VMs[0].WholeReads || current.LongestCutover >= old.LongestCutover || len(current.Warnings) != 0 {
		t.Errorf("9.0: %+v %v", current.VMs[0], current.Warnings)
	}
	for _, c := range [][2]string{{"", "5.0"}, {vmSourceHyperV, ""}, {vmSourceHyperV, "10.0"}, {vmSourceHyperV, "6.2"}} {
		if hypervReadsWhole(vmMachine{Source: c[0], ConfigVersion: c[1]}) {
			t.Errorf("%v is called old", c)
		}
	}
	for want, vm := range map[bool]*mbVM{true: {Source: vmSourceHyperV, Rounds: 1, LastMode: "full", LastWhy: "Disk 0: a VM needs configuration version 6.2 or later"}, false: {Source: vmSourceHyperV, Rounds: 1, LastMode: "full"}} {
		if vm.readsWhole() != want {
			t.Errorf("%+v", vm)
		}
		m := mhMigration{ID: "plan:p|1", Kind: "vmplan", Method: "vddk", SyncCount: 1, Drives: []mhDriveSummary{{Key: "Disk 0", Kind: "disk", SourceBytes: 100 * gib, SyncCount: 1}}}
		r := ceEstimateMigration(m, ceContext{PlanVM: vm}, ceOptions{}, time.Now())
		if whole := r.Phases[0].Seconds > 600; whole != want {
			t.Errorf("readsWhole %v: the final copy counts %d s", want, r.Phases[0].Seconds)
		}
	}
	off := &hypervTracking{tracker: &fakeRCTHost{}, off: true}
	if _, why := off.limitFor(hypervDiskRef{Path: `D:\a.vhdx`}, nil); !strings.HasPrefix(why, "the VM is off") {
		t.Errorf("off: %q", why)
	}
}
