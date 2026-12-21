//go:build windows

package win32

import (
	"testing"

	"serverinventory/src/app/nativeui"
)

// TestDrawnTextMatchesItsMeasure checks that text is drawn as wide as
// MeasureText says, so wrapped labels break where the text really ends.
func TestDrawnTextMatchesItsMeasure(t *testing.T) {
	const w, h = 900, 40
	for _, c := range []struct {
		font nativeui.Font
		text string
	}{
		{nativeui.Font{Family: "Segoe UI", Size: 11, Weight: 400}, "Terminal fonts, appearance, tabs, and session controls are available through Terminal"},
		{nativeui.Font{Family: "Segoe UI", Size: 14, Weight: 700}, "Network Toolkit"},
		{nativeui.Font{Family: "Segoe UI", Size: 12, Weight: 600}, "Keyboard shortcuts and help"},
	} {
		b, err := NewBitmap(w, h, 1)
		if err != nil {
			t.Skip(err)
		}
		m := b.Canvas().MeasureText(c.font, c.text).W
		b.Paint(func(cv nativeui.Canvas) {
			cv.FillRect(nativeui.Rect{W: w, H: h}, nativeui.Color{A: 255})
			cv.Text(c.font, nativeui.Color{R: 255, G: 255, B: 255, A: 255}, 2, 4, c.text)
		})
		right := 0
		for y := int32(0); y < h; y++ {
			for x := int32(0); x < w; x++ {
				if p := b.c.pixel(x, y); p.R > 60 && int(x) > right {
					right = int(x)
				}
			}
		}
		drawn := float64(right - 2 + 1)
		sum := 0.0
		for _, r := range c.text {
			sum += b.Canvas().MeasureText(c.font, string(r)).W
		}
		t.Logf("%v %q: measured %.1f, per-character sum %.1f, drawn %.1f", c.font, c.text, m, sum, drawn)
		if drawn < m-4 || drawn > m+2 {
			t.Errorf("%q drawn %.1f px wide, measured %.1f", c.text, drawn, m)
		}
		b.Close()
	}
}
