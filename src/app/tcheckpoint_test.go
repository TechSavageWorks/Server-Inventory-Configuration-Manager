package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewVMIsCheckpointedBeforeItsFirstStartOnly(t *testing.T) {
	vm := vmMachine{Name: "APP01", CPUs: 2, MemoryMB: 4096, Disks: []vmDisk{{Label: "Hard disk 1"}}}
	plan, err := vmHyperVPlanFor(vm, nil, vmHyperVOptions{Folder: `D:\VMs`, Disks: []string{`D:\Copies\APP01\disk0.vhdx`}, Start: true, Checkpoint: true})
	if err != nil {
		t.Fatal(err)
	}
	script := plan.Script()
	cp, start := strings.Index(script, "Hyper-V\\Checkpoint-VM"), strings.Index(script, "Hyper-V\\Start-VM")
	if cp < 0 || start < 0 || cp > start {
		t.Fatalf("the checkpoint must come just before the first start:\n%s", script)
	}
	if !strings.Contains(script, tcFirstStartName) {
		t.Fatal("the checkpoint carries this application's name")
	}
	off, _ := vmHyperVPlanFor(vm, nil, vmHyperVOptions{Folder: `D:\VMs`, Disks: []string{`D:\Copies\APP01\disk0.vhdx`}, Start: false, Checkpoint: true})
	if strings.Contains(off.Script(), "Checkpoint-VM") {
		t.Fatal("a VM that is not started gets no checkpoint")
	}
	test := replFailoverScriptWith(plan, `D:\Copies`, []string{"disk0.vhdx"}, []string{`D:\Copies\Test failovers\APP01-TEST\disk0.vhdx`}, false)
	if strings.Contains(test, "Checkpoint-VM") {
		t.Fatal("a test VM is never checkpointed")
	}
	plan.noteReport(tcKept + " 0b9a1d2e-1111-2222-3333-444455556666")
	if id, problem := tcParseKept([]string{plan.CheckpointResult}); id != "0b9a1d2e-1111-2222-3333-444455556666" || problem != "" {
		t.Fatalf("parsed %q %q", id, problem)
	}
	if _, problem := tcParseKept([]string{tcFailed + " The operation is not supported."}); problem != "The operation is not supported." {
		t.Fatal("a refused checkpoint keeps its reason")
	}
}

func TestCheckpointScriptsTouchOnlyTheRecordedCheckpoint(t *testing.T) {
	r := tcRecord{VM: "APP01", HyperVID: "11111111-2222-3333-4444-555555555555", CheckpointID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Name: tcFirstStartName}
	for name, script := range map[string]string{"restore": tcRestoreScript(r), "remove": tcRemoveScript(r, true), "rollback": tcRollbackScript(r)} {
		for _, must := range []string{"Get-VM -Id '" + r.HyperVID + "'", "$vm.Name -ne 'APP01'", "[string]$_.Id -eq '" + r.CheckpointID + "'", "$_.Name -eq '" + tcFirstStartName + "'", "TC-GONE"} {
			if !strings.Contains(script, must) {
				t.Fatalf("%s script lacks %q:\n%s", name, must, script)
			}
		}
		if strings.Contains(script, "-TurnOff") || strings.Contains(script, "Remove-VM ") {
			t.Fatalf("%s script must never turn a VM off or remove it", name)
		}
	}
	restore := tcRestoreScript(r)
	if strings.Index(restore, "Stop-VM") > strings.Index(restore, "Restore-VMSnapshot") || !strings.Contains(restore, "did not shut down within ten minutes") {
		t.Fatal("going back shuts the guest down first and stops when it does not")
	}
	take := tcTakeScript(tcRecord{VM: "APP01", HyperVID: r.HyperVID, Name: tcFixupName})
	if !strings.Contains(take, "Checkpoint-VM -VM $vm -SnapshotName '"+tcFixupName+"'") || strings.Contains(take, "Get-VMSnapshot") {
		t.Fatalf("take script:\n%s", take)
	}
}

func TestCheckpointsAreRemovedOnlyOnceTheVMPassedItsChecks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "target-checkpoints.json")
	store := newTCStore(path)
	now := time.Date(2026, 11, 30, 10, 42, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	for _, vm := range []string{"DONE01", "FAIL01", "RUN01", "NEW01"} {
		created := now.Add(-3 * time.Hour)
		if vm == "NEW01" {
			created = now.Add(-10 * time.Minute)
		}
		store.Add(tcRecord{ID: vm, VM: vm, HyperVID: vm, CheckpointID: "cp-" + vm, Name: tcFirstStartName, Created: created})
	}
	states := map[string]string{"DONE01": guestFixDone, "FAIL01": guestFixFailed, "RUN01": guestFixRunning}
	ready := func(r tcRecord) (bool, string) {
		in := tcReadyInput{Record: r, Now: now}
		if state, ok := states[r.VM]; ok {
			in.Fix = &guestFixStatus{VM: r.VM, State: state, Started: r.Created.Add(time.Minute)}
		}
		mode, hold := tcJudgeReady(in)
		return mode != "", hold
	}
	due := store.Due(now, ready)
	if len(due) != 1 || due[0].VM != "DONE01" {
		t.Fatalf("only a VM whose fix-up passed is due: %+v", due)
	}
	for _, id := range []string{"FAIL01", "RUN01", "NEW01"} {
		if r, _ := store.Get(id); r.Hold == "" {
			t.Fatalf("%s says why it waits", id)
		}
	}
	if _, err := store.Begin("DONE01", "removing"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Begin("DONE01", "going back"); err == nil {
		t.Fatal("one action at a time on a checkpoint")
	}
	store.Progress("DONE01", "merging", 45)
	if r, _ := store.Get("DONE01"); r.Busy != "merging" || r.Percent != 45 {
		t.Fatalf("the merge progress shows: %+v", r)
	}
	if len(store.Due(now, ready)) != 0 {
		t.Fatal("a busy checkpoint is not due again")
	}
	store.End("DONE01", func(r *tcRecord) { r.State = tcStateRemoved })
	if _, err := store.Begin("DONE01", "going back"); err == nil {
		t.Fatal("a removed checkpoint cannot be restored")
	}
	reopened := newTCStore(path)
	if r, ok := reopened.KeptFor("NEW01"); !ok || r.State != tcStateKept {
		t.Fatal("the records survive a restart")
	}
	if _, ok := reopened.KeptFor("DONE01"); ok {
		t.Fatal("a removed checkpoint is not kept")
	}
	// Past the warning age a kept checkpoint is marked old.
	store.SetWarnHours(2)
	if r, _ := store.Get("FAIL01"); !r.Old {
		t.Fatal("a checkpoint kept past the warning age is old")
	}
	if r, _ := store.Get("NEW01"); r.Old {
		t.Fatal("a new checkpoint is not old")
	}
}

func TestCheckpointRemovalWaitsForRoleChecksAndIgnoresAnEarlierFixup(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 30, 0, 0, time.UTC)
	r := tcRecord{VM: "SQL01", HyperVID: "id", CheckpointID: "cp", Name: tcFirstStartName, Created: now.Add(-2 * time.Hour)}
	done := &guestFixStatus{VM: "SQL01", State: guestFixDone, Started: r.Created.Add(5 * time.Minute)}
	if mode, hold := tcJudgeReady(tcReadyInput{Record: r, Fix: done, Roles: []string{"sql"}, Now: now}); mode != "" || !strings.Contains(hold, "SQL Server checks") {
		t.Fatalf("a SQL Server waits for its role checks: %q %q", mode, hold)
	}
	if mode, hold := tcJudgeReady(tcReadyInput{Record: r, Fix: done, Roles: []string{"sql"}, RoleCheck: &rcStatus{State: rcFailed}, Now: now}); mode != "" || !strings.Contains(hold, "Go back") {
		t.Fatalf("failed role checks keep it for Go back: %q %q", mode, hold)
	}
	if mode, _ := tcJudgeReady(tcReadyInput{Record: r, Fix: done, Roles: []string{"sql"}, RoleCheck: &rcStatus{State: rcPassed}, Now: now}); mode != tcModeRunning {
		t.Fatal("passed role checks let it be removed")
	}
	// A failed fix-up of an earlier VM of the same name says nothing: with
	// no fix-up the checkpoint goes after an hour with Windows answering.
	stale := &guestFixStatus{VM: "SQL01", State: guestFixFailed, Started: r.Created.Add(-4 * 24 * time.Hour)}
	if mode, _ := tcJudgeReady(tcReadyInput{Record: r, Fix: stale, Now: now}); mode != tcModeRunning {
		t.Fatal("a fix-up older than the checkpoint must not hold it forever")
	}
	if mode, _ := tcJudgeReady(tcReadyInput{Record: r, Fix: stale, RolledBack: true, Now: now}); mode != "" {
		t.Fatal("going back to a rolled back VM's checkpoint deletes what was written on it")
	}
}

// A finished roll back went back to the kept checkpoint, at once or in the
// next sweep, and deleted every file written on the new VM (fault 282).
func TestRollBackKeepsWhatWasWrittenOnTheNewVM(t *testing.T) {
	now := time.Now()
	r := tcRecord{ID: "c1", VM: "APP01", HyperVID: "id", CheckpointID: "cp", Name: tcFirstStartName, Created: now.Add(-9 * 24 * time.Hour), State: tcStateKept}
	for _, fix := range []*guestFixStatus{nil, {VM: "APP01", State: guestFixDone, Started: now}, {VM: "APP01", State: guestFixFailed, Started: now}} {
		mode, hold := tcJudgeReady(tcReadyInput{Record: r, Fix: fix, RolledBack: true, Now: now})
		if mode != "" || hold != tcHoldRolledBack {
			t.Fatalf("%q %q", mode, hold)
		}
	}
	// It is no old checkpoint that somebody is told to remove.
	r.Hold = tcHoldRolledBack
	store := &tcStore{}
	store.decorateLocked(&r, now)
	if r.Old {
		t.Error("the warning about old checkpoints")
	}
	res := tcJudgeScan([]tcScanAnswer{{Computer: "HV02", Listed: true, All: []string{"id"}, VMs: []tcScanVM{{ID: "id", Name: "APP01", Checkpoints: []tcScanCp{{ID: "cp", Name: tcFirstStartName, Created: r.Created.Format(time.RFC3339)}}}}}}, nil, []tcRecord{r}, map[string]string{"id": "APP01"}, now, 24)
	if len(res.View.Findings) != 1 || res.View.Findings[0].Note != tcHoldRolledBack || res.View.Findings[0].Old {
		t.Errorf("%+v", res.View.Findings)
	}
	body := func(file, name string) string {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		at := strings.Index(text, name)
		if at < 0 {
			t.Fatalf("%s is not in %s", name, file)
		}
		text = text[at:]
		if end := strings.Index(text, "\n}"); end > 0 {
			text = text[:end]
		}
		return text
	}
	if text := body("tcheckpoint_windows.go", ") tcAfterRollback("); strings.Contains(text, "tcRemove(") {
		t.Error("a roll back changes the new VM's checkpoint")
	}
	if text := body("tcheckpoint_windows.go", ") removeDueCheckpoints("); strings.Contains(text, "tcModeRollback") {
		t.Error("the sweep goes back to a checkpoint")
	}
	if text := body("movebatch_rollback_windows.go", ") DeleteNewVM("); !strings.Contains(text, "tcBeforeDelete(") || strings.Index(text, "tcBeforeDelete(") > strings.Index(text, "mbRBDeleteScript(") {
		t.Error("the copies are not turned back before the VM is deleted")
	}
}

func TestCheckpointRemovalScriptsAndMergeState(t *testing.T) {
	r := tcRecord{VM: "APP01", HyperVID: "11111111-2222-3333-4444-555555555555", CheckpointID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Name: tcFirstStartName}
	auto := tcRemoveScript(r, true)
	if !strings.Contains(auto, "Heartbeat") || strings.Index(auto, "TC-WAIT") > strings.Index(auto, "Remove-VMSnapshot") {
		t.Fatalf("the automatic removal checks the heartbeat first:\n%s", auto)
	}
	if strings.Contains(tcRemoveScript(r, false), "Heartbeat") {
		t.Fatal("Remove now needs no heartbeat")
	}
	back := tcRollbackScript(r)
	if !(strings.Index(back, "'Off'") < strings.Index(back, "Restore-VMSnapshot") && strings.Index(back, "Restore-VMSnapshot") < strings.Index(back, "Remove-VMSnapshot")) {
		t.Fatalf("roll back applies the checkpoint while off, then removes it:\n%s", back)
	}
	// The checkpoint was made with the VM on the network; it must not come
	// back connected beside the old server.
	last := strings.Index(back, "Restore-VMSnapshot")
	for _, part := range []string{"Disconnect-VMNetworkAdapter", "-AutomaticStartAction Nothing", "Remove-VMSnapshot"} {
		at := strings.Index(back, part)
		if at <= last {
			t.Fatalf("%s must follow in this order after the checkpoint is applied:\n%s", part, back)
		}
		last = at
	}
	fix := tcRollbackScript(tcRecord{VM: "APP01", HyperVID: r.HyperVID, CheckpointID: r.CheckpointID, Name: tcFixupName})
	if strings.Contains(fix, "Restore-VMSnapshot") {
		t.Fatal("a fix-up checkpoint is only removed")
	}
	merge := tcMergeScript(r)
	for _, bad := range []string{"Remove-", "Restore-", "Stop-VM", "Set-"} {
		if strings.Contains(merge, bad) {
			t.Fatalf("the merge read changes nothing: %s", bad)
		}
	}
	if !strings.Contains(tcWaitReason([]string{"TC-WAIT Windows in APP01 does not answer its heartbeat yet."}), "heartbeat") {
		t.Fatal("TC-WAIT is read")
	}
	m, ok := tcParseMerge([]string{`TC-MERGE {"present":false,"others":0,"paths":"D:\\VMs\\APP01\\disk0_1A.avhdx","status":"Merging disks (45%)","state":"Running"}`})
	if !ok || m.Done() || m.Percent() != 45 || len(m.AVHDX()) != 1 {
		t.Fatalf("still on an .avhdx file is not done: %+v", m)
	}
	m, _ = tcParseMerge([]string{`TC-MERGE {"present":false,"others":0,"paths":["D:\\VMs\\APP01\\disk0.vhdx"],"status":"Operating normally","state":"Running"}`})
	if !m.Done() || m.Percent() != -1 {
		t.Fatalf("gone and back on .vhdx is done: %+v", m)
	}
	m, _ = tcParseMerge([]string{`TC-MERGE {"present":true,"others":0,"paths":[],"status":"","state":"Running"}`})
	if m.Done() {
		t.Fatal("present is not done")
	}
}

func TestCheckpointsNeverStack(t *testing.T) {
	script := tcCheckpointScript("Write-Output (%s)")
	if !strings.Contains(script, "Get-VMSnapshot") || strings.Index(script, "Get-VMSnapshot") > strings.Index(script, "Checkpoint-VM") || !strings.Contains(script, "if (-not $simmCp)") {
		t.Fatalf("an existing first-start checkpoint is reused, never a second one taken:\n%s", script)
	}
}

func TestScanAdoptsOurCheckpointsAndOnlyReportsOthers(t *testing.T) {
	now := time.Date(2026, 12, 6, 4, 30, 0, 0, time.UTC)
	old := now.Add(-4 * 24 * time.Hour).Format(time.RFC3339)
	fresh := now.Add(-2 * time.Hour).Format(time.RFC3339)
	lines := []string{"noise", tcScanPrefix + `{"computer":"HV-HOST02","vms":[` +
		`{"id":"AAAA","name":"SQL01","state":"Running","checkpoints":{"id":"cp1","name":"` + tcFirstStartName + `","created":"` + old + `","type":"Standard"},"avhdx":"C:\\CSV\\SQL01_1.avhdx"},` +
		`{"id":"BBBB","name":"APP02","state":"Running","checkpoints":[{"id":"cp2","name":"Before patching","created":"` + old + `","type":"Standard"}],"avhdx":[]},` +
		`{"id":"CCCC","name":"WEB01","state":"Running","checkpoints":[{"id":"cp3","name":"` + tcFirstStartName + `","created":"` + fresh + `","type":"Standard"}],"avhdx":[]},` +
		`{"id":"DDDD","name":"OTHER","state":"Off","checkpoints":[{"id":"cp4","name":"` + tcFirstStartName + `","created":"` + old + `","type":"Standard"}],"avhdx":[]},` +
		`{"id":"EEEE","name":"FILE01","state":"Running","checkpoints":[],"avhdx":["D:\\FILE01_9.avhdx"]}]}`}
	answer, ok := tcParseScan(lines)
	if !ok || len(answer.VMs) != 5 || len(answer.VMs[0].Checkpoints) != 1 {
		t.Fatalf("scan answer: %+v", answer)
	}
	records := []tcRecord{
		{ID: "r-web", VM: "WEB01", HyperVID: "cccc", CheckpointID: "CP3", Name: tcFirstStartName, State: tcStateKept},
		{ID: "r-gone", VM: "FILE01", HyperVID: "EEEE", CheckpointID: "cp9", Name: tcFirstStartName, State: tcStateKept},
	}
	known := map[string]string{"aaaa": "SQL01", "cccc": "WEB01", "eeee": "FILE01"}
	res := tcJudgeScan([]tcScanAnswer{answer}, map[string]string{"HV-HOST01": "WinRM refused"}, records, known, now, 24)
	if len(res.Adopt) != 1 || res.Adopt[0].CheckpointID != "cp1" || res.Adopt[0].HyperVID != "AAAA" {
		t.Fatalf("our unrecorded checkpoint on a VM we made is adopted: %+v", res.Adopt)
	}
	if len(res.Gone) != 1 || res.Gone[0] != "r-gone" {
		t.Fatalf("a record whose checkpoint is not on its VM is gone: %+v", res.Gone)
	}
	byVM := map[string]tcFinding{}
	for _, f := range res.View.Findings {
		byVM[f.VM] = f
	}
	if f := byVM["SQL01"]; !f.Owned || !f.Old || f.Status != hvCheckFail {
		t.Fatalf("an old checkpoint of ours fails: %+v", f)
	}
	if f := byVM["APP02"]; f.Owned || f.Status != hvCheckWarn || !strings.Contains(f.Note, "Not made by this application") {
		t.Fatalf("someone else's old checkpoint is only reported: %+v", f)
	}
	if f := byVM["WEB01"]; !f.Owned || f.RecordID != "r-web" || f.Status != hvCheckWarn {
		t.Fatalf("a recorded one is ours: %+v", f)
	}
	if f := byVM["OTHER"]; f.Owned || !strings.Contains(f.Note, "did not make") {
		t.Fatalf("our name on a VM we did not make is only reported: %+v", f)
	}
	if f := byVM["FILE01"]; f.Status != hvCheckWarn || len(f.AVHDX) != 1 {
		t.Fatalf("a VM on .avhdx with no checkpoint is a warning: %+v", f)
	}
	if res.View.Findings[0].Status != hvCheckFail {
		t.Fatal("failures come first")
	}
	results := tcCheckResults(&res.View, now)
	failed := 0
	for _, r := range results {
		if r.Status == hvCheckFail {
			failed++
		}
	}
	if failed != 2 {
		t.Fatalf("the unreachable host and the old checkpoint of ours fail: %+v", results)
	}
	// The store adopts, marks gone and keeps the view.
	store := newTCStore(filepath.Join(t.TempDir(), "tc.json"))
	store.now = func() time.Time { return now }
	for _, r := range records {
		store.Add(r)
	}
	store.BeginScan()
	store.EndScan(&res)
	if r, ok := store.HasCheckpoint("cp1"); !ok || !r.Adopted || !tcKeptState(r.State) {
		t.Fatalf("adopted: %+v", r)
	}
	if r, _ := store.Get("r-gone"); r.State != tcStateGone {
		t.Fatalf("gone: %+v", r)
	}
	if view := store.Scan(); view == nil || len(view.Findings) != 5 {
		t.Fatal("the scan is kept")
	}
	script := tcScanScript("Write-Output (%s)")
	for _, bad := range []string{"Remove-", "Restore-", "Stop-VM", "Checkpoint-VM", "Set-"} {
		if strings.Contains(script, bad) {
			t.Fatalf("the scan only reads: %s", bad)
		}
	}
}

func TestVMRemovedMarksItsCheckpointsGone(t *testing.T) {
	store := newTCStore("")
	store.Add(tcRecord{ID: "a", VM: "APP01", HyperVID: "ID1", CheckpointID: "cp", Name: tcFirstStartName})
	store.MarkVMGone("id1", "Removed with the new VM.")
	if _, ok := store.KeptFor("ID1"); ok {
		t.Fatal("a removed VM keeps no checkpoint")
	}
}

// Checkpoint names are plain words; checkpoints taken before 3.4.10 keep
// their short names in Hyper-V, are still found by them and shown plainly.
func TestCheckpointNamesArePlainWords(t *testing.T) {
	for _, name := range []string{tcFirstStartName, tcFixupName} {
		if strings.Contains(name, "SIMM") || len(name) > 100 {
			t.Fatalf("name %q", name)
		}
	}
	if tcLabel(tcOldFirstStartName) != tcFirstStartName || tcLabel(tcOldFixupName) != tcFixupName || tcLabel("Mine") != "Mine" {
		t.Fatal("old names are not shown plainly")
	}
	old := tcRecord{VM: "APP01", HyperVID: "4f6c1d6e-2b1a-4c55-9d3e-0f1e2d3c4b5a", CheckpointID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Name: tcOldFirstStartName, RemoveAfter: time.Now()}
	if note := tcNote(old, ""); strings.Contains(note, "SIMM") || !strings.Contains(note, tcFirstStartName) {
		t.Fatalf("note %q", note)
	}
	if script := tcFindVM(old); !strings.Contains(script, "$_.Name -eq '"+tcOldFirstStartName+"'") {
		t.Fatal("an old checkpoint is no longer found by its real name")
	}
}

// While a roll back is not finished, and after one, nobody goes back to the
// new VM's checkpoint or merges it by hand (tools lab, 2026-12-30).
func TestCheckpointOfARolledBackVMIsLeftAloneByHand(t *testing.T) {
	if tcRefuseRolledBack("APP01", false, false) != nil {
		t.Error("a VM that was not rolled back")
	}
	if err := tcRefuseRolledBack("APP01", false, true); err == nil || !strings.Contains(err.Error(), "Roll back again") {
		t.Error(err)
	}
	if err := tcRefuseRolledBack("APP01", true, false); err == nil || !strings.Contains(err.Error(), "Migrate again") {
		t.Error(err)
	}
	r := tcRecord{ID: "c1", VM: "APP01", State: tcStateKept, Created: time.Now().Add(-9 * 24 * time.Hour), Hold: tcHoldHalfBack}
	(&tcStore{}).decorateLocked(&r, time.Now())
	if r.Old {
		t.Error("told to remove it while the roll back is not finished")
	}
	raw, err := os.ReadFile("tcheckpoint_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), "err = a.tcRollbackHolds(record); err != nil") != 2 {
		t.Error("Go back and Remove both ask whether the VM was rolled back")
	}
}
