package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// TestStatTilesDockCompact pins the page's @media (max-height:760px)
// .dock-top .mp-stat rule: summary-bar tiles go to one 30 px line on a
// short window and keep two lines elsewhere.
func TestStatTilesDockCompact(t *testing.T) {
	for _, c := range []struct {
		dock bool
		h, w float64
	}{{true, 737, 30.3}, {true, 900, 47.2}, {false, 737, 47.2}} {
		s := &StatTiles{Dock: c.dock, Tiles: RdTiles, Counts: map[string]int{"all": 3}, hover: -1}
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0, s, ui.Spacer()))
		u.Resize(ui.Size{W: 1366, H: c.h})
		u.Layout()
		if got := s.Bounds.H; got != c.w {
			t.Fatalf("dock %v window %v: tile height %v, want %v", c.dock, c.h, got, c.w)
		}
	}
}
