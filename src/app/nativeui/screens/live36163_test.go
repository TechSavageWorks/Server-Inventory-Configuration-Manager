package screens

import (
	"strings"
	"testing"
)

// A server whose roll back did not finish is not called cut over (rule 664).
func TestOpenRollBackIsNotCutOver(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	j.after = &AfterCutover{}
	j.after.Rollback.Records = []RBRecord{{ID: "r1", Name: "APP01", State: "failed", Message: "The application closed while this roll back ran."}}
	j.SetState(&JobsState{Rows: []JobRow{
		{Key: "a", Kind: "plan", Name: "APP01", State: "cutover", StateText: "Cut over", Group: "p1"},
		{Key: "b", Kind: "plan", Name: "APP02", State: "cutover", StateText: "Cut over", Group: "p1"}}})
	r := j.byKey["a"]
	if got := chipText(r); got != "Roll back not finished" || rowTone(r, stateTone) != rowTone(JobRow{mayBeDown: true}, nil) {
		t.Error(got)
	}
	if got := chipText(j.byKey["b"]); got != "Cut over" {
		t.Error(got)
	}
	v := &PlanVMMore{}
	v.Name, v.State = "APP01", "done"
	if st := planTrackStates(v, nil, j.after); st[3] != trkFailed || st[4] != trkTodo {
		t.Error(st)
	}
	if got := planNext(v, nil, j); got != "The roll back did not finish. Next: check the VMs, or Roll back again." {
		t.Error(got)
	}
}

// Copies that a new VM may run on are neither tested nor verified (rule 663).
func TestCopiesInUse(t *testing.T) {
	none := func(string) string { return "" }
	for _, v := range []ptVM{
		{Name: "APP01", State: "ready", Leftover: &Leftover{}},
		{Name: "APP01", State: "failed", Seeded: true, Down: &PlanDown{State: "off", New: "runs"}},
	} {
		if got := ptCanTest(&v, none); !strings.HasPrefix(got, "A new VM may run on the copies of APP01.") {
			t.Error(got)
		}
	}
	if got := ptCanTest(&ptVM{Name: "APP01", State: "failed", Seeded: true, Down: &PlanDown{State: "off", New: "off"}}, none); got != "" {
		t.Error(got)
	}
}
