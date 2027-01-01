package screens

import (
	"testing"
	"time"
)

// The window part of rule 700 (live 3.6.177).
func TestAJobWithoutAKnownRecoveryPoint(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	j := RpJob{}
	j.Status.State, j.Status.Rounds, j.Status.RecoveryPoint = "idle", 3, "2027-01-01T11:59:00Z"
	word := func() string { return rpProgressOf(j, nil, now).Word }
	if w := word(); w != "Ready to cut over" || rpJobBucket(j) != "healthy" {
		t.Errorf("a good copy: %q %q", w, rpJobBucket(j))
	}
	j.Recovery = &RpRecovery{AgeSeconds: -1}
	if w := word(); w != "Recovery point unknown" {
		t.Errorf("no known age: %q", w)
	}
	// Disks alone go by their round; with file drives the whole copy counts.
	if b := rpJobBucket(j); b != "healthy" {
		t.Errorf("disks alone: %q", b)
	}
	j.mixed = rpPlanDrives(&VSPlan{Pairs: []VSPair{{Letter: "D", Dest: "E", State: "done", LastPass: "2027-01-01T11:59:00Z", LastOK: "2027-01-01T11:59:00Z"}}}, "idle", now)
	if !j.mixed.seeded {
		t.Fatal("the test needs a copied drive")
	}
	if g := rpProgressOf(j, nil, now); rpJobBucket(j) != "behind" || g.Tone != "warning" {
		t.Errorf("a disk and a drive: %q %q", rpJobBucket(j), g.Tone)
	}
	j.Recovery.AgeSeconds = 60
	if b := rpJobBucket(j); b != "healthy" {
		t.Errorf("known again: %q", b)
	}

	// The first disk of a job that only copied files.
	d := DiskStatus{Source: "0", Size: 5 << 30}
	if it := DiskItemAt(d, JobStatus{State: "idle", Rounds: 2, Disks: []DiskStatus{d}}, "j1", nil, now, false); it.Badge != "Not copied yet" || it.Pct != 0 {
		t.Errorf("first disk: %q %d", it.Badge, it.Pct)
	}

	c := VSPair{Letter: "C", System: true}
	for method, want := range map[string]string{"vhdx": "Goes as a virtual disk", "files": "Pick where it goes"} {
		if s := stateText(c, &VSPlan{SystemMethod: method, Pairs: []VSPair{c}}, "BIRCH", now); s.text != want {
			t.Errorf("%s: %q", method, s.text)
		}
	}
}
