package screens

import (
	"testing"
)

// A VM left over from a cutover is settled before Next step offers a cutover
// (rule 681, faults 317, 342 and 343).
func TestLeftoverIsTheNextStep(t *testing.T) {
	for _, c := range []struct {
		lo   Leftover
		want string
	}{
		{Leftover{Adoptable: true, CanClean: true}, "Use this VM…"},
		{Leftover{CanClean: true}, "Clean up and cut over…"},
		{Leftover{}, "Check the host again"},
		{Leftover{CanClean: true, Step: "vm", Resumes: true}, ""},
	} {
		lo := c.lo
		v := PlanVMMore{Seeded: true}
		v.ID, v.Name, v.State, v.Paused, v.Leftover = "v1", "APP01", "failed", true, &lo
		p := PlanMore{}
		p.ID, p.Name, p.VMs = "p1", "Office", []PlanVMMore{v}
		j := NewJobs(&fakeAPI{})
		j.plansMore = &PlansMore{Plans: []PlanMore{p}}
		r := JobRow{Key: "vm:p1:v1", Kind: "plan", Plan: "p1", VM: "v1", Name: "APP01", State: "failed", Leftover: &lo, Actions: []string{"resume"}}
		next, resumeOff := "", false
		for _, k := range j.rowTasks(r, true) {
			if k.strong {
				next += k.Text
			}
			if k.Text == "Cut over…" {
				t.Error("a normal cutover beside", c.want)
			}
			if k.Text == "Resume" {
				resumeOff = k.Disabled
			}
		}
		if next != c.want {
			t.Errorf("next step %q, want %q", next, c.want)
		}
		if resumeOff != (lo.Step != "") {
			t.Error("Resume is off:", resumeOff)
		}
	}
	m := Migration{Name: "APP01", State: "rolled-back"}
	if !HistoryMatches(m, "rolled back", "", "rolled-back", false) || HistoryMatches(m, "", "", "paused", false) {
		t.Error("history is not found by its state")
	}
}
