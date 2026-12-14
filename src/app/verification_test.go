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
	in.Tests = []replTargetTest{{Name: "New test", Started: in.Now}}
	check(rdyWarn)
	in.Tests[0].StartUnconfirmed = true
	if c := rdyFind(t, rdyEvaluate(in), "test-failover"); c.Status != rdyWarn || !strings.Contains(c.Detail, "Startup was not confirmed") || strings.Contains(c.Detail, "running") {
		t.Fatal("interrupted startup presented as a running test", c)
	}
	in.Tests[0] = run
	if c := rdyFind(t, rdyEvaluate(in), "test-failover"); c.Status != rdyWarn || !strings.Contains(c.Detail, "Cleanup is unconfirmed") {
		t.Fatal("active list and saved cleanup disagree", c)
	}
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

type vrTargetFaults struct {
	*vmMemoryTarget
	beforeIsolation              func()
	badID, failIsolation, retain bool
}

func (m *vrTargetFaults) CloneVM(ctx context.Context, id, name, note string) (*vmTargetVM, error) {
	if m.badID {
		return &vmTargetVM{ID: id, Name: name}, nil
	}
	return m.vmMemoryTarget.CloneVM(ctx, id, name, note)
}

func (m *vrTargetFaults) Isolate(ctx context.Context, id string) error {
	if m.beforeIsolation != nil {
		m.beforeIsolation()
	}
	if m.failIsolation {
		return context.Canceled
	}
	return m.vmMemoryTarget.Isolate(ctx, id)
}

func (m *vrTargetFaults) DeleteVM(ctx context.Context, id string) error {
	if m.retain {
		return nil
	} // An acknowledged request alone does not prove deletion.
	return m.vmMemoryTarget.DeleteVM(ctx, id)
}

func TestVerificationInterruptedCloneStartup(t *testing.T) {
	for _, phase := range []string{"healthy", "unfinished", "removed", "receiver ID", "record unavailable"} {
		t.Run(phase, func(t *testing.T) {
			in := rdyTestInput(time.Now().UTC())
			in.View.Spec.Disks[0].Target = "disk-1"
			in.View.Status.State = replStatePaused
			in.View = vrWithReceipt(in.View)
			folder := t.TempDir()
			store := replTargetTestStore{path: filepath.Join(folder, "targettests.json")}
			history := &rdyStore{path: filepath.Join(folder, "ready.json")}
			server := &vmMemoryTarget{vms: map[string]*vmTargetVM{"r1": {ID: "r1", Name: "APP01", State: "running"}}}
			target := &vrTargetFaults{vmMemoryTarget: server, badID: phase == "receiver ID", failIsolation: phase == "unfinished" || phase == "removed", retain: phase == "unfinished"}
			read := func() ([]replTargetTest, vrRecord) {
				t.Helper()
				list, err := (replTargetTestStore{path: store.path}).Load()
				if err != nil {
					t.Fatal(err)
				}
				rec, err := (&rdyStore{path: history.path}).verification(in.Agent, in.View.Spec.ID)
				if err != nil {
					t.Fatal(err)
				}
				return list, rec
			}
			confirm := func(rec vrRecord) error {
				return rec.recordTest(rec.Tests[0].ID, "Casey", rdyPass, "Confirmed copy", true, time.Now().UTC())
			}
			target.beforeIsolation = func() {
				list, rec := read()
				if len(list) != 1 || !list[0].StartUnconfirmed || list[0].VMID != "t1" || len(rec.Tests) != 1 || rec.Tests[0].Cleanup != "incomplete" || confirm(rec) == nil {
					t.Fatal("identity was missing or a pass was possible before isolation")
				}
			}
			conn := vmTargetConnection{Platform: vmTargetScale, Server: "cluster.example.com"}
			record := func(run replTargetTest, state string) error {
				if phase == "record unavailable" && state == "incomplete" {
					return os.ErrPermission
				}
				return store.record(history, run, state)
			}
			opt := replTargetTestOptions{Agent: in.Agent, Job: in.View.Spec.ID, SourceVM: "APP01", Name: "APP01-TEST", Record: record, Revision: func(replJobView) string { return rdyRevision(in) }}
			_, err := replRunTargetTest(context.Background(), vrPausedTestAgent{view: in.View}, target, conn, opt)
			if (err == nil) != (phase == "healthy") {
				t.Fatal("unexpected start result", err)
			}
			list, rec := read()
			if phase == "receiver ID" {
				if len(list) != 0 || len(rec.Tests) != 0 || len(server.changes) > 0 {
					t.Fatal("receiver treated as a clone")
				}
				return
			}
			if len(rec.Tests) != 1 {
				t.Fatal("expected one history entry", rec)
			}
			if phase == "healthy" {
				if len(list) != 1 || list[0].StartUnconfirmed || rec.Tests[0].StartUnconfirmed || rec.Tests[0].Cleanup != "running" || confirm(rec) != nil {
					t.Fatal("confirmed boot not recorded")
				}
			} else if phase == "unfinished" {
				if len(list) != 1 || !list[0].StartUnconfirmed || rec.Tests[0].Cleanup != "incomplete" || confirm(rec) == nil {
					t.Fatal("failed startup passed or lost its cleanup entry")
				}
				// After restart only the original ID and name together can end the test.
				target.retain = false
				test := list[0]
				target.vms["t1"].Name = "renamed"
				end := func() error { return vmTargetTestEnd(context.Background(), target, test.VMID, test.Name, nil) }
				if end() == nil || target.vms["t1"] == nil {
					t.Fatal("renamed VM reported as removed")
				}
				target.vms["new"] = &vmTargetVM{ID: "new", Name: test.Name}
				if end() == nil || target.vms["new"] == nil {
					t.Fatal("reused name deleted the wrong VM")
				}
				delete(target.vms, "new")
				target.vms["t1"].Name = test.Name
				if err = end(); err != nil {
					t.Fatal(err)
				}
				if err = record(test, "removed"); err != nil {
					t.Fatal(err)
				}
				list, rec = read()
			}
			if phase != "healthy" {
				if len(list) != 0 || rec.Tests[0].Cleanup != "removed" || !rec.Tests[0].StartUnconfirmed || confirm(rec) == nil || target.vms["t1"] != nil {
					t.Fatal("failed startup treated as a test or clone retained")
				}
				in.Now = time.Now().UTC()
				in.Verification = rec
				if vrTestCheck(in, rdyRevision(in)).Status == rdyPass {
					t.Fatal("failed test was credited")
				}
			}
			if target.vms["r1"] == nil || target.vms["r1"].State != "running" {
				t.Fatal("receiver changed")
			}
		})
	}
}

func TestVerificationCleanupCanFinishWhenHistoryRecovers(t *testing.T) {
	history, _, run := vrFixture(t)
	store := replTargetTestStore{path: filepath.Join(filepath.Dir(history.path), "targettests.json")}
	if err := store.record(history, run, "running"); err != nil {
		t.Fatal(err)
	}
	path := history.vrPath(run.Agent, run.Job)
	previous, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = store.record(history, run, "removed"); err == nil {
		t.Fatal("reported cleanup before history was saved")
	}
	if list, err := store.Load(); err != nil || len(list) != 1 || !list[0].sameClone(run) {
		t.Fatal("cleanup retry disappeared", err)
	}
	if err = os.WriteFile(path, previous, 0600); err != nil {
		t.Fatal(err)
	}
	if err = store.record(history, run, "removed"); err != nil {
		t.Fatal(err)
	}
	if list, err := store.Load(); err != nil || len(list) != 0 {
		t.Fatal("active test after cleanup", err)
	}
	rec, err := history.verification(run.Agent, run.Job)
	if err != nil || len(rec.Tests) != 1 || rec.Tests[0].Cleanup != "removed" {
		t.Fatal("missing cleanup history", err)
	}
}

func TestVerificationEndUsesReviewedClone(t *testing.T) {
	_, _, copy := vrFixture(t)
	copy.StartUnconfirmed = true
	reviewed := copy.key()
	other := copy
	other.Agent, other.ID = "another-agent", "test-2"
	got, err := replReviewedTest([]replTargetTest{other, copy}, copy.ID, reviewed)
	if err != nil || got != copy {
		t.Fatal(got, err)
	}
	bad := func(list []replTargetTest, id string, key replTargetTestKey) {
		t.Helper()
		if got, err := replReviewedTest(list, id, key); err == nil {
			t.Fatal("unexpected permission to end", got)
		}
	}
	bad(nil, copy.ID, reviewed)
	bad([]replTargetTest{copy, copy}, copy.ID, reviewed)
	bad([]replTargetTest{copy}, copy.ID, replTargetTestKey{})
	for _, change := range []func(*replTargetTest){
		func(v *replTargetTest) { v.Agent = "another-agent" },
		func(v *replTargetTest) { v.Job = "different-job" },
		func(v *replTargetTest) { v.Platform = "proxmox" },
		func(v *replTargetTest) { v.Server = "another.example.com" },
		func(v *replTargetTest) { v.SourceID = "different-receiver" },
		func(v *replTargetTest) { v.VMID = "different-test" },
	} {
		item := copy
		change(&item)
		bad([]replTargetTest{item}, copy.ID, reviewed)
	}
	for _, id := range []string{"", " " + strings.ToUpper(copy.SourceID) + " "} {
		item := copy
		item.VMID = id
		bad([]replTargetTest{item}, copy.ID, item.key())
	}
}

func TestVerificationReconcilesActiveCopiesWithoutChangingHistory(t *testing.T) {
	_, in, copy := vrFixture(t)
	scope := vrScopeFor(in)
	v := vrRecord{Agent: copy.Agent, Job: copy.Job, Tests: []vrTest{{replTargetTest: copy, Cleanup: "removed", Updated: in.Now}}}
	before := vrHash(v)
	for _, state := range []string{"running", "incomplete", "removed"} {
		v.Tests[0].Cleanup = state
		show, r := vrReviewSaved(v, scope, in.Now, []replTargetTest{copy}, false)
		if r.Cleanup != 1 || r.Accepted || r.CleanupUnknown || len(show.Tests) != 1 || show.Tests[0].Cleanup == "removed" || v.Tests[0].Cleanup != state {
			t.Fatal("active test was counted twice, credited or edited", state, r)
		}
	}
	if vrHash(v) != before {
		t.Fatal("the saved history changed")
	}
	_, review := vrReviewSaved(v, scope, in.Now, nil, false)
	if review.Cleanup != 0 || review.CleanupUnknown {
		t.Fatal("cleaned copy treated as active", review)
	}
	other := copy
	other.VMID = "other-copy"
	for _, broken := range []replTargetTest{other, {ID: "missing"}, {ID: "wrong", VMID: "other", Job: copy.Job, Agent: "other"}} {
		show, r := vrReviewSaved(v, scope, in.Now, []replTargetTest{broken}, false)
		if !r.CleanupUnknown || r.Accepted || !strings.Contains(r.Pending, "could not be verified") || vrHash(v) != vrHash(show) {
			t.Fatal("unexpected active record promoted or imported", broken.ID, r)
		}
	}
}
