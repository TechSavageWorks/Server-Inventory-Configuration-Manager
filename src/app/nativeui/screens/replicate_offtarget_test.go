package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A paired target that has not answered since the app started has no info
// yet: its pane still opens, and its state shows in the list.
func TestReplicateTargetNotAnswered(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	id := ""
	for i := range r.state.Targets {
		if tg := &r.state.Targets[i]; !tg.IsLocal {
			tg.Live.Reachable, tg.Live.Info, id = false, nil, tg.ID
			break
		}
	}
	if id == "" {
		t.Fatal("no paired target in the test data")
	}
	r.setView("targets")
	r.list.Selected = "t|" + id
	r.showPane()
	u.Layout()
	if len(r.body.Children) == 0 || len(r.tasks.Danger) == 0 {
		t.Fatal("the target's details are empty")
	}
	if svg := nativeuitest.SVG(u, ui.Size{W: 1366, H: 768}); strings.Count(svg, "Not answering") < 3 {
		t.Fatalf("the state shows %d times, want the count tile, the row and the pane", strings.Count(svg, "Not answering"))
	}
}

// A chip wider than its cell is cut, never left out.
func TestPaintChipAtNarrow(t *testing.T) {
	_, _, u, _ := newRpTest(t)
	x := &u.Ctx
	ch := ui.NewChip("Not answering", ui.ChipDanger)
	cell := ui.Rect{X: 10, Y: 0, W: 50, H: 30}
	if w := paintChipAt(x, nativeuitest.NewHost().Measurer(), ch, cell.X, cell); w != 50 || ch.Bounds.W != 50 {
		t.Fatalf("drawn %v wide", w)
	}
}
