package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A window too short for a screen scrolls it with the wheel; a tall enough
// one lays the screen out in exactly the room there is.
func TestShortWindowScrollsTheScreen(t *testing.T) {
	page := ui.VBox(0)
	st := &State{Area: AreaMigration, Tool: map[Area]string{AreaMigration: "servers"}}
	f := New(st, Callbacks{}, page)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 910, H: 445})
	top := page.Bounds.Y
	if page.Bounds.H != ui.MinScreenH || page.Bounds.Right() > 910-10 {
		t.Fatalf("short: %+v", page.Bounds)
	}
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: 500, Y: 200}, Wheel: -20})
	if got, end := page.Bounds.Bottom(), f.body.Bounds.Bottom(); got != end || page.Bounds.Y >= top {
		t.Fatalf("after the wheel the screen ends at %v of %v", got, end)
	}
	// A list with nothing to scroll leaves the wheel to the screen.
	l := ui.NewList([]*ui.ListColumn{{Key: "a", Title: "A", Width: 100}}, func() []string { return []string{"1"} })
	l.Grow = 1
	page.Children = []ui.Widget{l}
	u.Layout()
	u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: ui.Point{X: 500, Y: 200}, Wheel: 20})
	if page.Bounds.Y != top {
		t.Fatalf("the short list kept the wheel: screen at %v, want %v", page.Bounds.Y, top)
	}
	u.Resize(ui.Size{W: 1366, H: 768})
	if page.Bounds != f.body.Bounds {
		t.Fatalf("tall: %+v in %+v", page.Bounds, f.body.Bounds)
	}
}
