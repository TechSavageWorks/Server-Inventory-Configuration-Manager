package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func vmTableNames(t *vmTableW) string {
	var out []string
	for _, r := range t.cells {
		out = append(out, shownText(r[0]))
	}
	return strings.Join(out, " ")
}

// A small table sorts by what its cells are, resizes, keeps both through a
// redraw, and scrolls its rows under pinned headings.
func TestVMTableSortsAndResizes(t *testing.T) {
	old := ui.TableMemory
	defer func() { ui.TableMemory = old }()
	NewPlaces(nil).ServeTables()
	picked := -1
	make_ := func() *vmTableW {
		rows := [][]any{{"DC2", "900 MB", ui.NewSelect([]ui.Option{{Value: "a", Text: "No"}}, "a", nil)}, {"DC10", "2 GB", ""}, {"DC1", "", ""}}
		w := vmTable([]string{"Name", "Size", ""}, rows)
		w.MaxH, w.OnRow = 60, func(i int) { picked = i }
		return w
	}
	w := make_()
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(ui.Size{W: 600, H: 60})
	click := func(p ui.Point) {
		u.Dispatch(&ui.Event{Kind: ui.MouseDown, Button: ui.ButtonLeft, Clicks: 1, Pos: p})
		u.Dispatch(&ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Clicks: 1, Pos: p})
	}
	size := ui.Point{X: w.colW[0] + 10, Y: 8}
	for _, want := range []string{"DC2 DC10 DC1", "DC10 DC2 DC1", "DC2 DC10 DC1"} {
		click(size)
		if got := vmTableNames(w); got != want {
			t.Fatalf("sorted %q, want %q", got, want)
		}
	}
	click(ui.Point{X: 10, Y: 8})
	click(ui.Point{X: 10, Y: w.headH + 5})
	if picked != 2 {
		t.Fatal("picked", picked)
	}
	// Dragging the first column's edge.
	edge := ui.Point{X: 1 + w.colW[0], Y: 8}
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Button: ui.ButtonLeft, Clicks: 1, Pos: edge})
	u.Dispatch(&ui.Event{Kind: ui.MouseMove, Pos: ui.Point{X: edge.X + 50, Y: 8}})
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Clicks: 1, Pos: ui.Point{X: edge.X + 50, Y: 8}})
	wide := w.colW[0]
	if wide < edge.X+45 {
		t.Fatal("not resized", wide, edge.X)
	}
	// A press on a heading over a scrolled row sorts; the row is not hit.
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Wheel: -1, Pos: ui.Point{X: 10, Y: 40}})
	if w.sy == 0 {
		t.Fatal("rows do not scroll")
	}
	if h := ui.HitTest(w, ui.Point{X: 10, Y: 8}); h != ui.Widget(w) {
		t.Fatalf("heading covered by %T", h)
	}
	w2 := make_()
	u2 := ui.NewUI(ui.Light, nativeuitest.NewHost(), w2)
	u2.Resize(ui.Size{W: 600, H: 60})
	if got := vmTableNames(w2); got != "DC1 DC2 DC10" || w2.colW[0] != wide {
		t.Fatal("not remembered", got, w2.colW[0], wide)
	}
}
