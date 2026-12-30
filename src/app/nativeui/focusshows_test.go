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
