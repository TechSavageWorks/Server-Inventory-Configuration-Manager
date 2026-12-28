package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Plan settings' pane opens under the area tabs, also while the update bar
// pushes them down, so another tab can always be clicked.
func TestPaneStartsUnderTheTabsWithTheUpdateBar(t *testing.T) {
	st := &State{Area: AreaMigration, Tool: map[Area]string{AreaMigration: "servers"}}
	f := New(st, Callbacks{}, ui.VBox(0))
	bar := ui.VBox(0)
	bar.FixedH = 44
	f.SetBanner(bar)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	d := ui.NewDrawer("Plan settings", ui.VBox(0))
	d.Kind = ui.DrawerPane
	d.Open(&u.Ctx)
	if d.Bounds.Y < f.top.Bounds.Bottom() {
		t.Fatalf("the pane starts at %v over the top bar's end %v", d.Bounds.Y, f.top.Bounds.Bottom())
	}
	if f.top.Bounds.Y < 44 || d.Bounds.Bottom() > 768-StatusBarHeight {
		t.Fatalf("top bar at %v, pane to %v", f.top.Bounds.Y, d.Bounds.Bottom())
	}
}
