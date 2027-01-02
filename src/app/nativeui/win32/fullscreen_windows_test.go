//go:build windows

package win32

import (
	"testing"

	"serverinventory/src/app/nativeui"
)

// Leaving full screen gives the window back as it was: maximized, with the
// Restore button working at the first press, or in its own frame (lab, T49).
func TestLeavingFullScreenGivesTheWindowBack(t *testing.T) {
	frame := func(w *Window) (r rect) { getWindowRect(w.hwnd, &r); return r }
	zoomed := func(w *Window) bool { return call(pIsZoomed, w.hwnd) != 0 }
	err := Run(Options{
		Title: "full screen test", Width: 400, Height: 300, Placement: Placement{Left: 40, Top: 50, Right: 640, Bottom: 450},
		Ready: func(w *Window) {
			defer w.Close()
			small := frame(w)
			if !w.ToggleFullScreen() || frame(w) == small {
				t.Error("full screen did not start")
			}
			if w.ToggleFullScreen() || frame(w) != small || zoomed(w) {
				t.Errorf("a normal window came back at %+v, was %+v", frame(w), small)
			}
			call(pShowWindow, w.hwnd, swShowMaximized)
			big := frame(w)
			w.ToggleFullScreen()
			if zoomed(w) {
				t.Error("the full screen window counts as maximized")
			}
			w.ToggleFullScreen()
			if !zoomed(w) || frame(w) != big {
				t.Errorf("a maximized window came back at %+v, was %+v", frame(w), big)
			}
			call(pShowWindow, w.hwnd, 9 /* SW_RESTORE */)
			if zoomed(w) || frame(w) != small {
				t.Errorf("restoring gave %+v, want %+v", frame(w), small)
			}
		},
	}, nativeui.ThemeNamed("dark"), &nativeui.Box{})
	if err != nil {
		t.Fatalf("open full screen test window: %v", err)
	}
}
