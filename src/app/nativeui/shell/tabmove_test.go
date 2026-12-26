package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The area tabs are dragged into another order, and a click still opens one.
func TestAreaTabsMove(t *testing.T) {
	st := demoState()
	u, f, _ := newFrame(t, st)
	var saved []string
	f.Do.TabOrder = func() []string { return saved }
	f.Do.MoveTabs = func(ids func() []string, rects func() []ui.Rect) *ui.TabMover {
		return &ui.TabMover{Rects: rects, Move: func(a, b int) { saved = ui.MoveID(ids(), a, b) }}
	}
	u.Layout()
	mid := func(id string) ui.Point {
		r, _ := f.SpotRect("tab-" + id)
		return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	}
	area := st.Area
	from, to := mid("report"), mid("discovery")
	to.X -= 10
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: from, Button: ui.ButtonLeft})
	u.Dispatch(&ui.Event{Kind: ui.MouseMove, Pos: to})
	u.Layout()
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: to, Button: ui.ButtonLeft})
	if len(saved) != 3 || saved[0] != "report" || mid("report").X > mid("discovery").X || st.Area != area {
		t.Fatal(saved, st.Area)
	}
	click(u, mid("report"))
	if st.Area != AreaReport {
		t.Fatal("a click no longer opens the tab")
	}
}
