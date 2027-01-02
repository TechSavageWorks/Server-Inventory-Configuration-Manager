package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A tool opened just before the window closes is the one it opens at again
// (migration lab, point 354).
func TestPlacesAreSavedAsTheWindowCloses(t *testing.T) {
	api := newDiscAPI()
	api.get["/api/ui-place"] = `{"place":{"top":"migration","tools":{"migration":"rollback"}}}`
	p := NewPlaces(api)
	if err := p.Load(); err != nil {
		t.Fatal(err)
	}
	p.Flush()
	if n := len(api.posts); n != 0 {
		t.Fatal("saved without a change:", n)
	}
	p.SetShown("migration", map[string]string{"migration": "servers"})
	// Jobs reads the places as it opens, before that change is saved.
	if err := p.Load(); err != nil {
		t.Fatal(err)
	}
	if _, tools := p.Shown(); tools["migration"] != "servers" {
		t.Fatal("reading again undid the screen just opened:", tools)
	}
	p.Flush()
	p.Flush()
	if n := len(api.posts); n != 1 {
		t.Fatal("saves:", n)
	}
}

// Jobs' toolbar takes the page's smaller sizes in a small window, so it stays
// on one line and the list keeps its rows (800x600, migration lab).
func TestJobsToolbarIsTightInASmallWindow(t *testing.T) {
	j := NewJobs(&fakeAPI{})
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	width := func(w float64) float64 {
		u.Resize(ui.Size{W: w, H: 600})
		u.Layout()
		return j.view.Bounds.W + j.colBtn.Bounds.W + j.repBtn.Bounds.W
	}
	if small, big := width(800), width(1700); small > big-28 {
		t.Error(small, big)
	}
}
