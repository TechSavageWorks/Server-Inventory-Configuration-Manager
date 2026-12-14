package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func vrFixture(t *testing.T) (*rdyStore, rdyInput, replTargetTest) {
	t.Helper()
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	in := rdyTestInput(now)
	store := &rdyStore{path: filepath.Join(t.TempDir(), "readiness.json")}
	return store, in, replTargetTest{ID: "test-1", Job: in.View.Spec.ID, Agent: in.Agent, Platform: "scale", Server: "cluster.example.com",
		SourceVM: "Receiver", SourceID: "vm-1", VMID: "vm-2", Name: "APP-Test", Started: now.Add(-time.Minute), RecoveryPoint: in.View.Status.RecoveryPoint,
		Seeded: in.View.Status.InitialCopyAt, Revision: rdyRevision(in)}
}

func TestVerificationTestSurvivesRestartAndRequiresCleanup(t *testing.T) {
	s, in, run := vrFixture(t)
	check := func(want string) {
		t.Helper()
		reopened := &rdyStore{path: s.path}
		var err error
		in.Verification, err = reopened.verification(in.Agent, in.View.Spec.ID)
		if err != nil {
			t.Fatal(err)
		}
		c := rdyFind(t, rdyEvaluate(in), "test-failover")
		if c.Status != want {
			t.Fatalf("want %s, got %+v", want, c)
		}
	}
	if err := s.vrTrack(run, "running", run.Started); err != nil {
		t.Fatal(err)
	}
	check(rdyWarn)
	seq := in.Verification.Sequence
	save := func(v *vrRecord) error {
		return v.recordTest(run.ID, "Casey", rdyPass, "Boot and payroll verified", true, in.Now)
	}
	if err := s.vrChange(run.Agent, run.Job, &seq, save); err != nil {
		t.Fatal(err)
	}
	if err := s.vrChange(run.Agent, run.Job, &seq, save); err == nil {
		t.Fatal("stale update allowed")
	}
	if err := s.vrChange(run.Agent, run.Job, nil, save); err == nil {
		t.Fatal("test outcome replaced")
	}
	check(rdyWarn)
	if err := s.vrTrack(run, "incomplete", in.Now); err != nil {
		t.Fatal(err)
	}
	check(rdyWarn)
	if err := s.vrTrack(run, "removed", in.Now); err != nil {
		t.Fatal(err)
	}
	check(rdyPass)
	in.View.Status.RecoveryPoint = in.Now
	check(rdyPass)
	for name, change := range map[string]func(*rdyInput){
		"disk":       func(v *rdyInput) { v.View.Spec.Disks = []replDiskMap{{Source: "1", Target: "different"}} },
		"receiver":   func(v *rdyInput) { v.View.Spec.Receiver.Thumbprint = "aabb" },
		"network":    func(v *rdyInput) { v.NetPlan = &cutoverPlan{Network: "new"} },
		"seed":       func(v *rdyInput) { v.View.Status.InitialCopyAt = in.Now },
		"older copy": func(v *rdyInput) { v.View.Status.RecoveryPoint = run.RecoveryPoint.Add(-time.Second) },
	} {
		v := in
		change(&v)
		if c := rdyFind(t, rdyEvaluate(v), "test-failover"); c.Status != rdyStale {
			t.Fatal(name, c)
		}
	}
	in.Tests = []rdyTestRun{{Running: true, Name: "New test", Started: in.Now}}
	check(rdyWarn)
	in.Tests = nil
	in.TestError = true
	check(rdyUnknown)
	in.TestError = false
	in.View.Status.Failures = 1
	if rdyEvaluate(in).Decision != rdyBlocked {
		t.Fatal("test pass overrode a required failure")
	}
	other, err := s.verification("other", run.Job)
	if err != nil || len(other.Tests) > 0 {
		t.Fatal("evidence crossed job boundary")
	}
	path := s.vrPath(run.Agent, run.Job)
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.vrTrack(run, "removed", in.Now) == nil {
		t.Fatal("ignored corrupted evidence")
	}
	if b, _ := os.ReadFile(path); string(b) != "bad" {
		t.Fatal("overwrote corrupted evidence")
	}
}

func TestVerificationFailedAndUnrecordedTestsNeverPass(t *testing.T) {
	s, in, run := vrFixture(t)
	if err := s.vrTrack(run, "removed", in.Now); err != nil {
		t.Fatal(err)
	}
	v, _ := s.verification(run.Agent, run.Job)
	in.Verification = v
	if vrTestCheck(in, run.Revision).Status != rdyUnknown {
		t.Fatal("cleanup alone is not a pass")
	}
	for _, id := range []string{"missing", run.ID} {
		if v.recordTest(id, "Operator", rdyPass, "Test OK", id != run.ID, in.Now) == nil {
			t.Fatal("missing copy confirmation")
		}
	}
	if err := v.recordTest(run.ID, "Operator", rdyFail, "Database unavailable", true, in.Now); err != nil {
		t.Fatal(err)
	}
	in.Verification = v
	if c := rdyFind(t, rdyEvaluate(in), "test-failover"); c.Status != rdyFail || c.Fix == "" || !strings.Contains(c.Source, "Operator") {
		t.Fatal(c)
	}
	run.VMID = "not the same"
	if s.vrTrack(run, "removed", in.Now) == nil {
		t.Fatal("accepted changed VM")
	}
}

func TestVerificationHyperVOnlyMatchesOneWholeLocalCopy(t *testing.T) {
	_, in, run := vrFixture(t)
	j := in.View
	pin := strings.Repeat("AB", 32)
	j.Spec.Receiver.Thumbprint = pin
	j.Spec.Disks = append(j.Spec.Disks, replDiskMap{Target: "extra.vhdx"})
	row := replAgentRow{ID: "a1", Live: replAgentLive{Reachable: true, Checked: in.Now, Jobs: []replJobView{j}}}
	match := func(thumb string, rows []replAgentRow, copies ...string) string {
		id, _ := vrMatchCopies(run.Job, run.RecoveryPoint, copies, thumb, rows, in.Now)
		return id
	}
	rows := []replAgentRow{row}
	disks := []string{"extra.vhdx", "app01-disk0.vhdx"}
	if match(pin, rows, disks...) != "a1" || match("AC", rows, disks...) != "" || match(strings.Repeat("AC", 32), rows, disks...) != "" || match(pin, rows, "extra.vhdx") != "" || match(pin, append(rows, row), disks...) != "" {
		t.Fatal("unsafe copy association")
	}
	rows[0].Live.Checked = in.Now.Add(-time.Hour)
	if match(pin, rows, disks...) != "" {
		t.Fatal("stale inventory")
	}
}

func vrWithReceipt(j replJobView) replJobView {
	st := &j.Status
	j.RecoveryTracking = true
	st.RoundSeq, st.Consistent = 1, true
	st.Checkpoint = &replDiskCheckpoint{Job: j.Spec.ID, Identity: replCopyIdentity(j.Spec), Point: st.RecoveryPoint, Finished: st.LastEnd, Members: len(j.Spec.Disks), Sequence: 1, Received: 1, Durable: 1, Applied: 1}
	return j
}

func TestVerificationRequiresMatchingCopyReceipt(t *testing.T) {
	_, in, run := vrFixture(t)
	pin := strings.Repeat("AF", 32)
	in.View.Spec.Receiver.Thumbprint = pin
	in.View = vrWithReceipt(in.View)
	test := vrTest{replTargetTest: run}
	test.Revision = rdyRevision(in)
	verify := func(previous, canStart bool) {
		t.Helper()
		if got := vrSameCopy(test, in, rdyRevision(in)); got != previous {
			t.Fatalf("previous test matched=%v, want %v", got, previous)
		}
		row := replAgentRow{ID: in.Agent, Live: replAgentLive{Reachable: true, Checked: in.Now, Jobs: []replJobView{in.View}}}
		id, _ := vrMatchCopies(run.Job, run.RecoveryPoint, []string{in.View.Spec.Disks[0].Target}, pin, []replAgentRow{row}, in.Now)
		if (id != "") != canStart {
			t.Fatalf("current copy matched=%q, want %v", id, canStart)
		}
	}
	verify(true, true)
	in.View.Status.Consistent = false
	verify(true, false)
	in.View.Status.Consistent = true
	in.View.Status.Checkpoint.Applied = 0
	verify(false, false)
	in.View.Status.Checkpoint = nil
	verify(false, false)
	in.View = vrWithReceipt(in.View)
	in.View.Status.Checkpoint.Point = run.RecoveryPoint.Add(-time.Minute)
	verify(false, false)
	in.View = vrWithReceipt(in.View)
	in.View.Spec.AllowLive = true
	verify(false, false)
	in.View.Spec.AllowLive = false
	in.View.Status.Checkpoint.Point = in.Now.Add(time.Second)
	verify(false, false)
}

func TestVerificationRemappedJobCannotReviveAnOldTest(t *testing.T) {
	_, in, run := vrFixture(t)
	in.View = vrWithReceipt(in.View)
	job := &replJob{spec: in.View.Spec, status: in.View.Status}
	test := vrTest{replTargetTest: run}
	schedule := job.spec
	schedule.IntervalMinutes++
	next := replStagedJob(job, schedule)
	in.View.Spec, in.View.Status = next.spec, next.status
	if !vrSameCopy(test, in, rdyRevision(in)) {
		t.Fatal("schedule change lost the recorded rehearsal")
	}
	remap := next.spec
	remap.Disks = append([]replDiskMap(nil), remap.Disks...)
	remap.Disks[0].Target = "replacement.vhdx"
	next.pending = &remap
	preview := (&replAgent{}).viewLocked(next, in.Now)
	if !preview.Status.InitialCopyAt.IsZero() || !preview.Status.RecoveryPoint.IsZero() || preview.Status.Checkpoint != nil || preview.Status.Consistent {
		t.Fatal("pending target displayed the old copy milestones")
	}
	if next.status.Checkpoint == nil || next.status.InitialCopyAt.IsZero() {
		t.Fatal("a preview mutated the running job")
	}
	back := replStagedJob(replStagedJob(next, remap), job.spec)
	if !back.status.InitialCopyAt.IsZero() || !back.status.RecoveryPoint.IsZero() || back.status.Checkpoint != nil || back.status.Consistent || back.status.Rounds != job.status.Rounds {
		t.Fatal("old copy attributed to remapped job or historical rounds discarded")
	}
	back.status.InitialCopyAt = in.Now
	back.status.RecoveryPoint = in.Now.Add(-time.Minute)
	back.status.LastEnd = in.Now
	in.View.Spec, in.View.Status = back.spec, back.status
	in.View = vrWithReceipt(in.View)
	if vrSameCopy(test, in, rdyRevision(in)) {
		t.Fatal("the replacement disk inherited an old rehearsal")
	}
}

type vrPausedTestAgent struct {
	replAgentAPI
	view replJobView
}

func (a vrPausedTestAgent) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{a.view}}, nil
}

func TestVerificationRefusesUnconfirmedTargetBeforeClone(t *testing.T) {
	_, in, _ := vrFixture(t)
	job := in.View
	job.Status.State, job.Status.Consistent = replStatePaused, true
	job.Spec.Disks[0].Target = "disk-1"
	job.RecoveryTracking = true
	platform := &vmMemoryTarget{vms: map[string]*vmTargetVM{"r1": {ID: "r1", Name: "APP01", State: "running"}}}
	conn := vmTargetConnection{Platform: vmTargetProxmox, Server: "pve.example.com"}
	test := func() error {
		_, err := replRunTargetTest(context.Background(), vrPausedTestAgent{view: job}, platform, conn, replTargetTestOptions{Agent: in.Agent, Job: job.Spec.ID, SourceVM: "APP01", Name: "APP01-TEST"})
		return err
	}
	if err := test(); err == nil || !strings.Contains(err.Error(), "complete copy") || len(platform.changes) > 0 {
		t.Fatal("missing receipt reached the platform", err)
	}
	job.Spec.FilesOnly = true
	job.Spec.Disks = nil
	if err := test(); err == nil || len(platform.changes) > 0 {
		t.Fatal("a job with no disk mapping reached the platform", err)
	}
}
