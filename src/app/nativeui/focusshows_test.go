package nativeui

import "testing"

// A key does nothing on a control that is not on screen: Esc had given the
// keyboard back to a page that was switched away meanwhile, and Enter
// pressed there (migration lab, 3.6.138).
func TestKeysLeaveAHiddenPageAlone(t *testing.T) {
	pressed := 0
	btn := SecondaryButton("Test", "", func() { pressed++ })
	page := VBox(0, btn)
	other := VBox(0, SecondaryButton("Elsewhere", "", nil))
	other.Hidden = true
	u := NewUI(Light, nil, VBox(0, page, other))
	u.Resize(Size{W: 400, H: 300})
	u.SetFocus(btn)
	key := func(k Key) { u.Dispatch(&Event{Kind: KeyDown, Key: k}); u.Dispatch(&Event{Kind: KeyUp, Key: k}) }
	key(KeyEnter)
	if pressed != 1 {
		t.Fatal("Enter on the button:", pressed)
	}
	o := &Overlay{Widget: VBox(0, SecondaryButton("Close", "", nil)), Modal: true}
	o.Dismiss = func() { u.CloseOverlay(o) }
	u.Open(o)
	page.Hidden, other.Hidden = true, false
	key(KeyEscape)
	key(KeyEnter)
	key(KeySpace)
	if pressed != 1 {
		t.Fatal("a key pressed a button that is not on screen")
	}
	key(KeyTab)
	if u.Focus() == Widget(btn) {
		t.Fatal("Tab stays on the hidden page")
	}
}

// Ctrl+K and the window's other keys work with Network now open, as on the
// page.
func TestNetworkPanelLeavesTheShortcuts(t *testing.T) {
	n := &NetNow{}
	n.Focusable = true
	u := NewUI(Light, nil, n)
	u.Resize(Size{W: 900, H: 600})
	got := 0
	u.Shortcut = func(*Ctx, *Event) bool { got++; return true }
	n.Toggle(&u.Ctx)
	u.Dispatch(&Event{Kind: KeyDown, Key: 'K', Mods: ModCtrl})
	if !n.IsOpen() || got != 1 {
		t.Fatal(n.IsOpen(), got)
	}
}

type strokes struct {
	noInk
	at []Rect
}

func (s *strokes) StrokeRoundRect(r Rect, _, _ float64, _ Color) { s.at = append(s.at, r) }

// A control that draws no focus of its own gets the window's ring.
func TestEveryControlShowsItsFocus(t *testing.T) {
	w := &Fixed{Node: Node{FixedW: 80, FixedH: 20, Focusable: true}}
	u := NewUI(Light, nil, VBox(0, w))
	u.Resize(Size{W: 300, H: 200})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab})
	s := &strokes{noInk: noInk{&u.Ctx}}
	u.Paint(s)
	if u.Focus() != Widget(w) || len(s.at) != 1 || s.at[0] != w.Bounds.Inset(Uniform(-3)) {
		t.Fatal(u.Focus(), s.at)
	}
}

// The keys never go from one screen's tasks to another's (tools lab,
// 3.6.140), but stay on the task when its own column is made anew.
func TestTasksOfAnotherScreenGetNoKeys(t *testing.T) {
	ran := ""
	col := func(names ...string) *TaskList {
		l := &TaskList{Groups: []TaskGroup{{}}}
		for _, n := range names {
			n := n
			l.Groups[0].Tasks = append(l.Groups[0].Tasks, &Task{Text: n, OnClick: func() { ran = n }})
		}
		return l
	}
	page := VBox(0, col("Open", "Add to a plan"))
	u, _ := newTestUI(page)
	u.Resize(Size{400, 400})
	key := func(k Key) { u.Dispatch(&Event{Kind: KeyDown, Key: k}) }
	key(KeyTab)
	key(KeyTab)
	page.Children = []Widget{col("Sync now", "Open", "Add to a plan")}
	u.Layout()
	if key(KeyEnter); ran != "Add to a plan" {
		t.Fatalf("made anew: %q", ran)
	}
	ran = ""
	page.Children = []Widget{col("Log", "Stop")}
	u.Layout()
	if key(KeyEnter); ran != "" {
		t.Fatalf("another screen's %q ran", ran)
	}
}
