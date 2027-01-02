package nativeui

import "testing"

// After Hide details the head's own buttons take every press: the tasks
// and the body, which stood where the head is now, take none. All tools
// share this pane.
func TestTheHeadWorksWhileTheDetailsAreHidden(t *testing.T) {
	for _, right := range []bool{false, true} {
		tasks := &TaskList{Primary: &Task{Text: "Cut over…"}, Groups: []TaskGroup{{Tasks: []*Task{{Text: "Test"}, {Text: "Roll back"}, {Text: "Pause"}}}}}
		body := VBox(8)
		for i := 0; i < 30; i++ {
			body.Children = append(body.Children, Text("line", 12, WeightNormal, ToneText))
		}
		p := NewDetailsPane(body, tasks)
		var u *UI
		p.UsePage(nil, false, func() { u.Layout() })
		p.SetHead("Finance", "")
		list := VBox(0)
		list.Grow = 1
		root := VBox(8, list, NewDockBar(p))
		u, _ = newTestUI(root)
		u.Resize(Size{1440, 900})
		p.SetState(PaneState{Right: right})
		press := func(b *Button) {
			t.Helper()
			r := b.Bounds
			if r.W <= 0 || b.Hidden {
				t.Fatalf("right %v: %q is not shown", right, b.Text)
			}
			clickAt(u, Point{r.X + r.W/2, r.Y + r.H/2})
			u.Layout()
		}
		press(p.page.hide)
		if !p.Hides() {
			t.Fatalf("right %v: not hidden", right)
		}
		press(p.page.hide)
		if p.Hides() {
			t.Fatalf("right %v: Show details did nothing", right)
		}
		press(p.page.hide)
		press(p.page.dock)
		if p.State().Right == right {
			t.Fatalf("right %v: %q did nothing", right, p.page.dock.Text)
		}
	}
}

// Jobs' pane has its own look, and its head can hold buttons too.
func TestAHiddenPaneLeavesTheHeadFree(t *testing.T) {
	tasks := &TaskList{Primary: &Task{Text: "Cut over…"}}
	p := NewDetailsPane(VBox(8, Text("line", 12, WeightNormal, ToneText)), tasks)
	p.Remember(nil, nil)
	list := VBox(0)
	list.Grow = 1
	u, _ := newTestUI(VBox(8, list, p))
	u.Resize(Size{1440, 900})
	p.SetHide(true)
	u.Layout()
	if b := p.head.Bounds; b.W <= 0 || tasks.Bounds.Contains(Point{b.Right() - 20, b.Y + b.H/2}) || p.scroll.Bounds.H > 0 {
		t.Fatalf("head %v under tasks %v or body %v", b, tasks.Bounds, p.scroll.Bounds)
	}
}

// Picking a row whose details want less room never makes the pane lower:
// the rows above would move away from under the pointer (rule 543). A new
// window height starts afresh.
func TestPickingARowNeverMakesThePaneLower(t *testing.T) {
	p := NewDetailsPane(VBox(8), nil)
	var u *UI
	p.UsePage(nil, false, func() { u.Layout() })
	list := VBox(0)
	list.Grow = 1
	u, _ = newTestUI(VBox(8, list, NewDockBar(p)))
	u.Resize(Size{1280, 800})
	low := p.Bounds.H
	p.BodyLeast = 278
	u.Layout()
	high := p.Bounds.H
	if high <= low {
		t.Fatal("drive cards make the pane higher", low, high)
	}
	p.BodyLeast = 0
	u.Layout()
	if p.Bounds.H != high {
		t.Fatal("the pane got lower with the next row", high, p.Bounds.H)
	}
	u.Resize(Size{1280, 760})
	if p.Bounds.H >= high {
		t.Fatal("a new window height starts afresh", p.Bounds.H)
	}
}

// A pane inside the page without tasks (Directory, Exchange) keeps Hide
// details beside its title, not at the far edge.
func TestInlinePaneKeepsHideBesideTheTitle(t *testing.T) {
	p := NewDetailsPane(VBox(8, Text("line", 12, WeightNormal, ToneText)), nil)
	p.UsePage(nil, true, nil)
	k := p.head.Children
	if _, last := k[len(k)-1].(*spacer); !last {
		t.Fatal("the buttons stand at the edge")
	}
}
