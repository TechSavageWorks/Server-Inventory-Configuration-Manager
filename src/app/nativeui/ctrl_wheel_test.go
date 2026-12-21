package nativeui

import "testing"

// zoomsText stands for the Terminal and the Text Editor, which zoom their own
// text with Ctrl+wheel.
type zoomsText struct {
	Fixed
	zoomed int
}

func (z *zoomsText) Event(_ *Ctx, e *Event) bool {
	if e.Kind == MouseWheel && e.Ctrl() {
		z.zoomed++
		return true
	}
	return false
}

func TestCtrlWheelReachesTheWindowUnlessAControlZoomsItsText(t *testing.T) {
	tall := &Fixed{Node: Node{FixedW: 200, FixedH: 2000}}
	scroll := NewScroll(tall)
	text := &zoomsText{Fixed: Fixed{Node: Node{FixedW: 200, FixedH: 100}}}
	root := VBox(0, scroll, text)
	scroll.FixedH = 300
	u, _ := newTestUI(root)
	u.Layout()
	root.Layout(&u.Ctx, Rect{0, 0, 200, 400})
	var window []float64
	u.CtrlWheel = func(_ *Ctx, e *Event) { window = append(window, e.Wheel) }

	in := Point{10, 10}
	u.Dispatch(&Event{Kind: MouseWheel, Pos: in, Wheel: -1, Mods: ModCtrl})
	if scroll.Offset != 0 || len(window) != 1 || window[0] != -1 {
		t.Fatalf("Ctrl+wheel over a scroll area: offset %v, window got %v", scroll.Offset, window)
	}
	u.Dispatch(&Event{Kind: MouseWheel, Pos: in, Wheel: -1})
	if scroll.Offset == 0 || len(window) != 1 {
		t.Fatalf("a plain wheel must still scroll: offset %v, window got %v", scroll.Offset, window)
	}
	u.Dispatch(&Event{Kind: MouseWheel, Pos: Point{10, text.Bounds.Y + 10}, Wheel: 1, Mods: ModCtrl})
	if text.zoomed != 1 || len(window) != 1 {
		t.Fatalf("text zoom must win: zoomed %d, window got %v", text.zoomed, window)
	}
}
