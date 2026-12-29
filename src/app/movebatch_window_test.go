package main

import (
	"strings"
	"testing"
	"time"
)

// TestRollbackWindowHoldsTheOldVMsName: a plan with a window keeps the old
// VM's own name until the window after the cutover ends, never offers the
// rename meanwhile, lists the VM once when it ends, and a plan without one
// (or that never renames) holds nothing.
func TestRollbackWindowHoldsTheOldVMsName(t *testing.T) {
	if mbCheckRenameWindow(-1) == nil || mbCheckRenameWindow(mbMaxRenameAfterHours+1) == nil || mbCheckRenameWindow(48) != nil {
		t.Fatal("the window is 0 to 30 days")
	}
	runner, now := mbTestRunner(t, &mbFakeTarget{})
	plan, err := runner.Create("Wave 1", "vc.example.com", mbSettings{SyncMinutes: 30, Concurrency: 1, DisconnectSource: true, FixUp: true, StartVMs: true, RenameAfterHours: 48}, mbVMs("SQL01"))
	if err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	vm := plan.VMs[0]
	vm.State = mbCutting
	runner.mu.Unlock()
	if why := runner.RenameWindowHold("SQL01"); !strings.Contains(why, "rollback window") || !strings.Contains(why, uiWhen(now.Add(48*time.Hour))) {
		t.Fatalf("a VM cutting over is held from now: %q", why)
	}
	runner.mu.Lock()
	vm.State, vm.CutOver = mbDone, now.Add(-time.Hour)
	runner.mu.Unlock()
	if runner.RenameWindowHold("SQL01") == "" || len(runner.RenameWindowsEnded()) != 0 {
		t.Fatal("inside the window the name is held and nothing is due")
	}
	if err := runner.SetOldVM(plan.ID, vm.ID, vmOldVMRead{Name: "SQL01", PowerState: "poweredOff", Adapters: 1, Connecting: 1}); err != nil {
		t.Fatal(err)
	}
	views, _, _ := runner.View()
	old := views[0].VMs[0].OldVM
	if old == nil || old.Fix != mbOldVMFixName(true, false) || !strings.Contains(mbOldVMLinesText(old.Lines), "keeps its own name until") {
		t.Fatalf("only the disconnect is offered while the window holds the name: %+v", old)
	}
	*now = now.Add(48 * time.Hour)
	if why := runner.RenameWindowHold("SQL01"); why != "" {
		t.Fatalf("the window ended: %q", why)
	}
	ended := runner.RenameWindowsEnded()
	if len(ended) != 1 || ended[0].Name != "SQL01" || !ended[0].FixUp {
		t.Fatalf("the ended window is listed: %+v", ended)
	}
	runner.TriedRename(ended[0].Key)
	if len(runner.RenameWindowsEnded()) != 0 {
		t.Fatal("a window's rename is tried once")
	}
	if err := runner.SetOldVM(plan.ID, vm.ID, vmOldVMRead{Name: "SQL01", PowerState: "poweredOff", Adapters: 1}); err != nil {
		t.Fatal(err)
	}
	views, _, _ = runner.View()
	if old := views[0].VMs[0].OldVM; old.Fix != mbOldVMFixName(false, true) {
		t.Fatalf("after the window the rename is offered: %+v", old)
	}

	none := mbSettings{RenameAfterHours: 0}
	if !mbRenameWindowEnds(none, &mbVM{CutOver: *now}, *now).IsZero() {
		t.Fatal("no window, no hold")
	}
	if !mbRenameWindowEnds(mbSettings{RenameAfterHours: 24, KeepSourceName: true}, &mbVM{CutOver: *now}, *now).IsZero() {
		t.Fatal("a plan that never renames has no window")
	}
}

// TestRolledBackVMHasNoRenameWindow: a rolled-back VM's old VM is running
// again and is never renamed by a window.
func TestRolledBackVMHasNoRenameWindow(t *testing.T) {
	runner, now := mbTestRunner(t, &mbFakeTarget{})
	plan, err := runner.Create("Wave 1", "vc.example.com", mbSettings{SyncMinutes: 30, Concurrency: 1, RenameAfterHours: 24}, mbVMs("APP01"))
	if err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	vm := plan.VMs[0]
	vm.State, vm.CutOver, vm.RolledBack = mbDone, now.Add(-48*time.Hour), &mbRollback{}
	runner.mu.Unlock()
	if runner.RenameWindowHold("APP01") != "" || len(runner.RenameWindowsEnded()) != 0 {
		t.Fatal("a rolled-back VM is left alone")
	}
	// Migrated again and cut over again, its earlier roll back is history:
	// the window counts, and the checks of its new VM run (rule 583).
	runner.mu.Lock()
	vm.HyperVID, vm.CutOver = "new-2", now.Add(-time.Hour)
	vm.RolledBack.Again = now.Add(-2 * time.Hour)
	runner.mu.Unlock()
	if runner.RenameWindowHold("APP01") == "" {
		t.Fatal("the old VM's name isn't kept after the second cutover")
	}
	vm.Diag = &mbDiag{At: now.Add(-3 * time.Hour), Headline: "old"}
	mbRollbackInterrupted(runner.plans)
	if vm.Diag != nil {
		t.Fatal("the start problem of the earlier new VM is still shown")
	}
	vm.Diag = &mbDiag{At: now.Add(-time.Minute), Headline: "new"}
	mbRollbackInterrupted(runner.plans)
	if vm.Diag == nil {
		t.Fatal("the start problem of this new VM is gone")
	}
	if !runner.markRolledBackLocked("Wave 1", "new-2", "APP01", "hv02", "again", false, *now, true) || !mbRolledBackHeld(vm) {
		t.Fatal("a second roll back is not recorded")
	}
}

// The plan's present choice for the old VM's name counts, not the one of the
// cutover, because the plan's page shows the present one (rule 603).
func TestTheOldVMsNameFollowsThePlan(t *testing.T) {
	runner, _ := mbTestRunner(t, &mbFakeTarget{})
	plan, err := runner.Create("Wave 1", "vc.example.com", mbSettings{SyncMinutes: 30, Concurrency: 1, KeepSourceName: true}, mbVMs("SQL01", "APP01"))
	if err != nil {
		t.Fatal(err)
	}
	const id = "4F6C1D6E-2B1A-4C55-9D3E-0F1E2D3C4B5A"
	runner.mu.Lock()
	plan.VMs[0].State, plan.VMs[0].HyperVID = mbDone, id
	runner.mu.Unlock()
	record := func(keep bool, planName, newID string) rbRecord {
		return rbRecord{ID: "r1", Name: "SQL01", Plan: planName, State: rbStateReady, Source: rbSource{Kind: "hyperv", VMID: "vm-1", Name: "SQL01", KeepName: keep}, New: rbNew{Kind: "hyperv", ID: newID}}
	}
	list := []rbRecord{record(true, "Wave 1", strings.ToLower(id))}
	if got := runner.NamesWanted(list); !got[0].Source.KeepName {
		t.Fatal("the plan keeps the name")
	}
	runner.mu.Lock()
	plan.Settings.KeepSourceName = false
	runner.mu.Unlock()
	if got, _ := fxRenameCandidate(runner.NamesWanted(list), "SQL01"); got == nil {
		t.Error("the plan was changed to renaming, but the old VM keeps its name")
	}
	if !list[0].Source.KeepName {
		t.Error("the caller's records were changed")
	}
	for _, other := range []rbRecord{record(true, "", id), record(true, "Wave 1", "11111111-2222-3333-4444-555555555555")} {
		if got := runner.NamesWanted([]rbRecord{other}); !got[0].Source.KeepName {
			t.Errorf("a cutover without a plan VM keeps its own choice: %+v", other)
		}
	}
	var none *mbRunner
	if got := none.NamesWanted(list); len(got) != 1 || !got[0].Source.KeepName {
		t.Error("without plans the records stay as they are")
	}
	if got := runner.NewVMs(plan.ID, nil); len(got) != 1 || got[0] != id {
		t.Errorf("new VMs of the plan: %v", got)
	}
	if got := runner.NewVMs(plan.ID, []string{plan.VMs[1].ID}); len(got) != 0 {
		t.Errorf("APP01 has no new VM yet: %v", got)
	}
}
