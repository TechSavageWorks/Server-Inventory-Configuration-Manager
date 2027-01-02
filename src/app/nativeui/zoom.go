package nativeui

import "math"

// zoomSteps are the sizes a browser's zoom goes through; the window's
// smallest and largest stay usable.
var zoomSteps = []float64{0.5, 2.0 / 3, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3}

// NextZoom is the next size after zoom in dir's direction (1 larger,
// -1 smaller), or full size for 0.
func NextZoom(zoom float64, dir int) float64 {
	if dir == 0 {
		return 1
	}
	at := 0
	for i, z := range zoomSteps {
		if math.Abs(z-zoom) < math.Abs(zoomSteps[at]-zoom) {
			at = i
		}
	}
	if dir > 0 && at < len(zoomSteps)-1 {
		at++
	}
	if dir < 0 && at > 0 {
		at--
	}
	return zoomSteps[at]
}

// zoomKey reads Ctrl with Plus, Minus or 0, on the main keys or the number
// pad.
func zoomKey(e *Event) (dir int, ok bool) {
	if e.Kind != KeyDown || !e.Ctrl() || e.Alt() {
		return 0, false
	}
	switch e.Key {
	case 0xBB, 0x6B:
		return 1, true
	case 0xBD, 0x6D:
		return -1, true
	case Key('0'), 0x60:
		return 0, true
	}
	return 0, false
}
