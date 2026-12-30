package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

type mbAdoptFakeTarget struct {
	*mbLOFakeTarget
	amu     sync.Mutex
	adopted []string
}

func (f *mbAdoptFakeTarget) AfterAdopt(ctx context.Context, plan *mbPlan, vm *mbVM, id, node string, running bool, log func(string)) []string {
	f.amu.Lock()
	defer f.amu.Unlock()
	f.adopted = append(f.adopted, id+"|"+node)
	return nil
}

// DESK1000VM1 (2026-12-01): the cutover made the whole VM, then Start-VM
// failed for lack of memory. The row says so (never "an earlier cutover"),
// and once the VM runs, Use this VM records it as the cutover's result
// without making it again.
func TestAVMTheCutoverMadeButCouldNotStartIsUsedOnceItRuns(t *testing.T) {
	fake := &mbFakeTarget{}
	made := mbLOOurs("desk01")
	lo := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}, info: mbLeftoverInfo{Host: "HV01"}, laterFrom: 2, later: made}
	target := &mbAdoptFakeTarget{mbLOFakeTarget: lo}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2, StartVMs: true}, mbVMs("desk01"))
	runner.Sweep()
	fake.mu.Lock()
	fake.createErr = errors.New("exit status 1: CLUSTER-ROLE-ADDED\nCHECKPOINT-KEPT 85143301\nHyper-V\\Start-VM : 'desk01' failed to start.\nNot enough memory in the system to start the virtual machine desk01 with ram size 16384 megabytes.")
	fake.mu.Unlock()
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-desk01"}, *now)
	runner.Sweep()
	runner.mu.Lock()
	p, _ := runner.planLocked(plan.ID)
	vm := *mbFindVM(p, "vm-desk01")
	left := *vm.Leftover
	runner.mu.Unlock()
	if vm.State != mbFailed || !left.FromCutover || !left.Ours || left.ID != made.ID {
		t.Fatalf("vm %+v leftover %+v", vm, left)
	}
	if strings.Contains(left.Why, "earlier cutover") || strings.Contains(left.Why, "nothing was changed") || !strings.Contains(left.Why, "did not have enough free memory") || !strings.Contains(left.CreateError, "Not enough memory") {
		t.Fatalf("why %q create %q", left.Why, left.CreateError)
	}
	// Someone else's VM of the name is never adopted.
	lo.lmu.Lock()
	other := made
	other.ID = "bbbbbbbb-0000-0000-0000-000000000000"
	lo.later = other
	lo.lmu.Unlock()
	if err := runner.AdoptLeftover(context.Background(), plan.ID, "vm-desk01"); err == nil || !strings.Contains(err.Error(), "ID differs") {
		t.Fatalf("other VM adopted: %v", err)
	}
	// Moved to another node and started there: matched by the cluster.
	lo.lmu.Lock()
	lo.later = mbLeftoverInfo{Host: "HV01", Elsewhere: "HV02", ElsewhereID: strings.ToUpper(made.ID)}
	lo.lmu.Unlock()
	if err := runner.AdoptLeftover(context.Background(), plan.ID, "vm-desk01"); err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	vm = *mbFindVM(p, "vm-desk01")
	runner.mu.Unlock()
	if vm.State != mbDone || vm.HyperVID != made.ID || vm.Leftover != nil || vm.Error != "" || vm.CutOver.IsZero() {
		t.Fatalf("not adopted %+v", vm)
	}
	fake.mu.Lock()
	created := len(fake.created)
	fake.mu.Unlock()
	if created != 0 {
		t.Fatalf("a VM was made again: %v", fake.created)
	}
	for i := 0; i < 100; i++ {
		target.amu.Lock()
		n := len(target.adopted)
		target.amu.Unlock()
		if n > 0 {
			break
		}
		runner.mu.Lock()
		runner.mu.Unlock()
	}
	if err := runner.AdoptLeftover(context.Background(), plan.ID, "vm-desk01"); err == nil {
		t.Fatal("adopted twice")
	}
}

func TestMemoryCheckCountsHyperVsShare(t *testing.T) {
	plan := &mbPlan{Settings: mbSettings{StartVMs: true}}
	if got := mbMemoryShort(plan, &mbVM{Name: "desk"}, 16384, mbLeftoverInfo{Host: "HV01", AvailableMB: 16900}); !strings.Contains(got, "about 18.0 GB free") {
		t.Fatalf("16.5 GB free let a 16 GB VM through: %q", got)
	}
	if got := mbMemoryShort(plan, &mbVM{Name: "desk"}, 16384, mbLeftoverInfo{Host: "HV01", AvailableMB: 20000}); got != "" {
		t.Fatalf("refused with room: %q", got)
	}
}

// A row saved by 3.4.13 says "an earlier cutover left" with no FromCutover;
// its last cutover failed, so Use this VM is still offered, and never for a
// VM no cutover of this plan made or one found before any cutover failed.
func TestAVMSavedByAnOlderVersionCanStillBeUsed(t *testing.T) {
	failed := &mbVM{Name: "desk01", State: mbFailed}
	failed.CutoverFailed = failed.CutoverFailed.AddDate(2026, 0, 0)
	lo := &mbLeftover{ID: "aaaa", Ours: true, State: "Running"}
	mbMarkAdoptableAll([]*mbPlan{{VMs: []*mbVM{failed}}})
	mbMarkAdoptable(failed, lo)
	if !lo.Adoptable || mbAdoptable(&mbVM{Name: "desk01", State: mbFailed, CutoverFailed: failed.CutoverFailed, Leftover: lo}) != "" {
		t.Fatalf("not offered: %+v", lo)
	}
	for _, c := range []struct {
		vm *mbVM
		lo *mbLeftover
	}{
		{&mbVM{Name: "desk01"}, &mbLeftover{ID: "aaaa", Ours: true}},
		{failed, &mbLeftover{ID: "aaaa"}},
		{failed, &mbLeftover{Ours: true}},
	} {
		mbMarkAdoptable(c.vm, c.lo)
		c.vm.Leftover = c.lo
		if c.lo.Adoptable || mbAdoptable(c.vm) == "" {
			t.Fatalf("offered for %+v", c.lo)
		}
	}
}

type mbAdoptStartFake struct {
	*mbAdoptFakeTarget
	startErr error
	started  int
}

func (f *mbAdoptStartFake) StartMade(ctx context.Context, plan *mbPlan, vm *mbVM, id string) error {
	f.started++
	return f.startErr
}

// Lab fault 303: the VM the cutover made was still off, and using it showed
// the server as moved in green with both VMs off. It is started first, and a
// start that fails leaves the row as it is.
func TestAVMThatIsOffIsStartedBeforeItCountsAsMoved(t *testing.T) {
	fake := &mbFakeTarget{}
	made := mbLOOurs("desk01")
	made.State = "Off"
	lo := &mbLOFakeTarget{mbRBFakeTarget: &mbRBFakeTarget{mbFakeTarget: fake}, info: mbLeftoverInfo{Host: "HV01"}, laterFrom: 2, later: made}
	target := &mbAdoptStartFake{mbAdoptFakeTarget: &mbAdoptFakeTarget{mbLOFakeTarget: lo}, startErr: errors.New("exit status 1: Not enough memory in the system to start the virtual machine desk01")}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2, StartVMs: true}, mbVMs("desk01"))
	runner.Sweep()
	fake.mu.Lock()
	fake.createErr = errors.New("exit status 1: Not enough memory in the system to start the virtual machine desk01")
	fake.mu.Unlock()
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-desk01"}, *now)
	runner.Sweep()
	state := func() mbVM {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		p, _ := runner.planLocked(plan.ID)
		return *mbFindVM(p, "vm-desk01")
	}
	err := runner.AdoptLeftover(context.Background(), plan.ID, "vm-desk01")
	var msg *userMsg
	if !errors.As(err, &msg) || !strings.Contains(msg.Say, "too little free memory") || target.started != 1 {
		t.Fatalf("a VM that did not start: %v (%d starts)", err, target.started)
	}
	if vm := state(); vm.State != mbFailed || vm.Leftover == nil || !vm.CutOver.IsZero() {
		t.Fatalf("counted as moved while it is off: %+v", vm)
	}
	target.startErr = nil
	if err = runner.AdoptLeftover(context.Background(), plan.ID, "vm-desk01"); err != nil {
		t.Fatal(err)
	}
	vm := state()
	if vm.State != mbDone || target.started != 2 || strings.Contains(strings.Join(vm.Notes, " "), "not running yet") {
		t.Fatalf("not used once it runs: %+v", vm)
	}
}

// Lab fault 302: memory that Windows gives back within a minute must not end
// a cutover whose old server is already off.
func TestTheStartOfANewVMIsTriedAgainForReasonsThatPass(t *testing.T) {
	plan := &vmHyperVPlan{}
	script := plan.startScript("Write-Output (%s)")
	for _, part := range []string{"AddSeconds(120)", "Hyper-V\\Start-VM -VM $vm -ErrorAction Stop; break", "0x8007000E", "-ge $startUntil) { throw }", "Write-Output ('" + vmStartWaited} {
		if !strings.Contains(script, part) {
			t.Errorf("%q is missing:\n%s", part, script)
		}
	}
	plan.noteReport(vmStartWaited + "3")
	if !strings.Contains(strings.Join(plan.CreationNotes("id", ""), " "), "tried again and worked") {
		t.Error("the note does not say that the start took more tries")
	}
}
