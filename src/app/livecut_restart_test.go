package main

import (
	"strings"
	"testing"
	"time"
)

// With the restart left to a person, a move of Windows as files stops after
// Prepare like a disk copy does, and Restart runs the one step that is left
// (rule 478).
func TestLiveCutoverWaitsForAPersonsRestart(t *testing.T) {
	for _, method := range []string{"files", "vhdx"} {
		plan := lcTestPlan()
		plan.SystemMethod, plan.Restart = method, false
		for _, s := range lcSteps(plan) {
			if s.ID == "restart" {
				t.Fatalf("%s: restarts although nobody asked for it", method)
			}
		}
		var r lcRunner
		if err := r.AddRestart("a1", "j1"); err == nil {
			t.Fatal("nothing was cut over")
		}
		if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := r.AddRestart("a1", "j1"); err == nil {
			t.Fatal("it still runs")
		}
		f := &lcFake{}
		r.Run(f, func(string) {}, time.Now)
		v, before := r.View(), len(f.calls)
		if !lcWaitsForRestart(v) || strings.Contains(strings.Join(f.calls, " "), "restart") {
			t.Fatalf("%s: view %+v calls %v", method, v, f.calls)
		}
		if err := r.AddRestart("a1", "other"); err == nil {
			t.Fatal("another job's restart")
		}
		if err := r.AddRestart("a1", "j1"); err != nil {
			t.Fatal(err)
		}
		if lcWaitsForRestart(r.View()) || r.AddRestart("a1", "j1") == nil {
			t.Fatal("a second press started a second restart")
		}
		r.Run(f, func(string) {}, time.Now)
		v = r.View()
		last := v.Steps[len(v.Steps)-1]
		if got := f.calls[before:]; len(got) != 1 || got[0] != "restart" || !v.Done || last.ID != "restart" || last.State != "done" || !v.Started.Equal(r.View().Started) {
			t.Fatalf("%s: calls %v view %+v", method, f.calls[before:], v)
		}
	}
	if lcWaitsForRestart(&lcView{Done: true, RolledBack: time.Now(), Steps: []lcStep{{ID: "prepare", State: "done"}}}) {
		t.Fatal("rolled back")
	}
}

func TestLiveCutoverReportsAgainAfterRestart(t *testing.T) {
	var reports lcReports
	v := &lcView{Started: time.Now(), Done: true}
	reports.Fetched("192.0.2.9:5000", v)
	if !reports.Told(v.Started) {
		t.Fatal("it has the report")
	}
	reports.Again(v.Started)
	if reports.Told(v.Started) {
		t.Fatal("the cutover runs on, so that was not its last report")
	}
}

// All servers says that a prepared target waits, instead of "nothing more
// runs for this job".
func TestAllServersSayThatThePreparedTargetWaits(t *testing.T) {
	cut := func() *lcView {
		return &lcView{Agent: "a1", Job: "j1", Done: true, Armed: true, Steps: []lcStep{{ID: "prepare", State: "done"}}}
	}
	for name, c := range map[string]struct {
		change func(*lcView)
		want   bool
	}{
		"waits":        {func(*lcView) {}, true},
		"not armed":    {func(v *lcView) { v.Armed = false }, false},
		"set back":     {func(v *lcView) { v.Armed, v.Disarmed = false, true }, true},
		"restarted":    {func(v *lcView) { v.Steps = append(v.Steps, lcStep{ID: "restart", State: "done"}) }, false},
		"another job":  {func(v *lcView) { v.Job = "j2" }, false},
		"rolled back":  {func(v *lcView) { v.RolledBack = time.Now() }, false},
		"still copies": {func(v *lcView) { v.Running = true }, false},
	} {
		rows, v := []asRow{{Kind: asKindJob, Agent: "a1", Job: "j1", State: asCutOver}}, cut()
		c.change(v)
		asNoteRestart(rows, v)
		if rows[0].RestartReady != c.want || strings.Contains(rows[0].Reason, "choose Restart") != c.want {
			t.Errorf("%s: %+v", name, rows[0])
		}
	}
	asNoteRestart(nil, nil)
}

// A failover that only prepared this computer waits for the same restart,
// also after the application was started again (rule 702).
func TestAFailoverWaitsForAPersonsRestart(t *testing.T) {
	dir := t.TempDir()
	r := lcRunner{file: dir + "/cut.json"}
	if r.Failover("j1") {
		t.Fatal("nothing ran")
	}
	if err := r.BeginFailover("a1", "j1", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := &lcFake{}
	r.Run(f, func(string) {}, time.Now)
	if v := r.View(); !lcWaitsForRestart(v) || !r.Failover("j1") || r.Failover("other") {
		t.Fatalf("view %+v calls %v", v, f.calls)
	}
	before := len(f.calls)
	if err := r.AddRestart("a1", "j1"); err != nil {
		t.Fatal(err)
	}
	r.Run(f, func(string) {}, time.Now)
	v := r.View()
	if got := f.calls[before:]; len(got) != 1 || got[0] != "restart" || !v.Done || lcWaitsForRestart(v) {
		t.Fatalf("calls %v view %+v", f.calls[before:], v)
	}
	if err := r.Begin("a1", "j1", lcTestPlan(), time.Now()); err != nil || r.Failover("j1") {
		t.Fatal("a cutover is no failover", err)
	}
}
