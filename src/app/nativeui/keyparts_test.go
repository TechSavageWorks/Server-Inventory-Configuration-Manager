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

// The wizard's ring sits on the step Enter opens, never on the current one.
func TestTabWalksTheOpenSteps(t *testing.T) {
	got := -1
	st := NewStepper("What", "Where", "How", "When")
	for i, state := range []StepState{StepCurrent, StepDone, StepDone, StepTodo} {
		st.Steps[i].State = state
	}
	st.OnPick = func(i int) { got = i }
	u, _ := newTestUI(VBox(0, st))
	u.Resize(Size{900, 200})
	for _, want := range []int{1, 2} {
		u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
		c := &rec{}
		u.Paint(c)
		if last := c.ops[len(c.ops)-1]; last[:6] != "stroke" {
			t.Fatalf("no ring on step %d: %s", want+1, last)
		}
		if u.Dispatch(&Event{Kind: KeyDown, Key: KeyEnter}); got != want {
			t.Fatalf("Enter opened step %d, want %d", got+1, want+1)
		}
	}
}

// A read that brings the tasks up to date leaves the keys on the same task;
// when that task is gone Enter starts nothing, and Tab goes on to the one
// that took its place (rule 641).
func TestTaskKeepsTheKeysAfterARead(t *testing.T) {
	ran := ""
	task := func(name string) *Task { return &Task{Text: name, OnClick: func() { ran = name }} }
	set := func(l *TaskList, names ...string) {
		l.Groups = []TaskGroup{{}}
		for _, n := range names {
			l.Groups[0].Tasks = append(l.Groups[0].Tasks, task(n))
		}
	}
	list := &TaskList{}
	set(list, "Sync now", "Log", "Stop")
	u, _ := newTestUI(VBox(0, list))
	u.Resize(Size{400, 400})
	key := func(k Key) { u.Dispatch(&Event{Kind: KeyDown, Key: k}) }
	enter := func(want string) {
		t.Helper()
		ran = ""
		if key(KeyEnter); ran != want {
			t.Fatalf("Enter ran %q, want %q", ran, want)
		}
	}
	key(KeyTab)
	key(KeyTab)
	enter("Log")
	set(list, "Check now", "Sync now", "Log", "Stop")
	enter("Log")
	set(list, "Check now", "Stop")
	enter("")
	key(KeyTab)
	enter("Stop")
}
