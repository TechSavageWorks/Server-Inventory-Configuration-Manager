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

// Scrolling with the pointer at rest takes the tooltip away: what it named
// is no longer under it.
func TestWheelHidesTheTooltip(t *testing.T) {
	var many []*Task
	for i := 0; i < 40; i++ {
		many = append(many, &Task{Text: "Task", Tooltip: "Tip " + string(rune('A'+i%26))})
	}
	list := &TaskList{Groups: []TaskGroup{{Name: "Actions", Tasks: many}}}
	u := NewUI(Light, nil, list)
	u.Resize(Size{250, 300})
	list.place()
	third := list.spots[3].r
	at := Point{third.X + 20, third.Y + 10}
	u.Dispatch(&Event{Kind: MouseMove, Pos: at})
	before := u.tipPart
	u.tooltip = before
	u.Dispatch(&Event{Kind: MouseWheel, Pos: at, Wheel: -3})
	if before == "" || u.tooltip != "" || u.tipPart == before || u.tipPart != list.TipAt(at) {
		t.Fatalf("before %q, shown %q, now %q", before, u.tooltip, u.tipPart)
	}
}
