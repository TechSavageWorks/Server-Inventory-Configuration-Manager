package nativeui

import "testing"

func listFixture() (*List, map[string][]string) {
	data := map[string][]string{
		"print01": {"PRINT01", "vCenter → Hyper-V", "Verify", "Wave 1"},
		"dc01":    {"DC01", "vCenter → Hyper-V", "Replicate", "Wave 2"},
		"brfs01":  {"BR-FS01", "vCenter → Hyper-V", "Replicate", "Wave 10"},
	}
	order := []string{"print01", "dc01", "brfs01"}
	col := func(key, title string, i int, w float64) *ListColumn {
		return &ListColumn{Key: key, Title: title, Width: w, Text: func(k string) string { return data[k][i] }}
	}
	l := NewList([]*ListColumn{col("server", "Server", 0, 188), col("how", "How it moves", 1, 169), col("stage", "Stage", 2, 202), col("wave", "Wave / plan", 3, 0)}, func() []string { return order })
	l.Checks = true
	return l, data
}

func TestListSortsSelectsTicksAndResizes(t *testing.T) {
	l, _ := listFixture()
	u, _ := newTestUI(l)
	u.Resize(Size{1305, 400})
	// Natural sort: Wave 2 before Wave 10.
	head := l.colRects()[3]
	click := func(p Point, b int) {
		u.Dispatch(&Event{Kind: MouseMove, Pos: p})
		u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: b})
		u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: b})
	}
	click(Point{head.X + 20, head.Y + 10}, ButtonLeft)
	if got := l.Order(); got[0] != "print01" || got[1] != "dc01" || got[2] != "brfs01" {
		t.Fatalf("sorted by wave: %v", got)
	}
	click(Point{head.X + 20, head.Y + 10}, ButtonLeft)
	if got := l.Order(); got[0] != "brfs01" {
		t.Fatalf("descending: %v", got)
	}
	// Row click selects; the tick column ticks without selecting.
	click(Point{300, ListHeadH + 10}, ButtonLeft)
	if l.Selected != "brfs01" {
		t.Fatalf("selected %q", l.Selected)
	}
	click(Point{10, ListHeadH + l.RowH + 10}, ButtonLeft)
	if !l.Checked["dc01"] || l.Selected != "brfs01" {
		t.Fatalf("tick: %v selected %q", l.Checked, l.Selected)
	}
	click(Point{10, 10}, ButtonLeft)
	if !l.allChecked() {
		t.Fatal("header tick ticks every row")
	}
	// Right click selects and asks for the menu.
	var menuFor string
	l.OnContext = func(k string, _ Point) { menuFor = k }
	click(Point{300, ListHeadH + 2*l.RowH + 10}, ButtonRight)
	if menuFor != "print01" || l.Selected != "print01" {
		t.Fatalf("context menu for %q, selected %q", menuFor, l.Selected)
	}
	// Dragging a column edge resizes it and reports the widths.
	mem := &memList{}
	l.Memory = mem
	edge, wide := l.colRects()[0].Right(), l.colRects()[0].W
	u.Dispatch(&Event{Kind: MouseMove, Pos: Point{edge, 10}})
	u.Dispatch(&Event{Kind: MouseDown, Pos: Point{edge, 10}, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: MouseMove, Pos: Point{edge + 40, 10}})
	u.Dispatch(&Event{Kind: MouseUp, Pos: Point{edge + 40, 10}, Button: ButtonLeft})
	if int(mem.widths["Server"]) != int(wide)+40 {
		t.Fatalf("widths %v", mem.widths)
	}
	// Keyboard moves the selection.
	u.SetFocus(l)
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyHome})
	if l.Selected != l.Order()[0] {
		t.Fatalf("Home selected %q", l.Selected)
	}
}

func TestListKeepsItsHeaderPinnedAndVirtualizes(t *testing.T) {
	keys := make([]string, 5000)
	for i := range keys {
		keys[i] = string(rune('a'+i%26)) + string(rune('0'+i%10))
	}
	l := NewList([]*ListColumn{{Key: "k", Title: "Key", Text: func(k string) string { return k }}}, func() []string { return keys })
	u, _ := newTestUI(l)
	u.Resize(Size{600, 300})
	u.Dispatch(&Event{Kind: MouseWheel, Pos: Point{100, 100}, Wheel: -40})
	c := &rec{}
	u.Paint(c)
	if l.offset <= 0 {
		t.Fatal("wheel did not scroll")
	}
	if n := len(c.ops); n > 400 {
		t.Fatalf("painted %d operations for 5000 rows; rows out of view must not be drawn", n)
	}
}

// TestListScrollsSideways: columns wider than the list scroll sideways
// with Shift+wheel or the bar along the bottom (Jobs at 1024x768).
func TestListScrollsSideways(t *testing.T) {
	l, _ := listFixture()
	u, _ := newTestUI(l)
	u.Resize(Size{400, 300})
	if l.hmax() <= 0 || l.hthumb().Empty() {
		t.Fatal("no sideways bar", l.contentW(l.viewW()), l.viewW())
	}
	x0 := l.colRects()[1].X
	p := Point{200, 100}
	u.Dispatch(&Event{Kind: MouseMove, Pos: p})
	u.Dispatch(&Event{Kind: MouseWheel, Pos: p, Wheel: -1, Mods: ModShift})
	if l.scrollX != WheelLine || l.colRects()[1].X != x0-WheelLine {
		t.Fatal("shift+wheel", l.scrollX, l.colRects()[1].X)
	}
	// Plain wheel still scrolls rows, not columns.
	u.Dispatch(&Event{Kind: MouseWheel, Pos: p, Wheel: -1})
	if l.scrollX != WheelLine {
		t.Fatal("plain wheel moved columns")
	}
	// Drag the thumb to the far right end.
	th := l.hthumb()
	g := Point{th.X + 5, th.Y + 3}
	u.Dispatch(&Event{Kind: MouseMove, Pos: g})
	u.Dispatch(&Event{Kind: MouseDown, Pos: g, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: MouseMove, Pos: Point{1000, g.Y}})
	u.Dispatch(&Event{Kind: MouseUp, Pos: Point{1000, g.Y}, Button: ButtonLeft})
	if l.scrollX != l.hmax() {
		t.Fatal("drag", l.scrollX, l.hmax())
	}
	if l.Selected != "" {
		t.Fatal("a bar drag selected a row")
	}
	// Wide enough: no bar, nothing moved.
	u.Resize(Size{1305, 400})
	if l.hmax() != 0 || l.scrollX != 0 || !l.hthumb().Empty() {
		t.Fatal("fits", l.hmax(), l.scrollX)
	}
}

// A narrow list wraps its empty line, and a short column keeps all of it.
func TestListEmptyLineWraps(t *testing.T) {
	l := NewList([]*ListColumn{{Key: "a", Title: "A", Width: 900}}, func() []string { return nil })
	l.Empty = "No migration history is recorded yet. Start a replication job, migration plan, or file share move to track sync times and errors."
	u, _ := newTestUI(l)
	x := &u.Ctx
	wide, narrow := l.Measure(x, Size{W: 1400, H: 600}).H, l.Measure(x, Size{W: 420, H: 600}).H
	if wide != ListHeadH+l.RowH || narrow <= wide+listEmptyLineH {
		t.Fatalf("wide %v narrow %v", wide, narrow)
	}
	if f := l.ShrinkFloor(true); f < narrow {
		t.Fatalf("a short column keeps %v of %v", f, narrow)
	}
}
