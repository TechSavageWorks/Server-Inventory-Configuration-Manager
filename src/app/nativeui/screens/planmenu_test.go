package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The plan picker has a search, All plans first and an order that can be
// changed; All plans shows every plan's counts and none of the actions of
// one plan (mpIsAll).
func TestPlanPickerAllPlans(t *testing.T) {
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
	is("All plans", "Head Office", "Branch")
	nativeuitest.Render(t, u, size, "plans-picker")
	m.mover.Move(1, 0)
	is("All plans", "Branch", "Head Office")
	m.mover.Reset()
	is("All plans", "Head Office", "Branch")
	m.search.SetValue("esx-lab")
	m.fill()
	is("Branch")
	m.search.SetValue("nothing")
	m.fill()
	if m.none.Hidden {
		t.Fatal("no plan matches")
	}
	m.search.SetValue("all pl")
	m.fill()
	m.search.OnEnter()
	u.Resize(size)
	if !s.isAll() || s.pick.Name != "All plans" || s.tiles.Counts["total"] != 6 || !s.edit.Hidden || !s.del.Hidden || !s.cxGroup.Base().Hidden || s.perPlan.Hidden || !s.cards.Hidden {
		t.Fatal(s.pick.Name, s.tiles.Counts)
	}
	nativeuitest.Render(t, u, size, "plans-all")
	// Sync all asks the plans that are not paused.
	s.syncAll()
	q.drain(func() bool { return !s.busy })
	if p := api.posted(); len(p) != 1 || p[0]["id"] != "p1" || s.status.Text != "Asked. Each VM syncs as soon as its plan can start it." {
		t.Fatal(p, s.status.Text)
	}
	s.showInJobs("total")
	if j.pickLabel != "All plans" || len(j.pickKeys) != 6 {
		t.Fatal(j.pickLabel, j.pickKeys)
	}
}
