package main

import (
	"testing"
	"time"
)

// A second fix-up of the same new VM keeps the finished rename of its old VM,
// and a plan's VM stays the plan's in the list (rule 595; lab, 2026-12-28,
// fault 191).
func TestASecondFixUpKeepsWhatIsKnown(t *testing.T) {
	const id = "4f6c1d6e-2b1a-4c55-9d3e-0f1e2d3c4b5a"
	board := &guestFixBoard{}
	board.Set(guestFixStatus{VM: "APP01", HyperVID: id, State: guestFixDone})
	board.NoteStep("APP01", guestAutoFixStep{Step: fxRenameStep, Status: "done", Message: "renamed"})
	board.Set(guestFixStatus{VM: "APP01", HyperVID: id, State: guestFixWaiting})
	board.Set(guestFixStatus{VM: "APP01", HyperVID: id, State: guestFixDone, Steps: []guestAutoFixStep{{Step: "IP settings", Status: "done"}}})
	if steps := board.Get("APP01").Steps; len(steps) != 2 || steps[1].Step != fxRenameStep {
		t.Fatalf("steps: %+v", steps)
	}
	board.Set(guestFixStatus{VM: "APP01", HyperVID: "11111111-2222-4333-8444-555555555555", State: guestFixWaiting})
	if steps := board.Get("APP01").Steps; len(steps) != 0 {
		t.Fatalf("another new VM got the old one's rename: %+v", steps)
	}

	cut := time.Date(2026, 12, 28, 14, 0, 0, 0, time.UTC)
	plan := mbPlanView{}
	plan.Name = "Wave 1"
	plan.VMs = []mbVMView{{mbVM: mbVM{Name: "APP01", State: mbDone, HyperVID: id, CutOver: cut}}}
	list := guestVMChoices(nil, []mbPlanView{plan}, []guestFixStatus{{VM: "APP01", HyperVID: id, State: guestFixDone, Started: cut.Add(time.Hour)}}, false)
	if len(list) != 1 || list[0].Via != "Migration plan Wave 1" || !list[0].CutOver.Equal(cut) || list[0].Fix != guestFixDone {
		t.Fatalf("list: %+v", list)
	}
}
