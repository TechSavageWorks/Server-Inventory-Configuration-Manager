package main

import (
	"strings"
	"testing"
	"time"
)

// Lab, 2026-12-23: the app said "Took 6:34 in 2 runs" and "Nothing was
// stopped" while the services were down for 28 minutes (rule 437).
func TestTheDowntimeCountsTheWaitBetweenTheRuns(t *testing.T) {
	at := time.Date(2026, 12, 23, 17, 14, 20, 0, time.UTC)
	job := func(state string, attempt, done int) replJobView {
		v := replJobView{}
		v.Spec.StopServices = []string{"MSSQLSERVER"}
		v.Status.State, v.Status.CutoverAttempt = state, attempt
		v.Status.ServiceStop = &replSvcProgress{Total: 2, Done: done, StartedAt: at}
		return v
	}
	path := t.TempDir() + "/livecut.json"
	var r lcRunner
	r.Attach(path, at)
	if err := r.Begin("a", "j", lcTestPlan(), at.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	// The stop list of an earlier cutover says nothing about this one.
	r.sawJob("a", "j", job(replStateCutover, 0, 2), at)
	if !r.View().DownSince.IsZero() {
		t.Fatal("counts before anything was stopped")
	}
	r.sawJob("a", "j", job(replStateCutover, 0, 1), at)
	r.sawJob("a", "other", job(replStateIdle, 0, 0), at.Add(time.Minute))
	r.sawJob("a", "j", job(replStateCutover, 1, 2), at.Add(2*time.Minute))
	if got := r.View().DownSince; !got.Equal(at) {
		t.Fatal("down since", got)
	}
	// The receiver restarts: the record still says so, and Continue keeps it.
	var again lcRunner
	again.Attach(path, at.Add(5*time.Minute))
	v := again.View()
	if v.Running || !v.DownSince.Equal(at) || !strings.Contains(v.Error, "have been stopped since "+uiWhen(at)) {
		t.Fatalf("after the restart: %+v", v)
	}
	plan := lcTestPlan()
	plan.User = `OLD01\Administrator`
	why := lcPasswordWaits(lcPasswordNeeded(plan, false, false, false), lcDownCarried(v, "a", "j"))
	if strings.Contains(why, "Nothing was stopped") || !strings.Contains(why, "stopped since "+uiWhen(at)+". The cutover waits") || !strings.HasPrefix(why, "Type the password of ") {
		t.Fatal(why)
	}
	if err := again.Begin("a", "j", lcTestPlan(), at.Add(15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	done := job(replStateCutDone, 0, 2)
	done.Status.CutoverAt = at.Add(7 * time.Minute)
	again.sawJob("a", "j", done, at.Add(16*time.Minute))
	if got := again.View().DownSince; !got.Equal(at) {
		t.Fatal("Continue lost when the services stopped:", got)
	}
	// Nothing known here: the old server's own times count.
	if got := lcDownFrom(time.Time{}, done, at.Add(16*time.Minute)); !got.Equal(at) {
		t.Fatal(got)
	}
	rows := acDowntimeRows(again.View(), "a", "j", true, at.Add(28*time.Minute+32*time.Second))
	if len(rows) != 1 || !strings.Contains(rows[0].Evidence, lcDurationText(28*60+32)) {
		t.Fatal(rows)
	}
	if len(acDowntimeRows(again.View(), "a", "j", false, at)) != 0 {
		t.Fatal("a downtime although the services do not run")
	}
	// Rolled back on the old server: its services run again.
	again.sawJob("a", "j", job(replStateIdle, 0, 2), at.Add(20*time.Minute))
	if !again.View().DownSince.IsZero() {
		t.Fatal("still down after the services started again")
	}
}
