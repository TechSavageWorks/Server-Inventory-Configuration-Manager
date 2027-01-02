package screens

import (
	"encoding/json"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// TestVMPageOffersItsPlanAndRollBack: a VM in a plan can be opened in Jobs,
// one that was cut over can be rolled back, and a plan made since the first
// read is known without opening the tool again.
func TestVMPageOffersItsPlanAndRollBack(t *testing.T) {
	x := newMvTest(t, ui.Size{W: 1366, H: 768})
	x.s.OpenJobs = func(string, string, string) {}
	x.s.Jobs.OpenRollback = func(string) {}
	var vm jv
	for _, v := range x.s.m.vms() {
		if v.s("name") == "DC01" {
			vm = v
		}
	}
	if vm == nil {
		t.Fatal("no DC01 in the fixture")
	}
	labels := func() string {
		var out []string
		for _, a := range x.s.inv.vaActs(vm) {
			out = append(out, a.label)
		}
		return strings.Join(out, "|")
	}
	plans := func(vms string) {
		x.api.mu.Lock()
		x.api.get["/api/plans"] = `{"plans":[{"id":"p1","name":"Wave 1","settings":{},"vms":[` + vms + `]}]}`
		x.api.mu.Unlock()
	}
	plans("")
	x.s.PlansMoved("one")
	x.wait(func() bool { p, _ := x.s.planVMOf(vm.s("id")); return p == nil })
	if got := labels(); strings.Contains(got, "Open in Jobs") || strings.Contains(got, "Roll back") {
		t.Fatalf("without a plan: %s", got)
	}

	id, _ := json.Marshal(vm.s("id"))
	plans(`{"id":` + string(id) + `,"name":"DC01","state":"copying"}`)
	x.s.PlansMoved("two")
	x.wait(func() bool { p, _ := x.s.planVMOf(vm.s("id")); return p != nil })
	if got := labels(); !strings.Contains(got, "Log|Open in Jobs") {
		t.Fatalf("in a plan: %s", got)
	}

	after := &AfterCutover{}
	after.Rollback.Records = []RBRecord{{ID: "r1", Name: "DC01"}}
	x.s.Jobs.after = after
	if got := labels(); !strings.Contains(got, "Log|Roll back…|Open in Jobs|Open in Roll back") {
		t.Fatalf("cut over: %s", got)
	}
	after.Rollback.Records[0].State = "done"
	if got := labels(); strings.Contains(got, "Roll back…") || !strings.Contains(got, "Open in Roll back") {
		t.Fatalf("rolled back: %s", got)
	}
}
