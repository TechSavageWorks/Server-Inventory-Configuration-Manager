package nativeui

import "testing"

// The wheel over a disabled control scrolls what it sits in; a press on it
// still does nothing.
func TestWheelOverADisabledControlScrolls(t *testing.T) {
	pressed := false
	b := SecondaryButton("Off", "", func() { pressed = true })
	b.Disabled = true
	tall := VBox(0, b, &Fixed{Node: Node{FixedW: 200, FixedH: 2000}})
	scroll := NewScroll(tall)
	u, _ := newTestUI(scroll)
	u.Layout()
	in := Point{b.Bounds.X + 5, b.Bounds.Y + 5}
	u.Dispatch(&Event{Kind: MouseWheel, Pos: in, Wheel: -1})
	if scroll.Offset == 0 {
		t.Fatal("the wheel over a disabled button must scroll the page")
	}
	scroll.Offset = 0
	u.Layout()
	u.Dispatch(&Event{Kind: MouseDown, Button: ButtonLeft, Pos: in})
	u.Dispatch(&Event{Kind: MouseUp, Button: ButtonLeft, Pos: in})
	if pressed {
		t.Fatal("a disabled button must not run")
	}
}
