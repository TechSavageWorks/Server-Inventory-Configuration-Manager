//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func vsReconnectTestPlan() *vsPlan {
	return &vsPlan{Agent: "a", Job: "j", Source: "lab", Paused: true, SystemMethod: "vhdx", Every: 15, Pairs: []vsPair{
		{Letter: "C", System: true, UsedBytes: 712 * vsGiB, ShadowStorageBytes: 198 * vsGiB, SourceBytes: 477 * vsGiB, SyncedBytes: 477 * vsGiB, LastPass: time.Now().UTC(), Full: true},
		{Letter: "D", Dest: `D:\`, State: "done", SyncedBytes: 99 * vsGiB},
		{Letter: "E", Dest: `E:\`, State: "done", SyncedBytes: 2800 * vsGiB},
	}}
}
func TestReconnectSystemRequiresOriginalPausedPlan(t *testing.T) {
	s := &vsState{plan: vsReconnectTestPlan()}
	if !s.canReconnectLocked("a", "j") || s.canReconnectLocked("a", "other") || s.canReconnectLocked("other", "j") {
		t.Fatal("plan binding")
	}
	for i, change := range []func(*vsState){
		func(s *vsState) { s.plan = nil },
		func(s *vsState) { s.plan.Paused = false },
		func(s *vsState) { s.plan.JobUnavailable = true },
		func(s *vsState) { s.running = true },
		func(s *vsState) { s.expanding = true },
		func(s *vsState) { s.verifying = true },
		func(s *vsState) { s.plan.Pairs[1].State = "running" },
		func(s *vsState) { s.plan.Pairs[0].Dest = `C:\other\` },
		func(s *vsState) { s.plan.Pairs[0].LastPass = time.Time{} },
		func(s *vsState) { s.plan.Pairs[0].SyncedBytes = 0 },
		func(s *vsState) { s.plan.Pairs[1].System = true },
		func(s *vsState) { s.plan.Pairs = nil },
	} {
		s := &vsState{plan: vsReconnectTestPlan()}
		change(s)
		if s.canReconnectLocked("a", "j") {
			t.Fatalf("accepted unsafe plan %d", i)
		}
	}
}
func TestReconnectSystemRequiresCurrentLocalSourceJob(t *testing.T) {
	job := replJobView{Spec: replJobSpec{ID: "j", FilesOnly: true, Receiver: replReceiverLink{Address: "192.0.2.50:44380"}}, Status: replJobStatus{State: replStatePaused}}
	check := func(v replJobView) bool { return vsReconnectJobHere(v, "j", "labnew", []string{"192.0.2.50"}) }
	if !check(job) {
		t.Fatal("local job rejected")
	}
	for i, change := range []func(*replJobView){
		func(v *replJobView) { v.Spec.ID = "another" },
		func(v *replJobView) { v.Status.State = replStateIdle },
		func(v *replJobView) { v.Status.State = replStateCutover },
		func(v *replJobView) { v.Spec.CutoverAt = new(time.Time) },
		func(v *replJobView) { v.Spec.Receiver.Address = "192.0.2.51:44380" },
		func(v *replJobView) { v.Spec.Receiver.Then = &replReceiverLink{} },
		func(v *replJobView) { v.Spec.Also = []replExtraTarget{{}} },
		func(v *replJobView) { v.Spec.FilesOnly = false },
		func(v *replJobView) { v.Spec.Disks = []replDiskMap{{Source: "0"}} },
	} {
		v := job
		change(&v)
		if check(v) {
			t.Fatalf("accepted other job %d", i)
		}
	}
	job.Spec.Receiver.Address = "LABNEW.example.org:44380"
	if !check(job) {
		t.Fatal("named local target rejected")
	}
}

func TestReconnectSystemStopsIfTheStageChangedBeforeComparison(t *testing.T) {
	plan := vsReconnectTestPlan()
	system := t.TempDir()
	stage := vsStagePath(system, "C")
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	id, err := vsStageIdentity(stage)
	if err != nil || id == "" {
		t.Fatal(err)
	}
	p := vsSystemPair(plan)
	p.Dest, p.StageID, p.StagePending, p.State = stage, id+"-old", true, "waiting"
	a := &application{serviceMode: true}
	a.update.appDataRoot = t.TempDir()
	a.volsync.loaded, a.volsync.plan = true, plan
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.vsPass(ctx, "unused.invalid", *p, false, false, "test", "scheduled", mhMigrationMeta{})
	if p.State != "failed" || p.Error == "" || !p.StagePending || p.FinalOK || p.ErrorCount != 1 {
		t.Fatalf("changed stage was not stopped: %+v", p)
	}
}

func TestReconnectSystemOnlyReusesExistingDirectory(t *testing.T) {
	ctx := context.Background()
	system := t.TempDir()
	stage := vsStagePath(system, "C")
	plan := vsReconnectTestPlan()
	facts := vsSystemFacts{Used: 2 << 20, Listed: 1 << 20, Shadow: 1 << 20, WinRE: true}
	if msg := vsRestoreStage(ctx, plan, system, facts); msg == nil {
		t.Fatal("nonexistent stage accepted")
	}
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Fatal("created a new stage")
	}
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if msg := vsRestoreStage(ctx, plan, system, facts); msg == nil {
		t.Fatal("empty stage accepted")
	}
	file := filepath.Join(stage, "original.bin")
	if err := os.WriteFile(file, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	blocked := facts
	blocked.WinRE = false
	if msg := vsRestoreStage(ctx, plan, system, blocked); msg == nil || vsFilesSystem(plan) {
		t.Fatal("Windows Recovery check bypassed")
	}
	blocked = facts
	blocked.BitLocker = true
	if msg := vsRestoreStage(ctx, plan, system, blocked); msg == nil || vsFilesSystem(plan) {
		t.Fatal("BitLocker check bypassed")
	}
	changed := *plan
	changed.Pairs = append([]vsPair(nil), plan.Pairs...)
	if msg := vsRestoreStage(ctx, &changed, system, facts); msg != nil {
		t.Fatalf("restore %+v", msg)
	}
	others := append([]vsPair(nil), plan.Pairs[1:]...)
	vsApplySystemChoiceToPlan(plan, &changed)
	p := vsSystemPair(plan)
	if p.Dest != stage || p.StageID == "" || !p.StagePending || p.DestUsed != 1<<20 || p.FinalOK || p.Full || !plan.Paused || !plan.SystemSet || !vsFilesSystem(plan) || !reflect.DeepEqual(others, plan.Pairs[1:]) {
		t.Fatal("lost plan state or other mappings")
	}
	now, err := os.Stat(file)
	if err != nil || !os.SameFile(info, now) || !info.ModTime().Equal(now.ModTime()) {
		t.Fatal("rewrote original file")
	}
}
