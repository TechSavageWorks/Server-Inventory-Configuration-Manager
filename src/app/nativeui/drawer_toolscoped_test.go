package nativeui

import "testing"

// A tool pane (Plan settings) lets the window's keys through (Ctrl+K) and
// closes when the tool or tab changes; a dialog drawer does neither.
func TestPaneDrawerIsToolScoped(t *testing.T) {
	u, _ := newTestUI(&Box{})
	calls := 0
	u.Shortcut = func(*Ctx, *Event) bool { calls++; return true }
	closed := 0
	pane := NewDrawer("Plan settings", &Box{})
	pane.Kind, pane.OnClose = DrawerPane, func() { closed++ }
	pane.Open(&u.Ctx)
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyF1})
	if calls != 1 {
		t.Fatal("the pane blocked a window shortcut")
	}
	dialog := NewDrawer("Dialog", &Box{})
	dialog.Kind = DrawerDialog
	dialog.Open(&u.Ctx)
	u.CloseToolScoped()
	if closed != 1 {
		t.Fatalf("pane OnClose ran %d times on a tool change", closed)
	}
	if n := len(u.Overlays()); n != 1 || u.Overlays()[0].Widget != dialog {
		t.Fatalf("after a tool change %d overlays remain", n)
	}
	// A pane opened without Open (no OnClose) still closes.
	bare := NewDrawer("Bare", &Box{})
	bare.Kind = DrawerPane
	u.Open(bare.Overlay())
	u.CloseToolScoped()
	if n := len(u.Overlays()); n != 1 {
		t.Fatalf("a bare pane overlay stayed open (%d)", n)
	}
}
