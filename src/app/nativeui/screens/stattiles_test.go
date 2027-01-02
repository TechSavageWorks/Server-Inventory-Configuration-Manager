package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// The plan's count tiles wrap as the page's do and never cut their words.
func TestStatTilesWrapInsteadOfCutting(t *testing.T) {
	s := &StatTiles{Dock: true, Tiles: PlanTiles, Counts: map[string]int{"total": 5}, hover: -1}
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	for _, w := range []float64{1200, 721, 400} {
		u.Resize(ui.Size{W: w, H: 900})
		u.Layout()
		rows := map[float64]float64{}
		for i, r := range s.rects() {
			if r.W < 86 {
				t.Fatalf("at %v tile %v is %v wide", w, PlanTiles[i][1], r.W)
			}
			rows[r.Y] = r.Right()
		}
		if w == 1200 && len(rows) != 1 || w < 727 && len(rows) < 2 {
			t.Fatalf("at %v: %d rows", w, len(rows))
		}
		for _, right := range rows {
			if right < w-1 || right > w+1 {
				t.Fatalf("at %v a row ends at %v", w, right)
			}
		}
	}
}
