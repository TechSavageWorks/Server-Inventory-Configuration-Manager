package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type mbDownFakeTarget struct {
	*mbLOFakeTarget
	started []string
	err     error
}

func (f *mbDownFakeTarget) StartOld(ctx context.Context, plan *mbPlan, vm *mbVM, log func(string)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.started = append(f.started, vm.Name)
	}
	return f.err
}

// downRunner is a plan whose cutover ran when the application stopped, read
// again by the next start.
func downRunner(t *testing.T) (*mbRunner, *mbDownFakeTarget, *mbPlan, *time.Time) {
	t.Helper()
	target := &mbDownFakeTarget{mbLOFakeTarget: &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: &mbFakeTarget{}}}}
	first, now := mbTestRunner(t, target.mbFakeTarget)
	plan, err := first.Create("Wave 1", "hv01", mbSettings{SyncMinutes: 5}, mbVMs("APP"))
	if err != nil {
		t.Fatal(err)
	}
	first.mu.Lock()
	live, _ := first.planLocked(plan.ID)
	vm := live.VMs[0]
	vm.State, vm.Seeded, vm.LastAttempt, vm.LastSync = mbCutting, true, *now, *now
	vm.Placement = &mbPlacement{Why: "No Hyper-V host has room for APP now."} // left by an earlier cutover
	err = first.saveLocked()
	first.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	runner := newMBRunner(first.path, target)
	runner.now = func() time.Time { return *now }
	if err := runner.Load(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mbWaitIdle(runner) })
	return runner, target, plan, now
}

func downVM(t *testing.T, r *mbRunner, id string) mbVM {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		t.Fatal(err)
	}
	return *plan.VMs[0]
}

// Lab 2026-12-28: the application stopped right after a cutover shut the old
// VM down, and nothing said that the server was off on both hosts.
func TestStoppedCutoverSaysTheServerIsOff(t *testing.T) {
	r, target, plan, now := downRunner(t)
	vm := downVM(t, r, plan.ID)
	if vm.State != mbFailed || vm.Down == nil || !vm.Down.Interrupted || vm.Down.State != mbDownUnknown || !strings.Contains(mbDownText(&vm), "may be off") {
		t.Fatalf("after the start %+v %+v", vm, vm.Down)
	}
	if vm.Placement != nil {
		t.Fatalf("an older refusal must not hide that the server is off: %+v", vm.Placement)
	}
	if due := r.DownsDue(); len(due) != 1 || due[0].VMID != "vm-APP" || due[0].Server != "hv01" {
		t.Fatalf("due %+v", due)
	}
	r.SetDown(plan.ID, "vm-APP", vmOldVMRead{}, "It could not be read.")
	if vm = downVM(t, r, plan.ID); vm.Down.State != mbDownUnknown || !strings.Contains(mbDownText(&vm), "It could not be read.") {
		t.Fatalf("an unread VM is not said to be off: %+v", vm.Down)
	}
	if len(r.DownsDue()) != 0 {
		t.Fatal("read again at once")
	}
	if err := r.CheckDown(plan.ID, "vm-APP"); err != nil || len(r.DownsDue()) != 1 {
		t.Fatal("Check now does not read it again", err)
	}
	r.SetDown(plan.ID, "vm-APP", vmOldVMRead{PowerState: "poweredOff"}, "")
	vm = downVM(t, r, plan.ID)
	text := mbDownText(&vm)
	if vm.Down.State != mbDownOff || !strings.Contains(text, "APP is off") || !strings.Contains(text, "Neither happens by itself") {
		t.Fatalf("off: %s", text)
	}

	// Nothing starts by itself, a chosen cutover does.
	*now = now.Add(24 * time.Hour)
	r.Sweep()
	mbWaitIdle(r)
	if len(target.rounds)+len(target.cutovers)+len(target.started) != 0 {
		t.Fatalf("started by itself: %v %v %v", target.rounds, target.cutovers, target.started)
	}
	if err := r.ScheduleCutover(plan.ID, []string{"vm-APP"}, *now); err != nil {
		t.Fatal(err)
	}
	r.Sweep()
	mbWaitIdle(r)
	if vm = downVM(t, r, plan.ID); vm.State != mbDone || vm.Down != nil {
		t.Fatalf("finished: %s %+v %s", vm.State, vm.Down, vm.Error)
	}
}

func TestStoppedCutoverWithTheOldVMRunning(t *testing.T) {
	r, _, plan, _ := downRunner(t)
	r.SetDown(plan.ID, "vm-APP", vmOldVMRead{PowerState: "poweredOn"}, "")
	if vm := downVM(t, r, plan.ID); vm.Down != nil || !strings.Contains(vm.Error, "The old VM is running, so nothing was lost") {
		t.Fatalf("%+v %q", vm.Down, vm.Error)
	}
}

func TestStartOldVMAfterAStoppedCutover(t *testing.T) {
	r, target, plan, _ := downRunner(t)
	r.SetDown(plan.ID, "vm-APP", vmOldVMRead{PowerState: "poweredOff"}, "")
	start := func() mbVM {
		t.Helper()
		if err := r.BeginStartOld(plan.ID, "vm-APP"); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if vm := downVM(t, r, plan.ID); vm.Down == nil || vm.Down.Step == "" {
				return vm
			}
		}
		t.Fatal("the start did not end")
		return mbVM{}
	}
	target.info = mbLeftoverInfo{Found: true, Name: "APP", Host: "HV02", State: "Running"}
	if vm := start(); vm.Down == nil || !strings.Contains(vm.Down.Error, "is not off") || len(target.started) != 0 {
		t.Fatalf("started beside a running new VM: %+v %v", vm.Down, target.started)
	}
	target.info = mbLeftoverInfo{}
	target.err = errors.New("the host refused")
	if vm := start(); vm.Down == nil || !strings.Contains(mbDownText(&vm), "the host refused") {
		t.Fatalf("%+v", vm.Down)
	}
	target.err = nil
	if vm := start(); vm.Down != nil || vm.State != mbReady || vm.Error != "" || len(target.started) != 1 {
		t.Fatalf("%+v %s %q %v", vm.Down, vm.State, vm.Error, target.started)
	}
	if err := r.BeginStartOld(plan.ID, "vm-APP"); err == nil {
		t.Fatal("offered again")
	}
}

// A cutover that fails after the shutdown says it as well, and Jobs too.
func TestFailedCutoverAfterShutdownIsDown(t *testing.T) {
	target := &mbFakeTarget{createErr: errors.New("not enough memory")}
	r, now := mbTestRunner(t, target)
	plan, err := r.Create("Wave 1", "vc", mbSettings{SyncMinutes: 5}, mbVMs("APP"))
	if err != nil {
		t.Fatal(err)
	}
	r.Sweep()
	mbWaitIdle(r)
	if err := r.ScheduleCutover(plan.ID, []string{"vm-APP"}, *now); err != nil {
		t.Fatal(err)
	}
	r.Sweep()
	mbWaitIdle(r)
	vm := downVM(t, r, plan.ID)
	if vm.State != mbFailed || vm.Down == nil || vm.Down.State != mbDownOff || !strings.Contains(mbDownText(&vm), "Nobody can use this server") {
		t.Fatalf("%s %+v", vm.State, vm.Down)
	}
}
