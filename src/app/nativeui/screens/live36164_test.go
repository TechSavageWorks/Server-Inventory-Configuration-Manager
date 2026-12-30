package screens

import (
	"strings"
	"testing"
	"time"
)

// After Migrate again the copies hold what the new VM wrote until the first
// sync, so the VM waits for it and is not tested.
func TestAwaitsSync(t *testing.T) {
	v := &PlanVMMore{Seeded: true, LastSync: "2026-12-21T10:00:00Z", RolledBack: &PlanRollback{Again: "2026-12-21T12:00:00Z"}}
	v.Name, v.State = "APP01", "ready"
	now := time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC)
	short, next := planTrackWords(*v, nil, now)
	if short != "Waits for its sync" || !strings.HasPrefix(next, "Its copies still hold what the new VM wrote.") {
		t.Error(short, next)
	}
	if st := planTrackStates(v, nil, nil); st[1] != trkWarn {
		t.Error(st)
	}
	p := &ptVM{Name: "APP01", State: "ready", Seeded: true, LastSync: v.LastSync, RolledBack: v.RolledBack}
	none := func(string) string { return "" }
	if got := ptCanTest(p, none); got != "APP01 can be tested after its next sync." {
		t.Error(got)
	}
	v.LastSync, p.LastSync = "2026-12-21T12:30:00Z", "2026-12-21T12:30:00Z"
	if short, _ := planTrackWords(*v, nil, now); short != "Test, then cut over" {
		t.Error(short)
	}
	if st := planTrackStates(v, nil, nil); st[1] == trkWarn {
		t.Error(st)
	}
	if got := ptCanTest(p, none); got != "" {
		t.Error(got)
	}
}

// A plan's next sync is one that will start.
func TestPlanNextSyncLeavesHeldVMsOut(t *testing.T) {
	now := time.Date(2026, 12, 21, 13, 0, 0, 0, time.UTC)
	const at = "2026-12-21T14:00:00Z"
	if got := planActivity(Plan{VMs: []PlanVM{{State: "ready", NextSync: at}}}, now); !strings.Contains(got, "Next sync: ") {
		t.Error(got)
	}
	for _, v := range []PlanVM{{Paused: true}, {Leftover: &Leftover{}}, {Down: &PlanDown{}}} {
		v.State, v.NextSync = "ready", at
		if got := planActivity(Plan{VMs: []PlanVM{v}}, now); strings.Contains(got, "Next sync") {
			t.Error(got)
		}
	}
}

// While the cutover that settles it runs, a left VM's box has no buttons.
func TestLeftoverBoxHeldWhileCutting(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	r := JobRow{Kind: "plan", Name: "APP01", Leftover: &Leftover{Adoptable: true, CanClean: true, Why: "It is off."}}
	if findButton(j.leftoverBoxIn(r, false, false), "Check again") == nil {
		t.Error("no buttons")
	}
	for _, b := range []string{"Check again", "Clean up and cut over again", "Use this VM and finish the cutover"} {
		if findButton(j.leftoverBoxIn(r, false, true), b) != nil {
			t.Error(b)
		}
	}
}
