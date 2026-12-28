package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rdyTestInput(now time.Time) rdyInput {
	spec := replJobSpec{ID: "j1", Name: "APP01", RPOMinutes: 15, StopServices: []string{"W3SVC"},
		Receiver: replReceiverLink{Address: "192.0.2.20:8770", Thumbprint: "AB"},
		Disks:    []replDiskMap{{Source: "0", Target: "APP01-disk0.vhdx", Size: 1 << 30}}}
	st := replJobStatus{State: replStateIdle, Rounds: 3, RecoveryPoint: now.Add(-5 * time.Minute), InitialCopyAt: now.Add(-time.Hour), LastEnd: now.Add(-4 * time.Minute)}
	return rdyInput{Agent: "a1", View: replJobView{Spec: spec, Status: st, RPOSecond: 300}, Reachable: true, Checked: now.Add(-10 * time.Second), Now: now}
}

func rdyFind(t *testing.T, r rdyResult, id string) rdyCheck {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no check %s", id)
	return rdyCheck{}
}

func TestReadinessKeepsCopyHealthApartFromTheCutoverDecision(t *testing.T) {
	now := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	in := rdyTestInput(now)
	r := rdyEvaluate(in)
	if len(r.Checks) != 10 {
		t.Fatalf("%d checks", len(r.Checks))
	}
	if r.Copy.State != "in-sync" || strings.Contains(strings.ToLower(r.Copy.Text), "ready") {
		t.Fatalf("copy %+v", r.Copy)
	}
	// Required checks pass, advisory ones lack evidence: review, never Ready.
	if r.Decision != rdyReview || r.Blockers != 0 || r.Open == 0 {
		t.Fatalf("decision %s blockers %d open %d", r.Decision, r.Blockers, r.Open)
	}
	for _, c := range r.Checks {
		if c.Status == "" || c.Title == "" || c.Detail == "" || c.Source == "" {
			t.Fatalf("incomplete check %+v", c)
		}
		if (c.Status == rdyFail || c.Status == rdyUnknown || c.Status == rdyWarn) && c.Fix == "" {
			t.Fatalf("check %s has no corrective action", c.ID)
		}
	}
	if c := rdyFind(t, r, "initial-copy"); c.Status != rdyPass || c.ExpiresAt.IsZero() || c.ObservedAt.IsZero() {
		t.Fatalf("initial copy %+v", c)
	}
	if err := rdyGate(r, r.Revision); err != nil {
		t.Fatalf("review blocked the cutover: %v", err)
	}
}

func TestReadinessBlocksOnFailedStaleOrMissingEvidence(t *testing.T) {
	now := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	// A failed latest round stays visible even though an older copy worked.
	in := rdyTestInput(now)
	in.View.Status.Failures, in.View.Status.State, in.View.Status.LastError = 1, replStateError, "the receiver did not answer"
	r := rdyEvaluate(in)
	if r.Decision != rdyBlocked || rdyFind(t, r, "latest-sync").Status != rdyFail || r.Copy.State != "failing" {
		t.Fatalf("failed round: %s %+v", r.Decision, r.Copy)
	}
	if rdyFind(t, r, "initial-copy").Status != rdyPass {
		t.Fatal("the earlier copy was hidden")
	}
	if err := rdyGate(r, ""); err == nil || !strings.Contains(err.Error(), "latest sync") {
		t.Fatalf("gate %v", err)
	}
	// No first copy: blocked.
	in = rdyTestInput(now)
	in.View.Status.InitialCopyAt, in.View.Status.Rounds, in.View.Status.RecoveryPoint, in.View.Status.LastEnd, in.View.RPOSecond = time.Time{}, 0, time.Time{}, time.Time{}, 0
	r = rdyEvaluate(in)
	if r.Decision != rdyBlocked || r.Copy.State != "not-seeded" || rdyFind(t, r, "outstanding").Status != rdyUnknown {
		t.Fatalf("not seeded: %s %+v", r.Decision, r.Copy)
	}
	// Evidence older than five minutes is stale and blocks.
	in = rdyTestInput(now)
	in.Checked = now.Add(-6 * time.Minute)
	r = rdyEvaluate(in)
	if r.Decision != rdyBlocked || rdyFind(t, r, "initial-copy").Status != rdyStale {
		t.Fatalf("stale: %s", r.Decision)
	}
	// An agent that does not answer leaves the copy's health unknown, not zero.
	in.Reachable = false
	r = rdyEvaluate(in)
	if r.Copy.State != "unknown" || r.Decision != rdyBlocked {
		t.Fatalf("unreachable: %+v %s", r.Copy, r.Decision)
	}
	// A live target plan: every drive must finish a clean copy.
	in = rdyTestInput(now)
	in.View.Spec.FilesOnly = true
	in.Plan = &vsPlan{Job: "j1", Pairs: []vsPair{{Letter: "C", Dest: `X:\`, LastOK: now.Add(-time.Hour)}, {Letter: "D", Dest: `Y:\`}}}
	r = rdyEvaluate(in)
	if c := rdyFind(t, r, "initial-copy"); c.Status != rdyFail || !strings.Contains(c.Detail, "1 drive of 2") || r.Decision != rdyBlocked {
		t.Fatalf("drives: %+v", c)
	}
	// A target that is full blocks.
	in = rdyTestInput(now)
	in.View.Status.Disks = []replDiskStatus{{Source: "0", Error: "The receiving computer's drive is almost full."}}
	r = rdyEvaluate(in)
	if rdyFind(t, r, "destination").Status != rdyFail || r.Decision != rdyBlocked {
		t.Fatal("a full target was not blocked")
	}
}

func TestReadinessRevisionInvalidatesApprovalsAndExceptions(t *testing.T) {
	now := time.Date(2026, 12, 12, 22, 0, 0, 0, time.UTC)
	store := &rdyStore{path: filepath.Join(t.TempDir(), "readiness.json")}
	in := rdyTestInput(now)
	r := rdyEvaluate(in)
	if _, err := store.AddException(r, "latest-sync", "Ana", "Accepted by the owner", 2, now); err == nil {
		t.Fatal("a required check was excepted")
	}
	if _, err := store.AddException(r, "network", "", "short", 2, now); err == nil {
		t.Fatal("an exception without an owner was saved")
	}
	if _, err := store.AddException(r, "network", "Ana", "Same addresses on the same switch", 30, now); err == nil {
		t.Fatal("a 30-day exception was saved")
	}
	for _, id := range []string{"network", "services", "test-failover", "application", "rollback"} {
		if _, err := store.AddException(r, id, "Ana", "Reviewed with the client on the change call", 2, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Approve(r, "cutover", now); err != nil {
		t.Fatal(err)
	}
	in.Exceptions, in.Approval = store.For("a1", "j1", now)
	r = rdyEvaluate(in)
	if r.Decision != rdyReady || r.Open != 0 || rdyFind(t, r, "network").Status != rdyException || rdyFind(t, r, "authorization").Status != rdyPass {
		t.Fatalf("with exceptions: %s open %d", r.Decision, r.Open)
	}
	reviewed := r.Revision
	// Each material change makes a new revision: exceptions and approval no longer count.
	changes := map[string]func(*rdyInput){
		"target":   func(i *rdyInput) { i.View.Spec.Receiver.Address = "192.0.2.21:8770" },
		"drives":   func(i *rdyInput) { i.View.Spec.Disks[0].Target = "other.vhdx" },
		"services": func(i *rdyInput) { i.View.Spec.StopServices = []string{"W3SVC", "MSSQLSERVER"} },
		"network": func(i *rdyInput) {
			i.Plan = &vsPlan{Job: "j1", Network: []liveNICPair{{Settings: guestCaptureAdapter{}}}}
		},
		"dns": func(i *rdyInput) { i.DNS = &jdSettings{Enabled: true, HostName: "app01", NewAddress: "192.0.2.30/24"} },
	}
	for name, change := range changes {
		changed := in
		changed.View.Spec.Disks = append([]replDiskMap(nil), in.View.Spec.Disks...)
		change(&changed)
		cr := rdyEvaluate(changed)
		if cr.Revision == reviewed {
			t.Fatalf("%s did not change the revision", name)
		}
		if rdyFind(t, cr, "authorization").Status == rdyPass || (cr.Approval != nil && cr.Approval.Current) {
			t.Fatalf("%s kept the old approval", name)
		}
		if rdyFind(t, cr, "application").Status == rdyException {
			t.Fatalf("%s kept an old exception", name)
		}
		if err := rdyGate(cr, reviewed); err == nil {
			t.Fatalf("%s: confirming the old review was accepted", name)
		}
	}
	// Copy progress is not a material change.
	progressed := in
	progressed.View.Status.Rounds, progressed.View.Status.RecoveryPoint = 9, now
	if rdyEvaluate(progressed).Revision != reviewed {
		t.Fatal("copy progress changed the revision")
	}
	// Exceptions expire.
	later := now.Add(3 * 24 * time.Hour)
	in.Exceptions, _ = store.For("a1", "j1", later)
	in.Now, in.Checked = later, later
	if rdyEvaluate(in).Decision != rdyReview {
		t.Fatal("an expired exception still counted")
	}
	if err := store.RemoveException("a1", "j1", "network"); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessCutOverJobIsDone(t *testing.T) {
	now := time.Now().UTC()
	in := rdyTestInput(now)
	in.View.Status.State = replStateCutDone
	r := rdyEvaluate(in)
	if r.Decision != rdyDone || rdyGate(r, "") == nil {
		t.Fatalf("done: %s", r.Decision)
	}
}

// A round that fails after a cutover was scheduled holds the schedule: the
// agent does not cut over onto a copy whose latest attempt failed.
func TestScheduledCutoverHeldWhenARoundFailsAfterScheduling(t *testing.T) {
	agent, platform, clock, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	at := clock.Now().Add(30 * time.Minute)
	if err := agent.Schedule(id, &at); err != nil {
		t.Fatal(err)
	}
	platform.openFail = errors.New("shadow copy failed")
	clock.Add(6 * time.Minute)
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.Failures == 0 {
		t.Fatalf("the round did not fail: %+v", v.Status)
	}
	platform.openFail = nil
	clock.Add(25 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.State == replStateCutDone || view.Spec.CutoverAt != nil || len(platform.stopped) != 0 {
		t.Fatalf("the cutover ran after a failed round: %+v", view.Status)
	}
	held := false
	for _, alert := range agent.Alerts() {
		if alert.Kind == "cutover" && strings.Contains(alert.Text, "scheduled cutover was not started") {
			held = true
		}
	}
	if !held {
		t.Fatal("no alert said the scheduled cutover was held")
	}
	// Scheduled again after a good round, it runs.
	clock.Add(10 * time.Minute)
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.Failures != 0 {
		t.Fatalf("the round did not recover: %+v", v.Status)
	}
	at = clock.Now().Add(time.Minute)
	if err := agent.Schedule(id, &at); err != nil {
		t.Fatal(err)
	}
	clock.Add(2 * time.Minute)
	agent.Tick() // everything is compared first (rule 424)
	replWaitIdle(t, agent, id)
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateCutDone {
		t.Fatalf("the rescheduled cutover did not run: %+v", v.Status)
	}
}

// A bulk cutover from All jobs goes through the same readiness gate as
// the job's own Cut over button: a blocked job is refused and never asked
// to cut over, the rest go ahead.
func TestBulkCutoverRefusesABlockedJob(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	rows, _ := asBuild(asTestInput(now))
	agents := asFakeJobs{"a1": {}, "a2": {}, "a3": {}, "a4": {}}
	runner := &asRunner{jobs: agents, plans: &asFakePlans{}, waves: newASWaveStore(filepath.Join(t.TempDir(), "waves.json")), now: func() time.Time { return now }}
	runner.cutoverGate = func(ctx context.Context, c replAgentAPI, row asRow) error {
		if row.Name == "APP01" {
			return errors.New("the cutover is blocked until the required checks pass: latest sync (the last round failed)")
		}
		return nil
	}
	keys := []string{}
	for _, r := range rows {
		if r.Name == "APP01" || r.Name == "SQL01" {
			keys = append(keys, r.Key)
		}
	}
	results := runner.Run(context.Background(), asBulkRequest{Action: asActCutover, Keys: keys}, rows, nil)
	if len(agents["a1"].calls) != 0 {
		t.Fatalf("a blocked job must not be cut over: %v", agents["a1"].calls)
	}
	refused, done := 0, 0
	for _, r := range results {
		if r.OK {
			done++
		} else if strings.Contains(r.Text, "blocked") {
			refused++
		}
	}
	if refused != 1 || done != 1 || len(agents["a2"].calls) != 1 {
		t.Fatalf("results %+v, calls %v", results, agents["a2"].calls)
	}
}

// All jobs shows the same readiness as the job's page: a failed required
// check takes Cut over off the row, a stale one leaves it for the bulk
// gate to read again.
func TestAllJobsRowsCarryTheSharedReadiness(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	in := asTestInput(now)
	in.Readiness = map[string]rdyResult{"a1/j1": {Decision: rdyBlocked, Summary: "Not ready to cut over: 1 required check not passed.", Blockers: 1,
		Checks: []rdyCheck{{ID: "latest-sync", Required: true, Status: rdyFail, Fix: "Let a round finish."}}}}
	rows, _ := asBuild(in)
	app := asByName(rows)["APP01"]
	if app.Readiness == nil || app.Readiness.Decision != rdyBlocked || app.Readiness.Fix != "Let a round finish." || asHas(app, asActCutover) {
		t.Fatalf("a failed required check: %+v %v", app.Readiness, app.Actions)
	}
	in.Readiness["a1/j1"] = rdyResult{Decision: rdyBlocked, Blockers: 1, Checks: []rdyCheck{{ID: "latest-sync", Required: true, Status: rdyStale, Fix: "Refresh."}}}
	rows, _ = asBuild(in)
	if app = asByName(rows)["APP01"]; !asHas(app, asActCutover) || app.Readiness.Decision != rdyBlocked {
		t.Fatalf("stale evidence keeps the action for the bulk gate: %+v %v", app.Readiness, app.Actions)
	}
}

func TestReadinessPairedDriveProofAndNativeHold(t *testing.T) {
	x := newNativeLab()
	now := x.now
	in := rdyTestInput(now)
	in.Agent = x.r.Agent
	in.View.Spec = x.s.Job.Spec
	target := x.s.Target.Plan
	target.Pairs[0].LastOK = now.Add(-time.Minute)
	row := replTargetRow{ID: x.r.Target, Thumbprint: x.s.Target.Pin, Live: replTargetLive{Reachable: true, Checked: now.Add(-20 * time.Second), Info: &replTargetInfo{VolSyncPlan: target}}}
	in.useTarget(row)
	result := rdyEvaluate(in)
	if result.Blockers != 0 || rdyFind(t, result, "initial-copy").Status != rdyPass {
		t.Fatal("valid paired copy blocked", result)
	}
	rev := result.Revision
	x.must(t, "review")
	x.must(t, "apply")
	// Either endpoint's pause is enough, including a lost reply between saves.
	for _, onlySource := range []bool{false, true} {
		v := in
		if onlySource {
			v.Plan = nil
			v.View.Status.Native = x.s.Job.Status.Native
		}
		r := rdyEvaluate(v)
		d := rdyFind(t, r, "destination")
		if r.Copy.State != replStatePaused || r.Decision != rdyBlocked || d.Status != rdyFail || !strings.Contains(d.Fix, "Native copy status") || rdyGate(r, r.Revision) == nil {
			t.Fatal("reservation allowed cutover", r)
		}
	}
	report := rtEvaluate(target, x.s.Source, x.s.Target.Facts, now)
	if len(report.Drives) == 0 || report.Drives[0].Chosen != "paused" {
		t.Fatal("suggested file copying while held")
	}
	x.providerState = "healthy"
	x.must(t, "review-return")
	x.must(t, "return")
	if r := rdyEvaluate(in); r.Decision != rdyBlocked || rdyFind(t, r, "initial-copy").Status != rdyFail || rdyGate(r, rev) == nil {
		t.Fatal("initial copy was not invalidated", r)
	}
	target.Pairs[1].LastOK = now
	if r := rdyEvaluate(in); r.Blockers != 0 {
		t.Fatal("fresh comparison did not clear the checklist", r)
	}
	for _, problem := range []string{"unreachable", "missing", "old", "pin", "agent", "job", "unassigned", "unknown", "empty"} {
		t.Run(problem, func(t *testing.T) {
			v, row, p := in, row, *target
			row.Live.Info = &replTargetInfo{VolSyncPlan: &p}
			switch problem {
			case "unreachable":
				row.Live.Reachable = false
			case "missing":
				row.Live.Info = nil
			case "old":
				row.Live.Checked = now.Add(-rdyFreshFor - time.Second)
			case "pin":
				row.Thumbprint = strings.Repeat("1", 64)
			case "agent":
				p.Agent = "another"
			case "job":
				p.Job = "another"
			case "unknown":
				p.JobUnavailable = true
			case "empty":
				p.Pairs = nil
			case "unassigned":
				p.Pairs = []vsPair{{Letter: "D"}}
			}
			v.useTarget(row)
			r := rdyEvaluate(v)
			if r.Decision != rdyBlocked || r.Copy.State != "unknown" || rdyGate(r, rev) == nil {
				t.Fatal("stale or unrelated evidence accepted", r)
			}
		})
	}
}

// A server whose only drive is Windows, copied as a virtual disk (a
// domain controller, NEWDC1 in the 2026-12-21 lab): the target's plan has
// no file destination, and the job's disk copy proves the initial copy.
func TestReadinessAcceptsAWindowsDriveCopiedAsAVirtualDisk(t *testing.T) {
	now := time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)
	in := rdyTestInput(now)
	in.View.Spec.Receiver.Thumbprint = strings.Repeat("AB", 32)
	plan := &vsPlan{Agent: "a1", Job: "j1", SystemMethod: "vhdx", Pairs: []vsPair{{Letter: "C", System: true}}}
	row := replTargetRow{ID: "t1", Thumbprint: strings.Repeat("AB", 32), Live: replTargetLive{Reachable: true, Checked: now.Add(-20 * time.Second), Info: &replTargetInfo{VolSyncPlan: plan}}}
	in.useTarget(row)
	if in.TargetProblem != "" {
		t.Fatalf("a virtual disk Windows drive was not confirmed: %s", in.TargetProblem)
	}
	r := rdyEvaluate(in)
	if r.Blockers != 0 || rdyFind(t, r, "initial-copy").Status != rdyPass || rdyFind(t, r, "destination").Status != rdyPass {
		t.Fatalf("blocked: %+v", r)
	}
	// Without its first block copy it is not seeded.
	in.View.Status.InitialCopyAt, in.View.Status.Rounds = time.Time{}, 0
	if rdyFind(t, rdyEvaluate(in), "initial-copy").Status == rdyPass {
		t.Fatal("a disk that never finished a copy passed")
	}
	// Files: the same drive with no destination is still unconfirmed.
	in = rdyTestInput(now)
	in.View.Spec.Receiver.Thumbprint = strings.Repeat("AB", 32)
	files := *plan
	files.SystemMethod = "files"
	row.Live.Info = &replTargetInfo{VolSyncPlan: &files}
	in.useTarget(row)
	if in.TargetProblem == "" {
		t.Fatal("a files Windows drive without a destination was confirmed")
	}
	// A job with no disks (all drives as files) gets no credit either.
	in = rdyTestInput(now)
	in.View.Spec.Receiver.Thumbprint = strings.Repeat("AB", 32)
	in.View.Spec.Disks = nil
	row.Live.Info = &replTargetInfo{VolSyncPlan: plan}
	in.useTarget(row)
	if in.TargetProblem == "" {
		t.Fatal("a job without the disk copy was confirmed")
	}
}

// Rule 395: a refused account is named, not counted as a drive error.
func TestReadinessNamesARefusedAccount(t *testing.T) {
	now := time.Date(2026, 12, 22, 21, 0, 0, 0, time.UTC)
	in := rdyTestInput(now)
	in.Plan = &vsPlan{Source: "OLD01", User: `EXAMPLE\admin`, Pairs: []vsPair{{Letter: "D", Dest: `D:\`, State: "failed", LastOK: now, Error: "the account or password was refused by OLD01"}}}
	c := rdyFind(t, rdyEvaluate(in), "latest-sync")
	if c.Status != rdyFail || !strings.Contains(c.Detail, `OLD01 refused the account or password of the drive copies, EXAMPLE\admin`) || !strings.Contains(c.Fix, "Type the password") {
		t.Fatalf("%+v", c)
	}
	in.Plan.Pairs = append(in.Plan.Pairs, vsPair{Letter: "E", Dest: `E:\`, State: "failed", LastOK: now, Error: "the disk is full"})
	if c = rdyFind(t, rdyEvaluate(in), "latest-sync"); !strings.Contains(c.Detail, "2 disks or drives") {
		t.Fatalf("another error is hidden: %+v", c)
	}
}
