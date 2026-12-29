package nativeui

import "testing"

// A press on a task leaves the focus on it, and Escape in the window it
// opened gives the focus back to it, not to the details' first part (lab
// fault 250).
func TestFocusComesBackToTheTaskThatOpenedAWindow(t *testing.T) {
	var u *UI
	open := func() {
		d := NewDialog("Fail over", VBox(0, SecondaryButton("One", "", nil), SecondaryButton("Two", "", nil)))
		d.Show(&u.Ctx)
	}
	l := &TaskList{Head: "Tasks", Primary: &Task{Text: "Read", OnClick: func() {}},
		Groups: []TaskGroup{{Tasks: []*Task{{Text: "Check", OnClick: func() {}}, {Text: "Fail over…", OnClick: open}}}}}
	pane := NewDetailsPane(VBox(0, Text("Body", 12, WeightNormal, ToneText)), l)
	u = NewUI(Light, nil, pane)
	u.Resize(Size{900, 400})
	press := func(r Rect) {
		at := Point{r.X + r.W/2, r.Y + r.H/2}
		u.Dispatch(&Event{Kind: MouseDown, Pos: at, Button: ButtonLeft, Clicks: 1})
		u.Dispatch(&Event{Kind: MouseUp, Pos: at, Button: ButtonLeft, Clicks: 1})
	}
	press(l.KeyParts()[2])
	if len(u.Overlays()) != 1 {
		t.Fatal("no window")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
	if len(u.Overlays()) != 0 || u.Focus() != Widget(l) || u.part != 2 || !u.Ctx.FocusVisible(l) {
		t.Fatalf("focus on %T, part %d", u.Focus(), u.part)
	}
	// Enter opens it again.
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter})
	if len(u.Overlays()) != 1 {
		t.Fatal("Enter did not press the same task")
	}
}
