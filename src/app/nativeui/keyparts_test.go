package nativeui

import "testing"

// Tab walks a task column's buttons one by one, past the ones that are
// off, Enter presses the marked one, and Shift+Tab comes back.
func TestTabWalksTheTasks(t *testing.T) {
	ran := ""
	task := func(name string, off bool) *Task {
		return &Task{Text: name, Disabled: off, OnClick: func() { ran = name }}
	}
	list := &TaskList{Primary: task("Read", false), Groups: []TaskGroup{{Tasks: []*Task{task("Check", true), task("Stop", false)}}}}
	before, after := NewLinkButton("Before", nil), NewLinkButton("After", nil)
	u, _ := newTestUI(VBox(0, before, list, after))
	u.Resize(Size{400, 400})
	key := func(k Key, m Mods) { u.Dispatch(&Event{Kind: KeyDown, Key: k, Mods: m}) }
	key(KeyTab, 0)
	for _, want := range []string{"Read", "Stop"} {
		key(KeyTab, 0)
		if key(KeyEnter, 0); ran != want {
			t.Fatalf("Enter ran %q, want %q", ran, want)
		}
	}
	key(KeyTab, 0)
	if u.Focus() != Widget(after) {
		t.Fatalf("after the tasks: %T", u.Focus())
	}
	key(KeyTab, ModShift)
	if key(KeySpace, 0); ran != "Stop" || u.Focus() != Widget(list) {
		t.Fatalf("back on %T, ran %q", u.Focus(), ran)
	}
}

// A control reached with Tab scrolls into view.
func TestTabScrollsIntoView(t *testing.T) {
	box := VBox(4)
	for i := 0; i < 40; i++ {
		box.Children = append(box.Children, NewLinkButton("Link", nil))
	}
	sc := NewScroll(box)
	u, _ := newTestUI(sc)
	u.Resize(Size{300, 120})
	for i := 0; i < 30; i++ {
		u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
		if b := u.Focus().Base().Bounds; b.Y < sc.Bounds.Y || b.Bottom() > sc.Bounds.Bottom() {
			t.Fatalf("press %d: the control is at %v", i+1, b)
		}
	}
}
