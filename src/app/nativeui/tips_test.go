package nativeui

import "testing"

// TestGripTooltipsAndColumnFit pins the page's grip titles and the column
// grip's double-click: the column takes its own width (.tc-grip).
func TestGripTooltipsAndColumnFit(t *testing.T) {
	l, _ := listFixture()
	mem := &memList{}
	l.Memory = mem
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
	got := mem.widths["Server"]
	if w := l.colRects()[0].W; w >= 188 || w < l.Columns[0].minW() || got != w {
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

// A pressed button's tooltip stays away while the pointer rests, also when
// the press puts a new button in its place, and is back after the pointer
// was somewhere else (as Chromium's title tooltips).
func TestPressedTooltipStaysAwayUntilThePointerWasElsewhere(t *testing.T) {
	button := func() *Button {
		b := NewButton("Plan settings", "", BtnDefault, nil)
		b.Tooltip = "Change how the plan runs"
		return b
	}
	other := NewButton("Other", "", BtnDefault, nil)
	row := HBox(8, button(), other)
	u, h := newTestUI(row)
	at := func(w Widget) Point { b := w.Base().Bounds; return Point{b.X + 5, b.Y + 5} }
	armed := func(p Point) bool {
		n := h.timers
		u.Dispatch(&Event{Kind: MouseMove, Pos: p})
		return h.timers > n
	}
	p := at(row.Children[0])
	if !armed(p) {
		t.Fatal("no tooltip for a button the pointer rests on")
	}
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft, Clicks: 1})
	u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	row.Children[0] = button()
	u.Layout()
	if armed(p) {
		t.Error("the tooltip comes back after the press")
	}
	armed(at(other))
	if !armed(p) {
		t.Error("no tooltip after the pointer was elsewhere")
	}
}

// A press can come before the first move over the button, and what it opens
// can take the button away and bring it back under the resting pointer.
func TestNoTooltipWhereThePointerRestsAfterAPress(t *testing.T) {
	b := NewButton("History", "", BtnDefault, nil)
	b.Tooltip = "Every migration that ran"
	next := NewButton("Next", "", BtnDefault, nil)
	next.Tooltip = "The next one"
	row := HBox(8, b, next)
	u, h := newTestUI(row)
	at := func(w Widget) Point { r := w.Base().Bounds; return Point{r.X + 5, r.Y + 5} }
	armed := func(p Point) bool {
		n := h.timers
		u.Dispatch(&Event{Kind: MouseMove, Pos: p})
		return h.timers > n
	}
	p := at(b)
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft, Clicks: 1})
	u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	if armed(p) {
		t.Error("the tooltip comes up after a press that came first")
	}
	b.Hidden = true
	u.Layout()
	armed(p)
	b.Hidden = false
	u.Layout()
	if armed(p) || armed(Point{p.X + 5, p.Y}) {
		t.Error("the tooltip comes up when the button is back")
	}
	if !armed(at(next)) {
		t.Error("no tooltip on another button")
	}
	if !armed(p) {
		t.Error("no tooltip after the pointer was elsewhere")
	}
}
