package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The Hyper-V lab, 2026-12-29: the old VM of a cutover made with 3.6.129
// started again with its host, beside the new one, and nothing said so.
func TestOldHyperVVMThatComesBackIsNamed(t *testing.T) {
	now := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	off := vmOldVMRead{Name: "APP01", PowerState: "poweredOff", Source: vmSourceHyperV}
	starts, runs := off, off
	starts.StartsAlways = true
	runs.StartsAlways, runs.PowerState = true, "poweredOn"
	if r := hypervOldVMReport(off, now); len(r.Lines) != 0 || r.Fix != "" || r.Pending {
		t.Errorf("an old VM that stays off gets %+v", r)
	}
	if r := hypervOldVMReport(vmOldVMRead{Missing: true, Source: vmSourceHyperV}, now); len(r.Lines) != 0 || !r.Missing {
		t.Errorf("a deleted old VM gets %+v", r)
	}
	if r := hypervOldVMReport(starts, now); r.Fix != hypervOldVMStartFix || !strings.Contains(r.Lines[0].Text, "starts by itself when its old host restarts") {
		t.Errorf("got %+v", r)
	}
	if r := hypervOldVMReport(runs, now); r.Fix != hypervOldVMRunningFix || !strings.Contains(r.Lines[0].Text, "runs again on its old host") {
		t.Errorf("got %+v", r)
	}

	vm := &mbVM{Name: "APP01", Source: vmSourceHyperV, State: mbDone, CutOver: now.Add(-60 * 24 * time.Hour)}
	if !mbOldVMDue(&mbPlan{Settings: mbSettings{KeepSourceName: true}}, vm, now, hypervOldVMEvery) {
		t.Error("the old VM of an older cutover is not read")
	}
	report := hypervOldVMReport(starts, now)
	vm.OldVM = &report
	if mbOldVMDue(&mbPlan{}, vm, now.Add(29*time.Minute), hypervOldVMEvery) || !mbOldVMDue(&mbPlan{}, vm, now.Add(31*time.Minute), hypervOldVMEvery) {
		t.Error("the old VM is not read every 30 minutes")
	}
	row := asPlanRow(mbPlanView{}, mbVMView{mbVM: *vm}, now)
	if row.State != asCutOver || !strings.Contains(row.Attention, "starts by itself") {
		t.Errorf("the row says %q in state %s", row.Attention, row.State)
	}
	vm.RolledBack = &mbRollback{At: now}
	if mbOldVMDue(&mbPlan{}, vm, now.Add(time.Hour), 0) || hypervOldVMWarning(vm) != "" {
		t.Error("after a roll back the old VM is the one in use")
	}
	if !hypervOldVMTry("test|vm", now) || hypervOldVMTry("test|vm", now.Add(time.Minute)) || !hypervOldVMTry("test|vm", now.Add(5*time.Minute)) {
		t.Error("a host that does not answer is asked every minute")
	}
	if hypervOldVMRead("test|vm"); !hypervOldVMTry("test|vm", now.Add(time.Hour+time.Minute)) {
		t.Error("a host that answered is not asked again")
	}
	for count, want := range map[int]time.Duration{1: 10, 10: 10, 20: 20, 90: 30} {
		if got := hypervOldVMWait(count); got != want*time.Minute {
			t.Errorf("%d old VMs are read every %s", count, got)
		}
	}
	vm.RolledBack = nil
	runner := &mbRunner{now: func() time.Time { return now.Add(11 * time.Minute) }, plans: []*mbPlan{{VMs: []*mbVM{vm}}}}
	if len(runner.OldVMsDue("", false)) != 1 {
		t.Error("a single old VM is not read after 11 minutes")
	}
}

func TestWholeReadsOfAnOldVersionNameTheVersion(t *testing.T) {
	tracking := &hypervTracking{tracker: struct{ hypervTracker }{}, off: true, old: "5.0"}
	_, why := tracking.limitFor(hypervDiskRef{Path: `D:\a.vhdx`}, nil)
	vm := &mbVM{Source: vmSourceHyperV, LastMode: "full", Rounds: 1, LastWhy: why}
	if !strings.Contains(why, "it has 5.0") || !vm.readsWhole() {
		t.Errorf("got %q", why)
	}
}

// The real second round of such a VM is "delta", not "full" (fault 246).
func TestALaterRoundOfAnOldVersionStillReadsWhole(t *testing.T) {
	for version, want := range map[string]bool{"5.0": true, "10.0": false} {
		_, host, request := newRCTFixture(t)
		host.state.Version, host.noRecovery = version, want
		vm := &mbVM{Source: vmSourceHyperV}
		for vm.Rounds = 1; vm.Rounds <= 3; vm.Rounds++ {
			result, err := hypervMoveRound(context.Background(), host, request(false), func(string) {})
			if err != nil {
				t.Fatal(err)
			}
			disk := result.Round.Disks[0]
			vm.LastMode, vm.LastVia, vm.LastWhy = disk.Mode, disk.Read, disk.Why
			if vm.readsWhole() != want {
				t.Errorf("version %s, round %d (%s, %s, %q): readsWhole is %v", version, vm.Rounds, disk.Mode, disk.Read, disk.Why, !want)
			}
			if want && vm.Rounds > 1 && (disk.Mode != "delta" || disk.Read != "file") {
				t.Errorf("round %d is %s by %s", vm.Rounds, disk.Mode, disk.Read)
			}
		}
	}
}
