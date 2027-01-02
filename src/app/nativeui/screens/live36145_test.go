package screens

import (
	"strings"
	"testing"
	"time"
)

// While the new VM of a stopped cutover runs, or may run, nobody says that
// the server is off, and neither VM is offered for a start (rule 644).
func TestStoppedCutoverNamesTheNewVM(t *testing.T) {
	now := time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC)
	runs := &PlanDown{State: "off", Stopped: "2026-12-30T00:40:00Z", New: "runs", NewHost: "HV-NODE2"}
	if s, tone := downHint(runs); s != "New VM runs, cutover not finished" || tone != "warn" {
		t.Error(s, tone)
	}
	if s := DownText(runs, "APP01", now); s != "The cutover of APP01 stopped before it was finished, but the new VM runs on HV-NODE2. The old VM is off. Finish the cutover with that VM." {
		t.Error(s)
	}
	maybe := &PlanDown{State: "off", Stopped: "2026-12-30T00:40:00Z", New: "unknown"}
	if s := DownText(maybe, "APP01", now); !strings.Contains(s, "may be running on the new Hyper-V host, which could not be read") || strings.Contains(s, "Nobody can use") {
		t.Error(s)
	}
	if s, _ := downHint(maybe); s != "Server may be off" {
		t.Error(s)
	}
	if s := downNext(maybe); s != "Next: find out whether the new VM runs." {
		t.Error(s)
	}
	for _, d := range []*PlanDown{runs, maybe} {
		if rowDownCut(JobRow{Down: d, Plan: "p1", Seeded: true}) {
			t.Error("offers Finish the cutover", d.New)
		}
		j := &Jobs{Now: func() time.Time { return now }}
		box := j.downBox(d, "p1", "Plan", "v1", "APP01", true, "Why.")
		if findButton(box, "Check now") == nil || findButton(box, "Finish the cutover") != nil || findButton(box, "Start the old VM") != nil {
			t.Error(d.New, hbTexts(box))
		}
	}
	lo := &Leftover{Unread: true, Ours: true, FromCutover: true}
	if LeftoverTitle(*lo) != "The new VM may be on the Hyper-V host" || !lo.saidByDown(maybe) || lo.saidByDown(runs) {
		t.Error("leftover on an unread host")
	}
}

// A rolled-back VM says so at the tick box and in the cutover windows.
func TestRolledBackCannotBeCutOver(t *testing.T) {
	v := PlanVM{Name: "APP01", State: "done", Seeded: true, RolledBack: &PlanRollback{At: "2026-12-30T00:40:00Z"}}
	if s := mpCanCutOverView(v); s != "rolled back, choose Migrate again first" {
		t.Error(s)
	}
	v.RolledBack.Partial = true
	if s := mpCanCutOverView(v); s != "only partly rolled back, choose Roll back again first" {
		t.Error(s)
	}
}
