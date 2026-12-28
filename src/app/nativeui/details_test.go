package nativeui

import (
	"math"
	"regexp"
	"testing"
)

// The pane's parts sit where the page puts them (#asPane at 1366x768: the
// pane at 51,430 1307x283, Tasks at 1137,475, the next step's button at
// 1150,507 195x28, Log at 1150,567, the first action at 1150,624).
func TestDetailsPaneMatchesThePage(t *testing.T) {
	var clicked string
	tasks := &TaskList{
		Head:    "Next step",
		Primary: &Task{Text: "Cut over…", OnClick: func() { clicked = "cutover" }},
		Groups: []TaskGroup{
			{Name: "Next step", Tasks: []*Task{{Text: "Log"}}},
			{Name: "Actions", Tasks: []*Task{{Text: "Test", OnClick: func() { clicked = "test" }}, {Text: "Sync now", Disabled: true, OnClick: func() { clicked = "sync" }}}},
		},
		Danger: []*Task{{Text: "Take out of the plan"}},
	}
	p := NewDetailsPane(Text("body", 12, WeightNormal, ToneText), tasks)
	p.SetHead("DC01", "Agent → Hyper-V", NewChip("In sync, ready to cut over", ChipGood))
	root := &Box{Node: Node{Children: []Widget{p}}, Axis: AxisColumn}
	root.Style.Padding = Insets{Top: 430, Left: 51}
	u, _ := newTestUI(root)
	p.Height = 283
	u.Resize(Size{1358, 713})
	if b := p.Bounds; b.X != 51 || b.Y != 430 || b.H != 283 {
		t.Fatalf("pane %v", b)
	}
	if b := p.head.Bounds; b.Y != 439 || b.H != 35 {
		t.Fatalf("head %v", b)
	}
	if b := tasks.Bounds; b.X != 1137 || b.Y != 475 || b.W != PaneTasksW {
		t.Fatalf("tasks %v", b)
	}
	tasks.place()
	want := []Rect{{1150, 507, 195, 28}, {1150, 567, 195, 28}, {1150, 624, 195, 28}, {1150, 658, 195, 28}}
	for i, w := range want {
		if got := tasks.spots[i].r; got.X != w.X || got.W != w.W || got.H != w.H || math.Abs(got.Y-w.Y) > 1 {
			t.Fatalf("task %d at %v, want %v", i, got, w)
		}
	}
	// The destructive task is set apart below the rest (scrolled out of
	// view here, as on the page).
	if d := tasks.spots[len(tasks.spots)-1]; !d.danger || math.Abs(d.r.Y-702) > 1 {
		t.Fatalf("danger task %v", d.r)
	}
	click := func(pt Point) {
		u.Dispatch(&Event{Kind: MouseMove, Pos: pt})
		u.Dispatch(&Event{Kind: MouseDown, Pos: pt, Button: ButtonLeft})
		u.Dispatch(&Event{Kind: MouseUp, Pos: pt, Button: ButtonLeft})
	}
	click(Point{1200, 520})
	if clicked != "cutover" {
		t.Fatalf("primary click: %q", clicked)
	}
	click(Point{1200, 670})
	if clicked != "cutover" {
		t.Fatal("a disabled task ran")
	}
	// Wheel scrolls the Tasks column.
	u.Dispatch(&Event{Kind: MouseMove, Pos: Point{1200, 600}})
	u.Dispatch(&Event{Kind: MouseWheel, Pos: Point{1200, 600}, Wheel: -3})
	if tasks.offset <= 0 {
		t.Fatal("tasks did not scroll")
	}
	// Dragging the grip up makes the pane taller and reports the height.
	var reported float64
	p.OnHeight = func(h float64) { reported = h }
	g := Point{700, 434}
	u.Dispatch(&Event{Kind: MouseMove, Pos: g})
	u.Dispatch(&Event{Kind: MouseDown, Pos: g, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: MouseMove, Pos: Point{700, 384}})
	u.Dispatch(&Event{Kind: MouseUp, Pos: Point{700, 384}, Button: ButtonLeft})
	if p.Height != 333 || reported != 333 {
		t.Fatalf("height %v reported %v", p.Height, reported)
	}
}

// With room to spare, the destructive tasks sit at the bottom of the column.
func TestTaskListPinsDangerToTheBottom(t *testing.T) {
	l := &TaskList{Groups: []TaskGroup{{Name: "Actions", Tasks: []*Task{{Text: "Test"}}}}, Danger: []*Task{{Text: "Remove"}}}
	l.Layout(nil, Rect{0, 0, PaneTasksW, 400})
	l.place()
	if d := l.spots[1].r; d.Bottom() != 390 {
		t.Fatalf("danger at %v", d)
	}
}

func TestChipSizes(t *testing.T) {
	u, _ := newTestUI(HBox(0))
	x := &u.Ctx
	if h := NewChip("In sync", ChipGood).Measure(x, Size{}).H; math.Abs(h-21) > 1 {
		t.Fatalf("status chip %v high, page 21", h)
	}
	if h := NewRoleBadge("dc", false).Measure(x, Size{}).H; h != 18 {
		t.Fatalf("row badge %v high, page 18", h)
	}
	if h := NewRoleBadge("dc", true).Measure(x, Size{}).H; h != 20 {
		t.Fatalf("pane badge %v high", h)
	}
}

// RoleKinds must match the page's roleKinds table word for word.
func TestRoleKindsMatchThePage(t *testing.T) {
	src := readIndex(t)
	m := regexp.MustCompile(`(\w+):\{word:'([^']*)',name:'([^']*)',icon:'([^']*)'\}`).FindAllStringSubmatch(src[regexp.MustCompile(`roleKinds=\{`).FindStringIndex(src)[0]:], -1)
	seen := 0
	for _, g := range m {
		k, ok := RoleKinds[g[1]]
		if !ok {
			break
		}
		seen++
		if k != (RoleKind{g[2], g[3], g[4]}) {
			t.Errorf("%s: native %+v, page %v", g[1], k, g[2:])
		}
		if _, ok := roleColors[g[1]]; !ok {
			t.Errorf("%s has no badge colors", g[1])
		}
	}
	if seen != len(RoleKinds) {
		t.Fatalf("matched %d of %d roles", seen, len(RoleKinds))
	}
}

// A column scrolled down and then given fewer tasks must not stay scrolled
// past its last button (the danger tasks are pinned to the bottom).
func TestTaskListScrollFitsItsTasks(t *testing.T) {
	many := []*Task{}
	for i := 0; i < 20; i++ {
		many = append(many, &Task{Text: "Task"})
	}
	for _, page := range []bool{false, true} {
		l := &TaskList{Page: page, Groups: []TaskGroup{{Name: "Actions", Tasks: many}}, Danger: []*Task{{Text: "Take out of the plan"}}}
		l.Bounds = Rect{0, 0, 220, 200}
		l.offset = 1e6
		l.clamp()
		l.place()
		last := l.spots[len(l.spots)-1].r
		if last.Bottom() > 200 || last.Bottom() < 180 {
			t.Fatalf("page %v: the last button ends at %.0f of 200", page, last.Bottom())
		}
		l.Groups[0].Tasks = many[:2]
		l.clamp()
		if l.offset != 0 {
			t.Fatalf("page %v: still scrolled by %.0f", page, l.offset)
		}
	}
}

// A long name in a heading goes on in the next line instead of being cut
// (rule 527), and the tasks stand below it.
func TestTaskHeadingWrapsALongName(t *testing.T) {
	list := func(name string) *TaskList {
		l := &TaskList{Flow: true, Groups: []TaskGroup{{Name: name, Tasks: []*Task{{Text: "Remove"}}}}}
		u, _ := newTestUI(l)
		u.Resize(Size{200, 400})
		u.Layout()
		return l
	}
	long := list("For the selected: APP01-PRODUCTION-FILESERVER-DISK-0-CONVERTED.EXAMPLE.COM")
	heads, _ := long.place()
	short := list("Selected")
	one, _ := short.place()
	if len(one) != 1 || len(heads) < 2 {
		t.Fatalf("%d and %d lines", len(one), len(heads))
	}
	if last := heads[len(heads)-1]; long.spots[0].r.Y < last.y+taskHdH || long.spots[0].r.Y <= short.spots[0].r.Y {
		t.Errorf("task at %v, last line at %v", long.spots[0].r.Y, last.y)
	}
	for _, h := range heads {
		if w := long.x.Measure(long.headFont(), h.text).W + taskHeadSpacing*float64(len(h.text)); w > 200-25 {
			t.Errorf("%q is %v wide", h.text, w)
		}
	}
}

// The only thing a ticked row can do stands on top, also when it is
// destructive (lab: Roll back below the visible part).
func TestOnlyDestructiveActionLeadsForTickedRows(t *testing.T) {
	off := func(s string) *Task { return &Task{Text: s, Disabled: true, Sel: true} }
	l := &TaskList{Head: "Tasks", Groups: []TaskGroup{{Name: "1 selected", Tasks: []*Task{off("Cut over"), off("Test")}}}, Danger: []*Task{{Text: "Roll back", Sel: true}}}
	first := func(page bool) (string, float64) {
		l.Page = page
		l.Bounds = Rect{W: 220, H: 600}
		l.place()
		return l.spots[0].task.Text, l.spots[0].r.Y
	}
	for _, page := range []bool{false, true} {
		if s, y := first(page); s != "Roll back" || y > 90 {
			t.Errorf("page %v: %q at %v", page, s, y)
		}
	}
	if l.Labels()[0] != "Roll back" {
		t.Error(l.Labels())
	}
	l.Groups[0].Tasks[1].Disabled = false
	if s, _ := first(true); s != "Cut over" || l.Labels()[2] != "Roll back" {
		t.Errorf("another action is on: %q", s)
	}
	l.Groups[0].Tasks[1].Disabled, l.Danger[0].Disabled = true, true
	if s, _ := first(true); s != "Cut over" {
		t.Errorf("nothing is on: %q", s)
	}
}
