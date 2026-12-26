package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The bars make their controls anew on every layout; Tab still walks them
// from the first press after a start, and the ring shows.
func TestTabWalksTheBarsWhileTheyRedraw(t *testing.T) {
	u, f, _ := newFrame(t, demoState())
	seen := map[string]bool{}
	for i := 0; i < 8; i++ {
		u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyTab})
		u.Layout()
		w := u.Focus()
		if w == nil || ui.Find(f, w.Base().ID) != w || !u.Ctx.FocusVisible(w) {
			t.Fatalf("press %d: focus is on %+v", i+1, w)
		}
		if seen[w.Base().ID] {
			t.Fatalf("press %d is back on %s", i+1, w.Base().ID)
		}
		seen[w.Base().ID] = true
	}
}
