package shell

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

type countHost struct {
	*nativeuitest.Host
	asked int
}

func (h *countHost) Invalidate() { h.asked++ }

// The window lays itself out before every paint. The top bar makes its
// buttons anew each time, so a pressed one must hand its focus on without
// asking for another paint, or the window never rests.
func TestPressedTabLetsTheWindowRest(t *testing.T) {
	st := demoState()
	u, _, h := newFrame(t, st)
	count := &countHost{Host: h}
	u.Ctx.Host = count
	pressed := 0
	var first []ui.Widget
	ui.Walk(u.Root, func(w ui.Widget) bool {
		if w.Base().Focusable && !w.Base().Disabled {
			first = append(first, w)
		}
		return true
	})
	for _, w := range first {
		b := w.Base().Bounds
		u.SetFocus(w)
		u.Layout()
		u.Paint(h.C)
		count.asked = 0
		for i := 0; i < 3; i++ {
			u.Layout()
			u.Paint(h.C)
		}
		if count.asked > 0 {
			t.Errorf("the control at %v asks for %d repaints at rest", b, count.asked)
		}
		if u.Focus() != nil && u.Focus() != w {
			pressed++
		}
	}
	if len(first) == 0 || pressed == 0 {
		t.Fatalf("%d controls tried, %d made anew: the test covers nothing", len(first), pressed)
	}
}
