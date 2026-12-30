package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// mbSpaceFake has a disk for the copies whose free space the test sets.
type mbSpaceFake struct {
	*mbFakeTarget
	free      uint64
	afterSync func()
	points    []vmVMPoint
	pointsErr error
	asked     []string
	holdSync  error
	marked    bool
	reads     int
	more      []mbSpace
	moreLater []mbSpace
}

func (f *mbSpaceFake) CopySpace(ctx context.Context, plan *mbPlan, vm *mbVM) ([]mbSpace, error) {
	more := f.more
	if len(f.cutovers) > 0 || f.reads > 0 {
		more = append(more, f.moreLater...)
	}
	f.reads++
	return append([]mbSpace{{Where: `D:\Copies on HV-HOST02`, Free: f.free, Total: 100 << 30, Copies: true, MemoryMB: 2048}}, more...), nil
}

func (f *mbSpaceFake) Round(ctx context.Context, plan *mbPlan, vm *mbVM, cutover bool, throttle *vmThrottle, progress func(string, vmCopyProgress), log func(string)) (*vmMoveResult, error) {
	if !cutover && f.holdSync != nil {
		f.marked = vmBeforeCutover(ctx)
		return nil, f.holdSync
	}
	result, err := f.mbFakeTarget.Round(ctx, plan, vm, cutover, throttle, progress, log)
	if !cutover && f.afterSync != nil {
		f.afterSync()
	}
	return result, err
}

func (f *mbSpaceFake) Points(ctx context.Context, plan *mbPlan, vm *mbVM) ([]vmVMPoint, error) {
	f.asked = append([]string(nil), vm.Disks...)
	return f.points, f.pointsErr
}
func (f *mbSpaceFake) Revert(ctx context.Context, plan *mbPlan, vm *mbVM, at time.Time, log func(string)) error {
	return nil
}
func (f *mbSpaceFake) DropPoints(ctx context.Context, plan *mbPlan, vm *mbVM) error { return nil }

func mbSpaceRunner(t *testing.T) (*mbRunner, *mbSpaceFake, *time.Time, string) {
	t.Helper()
	fake := &mbFakeTarget{fail: map[string]error{}}
	runner, now := mbTestRunner(t, fake)
	target := &mbSpaceFake{mbFakeTarget: fake, free: 90 << 30, points: []vmVMPoint{{At: *now, Latest: true}}}
	runner.target = target
	plan, err := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
	if err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	return runner, target, now, plan.ID
}

func mbSpaceCutover(t *testing.T, runner *mbRunner, plan string, now time.Time) mbVM {
	t.Helper()
	if err := runner.ScheduleCutover(plan, []string{"vm-app01"}, now); err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	return mbSnapshotVM(runner, plan, "vm-app01")
}

func TestCutoverWithRoomGoesStraightOn(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	vm := mbSpaceCutover(t, runner, plan, *now)
	if vm.State != mbDone || len(target.rounds) != 1 || len(target.cutovers) != 1 {
		t.Fatalf("rounds %v cutovers %v vm %+v", target.rounds, target.cutovers, vm)
	}
}

// A full disk stops the cutover while the old server still runs.
func TestCutoverWithoutSpaceLeavesTheOldServerRunning(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	target.free = 0
	vm := mbSpaceCutover(t, runner, plan, *now)
	if len(target.cutovers) != 0 || len(target.rounds) != 1 || vm.State != mbFailed || vm.Down != nil || vm.NeedsYou != nil {
		t.Fatalf("rounds %v cutovers %v vm %+v", target.rounds, target.cutovers, vm)
	}
	for _, want := range []string{"nothing is free", "4.0 GB", "D:\\Copies on HV-HOST02", "nothing was changed"} {
		if !strings.Contains(vm.Error, want) {
			t.Fatalf("no %q in %q", want, vm.Error)
		}
	}
	if !mbCutoverNotStarted(vm.Error) || vm.CBTUntrusted != "" || vm.UsableAt.IsZero() {
		t.Fatalf("a cutover that never started says %q, %+v", vm.Error, vm)
	}
}

// With little room one more sync runs first, and its result is kept.
func TestCutoverSyncsFirstWhenSpaceIsTight(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	target.free = 10 << 30
	vm := mbSpaceCutover(t, runner, plan, *now)
	if vm.State != mbDone || len(target.rounds) != 2 || len(target.cutovers) != 1 {
		t.Fatalf("rounds %v cutovers %v vm %+v", target.rounds, target.cutovers, vm)
	}

	runner, target, now, plan = mbSpaceRunner(t)
	target.free, target.afterSync = 10<<30, func() { target.free = 1 << 30 }
	vm = mbSpaceCutover(t, runner, plan, *now)
	if len(target.rounds) != 2 || len(target.cutovers) != 0 || vm.State != mbFailed || !strings.Contains(vm.Error, "1.0 GB is free") || vm.CBTUntrusted != "" || vm.Rounds != 2 {
		t.Fatalf("rounds %v cutovers %v vm %+v", target.rounds, target.cutovers, vm)
	}

	// The sync itself finds the disk full.
	runner, target, now, plan = mbSpaceRunner(t)
	target.free = 5 << 30
	target.fail["app01"] = errors.New(`writing \\HV-HOST02\D$\Copies\app01.vhdx: There is not enough space on the disk.`)
	vm = mbSpaceCutover(t, runner, plan, *now)
	if len(target.cutovers) != 0 || vm.Down != nil || !mbCutoverNotStarted(vm.Error) || strings.Index(vm.Error, "not enough free space in D:\\Copies") > 120 {
		t.Fatalf("cutovers %v vm %+v", target.cutovers, vm)
	}
}

// Earlier points may give their space back, so the sync decides; a cutover
// to a point the sync removed is refused before the shutdown.
func TestCutoverWithEarlierPointsLetsTheSyncDecide(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	older := now.Add(-time.Hour)
	target.points = []vmVMPoint{{At: *now, Latest: true}, {At: older}}
	*now = now.Add(31 * time.Minute)
	runner.Sweep()
	target.free, target.afterSync = 0, func() { target.free = 8 << 30; target.points = target.points[:1] }
	runner.mu.Lock()
	mbFindVM(runner.plans[0], "vm-app01").CutoverPoint = older
	mbFindVM(runner.plans[0], "vm-app01").CutoverAt = *now
	runner.mu.Unlock()
	runner.Sweep()
	vm := mbSnapshotVM(runner, plan, "vm-app01")
	if len(target.cutovers) != 0 || !strings.Contains(vm.Error, "was removed to make room") {
		t.Fatalf("cutovers %v vm %+v", target.cutovers, vm)
	}
	vm = mbSpaceCutover(t, runner, plan, *now)
	if vm.State != mbDone {
		t.Fatalf("%+v", vm)
	}
}

// The disk fills during the last copy: the server is off, and the words say
// why and what to do before the raw error.
func TestDiskFullInTheLastCopyIsNamed(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	target.fail["app01"] = errors.New(`writing \\HV-HOST02\D$\Copies\app01.vhdx: truncate: There is not enough space on the disk.`)
	vm := mbSpaceCutover(t, runner, plan, *now)
	if vm.Down == nil || vm.NeedsYou == nil || !strings.HasPrefix(vm.Error, "there is not enough free space in D:\\Copies on HV-HOST02") || !strings.Contains(vm.Error, "start the old VM again") || !strings.HasSuffix(vm.Error, "not enough space on the disk)") {
		t.Fatalf("%+v", vm)
	}
	if !strings.Contains(vm.NeedsYou.Title, "disk is full") {
		t.Fatalf("%+v", vm.NeedsYou)
	}
	if mbDiskFull(errors.New("the checkpoint could not be created: There is not enough space on the disk.")) {
		t.Fatal("the old host's full disk was taken for the new host's")
	}
}

// A sync that wrote into the copy and failed leaves no usable copy unless a
// read finds one, and that read asks for the copies the plan knows.
func TestFailedSyncShowsNoUsableCopy(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	if vm := mbSnapshotVM(runner, plan, "vm-app01"); vm.UsableAt.IsZero() {
		t.Fatalf("%+v", vm)
	}
	target.fail["app01"] = errors.New("There is not enough space on the disk.")
	target.pointsErr = errors.New("cannot be read")
	*now = now.Add(31 * time.Minute)
	runner.Sweep()
	vm := mbSnapshotVM(runner, plan, "vm-app01")
	if !vm.UsableAt.IsZero() || len(vm.Points) != 0 {
		t.Fatalf("%+v", vm)
	}
	row := asPlanRow(mbPlanView{}, mbVMView{mbVM: vm}, *now)
	if !row.NoWholeCopy || !row.UsableAt.IsZero() {
		t.Fatalf("%+v", row)
	}
	if len(target.asked) != 1 || target.asked[0] != `D:\Copies\app01\disk0.vhdx` {
		t.Fatalf("asked for the points of %v", target.asked)
	}
}

// A sync before the cutover is not kept waiting for the space that is kept
// free on the new host, and one that the old host has no room for leaves the
// numbers to decide (lab, 2026-12-30: cutovers that fit were refused).
func TestHeldSyncBeforeTheCutoverLeavesTheNumbersToDecide(t *testing.T) {
	for _, c := range []struct {
		name    string
		free    uint64
		written int64
		done    bool
	}{{"fits", 10 << 30, 0, true}, {"changes don't fit", 6 << 30, 1 << 30, false}, {"nothing free", 1 << 30, 0, false}} {
		runner, target, now, plan := mbSpaceRunner(t)
		older := now.Add(-time.Hour)
		target.points = []vmVMPoint{{At: *now, Latest: true}, {At: older}}
		*now = now.Add(31 * time.Minute)
		runner.Sweep()
		runner.mu.Lock()
		mbFindVM(runner.plans[0], "vm-app01").LastWritten = c.written
		runner.mu.Unlock()
		target.free = c.free
		target.holdSync = &pgHoldError{Reason: "the old host has too little free space"}
		vm := mbSpaceCutover(t, runner, plan, *now)
		if !target.marked {
			t.Fatalf("%s: the sync isn't marked as the cutover's own", c.name)
		}
		if (vm.State == mbDone) != c.done || (len(target.cutovers) == 1) != c.done {
			t.Fatalf("%s: cutovers %v vm %+v", c.name, target.cutovers, vm)
		}
		if !c.done && (vm.Down != nil || !mbCutoverNotStarted(vm.Error) || strings.Contains(vm.Error, "old host has too little")) {
			t.Fatalf("%s: %+v", c.name, vm)
		}
	}
}

// The refusal stays on the row while the next sync runs, is held or ends.
func TestRefusedCutoverStaysNamedWhenTheNextSyncIsHeld(t *testing.T) {
	runner, target, now, plan := mbSpaceRunner(t)
	target.free = 0
	mbSpaceCutover(t, runner, plan, *now)
	target.holdSync = &pgHoldError{Reason: "the old host has too little free space"}
	*now = now.Add(31 * time.Minute)
	runner.Sweep()
	vm := mbSnapshotVM(runner, plan, "vm-app01")
	if vm.State != mbReady || vm.Held == "" || vm.CutoverMissed.IsZero() || !strings.Contains(cutoverStoppedText(vm.CutoverMissed, vm.CutoverWhy), "nothing is free") {
		t.Fatalf("%+v", vm)
	}
}

// Cut over now on a paused VM resumes that VM and leaves the others.
func TestCutOverNowResumesThePausedVM(t *testing.T) {
	for _, whole := range []bool{true, false} {
		fake := &mbFakeTarget{fail: map[string]error{}}
		runner, now := mbTestRunner(t, fake)
		plan, err := runner.Create("Wave 1", "vc", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01", "app02"))
		if err != nil {
			t.Fatal(err)
		}
		runner.Sweep()
		if whole {
			err = runner.SetPaused(plan.ID, true)
		} else {
			_, err = runner.SetVMPaused(plan.ID, []string{"vm-app01", "vm-app02"}, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		// A set time leaves the pause alone.
		if err = runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		runner.Sweep()
		if len(fake.cutovers) != 0 {
			t.Fatal("a set time started a paused VM")
		}
		if err = runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now); err != nil {
			t.Fatal(err)
		}
		runner.Sweep()
		one, two := mbSnapshotVM(runner, plan.ID, "vm-app01"), mbSnapshotVM(runner, plan.ID, "vm-app02")
		if one.State != mbDone || !two.Paused || two.State == mbDone || len(fake.cutovers) != 1 {
			t.Fatalf("whole %v: %v %+v %+v", whole, fake.cutovers, one, two)
		}
	}
}

func TestCutoverSpaceNotes(t *testing.T) {
	runner, target, _, plan := mbSpaceRunner(t)
	for _, c := range []struct {
		free  uint64
		want  string
		stops bool
	}{{90 << 30, "", false}, {10 << 30, "one more sync runs", false}, {0, "nothing is free", true}} {
		target.free = c.free
		notes, err := runner.CutoverSpace(plan, []string{"vm-app01"})
		if err != nil {
			t.Fatal(err)
		}
		if c.want == "" && len(notes) == 0 {
			continue
		}
		if len(notes) != 1 || notes[0].Stops != c.stops || !strings.Contains(notes[0].Text, c.want) {
			t.Fatalf("%d: %+v", c.free, notes)
		}
	}
}

// With earlier points kept and too little free, the window names the need.
func TestCutoverSpaceNoteWithEarlierPoints(t *testing.T) {
	vm := &mbVM{Name: "app01", Seeded: true, Points: []vmVMPoint{{Latest: true}, {}}}
	text, stops := mbSpaceSay(vm, []mbSpace{{Where: `D:\Copies`, Free: 0, Copies: true}}, time.Now())
	if stops || !strings.Contains(text, "nothing free") || !strings.Contains(text, "2.0 GB") || !strings.Contains(text, "keeps running") {
		t.Fatalf("%v %q", stops, text)
	}
}

// The new VM's own files may lie on another drive than its disks. When that
// one is full the cutover stops, whatever recovery points are kept (lab,
// 2026-12-30, fault 287: the old server was shut down and stayed off).
func TestCutoverStopsWhenTheConfigurationDriveIsFull(t *testing.T) {
	copies := mbSpace{Where: `V:\Copies on HV-HOST02`, Free: 42 << 30, Copies: true}
	files := mbSpace{Where: `C:\ProgramData\Microsoft\Windows\Hyper-V on HV-HOST02`, Free: 0}
	vm := &mbVM{Name: "app01", Seeded: true, Points: []vmVMPoint{{Latest: true}, {}, {}}}
	text, stops := mbSpaceSay(vm, []mbSpace{copies, files}, time.Now())
	if !stops || !strings.Contains(text, "ProgramData") || strings.Contains(text, "V:") {
		t.Fatalf("%v %q", stops, text)
	}
	files.Unread = true
	text, stops = mbSpaceSay(vm, []mbSpace{copies, files}, time.Now())
	if stops || !strings.Contains(text, "could not be read") || !strings.Contains(text, "2.0 GB") {
		t.Fatalf("%v %q", stops, text)
	}

	runner, target, now, plan := mbSpaceRunner(t)
	target.more = []mbSpace{{Where: `C:\ProgramData\Microsoft\Windows\Hyper-V on HV-HOST02`, Free: 0}}
	got := mbSpaceCutover(t, runner, plan, *now)
	if len(target.cutovers) != 0 || got.Down != nil || !strings.Contains(got.Error, "ProgramData") {
		t.Fatalf("%v %+v", target.cutovers, got)
	}

	// When it fills during the last copy, the words name that drive.
	runner, target, now, plan = mbSpaceRunner(t)
	target.fail["app01"] = errors.New("Failed to access configuration store: There is not enough space on the disk.")
	target.moreLater = []mbSpace{{Where: `C:\ProgramData\Microsoft\Windows\Hyper-V on HV-HOST02`, Free: 0}}
	got = mbSpaceCutover(t, runner, plan, *now)
	if got.Down == nil || !strings.HasPrefix(got.Error, `there is not enough free space in C:\ProgramData`) {
		t.Fatalf("%+v", got)
	}
}

// Hyper-V creates no VM while the host's system drive is full, also when all
// of the VM's folders are on another drive (fault 298).
func TestFullSystemDriveStopsTheCutoverBeforeTheShutdown(t *testing.T) {
	system := mbSpace{Where: `C:\ on HV-HOST02`, System: true}
	runner, target, now, plan := mbSpaceRunner(t)
	target.more = []mbSpace{system}
	got := mbSpaceCutover(t, runner, plan, *now)
	if len(target.cutovers) != 0 || got.Down != nil || !mbCutoverNotStarted(got.Error) || !strings.Contains(got.Error, `in C:\ on HV-HOST02: nothing is free, and Hyper-V needs about 1.0 GB on its system drive`) {
		t.Fatalf("%v %+v", target.cutovers, got)
	}
	runner, target, now, plan = mbSpaceRunner(t)
	system.Free = 1 << 30
	target.more = []mbSpace{system}
	if got = mbSpaceCutover(t, runner, plan, *now); got.State != mbDone {
		t.Fatalf("%+v", got)
	}
	// Every short drive is named when creating the VM fails; with none short
	// the copies' drive is not blamed.
	runner, target, now, plan = mbSpaceRunner(t)
	target.fail["app01"] = errors.New("Failed to access configuration store: There is not enough space on the disk.")
	system.Free = 0
	target.moreLater = []mbSpace{{Where: `E:\VMs on HV-HOST02`}, system}
	if got = mbSpaceCutover(t, runner, plan, *now); !strings.HasPrefix(got.Error, `there is not enough free space in E:\VMs on HV-HOST02 (nothing is free) and in C:\ on HV-HOST02 (nothing is free). Free`) {
		t.Fatalf("%+v", got)
	}
	runner, target, now, plan = mbSpaceRunner(t)
	target.fail["app01"] = errors.New("Failed to access configuration store: There is not enough space on the disk.")
	if got = mbSpaceCutover(t, runner, plan, *now); strings.Contains(got.Error, `D:\Copies`) || !strings.Contains(got.Error, "perhaps its system drive") {
		t.Fatalf("%+v", got)
	}
}

func TestReadPathMayNameASystemFolder(t *testing.T) {
	got, err := hvRemoteReadPath("HV-HOST02", `C:\ProgramData\Microsoft\Windows\Hyper-V\`)
	if err != nil || got != `\\HV-HOST02\C$\ProgramData\Microsoft\Windows\Hyper-V` {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{``, `ProgramData`, `\\other\share`, `C:\a\..\b`, `C:\a|b`} {
		if got, err := hvRemoteReadPath("HV-HOST02", bad); err == nil {
			t.Fatalf("%q gave %q", bad, got)
		}
	}
}
