package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A long Next line under the steps wraps; none of its words are cut off
// (tools lab, native 3.6.165).
func TestLongNextLineWraps(t *testing.T) {
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(0))
	next := "Next: " + awaitsSyncText + " Then test it again and cut over when the business is closed for the night."
	line := &trackLine{States: []string{trkDone, trkWarn, trkTodo, trkTodo, trkTodo}, Next: next}
	for _, w := range []float64{1200, 420, 240} {
		size := line.Measure(&u.Ctx, ui.Size{W: w})
		line.Layout(&u.Ctx, ui.Rect{W: w, H: size.H})
		c := &nativeuitest.SVGCanvas{}
		line.Paint(&u.Ctx, c)
		got := c.String()
		for _, word := range strings.Fields(next) {
			if !strings.Contains(got, strings.NewReplacer("'", "&#39;").Replace(word)) {
				t.Errorf("%v wide: %q is cut off", w, word)
			}
		}
	}
	if a, b := line.Measure(&u.Ctx, ui.Size{W: 420}).H, line.Measure(&u.Ctx, ui.Size{W: 1200}).H; a <= b {
		t.Errorf("height %v at 420, %v at 1200", a, b)
	}
}
