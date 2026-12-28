package screens

import (
	"strings"
	"testing"
	"time"
)

// What could stop a cutover at a set time is said (rule 572).
func TestSetCutoverSaysWhatCouldStopIt(t *testing.T) {
	now := time.Date(2026, 12, 28, 8, 48, 0, 0, time.UTC)
	at := now.Add(3 * time.Minute).Format(time.RFC3339)
	later := now.Add(40 * time.Minute).Format(time.RFC3339)
	j := NewJobs(&fakeAPI{})
	set := func(p PlanMore) { j.plansMore = &PlansMore{Plans: []PlanMore{p}} }
	vm := func(id, name, state, cut string) PlanVMMore {
		return PlanVMMore{ID: id, Name: name, State: state, Seeded: true, CutoverAt: cut}
	}
	plan := PlanMore{ID: "p1", Name: "Wave 1", VMs: []PlanVMMore{vm("b", "APP02", "ready", later), vm("a", "APP01", "ready", at), vm("c", "APP03", "ready", "")}}
	set(plan)
	if got := j.CutSoon(now); !strings.HasPrefix(got, "The cutover of APP01 and 1 more is set for ") || !strings.HasSuffix(got, ". It starts only while this application is open.") {
		t.Error(got)
	}
	if got := j.CutSoon(now.Add(-2 * time.Hour)); got != "" {
		t.Error("more than an hour before it asks nothing:", got)
	}
	rows := []JobRow{{Kind: "plan", Plan: "p1", VM: "a", Name: "APP01"}, {Kind: "plan", Plan: "p1", VM: "b", Name: "APP02"}}
	if got := j.cutPausedText(rows); got != "" {
		t.Error(got)
	}
	if h, _, _ := PlanRowHint(plan.VMs[1], &plan, nil, now); !strings.HasPrefix(h, "Cutover ") || h == "Cutover scheduled" {
		t.Error("the row shows the time:", h)
	}
	plan.VMs[1].Paused = true
	set(plan)
	waits := plan.VMs[1]
	waits.State = "ready"
	if short, next := planTrackWords(waits, &plan, now); short != "Cutover waits: paused" || !strings.HasPrefix(next, "The cutover at ") || !strings.HasSuffix(next, " does not start while this VM is paused. Next: Resume.") {
		t.Error(short, next)
	}
	if st := planTrackStates(&waits, &plan, nil); st[1] != trkWarn {
		t.Error("the track does not warn", st)
	}
	if got := j.cutPausedText(rows); got != "Paused: APP01. A cutover at a set time does not start until you press Resume." {
		t.Error(got)
	}
	plan.Paused = true
	set(plan)
	if got := j.cutPausedText(rows); got != "Paused: the plan Wave 1. A cutover at a set time does not start until you press Resume." {
		t.Error(got)
	}
	if got := j.CutSoon(now); got != "" {
		t.Error("a paused cutover does not ask:", got)
	}
	if h, tone, tip := PlanRowHint(plan.VMs[1], &plan, nil, now); h != "Paused with the plan, cutover won't start" || tone != "warn" || !strings.Contains(tip, "does not start until you press Resume.") {
		t.Error(h, tone, tip)
	}
	failed := vm("d", "APP04", "failed", "")
	failed.Error = "Cutover failed: the switch was not found"
	if text, tip := failed.retryWords(); text != "Copy again" || !strings.Contains(tip, "does not cut over") {
		t.Error(text, tip)
	}
}

// A VM that was rolled back is not cut over (rule 572).
func TestRolledBackIsNotCutOver(t *testing.T) {
	v := PlanVM{State: "done", RolledBack: &PlanRollback{At: "2026-12-28T04:00:00Z"}}
	if PlanMatches(v, "done") || !PlanMatches(v, "rolledBack") {
		t.Error("filters")
	}
	sm := PlanSummary{Total: 1, RolledBack: 1}
	if s, _ := PlanState(sm, false); s != "1 rolled back" {
		t.Error(s)
	}
	if n, m := len(planTilesFor(sm)), len(planTilesFor(PlanSummary{Total: 1})); n != m+1 {
		t.Error("Rolled back has its tile only when a VM is", n, m)
	}
	kept := []Checkpoint{{VM: "APP01", State: "kept", Hold: "The fix-up failed"}}
	if b, r := CpBannerText(kept, time.Now()); b != "Checkpoints are kept on purpose: APP01. " || !strings.Contains(r, "stays possible") {
		t.Error(b, r)
	}
	kept[0].Note = "Not removed: access denied"
	if b, r := CpBannerText(kept, time.Now()); b != "Checkpoints need cleanup: APP01. " || r != "Their removal did not finish." {
		t.Error(b, r)
	}
}
