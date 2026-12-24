package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func lcMovedCase(began time.Time) *lcView {
	return &lcView{Agent: "ag1", Job: "jobA", Running: true, Started: began, DownSince: began.Add(time.Minute), Steps: []lcStep{
		{ID: "shutdown", State: "done", DurationSeconds: 12},
		{ID: "prepare", State: "running", StartedAt: began.Add(2 * time.Minute), Stage: &lcStage{}},
		{ID: "dns", State: "pending"},
		{ID: "restart", State: "pending"},
	}}
}

// A console that was cut off closes the cutover on the moved server's word
// only, and only on one given after the target's last (rule 445).
func TestTheMovedServerEndsACutoverItsTargetNeverReported(t *testing.T) {
	began := time.Date(2026, 12, 24, 1, 50, 0, 0, time.UTC)
	heard, at := began.Add(10*time.Minute), began.Add(20*time.Minute)
	v := lcMovedCase(began)
	for name, got := range map[string]*lcView{
		"the old server":          lcClosedByMove(v, heard, "ag1", nil, at, time.Time{}),
		"another job's server":    lcClosedByMove(v, heard, "ag1", []string{"jobB"}, at, time.Time{}),
		"another agent":           lcClosedByMove(v, heard, "ag2", []string{"jobA"}, at, time.Time{}),
		"an answer from before":   lcClosedByMove(v, heard, "ag1", []string{"jobA"}, heard.Add(-time.Second), time.Time{}),
		"a cutover rolled back":   lcClosedByMove(&lcView{Agent: "ag1", Job: "jobA", RolledBack: heard, Started: began}, heard, "ag1", []string{"jobA"}, at, time.Time{}),
		"a cutover known as done": lcClosedByMove(&lcView{Agent: "ag1", Job: "jobA", Done: true, Started: began}, heard, "ag1", []string{"jobA"}, at, time.Time{}),
	} {
		if got != nil {
			t.Fatalf("%s closed the cutover: %+v", name, got)
		}
	}
	got := lcClosedByMove(v, heard, "ag1", []string{"jobB", "jobA"}, at, time.Time{})
	if got == nil || got.Running || !got.Done || !got.HeardAt.Equal(at) || !got.Finished.Equal(at) || got.DownSince != v.DownSince {
		t.Fatalf("the moved server did not close it: %+v", got)
	}
	if up := lcClosedByMove(v, heard, "ag1", []string{"jobA"}, at, heard.Add(time.Minute)); !up.Finished.Equal(heard.Add(time.Minute)) || !up.HeardAt.Equal(at) {
		t.Fatalf("the start of the moved server's Windows is known: %+v", up)
	}
	if up := lcClosedByMove(v, heard, "ag1", []string{"jobA"}, at, heard.Add(-time.Minute)); !up.Finished.Equal(at) {
		t.Fatal("a start from before the target's last answer cannot be this one")
	}
	for _, s := range got.Steps {
		want := "done"
		if s.ID == "dns" {
			want = "skipped"
		}
		if s.State != want || s.Stage != nil {
			t.Fatalf("step %s is %s", s.ID, s.State)
		}
	}
	if got.Steps[0].DurationSeconds != 12 || !v.Running || v.Steps[1].State != "running" {
		t.Fatal("the steps it saw, or the reading handed out before, changed")
	}
}

// The closed record outlives a restart of the application and a later failed
// reading of the target, and is closed once.
func TestAClosedCutoverStaysClosed(t *testing.T) {
	began := time.Now().UTC().Add(-20 * time.Minute)
	path := filepath.Join(t.TempDir(), "targets.json")
	c := &replTargetConsole{path: path, targets: []*replTargetRecord{{ID: "tg1", Name: "BIRCH"}}, live: map[string]*replTargetLive{
		"tg1": {LastContact: began.Add(5 * time.Minute), Info: &replTargetInfo{LiveCutRunning: true, LiveCut: lcMovedCase(began)}},
	}}
	before := c.List()
	if !before[0].Live.cutting() {
		t.Fatal("the case does not start as a running cutover")
	}
	if got := c.CloseMoved("ag1", []string{"jobA"}, time.Now().UTC(), time.Time{}); len(got) != 1 || got[0].Job != "jobA" {
		t.Fatalf("closed %+v", got)
	}
	if again := c.CloseMoved("ag1", []string{"jobA"}, time.Now().UTC(), time.Time{}); len(again) != 0 {
		t.Fatal("it was closed twice")
	}
	if !before[0].Live.Info.LiveCut.Running {
		t.Fatal("a row handed out before changed under its reader")
	}
	c.refreshOne(context.Background(), "tg1", true)
	live := c.List()[0].Live
	if live.Reachable || live.Info == nil || live.Info.LiveCutRunning || !live.Info.LiveCut.Done {
		t.Fatalf("a failed reading brought the old state back: %+v", live)
	}
	next := &replTargetConsole{path: path, targets: c.targets, live: map[string]*replTargetLive{}}
	next.loadLiveCache()
	if l := next.live["tg1"]; l == nil || l.Info == nil || !l.Info.LiveCut.Done || l.Info.LiveCut.HeardAt.IsZero() {
		t.Fatal("the closed cutover was not saved")
	}
}

func TestDNSAfterACutoverHeardOfLater(t *testing.T) {
	began := time.Date(2026, 12, 24, 1, 50, 0, 0, time.UTC)
	v := *lcMovedCase(began)
	soon, late := began.Add(20*time.Minute), began.Add(lcMovedDNSFor+time.Minute)
	if apply, wait := lcMovedDNS(v, true, jdStatus{}, soon); !apply || wait != "" {
		t.Fatal("the records should change now")
	}
	if apply, wait := lcMovedDNS(v, true, jdStatus{State: cxDone, At: began.Add(-time.Hour)}, soon); !apply || wait != "" {
		t.Fatal("an earlier cutover's result does not count for this one")
	}
	if apply, wait := lcMovedDNS(v, false, jdStatus{}, soon); apply || wait != "" {
		t.Fatal("DNS changes are off")
	}
	if apply, wait := lcMovedDNS(v, true, jdStatus{State: cxDone, At: began.Add(time.Minute)}, soon); apply || wait != "" {
		t.Fatal("they were changed already")
	}
	if apply, wait := lcMovedDNS(v, true, jdStatus{}, late); apply || wait == "" {
		t.Fatal("hours later a person decides")
	}
}
