package nativeui

import "testing"

// On a short window a column squeezes the list to two rows and the details
// pane to its first lines; when even that is too tall the list gives its
// second row before the pane loses its content, and the lines under both
// always stay whole.
func TestShortColumnKeepsPaneAndLastLine(t *testing.T) {
	for _, h := range []float64{400, 300, 260} {
		l, _ := listFixture()
		l.Grow = 1
		p := NewDetailsPane(VBox(0), nil)
		last := Text("No servers selected.", 12.5, WeightSemibold, ToneText)
		u, _ := newTestUI(VBox(0, l, p, last))
		u.Resize(Size{1305, h})
		u.Layout()
		if b := last.Bounds.Bottom(); b > h+0.5 {
			t.Fatalf("height %v: the last line ends at %v", h, b)
		}
		if p.Bounds.H < p.ShrinkFloor(false)-0.5 {
			t.Fatalf("height %v: the pane is %v tall", h, p.Bounds.H)
		}
		if l.Bounds.H < l.ShrinkFloor(true)-0.5 {
			t.Fatalf("height %v: the list is %v tall", h, l.Bounds.H)
		}
	}
}
