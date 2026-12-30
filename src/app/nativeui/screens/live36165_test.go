package screens

import (
	"strings"
	"testing"
	"time"
)

// An old VM that was started again and went off is said as that (rule 667).
func TestOldVMWentOffAgain(t *testing.T) {
	d := &PlanDown{State: "off", Restarted: true, Stopped: "2026-12-21T12:00:00Z"}
	got := DownText(d, "APP01", time.Now())
	if !strings.HasPrefix(got, "APP01 is off: its old VM was started again on ") || !strings.HasSuffix(got, ", but it is off now. Nobody can use this server. Start the old VM again and look at its console, or finish the cutover. Neither happens by itself.") {
		t.Error(got)
	}
	if text, _ := downHint(d); text != "Server is off" {
		t.Error(text)
	}
}

// Cleaning up and cutting over again says what it does to a pause.
func TestCleanupSaysThePause(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	r := JobRow{Kind: "plan", Plan: "p1", VM: "v1", Name: "APP01"}
	p := PlanMore{ID: "p1", VMs: []PlanVMMore{{ID: "v1", Name: "APP01"}}}
	j.plansMore = &PlansMore{Plans: []PlanMore{p}}
	if got := j.pausedNote(r); got != "" {
		t.Error(got)
	}
	v := &j.plansMore.Plans[0].VMs[0]
	v.Paused = true
	if got := j.pausedNote(r); got != " APP01 is paused and is resumed for this." {
		t.Error(got)
	}
	j.plansMore.Plans[0].Paused = true
	if got := j.pausedNote(r); got != " The plan is paused: APP01 is resumed for this, and the other VMs stay paused." {
		t.Error(got)
	}
}
