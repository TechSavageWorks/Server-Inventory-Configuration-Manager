package main

import (
	"testing"
	"time"
)

func TestCutoverEstimateAddsApplicationStages(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	m := mhMigration{ID: "job:a|j", Kind: "agent", Name: "APP01", SyncCount: 3, LastSyncAt: now.Add(-10 * time.Minute)}
	plain := ceEstimateMigration(m, ceContext{}, ceOptions{Restart: ceBoolPtr(true)}, now)
	assertValidCutoverEstimate(t, plain)
	if len(plain.Phases[3].Substeps) != 0 {
		t.Fatalf("a job without services gained stages: %+v", plain.Phases[3])
	}
	job := &replJobView{Spec: replJobSpec{StopServices: []string{"MSSQLSERVER", "SQLSERVERAGENT", "W3SVC"}}}
	est := ceEstimateMigration(m, ceContext{AgentJob: job}, ceOptions{Restart: ceBoolPtr(true)}, now)
	assertValidCutoverEstimate(t, est)
	p := est.Phases[3]
	if len(p.Substeps) != 3 || p.Substeps[0].ID != "restart" || p.Substeps[1].ID != "app_start" || p.Substeps[2].ID != "app_check" {
		t.Fatalf("stages %+v", p.Substeps)
	}
	if p.Substeps[1].Seconds != 2*ceAppStartHeavySec+ceAppStartSec || p.Substeps[2].Seconds != ceAppCheckBaseSec+ceAppCheckSQLSec {
		t.Fatalf("baseline stages %+v", p.Substeps)
	}
	if p.Seconds != plain.Phases[3].Seconds+p.Substeps[1].Seconds+p.Substeps[2].Seconds {
		t.Fatalf("phase %d total %d, plain %d/%d", p.Seconds, est.TotalSeconds, plain.Phases[3].Seconds, plain.TotalSeconds)
	}
	if p.Substeps[0].Seconds != plain.Phases[3].Seconds {
		t.Fatalf("restart stage %d, want %d", p.Substeps[0].Seconds, plain.Phases[3].Seconds)
	}

	m.AppReady = []mhAppReady{{CutoverID: "c1", StartSeconds: 47, CheckSeconds: 12.2}}
	measured := ceEstimateMigration(m, ceContext{AgentJob: job}, ceOptions{Restart: ceBoolPtr(true)}, now)
	assertValidCutoverEstimate(t, measured)
	s := measured.Phases[3].Substeps
	if s[1].Seconds != 47 || s[1].Source != "measured" || s[2].Seconds != 13 || s[2].Source != "measured" {
		t.Fatalf("measured stages %+v", s)
	}

	off := ceEstimateMigration(m, ceContext{AgentJob: job}, ceOptions{Restart: ceBoolPtr(false)}, now)
	if off.Phases[3].Applicable || off.Phases[3].Seconds != 0 || len(off.Phases[3].Substeps) != 0 {
		t.Fatalf("no restart still counted applications: %+v", off.Phases[3])
	}
}

func TestAfterCutoverChecksMeasureApplicationStart(t *testing.T) {
	restart := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	m := mhMigration{Cutovers: []mhCutoverRun{{ID: "c1", Status: "done", FinishedAt: restart.Add(5 * time.Second), Phases: []mhCutoverPhase{
		{ID: mhPhaseRebootDest, StartedAt: restart, DurationSeconds: 5, Status: "done"},
	}}}}
	// Checks began 200 s after the restart and took 20 s. The estimate
	// already counts the 120 s boot, which leaves 80 s for the applications.
	r, ok := mhAppReadyFor(m, restart.Add(220*time.Second), 20, 2)
	if !ok || r.CutoverID != "c1" || r.StartSeconds != 80 || r.CheckSeconds != 20 || r.Services != 2 {
		t.Fatalf("measurement %+v %v", r, ok)
	}
	m.AppReady = append(m.AppReady, r)
	if _, ok := mhAppReadyFor(m, restart.Add(400*time.Second), 20, 2); ok {
		t.Fatal("measured the same cutover twice")
	}
	m.AppReady = nil
	if _, ok := mhAppReadyFor(m, restart.Add(3*time.Hour), 20, 2); ok {
		t.Fatal("a check hours later counted as application start")
	}
	if r, ok := mhAppReadyFor(m, restart.Add(60*time.Second), 10, 2); !ok || r.StartSeconds != 0 {
		t.Fatalf("a fast start went negative: %+v %v", r, ok)
	}
	if _, ok := mhAppReadyFor(mhMigration{}, restart, 10, 0); ok {
		t.Fatal("measured without a cutover")
	}

	store := newMHStore(t.TempDir())
	meta := mhMigrationMeta{ID: "job:a1|j1", Kind: "agent", Name: "APP01", Source: "APP01", AgentID: "a1", JobID: "j1", State: "active"}
	if err := store.RecordCutover(meta, mhCutoverRun{ID: "c1", Status: "done", StartedAt: restart.Add(-time.Minute), FinishedAt: restart.Add(5 * time.Second), Phases: m.Cutovers[0].Phases}); err != nil {
		t.Fatal(err)
	}
	if !store.RecordAppReady("a1", "j1", restart.Add(220*time.Second), 20, 2) || store.RecordAppReady("a1", "j1", restart.Add(300*time.Second), 20, 2) {
		t.Fatal("the store did not record exactly once")
	}
	got, _ := store.Find("", "a1", "j1", "", "", "")
	if got == nil || len(got.AppReady) != 1 || got.AppReady[0].StartSeconds <= 0 {
		t.Fatalf("stored %+v", got)
	}
	if !acAppsReady(acFacts{Answered: true, Services: map[string]string{"mssqlserver": "Running"}}, []string{"MSSQLSERVER"}) ||
		acAppsReady(acFacts{Answered: true, Services: map[string]string{"mssqlserver": "Stopped"}}, []string{"MSSQLSERVER"}) ||
		acAppsReady(acFacts{}, nil) {
		t.Fatal("acAppsReady")
	}
}
