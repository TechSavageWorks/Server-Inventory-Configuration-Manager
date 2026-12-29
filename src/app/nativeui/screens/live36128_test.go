package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Size on Hyper-V refuses while typing what Start would refuse (rule 622).
func TestSizeWindowSaysTheLimits(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	u.Resize(ui.Size{W: 1366, H: 768})
	q := make(uiThread, 64)
	w := OpenSizeWindow(&u.Ctx, &sizeAPI{}, q.post, SizeOpen{VM: "v1", Name: "APP01", Source: &SizeSource{MemoryMB: 16384, CPUs: 4}, OnSave: func(*VMSize) { t.Error("saved") }})
	q.drain(func() bool { return len(w.warn.Children) > 0 })
	for _, c := range []struct{ mem, min, max, want string }{
		{"0.25", "", "", "Give the VM between 0.5 GB and 12,288 GB of memory."},
		{"12289", "", "", "Give the VM between 0.5 GB and 12,288 GB of memory."},
		{"16", "0.25", "", "Give the minimum and the maximum between 0.5 GB and 12,288 GB."},
		{"16", "24", "", "The minimum memory is above the memory it starts with. Make it the same or less."},
		{"16", "", "8", "The maximum memory is below the memory it starts with. Make it the same or more."},
		{"8", "4", "32", ""},
	} {
		w.dyn.Checked = c.min+c.max != ""
		w.mem.SetValue(c.mem)
		w.min.SetValue(c.min)
		w.max.SetValue(c.max)
		w.check(false)
		if w.why.Text != c.want || w.save.Disabled != (c.want != "") {
			t.Errorf("%+v: %q, off %v", c, w.why.Text, w.save.Disabled)
		}
		for _, k := range w.warn.Children {
			if l := k.(*ui.Label); (l.ColorFn != nil) != (c.want != "") {
				t.Errorf("%+v: the hint %q hides %v", c, l.Text, l.ColorFn != nil)
			}
		}
		if c.want != "" {
			w.doSave()
		}
	}
	w.timer.Stop()
	if s := szLimit(&VMSize{MinMB: 2048, MaxMB: 1024}, nil); s != "The minimum memory is above the maximum." {
		t.Error(s)
	}
}

// Review names each changed size (rule 622).
func TestReviewNamesTheSizes(t *testing.T) {
	m := NewNewMigration(&nwAPI{pfAPI{fakeAPI{}}})
	var vms []NwVM
	for i := 1; i <= 9; i++ {
		id := itoa(i)
		vm := NwVM{}
		vm.ID, vm.Name = id, "APP0"+id
		vms = append(vms, vm)
	}
	if s := m.sizesText(vms); s != "" {
		t.Error(s)
	}
	m.sizes["2"] = &VMSize{MemoryMB: 8192, CPUs: 2}
	if s := m.sizesText(vms); s != "APP02: 8.0 GB of memory, 2 processors. The others stay as they are now." {
		t.Error(s)
	}
	for _, v := range vms {
		m.sizes[v.ID] = &VMSize{CPUs: 2}
	}
	if s := m.sizesText(vms); !strings.HasSuffix(s, "APP06: 2 processors; and 3 more VMs.") {
		t.Error(s)
	}
}

// After a failed roll back the red box gives the failed step's reason, the
// plan line doesn't count a VM being rolled back, and the checkpoint notice
// says what it waits for (rule 621).
func TestAFailedRollBackSaysWhy(t *testing.T) {
	j := NewJobs(&halfAPI{})
	j.after = halfRecord("partial")
	j.after.Rollback.Records[0].Steps = []RBStep{{State: "done", Message: "Turned off."}, {State: "failed", Message: "HV01 did not answer."}, {State: "failed", Message: "Not tried."}}
	v := &PlanVMMore{}
	v.Name, v.State, v.RolledBack = "DESK07", "done", &PlanRollback{Partial: true, Message: halfStopped}
	if s := hbTexts(j.halfBox(v)); !strings.Contains(s, "HV01 did not answer.") || strings.Contains(s, "Not tried.") || strings.Contains(s, "Turned off.") {
		t.Error(s)
	}

	st := &JobsState{OK: true, Rows: []JobRow{{Key: "plan:p1|v7", Kind: "plan", Name: "DESK07", Group: "p1", State: "cutover"}, {Key: "plan:p1|v8", Kind: "plan", Name: "DESK08", Group: "p1", State: "cutover"}}}
	st.Summary.Plans = []JobsPlan{{ID: "p1", Name: "Wave 1", Kind: "migration", Count: 2, Done: 2, Worst: "cutover"}}
	j.SetState(st)
	if s := hbTexts(j.planHead("p1")); !strings.Contains(s, "2 of 2 cut over") || strings.Contains(s, "Rolling back") {
		t.Error(s)
	}
	j.after = halfRecord("running")
	if s := hbTexts(j.planHead("p1")); !strings.Contains(s, "1 of 2 cut over") || !strings.Contains(s, "Rolling back") || !strings.Contains(s, "Cut over") {
		t.Error(s)
	}

	kept := []Checkpoint{{VM: "DESK07", State: "kept", Hold: "The roll back is not finished"}}
	if b, r := CpBannerText(kept, time.Now()); b != "Checkpoints are kept on purpose: DESK07. " || r != "The roll back is not finished. They are removed once the old VM runs again." {
		t.Error(b, r)
	}
	kept = append(kept, Checkpoint{VM: "APP01", State: "kept", Hold: "The fix-up failed"})
	if _, r := CpBannerText(kept, time.Now()); !strings.Contains(r, "stays possible") {
		t.Error(r)
	}
}

// While Roll back again runs, every place says so (rule 621).
func TestRollBackAgainSaysRollingBack(t *testing.T) {
	j := NewJobs(&halfAPI{})
	st := func() *JobsState {
		st := &JobsState{OK: true, Rows: []JobRow{{Key: "plan:p1|v7", Kind: "plan", Name: "DESK07", Group: "p1", State: "rolledback", StateText: halfBackText}}}
		st.Summary.Plans = []JobsPlan{{ID: "p1", Name: "Wave 1", Kind: "migration", Count: 1, Worst: "rolledback", WorstText: halfBackText}}
		return st
	}
	v := &PlanVMMore{Diag: &PlanDiag{}}
	v.Name, v.State, v.RolledBack = "DESK07", "done", &PlanRollback{Partial: true, Message: halfStopped}
	for state, want := range map[string]struct {
		hint, mark, next, plan string
	}{
		"partial": {bothOffText, trkFailed, "Partly rolled back: both VMs are off. Next: Roll back again.", halfBackText},
		"running": {"Rolling back", trkCurrent, "Rolling back again.", "Rolling back"},
	} {
		j.after = halfRecord(state)
		j.SetState(st())
		if s, _ := RowHint(j.byKey["plan:p1|v7"]); s != want.hint {
			t.Error(state, s)
		}
		if m := planTrackStates(v, nil, j.after); m[3] != want.mark || m[4] != trkTodo {
			t.Error(state, m)
		}
		if s := planNext(v, nil, j); s != want.next {
			t.Error(state, s)
		}
		s := hbTexts(j.planHead("p1"))
		if !strings.Contains(s, want.plan) || strings.Contains(s, halfBackText) != (state == "partial") || !strings.Contains(s, "0 of 1 cut over") {
			t.Error(state, s)
		}
		red := ui.Hex("#fff4f3")
		boxed := false
		ui.Walk(j.halfBox(v), func(w ui.Widget) bool {
			b, ok := w.(*NoteBox)
			boxed = boxed || ok && b.Fill == red
			return true
		})
		if boxed != (state == "partial") {
			t.Error(state, "red", boxed)
		}
		if diagOffered(v, j.after) {
			t.Error(state, "an old start problem is shown")
		}
	}
}

// Ticking one server shows that server, so Cut over... in the details is
// never another's (point 47 of the screen size lab).
func TestTickingOneServerShowsIt(t *testing.T) {
	rows := []JobRow{{Key: "a", Name: "APP01", State: "insync"}, {Key: "b", Name: "APP02", State: "insync"}, {Key: "c", Name: "APP03", State: "insync"}}
	j := NewJobs(&fakeAPI{rows: rows})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	j.SetState(&JobsState{OK: true, Rows: rows})
	j.refresh()
	j.list.Select("a")
	tick := func(key string, on bool, shown string) {
		if on {
			j.list.Checked[key] = true
		} else {
			delete(j.list.Checked, key)
		}
		j.list.OnChecked()
		if j.list.Selected != shown {
			t.Errorf("%s ticked %v: shows %s, not %s", key, on, j.list.Selected, shown)
		}
	}
	tick("b", true, "b")
	tick("c", true, "b")
	tick("b", false, "c")
	tick("c", false, "c")
	tick("b", true, "b")
	j.list.Select("a")
	tick("b", false, "a")
	tick("c", true, "c")
	// Another tick after the only ticked row left the list counts too.
	j.SetState(&JobsState{OK: true, Rows: rows[:2]})
	j.refresh()
	tick("a", true, "a")
}
