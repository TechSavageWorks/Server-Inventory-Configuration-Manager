package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// With several rows ticked in Jobs a clicked row shows its own details, with
// a way back; a tick or the row's menu shows the ticked ones again (rule 641).
func TestJobsClickedRowWhileTicked(t *testing.T) {
	j := NewJobs(&fakeAPI{rows: sampleRows()})
	q := make(uiThread, 16)
	j.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), j)
	u.Resize(ui.Size{W: 1366, H: 900})
	j.load()
	q.drain(func() bool { return len(j.keys) == 5 })
	j.list.Checked = map[string]bool{j.keys[0]: true, j.keys[1]: true}
	j.list.OnChecked()
	bulk := func(when string) {
		t.Helper()
		if j.pane.Title() != "2 servers selected" {
			t.Fatalf("%s: %q", when, j.pane.Title())
		}
	}
	bulk("ticked")
	j.list.Select(j.keys[2])
	name := j.row(j.keys[2]).Name
	if w := taskWords(j.tasks); j.pane.Title() != name || !strings.Contains(w, "Back to the 2 ticked") {
		t.Fatalf("clicked: %q, %s", j.pane.Title(), w)
	}
	j.showPane()
	if j.pane.Title() != name {
		t.Fatal("a read took the row's details away")
	}
	runTask(t, j.tasks, "Back to the 2")
	bulk("back")
	j.list.Select(j.keys[2])
	j.list.OnContext(j.keys[2], ui.Point{X: 100, Y: 200})
	bulk("the row's menu")
	j.list.Select(j.keys[2])
	j.list.Checked[j.keys[3]] = true
	j.list.OnChecked()
	if j.pane.Title() != "3 servers selected" {
		t.Fatal("another tick:", j.pane.Title())
	}
}
