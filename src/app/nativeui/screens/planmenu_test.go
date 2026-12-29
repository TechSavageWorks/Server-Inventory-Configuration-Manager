package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The plan picker has a search and an order that can be changed. "All plans"
// is not offered here, as on the page: the Jobs list has every plan's VMs.
func TestPlanPicker(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	api := &plansAPI{fakeAPI{rows: sampleRows()}}
	j := NewJobs(api)
	j.Places = NewPlaces(api)
	q := make(uiThread, 16)
	j.Post = q.post
	size := ui.Size{W: 1366, H: 1100}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(size)
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	s := j.openPlanSettings()
	q.drain(func() bool { return s.loaded })
	x := s.ctx
	open := func() *planMenu {
		m := s.openPick(x)
		u.Resize(size)
		return m
	}
	m := open()
	names := func() (out []string) {
		for _, o := range m.options() {
			out = append(out, o.name)
		}
		return
	}
	is := func(want ...string) {
		t.Helper()
		got := names()
		if len(got) != len(want) {
			t.Fatal(got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatal(got, want)
			}
		}
	}
	is("Head Office", "Branch")
	nativeuitest.Render(t, u, size, "plans-picker")
	m.mover.Move(1, 0)
	is("Branch", "Head Office")
	m.mover.Reset()
	is("Head Office", "Branch")
	m.search.SetValue("esx-lab")
	m.fill()
	is("Branch")
	m.search.SetValue("nothing")
	m.fill()
	if m.none.Hidden {
		t.Fatal("no plan matches")
	}
	m.search.SetValue("branch")
	m.fill()
	m.search.OnEnter()
	u.Resize(size)
	if s.plan().Name != "Branch" || s.pick.Name != "Branch" {
		t.Fatal(s.pick.Name)
	}
	s.showInJobs("total")
	if j.pickLabel != "Branch" || len(j.pickKeys) != len(s.plan().VMs) {
		t.Fatal(j.pickLabel, j.pickKeys)
	}
}
