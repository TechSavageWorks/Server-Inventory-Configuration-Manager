package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 387.
func TestDrivesKeptCurrentByQuickCopiesAreNotBehind(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	old := now.Add(-18 * time.Minute)
	read := func(change func(*vsPair)) replRecovery {
		p := vsPair{FileSystem: "NTFS", Letter: "D", Dest: "E", LastPass: old, LastOK: old, State: "done", WatchStatus: &vsWatchStatus{Mode: "idle", BytesKnown: true, CheckedAt: now.Add(-20 * time.Second)}}
		change(&p)
		view := replJobView{Spec: replJobSpec{ID: "j", FilesOnly: true, RPOMinutes: 15}, Status: replJobStatus{State: replStateIdle}}
		row := replAgentRow{ID: "a", Live: replAgentLive{Reachable: true, Checked: now}}
		return recoveryForJob(row, view, &vsPlan{Agent: "a", Job: "j", Watch: true, Every: 15, Pairs: []vsPair{p}}, now)
	}
	r := read(func(*vsPair) {})
	if r.Overdue || !r.Current || r.AgeSeconds != 18*60 || !strings.Contains(r.Summary, "kept the drives current") {
		t.Fatalf("%+v", r)
	}
	for name, change := range map[string]func(*vsPair){
		"a change waits":   func(p *vsPair) { p.WatchStatus.Pending, p.WatchStatus.Mode = 1, "deferred" },
		"an old check":     func(p *vsPair) { p.WatchStatus.CheckedAt = now.Add(-5 * time.Minute) },
		"a deferred copy":  func(p *vsPair) { p.WatchStatus.Observed, p.WatchStatus.Mode = 5, "deferred" },
		"files held open":  func(p *vsPair) { p.SnapFiles = []string{"data.mdf"} },
		"no quick copies":  func(p *vsPair) { p.WatchStatus = nil },
		"another file sys": func(p *vsPair) { p.FileSystem = "ReFS" },
	} {
		if r := read(change); !r.Overdue || r.Current || r.Oldest != "D" {
			t.Fatal(name, r.Overdue, r.Current)
		}
	}
	// Rule 705: a change journal that is off never gives another comparison.
	r = read(func(p *vsPair) { p.WatchStatus.Mode = "deferred" })
	if !strings.Contains(r.Summary+r.Hold, "its change journal can't be read") || strings.Contains(r.Summary, "another successful comparison") {
		t.Fatalf("%q %q", r.Summary, r.Hold)
	}
	r = read(func(p *vsPair) {
		p.NoJournal, p.WatchStatus.Mode, p.WatchStatus.Observed = "it is not active", "deferred", 3
	})
	if !strings.Contains(r.Summary+r.Hold, "its change journal can't be read") || strings.Contains(r.Summary+r.Hold, "another successful comparison") {
		t.Fatalf("a journal that is off: %q %q", r.Summary, r.Hold)
	}
	if replAge(70*time.Second) != "1 minute" || replAge(130*time.Second) != "2 minutes" {
		t.Fatal(replAge(70 * time.Second))
	}
}
