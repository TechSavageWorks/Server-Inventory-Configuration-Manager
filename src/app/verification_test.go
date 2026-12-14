package main

import (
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
