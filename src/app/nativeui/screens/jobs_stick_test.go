package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A server shown under a filter stays in view when its state changes, and
// the filter bar counts what it hides that works now.
func TestFilteredJobsKeepARowThatMovedOn(t *testing.T) {
	nativeuitest.LoadIcons(t)
	j := NewJobs(&fakeAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 768})
	set := func(first string) {
		j.SetState(&JobsState{Rows: []JobRow{
			{Key: "a", Name: "APP01", State: first, Percent: -1},
			{Key: "b", Name: "APP02", State: "insync", Percent: -1},
			{Key: "c", Name: "APP03", State: "seeding", Percent: 40},
		}})
		j.refresh()
	}
	set("paused")
	j.stateSel.OnChange("paused")
	if len(j.keys) != 1 || !j.fbarMoved.Hidden || j.fbarWork.Hidden || j.fbarWork.Text != "1 more server hidden by this filter is working now." {
		t.Fatalf("%v %q", j.keys, j.fbarWork.Text)
	}
	set("insync")
	if len(j.keys) != 1 || j.keys[0] != "a" || j.fbarMoved.Hidden || j.fbarMoved.Text != "1 server changed state since and stays in view." {
		t.Fatalf("%v %q", j.keys, j.fbarMoved.Text)
	}
	// Another filter starts over.
	j.stateSel.OnChange("seeding")
	if len(j.keys) != 1 || j.keys[0] != "c" || !j.fbarMoved.Hidden {
		t.Fatalf("%v", j.keys)
	}
}

func TestBusiestTransfersAreListedFirst(t *testing.T) {
	var rows []bwRow
	for i := 0; i < 9; i++ {
		rows = append(rows, bwRow{name: itoa(i), bits: float64(i)})
	}
	top, more := bwBusiest(rows)
	if len(top) != 6 || more != 3 || top[0].name != "8" || rows[0].name != "0" {
		t.Fatalf("%v %d", top, more)
	}
}

func TestRestoreSaysWhatItWaitsFor(t *testing.T) {
	r := NewRestore(&fakeAPI{})
	r.state = &RsState{}
	r.state.Convert.Running = true
	r.state.Restore = &RsRestore{Scan: &RsScan{IsAdministrator: true}}
	if got := r.reviewWhy(); got != "Wait for the disk conversion to finish first." {
		t.Fatal(got)
	}
}
