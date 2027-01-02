package screens

import (
	"strings"
	"testing"
	"time"
)

// A first copy that waits for space says so in its row (rule 711).
func TestAFirstCopyWaitsForSpace(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	j := RpJob{}
	j.Status.State = "idle"
	if p := rpProgressOf(j, nil, now); p.Word != "Waiting for the first round" {
		t.Error(p.Word)
	}
	for _, why := range []string{"Drive E: on the target is almost full.", "The copy is waiting for space on this computer."} {
		j.Status.LastError, j.Status.Rounds = why, 0
		if p := rpProgressOf(j, nil, now); p.Word != "Waiting for space" || p.Line != why {
			t.Errorf("%q %q", p.Word, p.Line)
		}
		j.Status.Rounds = 2
		if p := rpProgressOf(j, nil, now); p.Word == "Waiting for space" {
			t.Error("not the first copy")
		}
	}
}

// Nothing says "Ready to cut over" while a called off failover keeps the
// copies stopped.
func TestACalledOffJobIsNotReady(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	j := RpJob{Spec: RpSpec{FilesOnly: true}}
	j.Status.State, j.Status.Rounds = "idle", 3
	pl := &VSPlan{Every: 15, Pairs: []VSPair{{Letter: "D", Dest: "E:", State: "done", LastPass: "2027-01-02T11:55:00Z", LastOK: "2027-01-02T11:55:00Z"}}}
	j.files = rpPlanDrives(pl, "idle", now)
	if p, _ := filesProgress(j); p.Word != "Ready to cut over" || rpNextRound(j, false, now) != "Every 15 min" {
		t.Fatal(p.Word, rpNextRound(j, false, now))
	}
	j.calledOff = true
	if p, _ := filesProgress(j); p.Word != "Copies stopped" || p.Tone != "warning" || !strings.HasSuffix(p.Line, "copied. Their copies are stopped.") {
		t.Errorf("%+v", p)
	}
	if s := rpNextRound(j, false, now); s != "None" {
		t.Error(s)
	}
	j.files = nil
	if p := rpProgressOf(j, nil, now); p.Word != "Copies stopped" {
		t.Error(p.Word)
	}
}

func TestAStoppedRoundInTheHistory(t *testing.T) {
	for st, want := range map[string]string{"stopped": "Stopped", "canceled": "Canceled"} {
		if text, tone := MhState(st); text != want || tone != "neutral" {
			t.Error(st, text, tone)
		}
	}
}
