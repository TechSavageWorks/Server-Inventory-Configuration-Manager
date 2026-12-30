package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Roll back… in a row of the Roll back page: Esc in its window gives the
// keyboard back to it, Enter opens it again, and Tab reaches it (the rest of
// lab fault 250).
func TestRowButtonKeepsTheKeyboard(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	v := NewRollback(&rbAPI{})
	q := make(uiThread, 64)
	v.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), v)
	size := ui.Size{W: 1366, H: 900}
	u.Resize(size)
	go v.loadGuides()
	go v.load()
	q.drain(func() bool { return v.after != nil && v.guides != nil })
	u.Layout()
	nativeuitest.SVG(u, size)
	key := func(k ui.Key, m ui.Mods) {
		u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: k, Mods: m})
		u.Layout()
		nativeuitest.SVG(u, size)
	}
	open := func(want string) {
		t.Helper()
		if n := len(u.Overlays()); n != 1 || u.Focus() == ui.Widget(v.list) {
			t.Fatalf("%s: %d windows", want, n)
		}
		key(ui.KeyEscape, 0)
		if len(u.Overlays()) != 0 || u.Focus() != ui.Widget(v.list) {
			t.Fatalf("%s: Esc leaves %d, %T", want, len(u.Overlays()), u.Focus())
		}
	}
	b := v.fixAt["rb1"]
	at := ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
	open("the mouse")
	key(ui.KeyEnter, 0)
	open("Enter")
	// rb1's button, the chosen row rb2, its button, then out of the list.
	key(ui.KeyTab, 0)
	if key(ui.KeyEnter, 0); len(u.Overlays()) != 0 {
		t.Fatal("Enter on the row pressed a button")
	}
	u.SetFocus(v.list)
	key(ui.KeyTab, 0)
	key(ui.KeySpace, 0)
	open("Tab and Space")
	if key(ui.KeyTab, 0); u.Focus() == ui.Widget(v.list) {
		t.Fatal("Tab stays in the list")
	}
	key(ui.KeyTab, ui.ModShift)
	key(ui.KeyEnter, 0)
	open("Shift+Tab back")
	if key(ui.KeyArrowUp, 0); v.paneID != "rb1" {
		t.Fatal("the arrow keys no longer move the row", v.paneID)
	}
}
