package nativeui

import "testing"

func TestDisabledButtonsSayWhy(t *testing.T) {
	b := SecondaryButton("Next", "", nil)
	b.Disabled = true
	root := HBox(0, b)
	if got := tooltipOf(root, b); got != offGeneral {
		t.Fatalf("general: %q", got)
	}
	b.Tooltip = "Sync now"
	if got := tooltipOf(root, b); got != "Sync now. "+offGeneral {
		t.Fatalf("short own: %q", got)
	}
	b.Tooltip = "Choose a server in the list above first."
	if got := tooltipOf(root, b); got != b.Tooltip {
		t.Fatalf("own: %q", got)
	}
	b.Tooltip = ""

	f := NewWizardFooter(b)
	f.Why.Text = "Pick one or more reports."
	if got := tooltipOf(f, b); got != "Pick one or more reports." {
		t.Fatalf("footer: %q", got)
	}

	tick := NewConfirmTick("I understand this deletes the plan.", nil)
	box := VBox(0, tick, HBox(0, b))
	if got := tooltipOf(box, b); got != "Tick \u201cI understand this deletes the plan\u201d first." {
		t.Fatalf("tick: %q", got)
	}
	tick.Checked = true
	if got := tooltipOf(box, b); got != offGeneral {
		t.Fatalf("ticked: %q", got)
	}
	b.Disabled = false
	if got := tooltipOf(box, b); got != "" {
		t.Fatalf("on: %q", got)
	}

	task := &Task{Text: "Sync now", Disabled: true}
	if got := task.tip(); got != offInPane {
		t.Fatalf("task: %q", got)
	}
	// The tip is the task's under the pointer, not the one before it.
	list := &TaskList{Groups: []TaskGroup{{Name: "Actions", Tasks: []*Task{task, {Text: "Log", Tooltip: "Open the log of this server"}}}}}
	list.Layout(&Ctx{}, Rect{0, 0, 250, 300})
	list.place()
	for i, want := range []string{offInPane, "Open the log of this server"} {
		r := list.spots[i].r
		if got := list.TipAt(Point{r.X + 5, r.Y + 5}); got != want {
			t.Fatalf("task %d: %q", i, got)
		}
	}
}
