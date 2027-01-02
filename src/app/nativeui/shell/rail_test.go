package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The left bar is dragged wider, closed by dragging it narrow and opened by a
// double click, as the page's .sd-rail-grip; a tool without its own entry
// lights Jobs.
func TestRailGripAndParent(t *testing.T) {
	st := &State{Area: AreaMigration, Tool: map[Area]string{AreaMigration: "replicate"}, RailOpen: true}
	f := New(st, Callbacks{SetRail: func(open bool, w float64) {
		st.RailOpen = open
		if w > 0 {
			st.RailWidth = w
		}
	}}, ui.VBox(0))
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	at := func() ui.Point {
		b := f.grip.Bounds
		return ui.Point{X: b.X + 2, Y: b.Y + 200}
	}
	drag := func(dx float64) {
		p := at()
		u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: p, Button: ui.ButtonLeft, Clicks: 1})
		p.X += dx
		u.Dispatch(&ui.Event{Kind: ui.MouseMove, Pos: p})
		u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: p, Button: ui.ButtonLeft, Clicks: 1})
		u.Layout()
	}
	drag(60)
	if f.rail.Bounds.W != 280 {
		t.Errorf("dragged 60 px wider: %v", f.rail.Bounds.W)
	}
	drag(900)
	if f.rail.Bounds.W != 360 {
		t.Errorf("widest is 360, got %v", f.rail.Bounds.W)
	}
	drag(-300)
	if st.RailOpen || f.rail.Bounds.W != RailClosedWidth {
		t.Errorf("dragged narrow it closes, got %v", f.rail.Bounds.W)
	}
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: at(), Button: ui.ButtonLeft, Clicks: 2})
	u.Layout()
	if !st.RailOpen || f.rail.Bounds.W != 360 {
		t.Errorf("a double click opens it at its last width, got %v", f.rail.Bounds.W)
	}
	jobs, wiz := Tool{ID: "servers"}, Tool{ID: "wizard"}
	if !f.rail.lit(AreaMigration, jobs) || f.rail.lit(AreaMigration, wiz) {
		t.Error("Replicate servers should light Jobs")
	}
	st.Tool[AreaMigration] = "wizard"
	if f.rail.lit(AreaMigration, jobs) || !f.rail.lit(AreaMigration, wiz) {
		t.Error("New migration lights only itself")
	}
}
