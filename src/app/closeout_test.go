package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func coFixture() (mhMigration, time.Time) {
	t0 := time.Date(2026, 12, 1, 22, 0, 0, 0, time.UTC)
	cutStart := t0.Add(48 * time.Hour)
	m := mhMigration{ID: "m1", Kind: "replication", Name: "FS01", Source: "FS01", Target: "FS01-NEW", AgentID: "agent-7", JobID: "job-3", Method: "block",
		CreatedAt: t0, SyncCount: 12, FailedSyncCount: 1, TotalBytesTransferred: 5 << 30,
		Syncs: []mhSyncRun{
			{Seq: 1, Kind: "initial", StartedAt: t0.Add(time.Minute), FinishedAt: t0.Add(3 * time.Hour), Status: "ok", BytesTransferred: 4 << 30},
			{Seq: 5, Kind: "sync", StartedAt: t0.Add(20 * time.Hour), FinishedAt: t0.Add(20*time.Hour + time.Minute), Status: "failed", Errors: []mhError{{Message: "the target refused the write"}}},
		},
		Cutovers: []mhCutoverRun{{ID: "c1", StartedAt: cutStart, FinishedAt: cutStart.Add(40 * time.Minute), Status: "done", Mode: "Live",
			Phases: []mhCutoverPhase{
				{ID: mhPhaseFinalCopySource, Title: mhTitleFinalCopySource, StartedAt: cutStart, FinishedAt: cutStart.Add(10 * time.Minute), DurationSeconds: 600, Status: "done"},
				{ID: mhPhaseTurnOffSource, Title: mhTitleTurnOffSource, StartedAt: cutStart.Add(10 * time.Minute), FinishedAt: cutStart.Add(15 * time.Minute), DurationSeconds: 300, Status: "done"},
				{ID: mhPhaseFinalCopyDest, Title: mhTitleFinalCopyDest, StartedAt: cutStart.Add(15 * time.Minute), FinishedAt: cutStart.Add(25 * time.Minute), DurationSeconds: 600, Status: "done"},
				{ID: mhPhaseRebootDest, Title: mhTitleRebootDest, StartedAt: cutStart.Add(25 * time.Minute), FinishedAt: cutStart.Add(37 * time.Minute), DurationSeconds: 720, Status: "done"},
			}}},
	}
	return m, cutStart
}

func TestCloseoutBuildsBothReportsFromOneRecord(t *testing.T) {
	m, cutStart := coFixture()
	approvals := []rdyApproval{
		{Agent: "agent-7", Job: "job-3", Revision: "rev-old", Action: "cutover", Decision: "review", At: cutStart.Add(-72 * time.Hour)},
		{Agent: "agent-7", Job: "job-3", Revision: "rev-abc123", Action: "cutover", Decision: "review", Open: []string{"application"}, At: cutStart.Add(-10 * time.Second),
			Forecast: &rdyForecast{Seconds: 1500, MinSeconds: 1200, MaxSeconds: 1800}},
	}
	exceptions := []rdyExcept{
		{Agent: "agent-7", Job: "job-3", Check: "application", Owner: "Pat Example", Reason: "App owner checks from a client after the move", Created: cutStart.Add(-2 * time.Hour), Expires: cutStart.Add(5 * 24 * time.Hour)},
		{Agent: "agent-7", Job: "job-3", Check: "test-failover", Owner: "Pat Example", Reason: "No test window this week", Created: cutStart.Add(-30 * time.Hour), Expires: cutStart.Add(24 * time.Hour), Withdrawn: cutStart.Add(-20 * time.Hour)},
	}
	r := coBuild(coInput{Migration: m, Approvals: approvals, Exceptions: exceptions, Now: cutStart.Add(2 * time.Hour)})
	if r.Outcome != "done" || !r.Outage.Known || r.Outage.Seconds != 27*60 {
		t.Fatalf("outage from turn-off start to production must be 27 min: %+v", r.Outage)
	}
	if r.Approval == nil || r.Approval.Revision != "rev-abc123" || r.Outage.Forecast == nil || r.Outage.Forecast.Seconds != 1500 {
		t.Fatalf("the approval that started this cutover, with its frozen forecast, must be used: %+v", r.Approval)
	}
	if len(r.Exceptions) != 1 || r.Exceptions[0].Check != "application" || len(r.Other) != 1 {
		t.Fatalf("only the exception in force at cutover counts; the withdrawn one is history: %+v / %+v", r.Exceptions, r.Other)
	}
	if got := coVersusForecast(r.Outage); got != "Within the planned range." {
		t.Fatalf("27 min against 20 to 30 min: %q", got)
	}
	tech := srDocText(coTechnicalDoc(r))
	for _, want := range []string{"rev-abc123", "Application validation", "the target refused the write", "Turn off source", "Within the planned range.", "Client access"} {
		if !strings.Contains(tech, want) {
			t.Errorf("technical record lacks %q", want)
		}
	}
	client := coClientDoc(r)
	text := srDocText(client)
	for _, want := range []string{"unavailable for 27 min 0 s", "Accepted risks", "App owner checks from a client", "Move approved", "Old server stopped serving", "New server in production"} {
		if !strings.Contains(text, want) {
			t.Errorf("client summary lacks %q", want)
		}
	}
	for _, leak := range []string{"rev-abc123", "agent-7", "the target refused the write", "No test window", "Turn off source", "revision"} {
		if strings.Contains(text, leak) {
			t.Errorf("client summary must not show %q", leak)
		}
	}
	dir := t.TempDir()
	recordPath, summaryPath, err := coWrite(dir, r, "3.5.90")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{recordPath, summaryPath} {
		base := strings.TrimSuffix(p, ".html")
		for _, ext := range []string{".html", ".docx", ".pdf"} {
			if info, err := os.Stat(base + ext); err != nil || info.Size() == 0 {
				t.Errorf("%s%s was not written", filepath.Base(base), ext)
			}
		}
	}
	again, _, err := coWrite(dir, r, "3.5.90")
	if err != nil || again == recordPath {
		t.Fatalf("a second closeout must not replace the first: %v %s", err, again)
	}
}

func TestCloseoutDoesNotGuessAnOutage(t *testing.T) {
	m, cutStart := coFixture()
	m.Cutovers[0].Phases = nil
	r := coBuild(coInput{Migration: m, Now: cutStart.Add(time.Hour)})
	if !r.Outage.Known || r.Outage.Seconds != 40*60 || !strings.Contains(r.Outage.Basis, "upper bound") {
		t.Fatalf("without phase times the whole cutover is an upper bound: %+v", r.Outage)
	}
	if !strings.Contains(strings.Join(r.Unverified, " "), "no approval recorded") || !strings.Contains(strings.Join(r.Unverified, " "), "no estimate was frozen") {
		t.Fatalf("missing approval and forecast must be said: %v", r.Unverified)
	}
	m.Cutovers[0].Status = "failed"
	r = coBuild(coInput{Migration: m, Now: cutStart.Add(time.Hour)})
	if r.Outage.Known || r.Outcome != "failed" || coOutageText(r.Outage) != "Unknown" {
		t.Fatalf("a cutover that did not finish has no measured outage: %+v", r.Outage)
	}
	if !strings.Contains(srDocText(coClientDoc(r)), "did not complete") {
		t.Fatal("the client summary must say the move did not complete")
	}
	r = coBuild(coInput{Migration: mhMigration{Name: "APP02", Source: "APP02"}, Now: cutStart})
	if r.Outcome != "none" || r.Outage.Known {
		t.Fatalf("no cutover: %+v", r)
	}
}

func TestReadinessKeepsWithdrawnExceptionsForTheRecord(t *testing.T) {
	store := &rdyStore{path: filepath.Join(t.TempDir(), "readiness.json")}
	now := time.Now().UTC()
	res := rdyResult{Agent: "a", Job: "j", Revision: "r1", Checks: []rdyCheck{{ID: "application", Title: "Application validation"}}}
	if _, err := store.AddException(res, "application", "Pat Example", "Checked from a client", 2, now); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveException("a", "j", "application"); err != nil {
		t.Fatal(err)
	}
	if ex, _ := store.For("a", "j", now.Add(time.Minute)); len(ex) != 0 {
		t.Fatalf("a withdrawn exception no longer counts: %+v", ex)
	}
	ex, _ := store.History("a", "j")
	if len(ex) != 1 || rdyZero(ex[0].Withdrawn) {
		t.Fatalf("a withdrawn exception stays in the record: %+v", ex)
	}
	if err := store.Approve(res, "cutover", now, rdyForecast{Seconds: 600, MinSeconds: 500, MaxSeconds: 900}); err != nil {
		t.Fatal(err)
	}
	if _, ap := store.History("a", "j"); len(ap) != 1 || ap[0].Forecast == nil || ap[0].Forecast.Seconds != 600 {
		t.Fatalf("the approval freezes the forecast: %+v", ap)
	}
}
