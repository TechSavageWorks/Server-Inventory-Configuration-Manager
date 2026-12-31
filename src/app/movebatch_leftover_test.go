package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// mbLOFakeTarget answers FindLeftover with info until DeleteNewVM removes it.
type mbLOFakeTarget struct {
	*mbRBFakeTarget
	lmu   sync.Mutex
	info  mbLeftoverInfo
	finds int
	// From call then on (0 never), reads answer later, or fail with failLater.
	laterFrom int
	later     mbLeftoverInfo
	failLater bool
}

func (f *mbLOFakeTarget) FindLeftover(ctx context.Context, plan *mbPlan, vm *mbVM) (mbLeftoverInfo, error) {
	f.lmu.Lock()
	defer f.lmu.Unlock()
	f.finds++
	if f.laterFrom > 0 && f.finds >= f.laterFrom {
		if f.failLater {
			return mbLeftoverInfo{}, errors.New("WinRM cannot complete the operation")
		}
		return f.later, nil
	}
	return f.info, nil
}

func (f *mbLOFakeTarget) DeleteNewVM(ctx context.Context, plan *mbPlan, vm *mbVM, id, name, host string, copies []string, log func(string)) error {
	if err := f.mbRBFakeTarget.DeleteNewVM(ctx, plan, vm, id, name, host, copies, log); err != nil {
		return err
	}
	f.lmu.Lock()
	f.info = mbLeftoverInfo{Host: host}
	f.lmu.Unlock()
	return nil
}

func mbLOOurs(name string) mbLeftoverInfo {
	return mbLeftoverInfo{Found: true, Count: 1, ID: "aaaaaaaa-1111-2222-3333-444444444444", Name: name, State: "Off", Host: "HV02",
		Notes:       "Moved from VMware by Server Inventory and Migration Manager on 2026-11-30.",
		Created:     "2026-11-30T22:17:20Z",
		Disks:       []mbLeftoverDisk{{Path: `D:\Copies\` + name + `\disk1_ABC.avhdx`, OnCopy: true}},
		Checkpoints: []string{"SIMM before first start"}}
}

func TestJudgeLeftoverOnlyCleansItsOwnOffVM(t *testing.T) {
	plan := &mbPlan{Name: "P"}
	vm := &mbVM{Name: "app01"}
	now := time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	if lo := mbJudgeLeftover(plan, vm, mbLeftoverInfo{Host: "HV02"}, now); lo != nil {
		t.Fatalf("nothing found but %+v", lo)
	}
	lo := mbJudgeLeftover(plan, vm, mbLOOurs("app01"), now)
	if lo == nil || !lo.Ours || !lo.CanClean || lo.Direct || !strings.Contains(lo.Why, "nothing was changed") {
		t.Fatalf("ours %+v", lo)
	}
	cases := map[string]func(i *mbLeftoverInfo){
		"not ours":   func(i *mbLeftoverInfo) { i.Notes = "Production SQL" },
		"other disk": func(i *mbLeftoverInfo) { i.Disks = append(i.Disks, mbLeftoverDisk{Path: `E:\other.vhdx`}) },
		"no disks":   func(i *mbLeftoverInfo) { i.Disks = nil },
		"running":    func(i *mbLeftoverInfo) { i.State = "Running" },
		"two":        func(i *mbLeftoverInfo) { i.Count = 2 },
		"elsewhere":  func(i *mbLeftoverInfo) { i.Found, i.Elsewhere = false, "HV01" },
	}
	for name, change := range cases {
		info := mbLOOurs("app01")
		change(&info)
		lo := mbJudgeLeftover(plan, vm, info, now)
		if lo == nil || lo.CanClean || lo.Why == "" || lo.Detail == "" {
			t.Fatalf("%s: %+v", name, lo)
		}
	}
	// The recorded ID is enough without notes; a disk that is a copy itself
	// asks for the copies to be checked.
	info := mbLOOurs("app01")
	info.Notes = ""
	info.Disks = []mbLeftoverDisk{{Path: `D:\Copies\app01\disk1.vhdx`, Copy: true}}
	vm.HyperVID = strings.ToUpper(info.ID)
	if lo := mbJudgeLeftover(plan, vm, info, now); lo == nil || !lo.CanClean || !lo.Direct || !strings.Contains(lo.Detail, "recorded") {
		t.Fatalf("recorded %+v", lo)
	}
}

// A leftover VM stops the cutover before the source is touched, is not a
// failure and is not retried; Clean up and cut over again removes it and
// cuts over.
func TestLeftoverVMStopsTheCutoverAndCleanUpCutsOver(t *testing.T) {
	for _, paused := range []string{"", "vm", "plan"} {
		t.Run("paused "+paused, func(t *testing.T) { leftoverCleanUpCutsOver(t, paused) })
	}
}

func leftoverCleanUpCutsOver(t *testing.T, paused string) {
	fake := &mbFakeTarget{}
	target := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}, info: mbLOOurs("app01")}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "vc.example.com", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
	runner.Sweep()
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now)
	runner.Sweep()
	runner.mu.Lock()
	p, _ := runner.planLocked(plan.ID)
	vm := *mbFindVM(p, "vm-app01")
	runner.mu.Unlock()
	if len(fake.cutovers) != 0 || len(fake.created) != 0 {
		t.Fatalf("the source was touched: %v %v", fake.cutovers, fake.created)
	}
	if vm.State != mbReady || vm.Error != "" || vm.Failures != 0 || !vm.CutoverAt.IsZero() || vm.Leftover == nil || !vm.Leftover.CanClean {
		t.Fatalf("vm %+v leftover %+v", vm, vm.Leftover)
	}
	plans, _, _ := runner.View()
	row := asPlanRow(plans[0], plans[0].VMs[0], *now)
	if row.State != asFailed || row.Leftover == nil || !strings.Contains(row.Reason, "earlier cutover left") {
		t.Fatalf("row %+v", row)
	}
	// Not tried again by itself.
	runner.Sweep()
	if len(fake.cutovers) != 0 {
		t.Fatal("the cutover was retried by itself")
	}
	// A paused VM is cut over as well (rule 666): it was cleaned up, and the
	// cutover then waited while the app said that it runs.
	runner.mu.Lock()
	p.Paused, mbFindVM(p, "vm-app01").Paused = paused == "plan", paused == "vm"
	runner.mu.Unlock()
	// Refused before anything is removed when nothing can be copied now.
	ready := runner.ready
	runner.ready = func(*mbPlan) string { return "Sign in to vc.example.com." }
	if err := runner.BeginLeftoverCleanup(plan.ID, "vm-app01", false); err == nil || !strings.Contains(err.Error(), "Sign in to") || len(target.deleted) != 0 {
		t.Fatalf("cleaned up for a cutover that can't start: %v %v", err, target.deleted)
	}
	runner.ready = ready

	if err := runner.BeginLeftoverCleanup(plan.ID, "vm-app01", false); err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	if lo := mbFindVM(p, "vm-app01").Leftover; lo != nil && lo.Resumes != (paused != "") {
		t.Errorf("paused %q, but resumes is %v", paused, lo.Resumes)
	}
	runner.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		fake.mu.Lock()
		done := len(fake.created) == 1
		fake.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			runner.mu.Lock()
			t.Fatalf("not cut over: %+v %+v", mbFindVM(p, "vm-app01"), mbFindVM(p, "vm-app01").Leftover)
		}
		time.Sleep(10 * time.Millisecond)
	}
	runner.mu.Lock()
	got := *mbFindVM(p, "vm-app01")
	runner.mu.Unlock()
	if got.State != mbDone || got.Leftover != nil || len(target.deleted) != 1 || len(target.rescanned) != 1 {
		t.Fatalf("vm %+v deleted %v rescanned %v", got, target.deleted, target.rescanned)
	}
	// A look at the host that ends after the cutover finds the VM's own new
	// VM, which is in nobody's way (rule 668).
	target.lmu.Lock()
	target.info = mbLOOurs("app01")
	target.lmu.Unlock()
	if lo, err := runner.CheckLeftover(context.Background(), plan.ID, "vm-app01"); err != nil || lo == nil {
		t.Fatalf("nothing found: %v %v", lo, err)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	done := mbFindVM(p, "vm-app01")
	if done.Leftover != nil {
		t.Fatalf("its own new VM is in the way: %+v", done.Leftover)
	}
	done.Leftover = &mbLeftover{Name: "app01", Ours: true}
	mbLeftoverInterrupted([]*mbPlan{p})
	if done.Leftover != nil {
		t.Fatal("the note of an earlier version is kept")
	}
	// The replica check would start a VM on copies that may be in use.
	done.State, done.Leftover = mbReady, &mbLeftover{Name: "app01", Ours: true}
	if why := rckEligibleWhy(rckVMInfo{Name: "app01", State: done.State, Seeded: true, Held: rckHeld(done)}); !strings.Contains(why, "is on the Hyper-V host") {
		t.Fatalf("a replica check beside a VM in the way: %q", why)
	}
}

// A VM this application did not make is never removed.
func TestLeftoverCleanUpNeverRemovesAnotherVM(t *testing.T) {
	fake := &mbFakeTarget{}
	info := mbLOOurs("app01")
	info.Notes = "Someone else's VM"
	target := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}, info: info}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
	runner.Sweep()
	if err := runner.BeginLeftoverCleanup(plan.ID, "vm-app01", false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		runner.mu.Lock()
		p, _ := runner.planLocked(plan.ID)
		lo := mbFindVM(p, "vm-app01").Leftover
		var step, failed string
		if lo != nil {
			step, failed = lo.Step, lo.Error
		}
		runner.mu.Unlock()
		if step == "" && failed != "" {
			if !strings.Contains(failed, "did not make") {
				t.Fatalf("error %q", failed)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the clean-up did not stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(target.deleted) != 0 || len(fake.cutovers) != 0 {
		t.Fatalf("deleted %v cutovers %v", target.deleted, fake.cutovers)
	}
}

// Check again clears a name-taken failure once the VM is gone.
func TestCheckLeftoverClearsANameTakenFailure(t *testing.T) {
	fake := &mbFakeTarget{}
	target := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
	runner.Sweep()
	runner.mu.Lock()
	p, _ := runner.planLocked(plan.ID)
	vm := mbFindVM(p, "vm-app01")
	vm.State, vm.Error = mbFailed, "a VM named app01 now exists on the Hyper-V host; nothing was shut down"
	vm.Leftover = &mbLeftover{Name: "app01", Why: "x"}
	runner.mu.Unlock()
	lo, err := runner.CheckLeftover(context.Background(), plan.ID, "vm-app01")
	if err != nil || lo != nil {
		t.Fatalf("%+v %v", lo, err)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if vm.State != mbReady || vm.Error != "" || vm.Leftover != nil {
		t.Fatalf("%+v", vm)
	}
}

func TestLeftoverParseReadsTheLastAnswer(t *testing.T) {
	info, err := mbLeftoverParse([]string{"noise", mbLOPrefix + `{"found":true,"count":1,"id":"x","state":"Off","disks":[{"path":"a.avhdx","onCopy":true}]}`, ""})
	if err != nil || !info.Found || info.ID != "x" || len(info.Disks) != 1 || !info.Disks[0].OnCopy {
		t.Fatalf("%+v %v", info, err)
	}
	if _, err := mbLeftoverParse([]string{"nothing"}); err == nil {
		t.Fatal("no answer was accepted")
	}
	s := mbLeftoverFindScript("APP'01", []string{`D:\c\disk1.vhdx`}, "[Console]::Out.WriteLine(%s)")
	for _, bad := range []string{"Remove-", "Stop-VM", "Set-VM", "Merge-"} {
		if strings.Contains(s, bad) {
			t.Fatalf("the find script changes things: %s", bad)
		}
	}
	if !strings.Contains(s, "'APP''01'") {
		t.Fatal("the name is not quoted")
	}
}

type mbMemFakeTarget struct {
	*mbLOFakeTarget
	need int64
}

func (f *mbMemFakeTarget) MemoryNeedMB(plan *mbPlan, vm *mbVM) (int64, error) { return f.need, nil }

// A host without the memory to start the new VM stops the cutover while the
// source still runs; with enough memory it cuts over.
func TestCutoverStopsWhenTheHostLacksMemory(t *testing.T) {
	fake := &mbFakeTarget{}
	lo := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}, info: mbLeftoverInfo{Host: "HV02", AvailableMB: 40 * 1024}}
	target := &mbMemFakeTarget{mbLOFakeTarget: lo, need: 64 * 1024}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2, StartVMs: true}, mbVMs("sql01"))
	runner.Sweep()
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-sql01"}, *now)
	runner.Sweep()
	runner.mu.Lock()
	p, _ := runner.planLocked(plan.ID)
	vm := *mbFindVM(p, "vm-sql01")
	runner.mu.Unlock()
	if len(fake.cutovers) != 0 || vm.State != mbFailed || !strings.Contains(vm.Error, "HV02 has 40.0 GB of memory available and sql01 is given 64.0 GB") || !strings.Contains(vm.Error, "nothing was changed") || !vm.CutoverAt.IsZero() {
		t.Fatalf("cutovers %v vm %+v", fake.cutovers, vm)
	}
	if got := mbMemoryShort(&mbPlan{}, &mbVM{Name: "x"}, 64, mbLeftoverInfo{AvailableMB: 1}); got != "" {
		t.Fatal("a VM not started at cutover was refused")
	}
	lo.info.AvailableMB = 128 * 1024
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-sql01"}, *now)
	runner.Sweep()
	if len(fake.cutovers) != 1 {
		t.Fatalf("not cut over with enough memory: %v", fake.cutovers)
	}
}

// While a VM of the new VM's name may run on the copies, no sync writes to
// them (a writable reopen gives each VHDX a new data write GUID, and Hyper-V
// then refuses the new VM's checkpoint chain); Check again lets syncs carry
// on once the host is clear.
func TestNoSyncWhileANewVMMayRunOnTheCopies(t *testing.T) {
	for _, unchecked := range []bool{false, true} {
		fake := &mbFakeTarget{}
		// The check before the cutover finds nothing; the one after the
		// failed creation finds the VM it made, or cannot read the host.
		target := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake},
			info: mbLeftoverInfo{Host: "HV02"}, laterFrom: 2, later: mbLOOurs("app01"), failLater: unchecked}
		runner, now := mbTestRunner(t, fake)
		runner.target = target
		plan, _ := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
		runner.Sweep()
		fake.mu.Lock()
		fake.createErr = errors.New("Not enough memory in the system to start the virtual machine")
		fake.mu.Unlock()
		_ = runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now)
		runner.Sweep()
		runner.mu.Lock()
		p, _ := runner.planLocked(plan.ID)
		vm := *mbFindVM(p, "vm-app01")
		runner.mu.Unlock()
		if vm.State != mbFailed || vm.Leftover == nil {
			t.Fatalf("unchecked=%v: %+v leftover %+v", unchecked, vm, vm.Leftover)
		}
		if unchecked && (vm.Leftover.CanClean || !strings.Contains(vm.Leftover.Why, "could not be checked")) {
			t.Fatalf("unchecked leftover %+v", vm.Leftover)
		}
		fake.mu.Lock()
		rounds := len(fake.rounds)
		fake.mu.Unlock()
		// Failed rounds are normally retried; not while the VM may run.
		*now = now.Add(2 * time.Hour)
		runner.Sweep()
		answer, err := runner.SyncRequest(plan.ID, []string{"vm-app01"})
		if err != nil || answer.Queued != 0 || len(answer.Skipped) != 1 || !strings.Contains(answer.Skipped[0], "may run on the copies") {
			t.Fatalf("sync now %+v %v", answer, err)
		}
		// Nor is the copy checked or tested, and the row offers none of it
		// (rule 663): the new VM may have changed it.
		if _, err := runner.BeginVerify(plan.ID, "vm-app01"); err == nil || !strings.Contains(err.Error(), "copy is not verified while a VM named") {
			t.Fatalf("verified the copies of a new VM that may run: %v", err)
		}
		runner.mu.Lock()
		held := p.Settings
		view := *mbFindVM(p, "vm-app01")
		runner.mu.Unlock()
		if row := asPlanRow(mbPlanView{ID: plan.ID, Settings: held}, mbVMView{mbVM: view}, *now); asHas(row, asActSync) || asHas(row, asActTest) {
			t.Fatalf("offered while the new VM may run: %v", row.Actions)
		}
		runner.Sweep()
		fake.mu.Lock()
		if len(fake.rounds) != rounds {
			t.Fatalf("unchecked=%v: a sync ran while the new VM may run: %v", unchecked, fake.rounds)
		}
		fake.mu.Unlock()
		// The VM is gone: Check again clears it and syncs carry on.
		target.lmu.Lock()
		target.later, target.failLater = mbLeftoverInfo{Host: "HV02"}, false
		target.lmu.Unlock()
		if lo, err := runner.CheckLeftover(context.Background(), plan.ID, "vm-app01"); err != nil || lo != nil {
			t.Fatalf("check again %+v %v", lo, err)
		}
		runner.mu.Lock()
		if v := mbFindVM(p, "vm-app01"); v.Leftover != nil {
			t.Fatalf("still blocked %+v %+v", v, v.Leftover)
		}
		runner.mu.Unlock()
		// The cutover left the old VM off, which holds copies (rule 569);
		// it runs again.
		runner.SetDown(plan.ID, "vm-app01", vmOldVMRead{PowerState: "poweredOn"}, "")
		runner.Sweep()
		fake.mu.Lock()
		if len(fake.rounds) == rounds {
			t.Fatalf("unchecked=%v: no sync after the host was clear", unchecked)
		}
		fake.mu.Unlock()
	}
}

// Lab fault 276: the new VM had been used for a while, and Clean up and cut
// over again removed it without a word about what was written in it.
func TestCleanUpOfAVMThatRanNeedsAWord(t *testing.T) {
	r, target, plan, _ := downRunner(t)
	r.SetDown(plan.ID, "vm-APP", vmOldVMRead{PowerState: "poweredOff"}, "")
	look := func(state string) mbVM {
		t.Helper()
		info := mbLOOurs("APP")
		info.State = state
		target.lmu.Lock()
		target.info = info
		target.lmu.Unlock()
		if _, err := r.CheckLeftover(context.Background(), plan.ID, "vm-APP"); err != nil {
			t.Fatal(err)
		}
		return downVM(t, r, plan.ID)
	}
	if vm := look("Off"); vm.Leftover.Ran || vm.Down.New != mbNewOff {
		t.Fatalf("never seen on: %+v %+v", vm.Leftover, vm.Down)
	}
	// Whoever reads the host, the red box knows it too (fault 277).
	if vm := look("Running"); !vm.Leftover.Ran || vm.Down.New != mbNewRuns {
		t.Fatalf("on: %+v %+v", vm.Leftover, vm.Down)
	}
	if err := r.ResetCBT(plan.ID, []string{"vm-APP"}); err == nil || downVM(t, r, plan.ID).ResetCBT {
		t.Fatalf("change tracking was reset under a VM that runs on the copies: %v", err)
	}
	if vm := look("Off"); !vm.Leftover.Ran || !vm.Leftover.CanClean {
		t.Fatalf("off again: %+v", vm.Leftover)
	}
	if err := r.BeginLeftoverCleanup(plan.ID, "vm-APP", false); err == nil || !strings.Contains(err.Error(), "would be lost") {
		t.Fatalf("removed without a word: %v", err)
	}
	if err := r.BeginLeftoverCleanup(plan.ID, "vm-APP", true); err != nil {
		t.Fatal(err)
	}
	mbWaitIdle(r)
	for i := 0; i < 200 && mbLeftoverBusy(ptrVM(downVM(t, r, plan.ID))); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	target.lmu.Lock()
	gone := !target.info.Found
	target.lmu.Unlock()
	if !gone {
		t.Fatal("a confirmed clean-up did not remove the VM")
	}
}

func ptrVM(vm mbVM) *mbVM { return &vm }

// Lab fault 275: "was not created" stood there while the VM ran.
func TestCreateFailureFollowsWhatTheHostShows(t *testing.T) {
	ours, unread := &mbLeftover{Ours: true}, &mbLeftover{Unread: true}
	text := mbCreateFailedText("the network name is no longer available", nil, false)
	if strings.Contains(text, "was not created") || strings.Contains(text, "Start the source VM") || !strings.Contains(text, "not known whether") {
		t.Fatal(text)
	}
	if got := mbCreateFailedNow(text, ours, true); !strings.Contains(got, "was made but not finished: the network name") {
		t.Fatal(got)
	}
	none := mbCreateFailedNow(text, nil, true)
	if !strings.Contains(none, "was not created: the network name is no longer available. Start the source VM again") {
		t.Fatal(none)
	}
	if got := mbCreateFailedNow(none, unread, true); got != text {
		t.Fatal(got)
	}
	if got := mbCreateFailedNow("other", nil, true); got != "other" {
		t.Fatal(got)
	}
}
