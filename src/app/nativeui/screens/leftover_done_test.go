package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// A note about a VM in the way never hides a roll back that did not finish,
// and never leaves a cut-over VM's details empty (fault 323).
func TestUnfinishedRollBackBeforeLeftover(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	j.after = &AfterCutover{}
	r := JobRow{Key: "plan:p1|v1", Kind: "plan", Plan: "p1", VM: "v1", Name: "APP01"}
	v := PlanVMMore{ID: "v1", Name: "APP01", State: "done", Seeded: true, Leftover: &Leftover{Ours: true, Why: "The VM is on the host."}}
	j.plansMore = &PlansMore{Plans: []PlanMore{{ID: "p1", VMs: []PlanVMMore{v}}}}
	if got := hbTexts(ui.VBox(0, j.planMain(r)...)); !strings.Contains(got, "The VM is on the host.") {
		t.Error("the details are empty: " + got)
	}
	j.after.Rollback.Records = []RBRecord{{ID: "r1", Name: "APP01", State: "failed", Message: "The application closed while this roll back ran."}}
	main := ui.VBox(0, j.planMain(r)...)
	if findButton(main, "Roll back again…") == nil || strings.Contains(hbTexts(main), "The VM is on the host.") {
		t.Error(hbTexts(main))
	}
}
