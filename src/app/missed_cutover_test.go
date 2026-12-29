package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 408: a cutover whose time passed while the application was closed
// waits for a person; one that comes due while it is open starts as before.

func missedPlan(t *testing.T, target *mbFakeTarget, late time.Duration) (*mbRunner, *mbPlan, *time.Time) {
	t.Helper()
	runner, now := mbTestRunner(t, target)
	plan, err := runner.Create("P", "vc", mbSettings{Concurrency: 2}, mbVMs("app01"))
	if err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	mbWaitIdle(runner)
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// The application is closed, and opened again after the time.
	*now = now.Add(time.Hour + late)
	if err := runner.Load(); err != nil {
		t.Fatal(err)
	}
	return runner, runner.plans[0], now
}

func TestPlanCutoverMissedWhileClosedAsksFirst(t *testing.T) {
	target := &mbFakeTarget{}
	runner, plan, now := missedPlan(t, target, 3*time.Hour)
	runner.Sweep()
	mbWaitIdle(runner)
	if len(target.created) != 0 {
		t.Fatalf("a missed cutover ran by itself: %v", target.created)
	}
	views, _, _ := runner.View()
	vm := views[0].VMs[0]
	if vm.CutoverMissed.IsZero() || !vm.CutoverAt.IsZero() {
		t.Fatalf("the missed time is not kept: %+v", vm.mbVM)
	}
	row := asPlanRow(views[0], vm, *now)
	if !strings.Contains(row.CutoverMissed, "was not started") || !strings.Contains(strings.Join(row.Actions, " "), asActResumeCut) || !strings.Contains(strings.Join(row.Actions, " "), asActCancelCut) {
		t.Fatalf("the row must offer both: %q %v", row.CutoverMissed, row.Actions)
	}
	if err := runner.ResumeCutover(plan.ID, "vm-app01"); err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	mbWaitIdle(runner)
	views, _, _ = runner.View()
	if len(target.created) != 1 || !views[0].VMs[0].CutoverMissed.IsZero() {
		t.Fatalf("Cut over now did not cut over: %v %+v", target.created, views[0].VMs[0].mbVM)
	}
}

// Upgrade check, 2026-12-23: 3.6.44 opened again after this version must not
// find the held time in the plan file and start it.
func TestAHeldPlanCutoverIsSavedAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plans.json")
	due := time.Now().UTC().Add(-3 * time.Hour)
	raw, _ := json.Marshal([]*mbPlan{{ID: "p1", Name: "Wave 1", VMs: []*mbVM{{ID: "vm-1", Name: "APP01", State: mbReady, Seeded: true, CutoverAt: due}}}})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r := &mbRunner{path: path, now: time.Now}
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	saved := []*mbPlan{}
	raw, _ = os.ReadFile(path)
	if err := json.Unmarshal(raw, &saved); err != nil || len(saved) != 1 || !saved[0].VMs[0].CutoverAt.IsZero() || !saved[0].VMs[0].CutoverMissed.Equal(due) {
		t.Fatalf("%v %s", err, raw)
	}
}

func TestPlanMissedCutoverCanBeCleared(t *testing.T) {
	target := &mbFakeTarget{}
	runner, plan, _ := missedPlan(t, target, 3*time.Hour)
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if vm := runner.plans[0].VMs[0]; !vm.CutoverMissed.IsZero() || !vm.CutoverAt.IsZero() {
		t.Fatalf("not cleared: %+v", vm)
	}
	if err := runner.ResumeCutover(plan.ID, "vm-app01"); err == nil {
		t.Fatal("a cleared time must not start a cutover")
	}
}

func TestPlanCutoverALittleLateStillStarts(t *testing.T) {
	target := &mbFakeTarget{}
	runner, _, _ := missedPlan(t, target, 10*time.Minute)
	runner.Sweep()
	mbWaitIdle(runner)
	if len(target.created) != 1 {
		t.Fatalf("a cutover 10 minutes late should start: %v", target.created)
	}
}

// A cutover that stops before the old server is shut down keeps its reason on
// the row after the next copy round, which works again (rule 605).
func TestAStoppedCutoverKeepsItsReasonAfterTheNextRound(t *testing.T) {
	target := &mbFakeTarget{refuse: map[string]error{}}
	runner, now := mbTestRunner(t, target)
	plan, err := runner.Create("P", "vc", mbSettings{Concurrency: 2}, mbVMs("app01"))
	if err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	mbWaitIdle(runner)
	target.refuse["app01"] = errors.New("a disk of the old VM is larger now")
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now); err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	mbWaitIdle(runner)
	vm := mbFindVM(runner.plans[0], "vm-app01")
	if vm.State != mbFailed || !vm.CutoverMissed.IsZero() {
		t.Fatalf("the refused cutover: %+v", vm)
	}
	delete(target.refuse, "app01")
	*now = now.Add(24 * time.Hour)
	runner.Sweep()
	mbWaitIdle(runner)
	if vm.State != mbReady || vm.CutoverMissed.IsZero() {
		t.Fatalf("after the next round the reason is gone: %+v", vm)
	}
	views, _, _ := runner.View()
	row := asPlanRow(views[0], views[0].VMs[0], *now)
	if !strings.Contains(row.CutoverMissed, "stopped before the old server was shut down: a disk of the old VM is larger now. ") || !strings.Contains(strings.Join(row.Actions, " "), asActResumeCut) {
		t.Errorf("the row: %q %v", row.CutoverMissed, row.Actions)
	}
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if !vm.CutoverMissed.IsZero() {
		t.Error("the reason can't be cleared")
	}
	*now = now.Add(24 * time.Hour)
	runner.Sweep()
	mbWaitIdle(runner)
	if !vm.CutoverMissed.IsZero() {
		t.Error("the cleared reason came back")
	}
}

// A cutover that can't run is refused when asked for now, and one that waited
// too long asks again instead of starting when the reason ends (rule 501).
func TestPlanCutoverThatCouldNotStartAsksAgain(t *testing.T) {
	target := &mbFakeTarget{}
	runner, now := mbTestRunner(t, target)
	plan, err := runner.Create("P", "vc", mbSettings{Concurrency: 2}, mbVMs("app01"))
	if err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	mbWaitIdle(runner)
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	ready := "sign in first"
	runner.ready = func(*mbPlan) string { return ready }
	if err := runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now); err == nil || !strings.Contains(err.Error(), "sign in first") {
		t.Fatalf("a cutover that cannot run was accepted: %v", err)
	}
	*now = now.Add(time.Hour + 5*time.Minute)
	runner.Sweep()
	vm := mbFindVM(runner.plans[0], "vm-app01")
	if vm.CutoverAt.IsZero() {
		t.Fatal("a cutover 5 minutes late was held already")
	}
	*now = now.Add(20 * time.Minute)
	runner.Sweep()
	if !vm.CutoverAt.IsZero() || vm.CutoverMissed.IsZero() {
		t.Fatalf("a cutover that waited 25 minutes was not held: %+v", vm)
	}
	if err := runner.ResumeCutover(plan.ID, "vm-app01"); err == nil {
		t.Fatal("Cut over now was accepted while the plan cannot run")
	}
	ready = ""
	runner.Sweep()
	mbWaitIdle(runner)
	if len(target.created) != 0 {
		t.Fatalf("the cutover started by itself once the plan could run: %v", target.created)
	}
	if err := runner.ResumeCutover(plan.ID, "vm-app01"); err != nil {
		t.Fatal(err)
	}
	runner.Sweep()
	mbWaitIdle(runner)
	if len(target.created) != 1 {
		t.Fatalf("Cut over now did not start the cutover: %v", target.created)
	}
}

func missedSQL(t *testing.T) (*sqlTestEnv, *sqlDB) {
	t.Helper()
	e := newSQLTestEnv(t)
	e.create(t, sqlDBInput{Name: "Small", Method: sqlMethodBackup})
	d := e.r.plans[0].Databases[0]
	d.CutoverAt = e.now.Add(time.Hour)
	return e, d
}

func sqlDueKinds(r *sqlRunner, now time.Time) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	kinds := []string{}
	for _, w := range r.dueLocked(now) {
		if w.kind == "cutover" {
			kinds = append(kinds, w.kind)
		}
	}
	return strings.Join(kinds, ",")
}

func TestSQLCutoverMissedWhileClosedAsksFirst(t *testing.T) {
	e, d := missedSQL(t)
	at := d.CutoverAt
	e.r.mu.Lock()
	err := e.r.saveLocked()
	e.r.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for _, late := range []time.Duration{10 * time.Minute, 3 * time.Hour} {
		want := map[bool]string{true: "cutover"}[late < cutoverMissedAfter]
		now := at.Add(late)
		r := newSQLRunner(e.r.path)
		r.now = func() time.Time { return now }
		if err := r.Load(); err != nil {
			t.Fatal(err)
		}
		if got := sqlDueKinds(r, now); got != want {
			t.Fatalf("%s late: due %q, want %q", late, got, want)
		}
		got := r.plans[0].Databases[0]
		if missed := want == ""; missed != got.CutoverMissed.Equal(at) || missed != got.CutoverAt.IsZero() {
			t.Fatalf("%s late: %+v", late, got)
		}
		if want == "" {
			if err := r.Unschedule(r.plans[0].ID, []string{"Small"}); err != nil || !got.CutoverMissed.IsZero() {
				t.Fatalf("the missed time was not cleared: %v %+v", err, got)
			}
		}
	}
}

// A held old database: the cutover did start, so nothing speaks of a missed
// time, also in a plan saved by an older version (rule 561).
func TestSQLHeldDatabaseHasNoMissedCutover(t *testing.T) {
	for _, held := range []string{sqlHeldUnsure, "restoring", sqlBackupReview} {
		for _, older := range []bool{false, true} {
			e, d := missedSQL(t)
			at := d.CutoverAt
			e.r.mu.Lock()
			d.State, d.Error, d.SourceHeld = sqlFailed, "The cutover failed. Choose Roll back.", held
			if older {
				d.CutoverMissed, d.CutoverAt = at, time.Time{}
			}
			err := e.r.saveLocked()
			e.r.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			now := at.Add(3 * time.Hour)
			r := newSQLRunner(e.r.path)
			r.now = func() time.Time { return now }
			if err := r.Load(); err != nil {
				t.Fatal(err)
			}
			if got := r.View()[0].Databases[0]; !got.CutoverMissed.IsZero() || !got.CutoverAt.IsZero() || got.SourceHeld != held || got.State != sqlFailed || got.Error == "" {
				t.Errorf("%s, older %v: %+v", held, older, got)
			}
		}
	}
}

func TestSQLPauseHoldsAScheduledCutover(t *testing.T) {
	e, d := missedSQL(t)
	at, p := d.CutoverAt, e.r.plans[0]
	if got := sqlDueKinds(e.r, at.Add(time.Minute)); got != "cutover" {
		t.Fatalf("a due cutover must start: %q", got)
	}
	p.Paused = true
	if got := sqlDueKinds(e.r, at.Add(time.Minute)); got != "" || !d.CutoverAt.Equal(at) {
		t.Fatalf("a paused plan cut over: %q %+v", got, d)
	}
	if got := sqlDueKinds(e.r, at.Add(time.Hour)); got != "" || !d.CutoverMissed.Equal(at) {
		t.Fatalf("a cutover held past its time must ask: %q %+v", got, d)
	}
	p.Paused = false
	if got := sqlDueKinds(e.r, at.Add(2*time.Hour)); got != "" {
		t.Fatalf("resuming started a missed cutover: %q", got)
	}
	// A person's press still cuts over while the plan is paused.
	p.Paused = true
	d.CutoverAt, d.CutoverPressed = at, true
	if got := sqlDueKinds(e.r, at.Add(time.Minute)); got != "cutover" {
		t.Fatalf("Cut over pressed on a paused plan did nothing: %q", got)
	}
}

func TestDCScheduleMissedWhileClosedIsNotRunLate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dc.json")
	at := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	raw := `[{"id":"d1","name":"HQ","steps":{},"schedule":{"phase":"retire","at":"` + at.Format(time.RFC3339) + `"}}]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	for late, kept := range map[time.Duration]bool{5 * time.Minute: true, time.Hour: false} {
		r := newDCRunner(path, nil)
		r.now = func() time.Time { return at.Add(late) }
		if err := r.Load(); err != nil {
			t.Fatal(err)
		}
		if p := r.plans[0]; (p.Schedule != nil) != kept || !kept && !strings.Contains(p.Note, "did not start") {
			t.Fatalf("%s late: %+v %q", late, p.Schedule, p.Note)
		}
	}
}

// Rule 409: the old VM of a cutover from before the update waits for a press.
func TestMoveSharedOldVMOfAnOlderCutoverWaitsForAPress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Replication", "since.json")
	since := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	if got := msReadSince(path, since); !got.Equal(since) {
		t.Fatalf("first start: %v", got)
	}
	if got := msReadSince(path, since.Add(48*time.Hour)); !got.Equal(since) {
		t.Fatalf("the first start is not kept: %v", got)
	}
	plan := msTestPlan()
	plan.DisconnectSource = true
	groups := planGroupFile{Members: map[string]string{asKey(asKindJob, "a1", "j1"): "p1"}}
	job := msNewJob("a1", "j1", "APP01", replStateCutDone)
	job.Job.Status.CutoverAt = since.Add(-30 * 24 * time.Hour)
	work := msOldVMWork(groups, []mbPlanView{{ID: "p1", Name: "Wave 1", Settings: plan}}, []msJob{job})
	if len(work) != 1 || msOldVMByItself(work[0], msOldVMRecord{}, since) {
		t.Fatalf("an old cutover's VM is changed by itself: %+v", work)
	}
	if !msOldVMByItself(work[0], msOldVMRecord{Pressed: true}, since) || !msOldVMByItself(work[0], msOldVMRecord{Disconnected: true}, since) {
		t.Fatal("a press, or a change already begun, must carry on")
	}
	work[0].CutoverAt = since.Add(time.Hour)
	if !msOldVMByItself(work[0], msOldVMRecord{}, since) {
		t.Fatal("a cutover after the update follows its plan by itself")
	}
	work[0].CutoverAt = time.Time{}
	if msOldVMByItself(work[0], msOldVMRecord{}, since) {
		t.Fatal("a cutover without a time counts as older")
	}
	rows := []asRow{{Kind: asKindJob, Agent: "a1", Job: "j1", State: asCutOver}, {Kind: asKindJob, Agent: "a2", Job: "j2", State: asCutOver}}
	msNoteOldVMs(rows, map[string]msOldVMWaits{"a1|j1": {VM: "APP01", Fix: mbOldVMFixName(true, true)}})
	if rows[0].OldVM != "APP01" || strings.Join(rows[0].Actions, "") != asActOldVM || rows[1].OldVM != "" {
		t.Fatalf("rows %+v", rows)
	}
}

func TestAMissedLiveCutoverIsOneOpenAlert(t *testing.T) {
	at := time.Date(2026, 12, 23, 2, 5, 0, 0, time.UTC)
	job := replJobView{Spec: replJobSpec{ID: "j1", Name: "APP01"}}
	if _, ok := lcMissedAlert(nil, job); ok {
		t.Fatal("an alert without a time")
	}
	timed := &lcTimed{Agent: "a1", Job: "j1", At: at}
	if _, ok := lcMissedAlert(timed, job); ok {
		t.Fatal("an alert for a time that is still to come")
	}
	timed.Missed, timed.Problem = at.Add(15*time.Minute), "the old server's agent did not answer"
	alert, ok := lcMissedAlert(timed, job)
	if !ok || alert.Job != "j1" || alert.Cleared || !alert.Time.Equal(timed.Missed) || !strings.Contains(alert.Text, "was not started: the old server's agent did not answer") {
		t.Fatalf("alert %+v", alert)
	}
	job.Status.State = replStateCutDone
	if _, ok := lcMissedAlert(timed, job); ok {
		t.Fatal("a server that is cut over keeps no alert")
	}
}

// A database whose cutover waited too long for a sign-in asks again (rule 501).
func TestSQLCutoverWaitingForASignInAsksAgain(t *testing.T) {
	e, d := missedSQL(t)
	at, ready := d.CutoverAt, "sign in first"
	e.r.ready = func(*sqlPlan) string { return ready }
	if got := sqlDueKinds(e.r, at.Add(10*time.Minute)); got != "" || !d.CutoverMissed.IsZero() {
		t.Fatalf("10 minutes late: due %q, %+v", got, d)
	}
	sqlDueKinds(e.r, at.Add(20*time.Minute))
	ready = ""
	if got := sqlDueKinds(e.r, at.Add(21*time.Minute)); got != "" || !d.CutoverMissed.Equal(at) {
		t.Fatalf("the cutover started by itself after the sign-in: due %q, %+v", got, d)
	}
}
