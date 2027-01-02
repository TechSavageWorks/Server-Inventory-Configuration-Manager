package nativeui

import "testing"

// A window laid out anew while the button is down moves the control away from
// the pointer: the press still counts, unless the pointer left it.
func TestAPressCountsWhenTheControlMoves(t *testing.T) {
	n := 0
	line := Text("An old error", 12, WeightNormal, ToneText)
	b := PrimaryButton("Create the VM", func() { n++ })
	u := NewUI(Light, nil, VBox(0, line, b))
	u.Resize(Size{W: 400, H: 300})
	u.Layout()
	at := Point{X: b.Bounds.X + 10, Y: b.Bounds.Bottom() - 2}
	press := func(hide bool, up Point) int {
		n, line.Hidden = 0, !hide
		u.Layout()
		at = Point{X: b.Bounds.X + 10, Y: b.Bounds.Bottom() - 2}
		u.Dispatch(&Event{Kind: MouseDown, Button: ButtonLeft, Pos: at})
		line.Hidden = hide
		u.Layout()
		u.Dispatch(&Event{Kind: MouseUp, Button: ButtonLeft, Pos: Point{X: at.X + up.X, Y: at.Y + up.Y}})
		return n
	}
	if press(true, Point{}) != 1 || press(false, Point{}) != 1 {
		t.Error("the press was lost")
	}
	if press(true, Point{Y: 120}) != 0 {
		t.Error("a press that was dragged away counts")
	}
}
