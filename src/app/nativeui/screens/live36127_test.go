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
	if s := hbTexts(j.planHead("p1")); !strings.Contains(s, "1 of 2 cut over") || !strings.Contains(s, "Rolling back") || strings.Contains(s, "Cut over") {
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
