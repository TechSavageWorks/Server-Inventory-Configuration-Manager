package nativeui

import "testing"

// The fold drawers close as the page's do (rule 330): Escape from anywhere,
// a press back on the page (which still counts), the control that opened
// them, and a change of tool. Only one shows at a time.
func TestFoldDrawerCloses(t *testing.T) {
	was := Motion
	Motion = &MotionPolicy{Setting: "off"}
	defer func() { Motion = was }()
	other := 0
	var u *UI
	field := NewTextField("", nil)
	stay := false
	closed := 0
	open := func() {
		d := NewDrawer("Options", VBox(0, field))
		d.Kind, d.Stay = DrawerFold, stay
		d.OnClose = func() { closed++ }
		d.Open(&u.Ctx)
	}
	opener := SecondaryButton("Options", "", open)
	next := SecondaryButton("Next", "", func() { other++ })
	u, _ = newTestUI(HBox(8, opener, next))
	u.Resize(Size{1366, 768})
	click := func(w Widget) {
		b := w.Base().Bounds
		p := Point{b.X + b.W/2, b.Y + b.H/2}
		u.Dispatch(&Event{Kind: MouseMove, Pos: p})
		u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft})
		u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
	}
	want := func(what string, n int) {
		t.Helper()
		if len(u.overlays) != n {
			t.Fatalf("%s: %d drawers, want %d", what, len(u.overlays), n)
		}
	}
	key := func(k Key) { u.Dispatch(&Event{Kind: KeyDown, Key: k}) }

	click(opener)
	want("opened", 1)
	key(KeyEscape)
	want("Escape with focus on the page", 0)
	if closed != 1 {
		t.Fatalf("OnClose ran %d times", closed)
	}

	click(opener)
	click(opener)
	want("the opener again", 0)

	click(opener)
	click(next)
	want("a press on the page", 0)
	if other != 1 {
		t.Fatalf("the press on the page did %d things, want 1", other)
	}

	click(opener)
	u.CloseToolScoped()
	want("another tool", 0)

	click(opener)
	open()
	want("opened twice", 1)
	u.CloseToolScoped()

	// Tab goes from the opener into the drawer.
	click(opener)
	key(KeyTab)
	if u.focus == nil || !contains(u.overlays[0].Widget, u.focus) {
		t.Fatal("Tab does not reach the drawer")
	}
	key(KeyEscape)
	want("Escape with focus inside", 0)

	// A log stays open while the page is used.
	stay = true
	click(opener)
	click(next)
	want("a log and a press on the page", 1)
	if other != 2 {
		t.Fatal("the page under a log did not get the press")
	}
	click(opener)
	want("a log's own button", 0)
}
