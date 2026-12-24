//go:build windows

package win32

import (
	"testing"

	"serverinventory/src/app/nativeui"
)

// A window opens at the placement it is given and reports its frame when it
// closes, so the next start opens where this one was.
func TestWindowOpensAtItsPlacementAndReportsIt(t *testing.T) {
	want := Placement{Left: 40, Top: 50, Right: 40 + 900, Bottom: 50 + 640}
	var reported []Placement
	var opened Placement
	err := Run(Options{
		Title: "placement test", Width: 400, Height: 300, Placement: want,
		OnPlacement: func(p Placement) { reported = append(reported, p) },
		Ready: func(w *Window) {
			var wr rect
			getWindowRect(w.hwnd, &wr)
			opened = Placement{Left: wr.Left, Top: wr.Top, Right: wr.Right, Bottom: wr.Bottom}
			// Moving the window (as a drag ends) reports the new frame.
			call(pSetWindowPos, w.hwnd, 0, 60, 70, 920, 660, swpNoZOrder|swpNoActivate)
			// Maximize and Restore are each saved at once, and Restore
			// returns to the normal frame.
			call(pShowWindow, w.hwnd, swShowMaximized)
			if n := len(reported); n == 0 || !reported[n-1].Maximized {
				t.Errorf("maximizing reported %+v", reported)
			}
			call(pShowWindow, w.hwnd, 9 /* SW_RESTORE */)
			if n := len(reported); n == 0 || reported[n-1].Maximized {
				t.Errorf("restoring reported %+v", reported)
			}
			w.Close()
		},
	}, nativeui.ThemeNamed("dark"), &nativeui.Box{})
	if err != nil {
		t.Fatalf("open placement test window: %v", err)
	}
	if opened != want {
		t.Fatalf("opened at %+v, want %+v", opened, want)
	}
	if len(reported) == 0 {
		t.Fatal("closing reported no placement")
	}
	last := reported[len(reported)-1]
	if (last != Placement{Left: 60, Top: 70, Right: 980, Bottom: 730}) {
		t.Fatalf("reported %+v", last)
	}
}
