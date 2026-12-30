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
	vm := *plan.VMs[0]
	if vm.Down != nil {
		down := *vm.Down
		vm.Down = &down
	}
	return vm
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
	// The new VM is still there, off: it is no longer offered as the new VM
	// (lab fault 317).
	r.mu.Lock()
	p, _ := r.planLocked(plan.ID)
	copyOf := *mbFindVM(p, "vm-APP")
	r.mu.Unlock()
	copyOf.Leftover = &mbLeftover{Name: "APP", ID: "new-1", Host: "HV02", State: "off", Ours: true, CanClean: true, FromCutover: true, Adoptable: true, CreateError: "no memory"}
	copyOf.CutoverFailed = time.Time{}
	mbLeftoverGivenUp(&copyOf)
	if lo := copyOf.Leftover; lo.Adoptable || !lo.CanClean || lo.CreateError != "" || !strings.Contains(lo.Why, "old VM is in use again") {
		t.Fatalf("still offered as the new VM: %+v", lo)
	}
	if vm := start(); vm.Down != nil || vm.State != mbReady || vm.Error != "" || len(target.started) != 1 {
		t.Fatalf("%+v %s %q %v", vm.Down, vm.State, vm.Error, target.started)
	}
	if err := r.BeginStartOld(plan.ID, "vm-APP"); err == nil {
		t.Fatal("offered again")
	}
	// It is watched for an hour (rule 667). One reading as off is a restart.
	r.mu.Lock()
	clock := r.now()
	r.now = func() time.Time { return clock }
	r.mu.Unlock()
	read := func(power string) mbVM {
		t.Helper()
		r.mu.Lock()
		clock = clock.Add(time.Minute)
		r.mu.Unlock()
		if len(r.DownsDue()) != 1 {
			t.Fatal("the started old VM is not read")
		}
		r.NoteDownRead(context.Background(), plan.ID, "vm-APP", vmOldVMRead{PowerState: power}, "", nil)
		return downVM(t, r, plan.ID)
	}
	for _, power := range []string{"poweredOn", "poweredOff", "poweredOn", "poweredOff"} {
		if vm := read(power); vm.Down != nil {
			t.Fatalf("called off after one reading: %+v", vm.Down)
		}
	}
	vm := read("poweredOff")
	if vm.Down == nil || !vm.Down.Restarted || !strings.Contains(mbDownText(&vm), "was started again on") || !strings.Contains(mbDownText(&vm), "it is off now") {
		t.Fatalf("not said to be off: %+v", vm.Down)
	}
	if vm := read("poweredOn"); vm.Down != nil {
		t.Fatalf("it runs again: %+v", vm.Down)
	}
	if len(r.DownsDue()) != 0 {
		t.Fatal("read for ever")
	}
}

// A cutover that fails after the shutdown says it as well, and Jobs too.
func TestFailedCutoverAfterShutdownIsDown(t *testing.T) {
	fake := &mbFakeTarget{createErr: errors.New("not enough memory")}
	r, now := mbTestRunner(t, fake)
	// The new host is read after the failure: no VM is there.
	r.target = &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}, info: mbLeftoverInfo{Host: "HV02"}}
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

// Lab fault 270: the network broke while the new VM was made. It ran, but
// the row said that the server was off and nobody could use it.
func TestStoppedCutoverLooksForTheNewVM(t *testing.T) {
	r, target, plan, _ := downRunner(t)
	r.SetDown(plan.ID, "vm-APP", vmOldVMRead{PowerState: "poweredOff"}, "")
	look := func(info mbLeftoverInfo, err error) mbVM {
		t.Helper()
		failed := map[string]error{}
		if err != nil {
			vm := downVM(t, r, plan.ID)
			failed[plan.ID+"|"+vm.Node+"|"+vm.StartedOn] = err
		}
		target.lmu.Lock()
		target.info = info
		target.lmu.Unlock()
		r.ReadDownNew(context.Background(), plan.ID, "vm-APP", failed)
		return downVM(t, r, plan.ID)
	}
	vm := look(mbLeftoverInfo{}, errors.New("the connection timed out"))
	if text := mbDownText(&vm); vm.Down.New != mbNewUnknown || strings.Contains(text, "Nobody can use") || !strings.Contains(text, "may be running") || !strings.Contains(text, "The old VM is off.") || !strings.Contains(text, "the connection timed out") {
		t.Fatalf("unread: %q %s", vm.Down.New, text)
	}
	made := mbLeftoverInfo{Found: true, Count: 1, ID: "new-1", Name: "APP", Host: "HV02", State: "Running", Notes: "Moved from hv01 by Server Inventory and Migration Manager", Disks: []mbLeftoverDisk{{Path: `C:\c.vhdx`, OnCopy: true}}}
	vm = look(made, nil)
	if text := mbDownText(&vm); vm.Down.New != mbNewRuns || vm.Down.NewProblem != "" || strings.Contains(text, "APP is off") || !strings.Contains(text, "the new VM runs on HV02") {
		t.Fatalf("runs: %q %s", vm.Down.New, text)
	}
	if lo := vm.Leftover; lo == nil || !lo.Adoptable || lo.CanClean || strings.Contains(lo.Why, "nothing was changed") || !strings.Contains(lo.Why, "it is running") {
		t.Fatalf("the running VM: %+v", vm.Leftover)
	}
	made.State = "Off"
	vm = look(made, nil)
	if text := mbDownText(&vm); vm.Down.New != mbNewOff || !strings.Contains(text, "APP is off") || !vm.Leftover.Adoptable || !vm.Leftover.CanClean {
		t.Fatalf("off: %q %s %+v", vm.Down.New, text, vm.Leftover)
	}
	if vm = look(mbLeftoverInfo{Host: "HV02"}, nil); vm.Down.New != mbNewNone || vm.Leftover != nil || !strings.Contains(mbDownText(&vm), "Nobody can use this server") {
		t.Fatalf("gone: %+v %+v", vm.Down, vm.Leftover)
	}
}

// Lab fault 306: after a restart the row said that nobody could use the server
// and offered Start the old VM, while the new VM ran and was not read yet.
func TestStoppedCutoverReadsTheNewHostFirst(t *testing.T) {
	r, target, plan, now := downRunner(t)
	vm := downVM(t, r, plan.ID)
	if !mbDownNewMayRun(&vm) || mbSyncSkipReason(&vm) == "" {
		t.Fatalf("a copy could start before the hosts were read: %+v", vm.Down)
	}
	*now = now.Add(24 * time.Hour)
	r.Sweep()
	mbWaitIdle(r)
	if len(target.rounds) != 0 {
		t.Fatalf("copied into disks that the new VM may use: %v", target.rounds)
	}
	var lines []string
	r.log = func(text string) { lines = append(lines, text) }
	target.info = mbLeftoverInfo{Found: true, Count: 1, ID: "new-1", Name: "APP", Host: "HV02", State: "Running", Notes: "Moved from hv01 by Server Inventory and Migration Manager", Disks: []mbLeftoverDisk{{Path: `C:\c.vhdx`, OnCopy: true}}}
	off := vmOldVMRead{PowerState: "poweredOff"}
	r.NoteDownRead(context.Background(), plan.ID, "vm-APP", off, "", map[string]error{})
	vm = downVM(t, r, plan.ID)
	if vm.Down.State != mbDownOff || vm.Down.New != mbNewRuns || len(lines) != 1 || !strings.Contains(lines[0], "the new VM runs on HV02. The old VM is off.") {
		t.Fatalf("%+v %q", vm.Down, lines)
	}
	// The host goes away: nobody says that the VM is running (fault 308).
	r.NoteDownRead(context.Background(), plan.ID, "vm-APP", off, "", map[string]error{plan.ID + "|" + vm.Node + "|" + vm.StartedOn: errors.New("no answer")})
	if vm = downVM(t, r, plan.ID); vm.Down.New != mbNewUnknown || !strings.Contains(vm.Leftover.Why, "It was running when HV02 was last read.") || !mbDownNewMayRun(&vm) {
		t.Fatalf("%+v %+v", vm.Down, vm.Leftover)
	}
	target.info = mbLeftoverInfo{Host: "HV02"}
	r.NoteDownRead(context.Background(), plan.ID, "vm-APP", off, "", map[string]error{})
	if vm = downVM(t, r, plan.ID); vm.Down.New != mbNewNone || mbDownNewMayRun(&vm) || mbSyncSkipReason(&vm) != "" {
		t.Fatalf("%+v %q", vm.Down, mbSyncSkipReason(&vm))
	}
}
