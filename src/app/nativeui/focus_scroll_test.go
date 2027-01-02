package nativeui_test

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// ownScroll is a screen's own type made of a Scroll, as Needs you has.
type ownScroll struct{ *ui.Scroll }

// Tab brings the control it goes to into view, whatever scrolls it.
func TestTabScrollsToTheFocus(t *testing.T) {
	for _, own := range []bool{false, true} {
		col := ui.VBox(8)
		for i := 0; i < 40; i++ {
			col.Children = append(col.Children, ui.SecondaryButton("Cut over now…", "", func() {}))
		}
		tall := ui.SecondaryButton("Tall", "", func() {})
		tall.FixedH = 300
		col.Children = append(col.Children, tall)
		s := ui.NewScroll(col)
		var root ui.Widget = s
		if own {
			root = &ownScroll{s}
		}
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), root)
		u.Resize(ui.Size{W: 400, H: 200})
		u.Layout()
		for i := range col.Children {
			u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyTab})
			u.Layout()
			b := u.Focus().Base().Bounds
			if u.Focus() != col.Children[i] {
				t.Fatalf("own %v: Tab %d went elsewhere", own, i)
			}
			if b == tall.Bounds {
				if b.Y < 0 || b.Y > 20 {
					t.Fatalf("own %v: a control taller than the view starts at %v", own, b.Y)
				}
			} else if b.Y < 0 || b.Bottom() > 200 {
				t.Fatalf("own %v: Tab %d is out of view at %v", own, i, b)
			}
		}
	}
}
