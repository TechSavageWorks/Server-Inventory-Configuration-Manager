package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A note about a VM in the way never hides a roll back that did not finish
// (fault 323); a VM that is cut over ignores such a note (rule 668).
func TestUnfinishedRollBackBeforeLeftover(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	j.after = &AfterCutover{}
	r := JobRow{Key: "plan:p1|v1", Kind: "plan", Plan: "p1", VM: "v1", Name: "APP01"}
	v := PlanVMMore{ID: "v1", Name: "APP01", State: "done", Seeded: true, Leftover: &Leftover{Ours: true, Why: "The VM is on the host."}}
	j.plansMore = &PlansMore{Plans: []PlanMore{{ID: "p1", VMs: []PlanVMMore{v}}}}
	j.after.Rollback.Records = []RBRecord{{ID: "r1", Name: "APP01", State: "failed", Message: "The application closed while this roll back ran."}}
	main := ui.VBox(0, j.planMain(r)...)
	if findButton(main, "Roll back again…") == nil || strings.Contains(hbTexts(main), "The VM is on the host.") {
		t.Error(hbTexts(main))
	}
}

// While a VM is in the way nothing is copied, so nothing offers or promises
// it (fault 324, rule 668).
func TestVMInTheWayCopiesNothing(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	j.after = &AfterCutover{}
	r := JobRow{Key: "plan:p1|v1", Kind: "plan", Plan: "p1", VM: "v1", Name: "APP01"}
	v := PlanVMMore{ID: "v1", Name: "APP01", State: "failed", Seeded: true, Error: "Something went wrong."}
	show := func() ui.Widget {
		j.plansMore = &PlansMore{Plans: []PlanMore{{ID: "p1", VMs: []PlanVMMore{v}}}}
		return ui.VBox(0, append(j.planMain(r), j.rckBox(r))...)
	}
	if w := show(); findButton(w, "Retry") == nil || findButton(w, "Run replica check now") == nil {
		t.Error("the usual buttons are not there")
	}
	v.Leftover = &Leftover{Why: "It is on the host."}
	w := show()
	for _, b := range []string{"Retry", "Copy again", "Run replica check now"} {
		if findButton(w, b) != nil {
			t.Error(b)
		}
	}
	short, next := planTrackWords(v, nil, time.Now())
	if short != "A VM is in the way" || next != "Nothing is copied while a VM named APP01 is on the Hyper-V host. Next: settle that below." {
		t.Error(short, next)
	}
	if st := planTrackStates(&v, nil, j.after); st[1] != trkWarn || st[3] != trkFailed {
		t.Error(st)
	}
	v.State = "ready"
	if st := planTrackStates(&v, nil, j.after); st[1] != trkWarn || st[3] != trkTodo {
		t.Error(st)
	}
	v.Leftover, v.RolledBack, v.LastSync = nil, &PlanRollback{Again: "2026-12-21T12:00:00Z"}, "2026-12-21T10:00:00Z"
	if findButton(show(), "Run replica check now") != nil {
		t.Error("a check of copies that wait for their sync")
	}
}
