package nativeui

import "testing"

// TestGripTooltipsAndColumnFit pins the page's grip titles and the column
// grip's double-click: the column takes its own width (.tc-grip).
func TestGripTooltipsAndColumnFit(t *testing.T) {
	l, _ := listFixture()
	got := 0.0
	l.OnWidths = func(w map[string]float64) { got = w["server"] }
	u, _ := newTestUI(l)
	u.Resize(Size{1305, 400})
	edge := l.colRects()[0].Right()
	at := Point{edge, l.Bounds.Y + 10}
	if tip := l.TipAt(at); tip != "Drag to resize. Double-click for its own width." {
		t.Fatalf("grip tip %q", tip)
	}
	if tip := l.TipAt(Point{edge - 40, l.Bounds.Y + 10}); tip != "" {
		t.Fatalf("heading tip %q", tip)
	}
	u.Dispatch(&Event{Kind: MouseMove, Pos: at})
	u.Dispatch(&Event{Kind: MouseDown, Pos: at, Button: ButtonLeft, Clicks: 2})
	u.Dispatch(&Event{Kind: MouseUp, Pos: at, Button: ButtonLeft})
	if w := l.Columns[0].Width; w >= 188 || w < l.Columns[0].minW() || got != w {
		t.Fatalf("fit width %v (reported %v)", w, got)
	}
	// The release that ends the double-click does not sort the list.
	if l.SortKey != "" {
		t.Fatalf("double-click sorted by %q", l.SortKey)
	}
	// A column that draws its own cells keeps its width without FitW.
	l.Columns[1].Paint = func(*Ctx, Canvas, string, Rect) {}
	if w := l.fitWidth(&u.Ctx, 1); w != 0 {
		t.Fatalf("painted column fit %v", w)
	}

	p := NewDetailsPane(VBox(0), nil)
	pu, _ := newTestUI(VBox(0, Spacer(), p))
	pu.Resize(Size{800, 600})
	if tip := p.TipAt(Point{p.grip().X + 20, p.grip().Y + 2}); tip != "Drag to make the details taller or shorter" {
		t.Fatalf("pane grip tip %q", tip)
	}
}
