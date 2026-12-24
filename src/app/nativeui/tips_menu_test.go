package nativeui

import (
	"testing"
	"time"
)

// afterHost runs the newest timer when the test says so.
type afterHost struct {
	Host
	run func()
}

func (h *afterHost) After(_ time.Duration, f func()) (cancel func()) {
	h.run = f
	return func() { h.run = nil }
}

// A menu's button shows no tooltip over the open menu, neither the one it
// had nor a new one while the pointer moves on it.
func TestNoTooltipUnderAnOpenMenu(t *testing.T) {
	b := SecondaryButton("Settings", "", func() {})
	b.Tooltip = "Application menu"
	u, _ := newTestUI(b)
	h := &afterHost{Host: u.Ctx.Host}
	u.Ctx.Host = h
	at := Point{b.Bounds.X + 5, b.Bounds.Y + 5}
	u.Dispatch(&Event{Kind: MouseMove, Pos: at})
	if h.run == nil {
		t.Fatal("no tooltip timer")
	}
	h.run()
	if u.tooltip == "" {
		t.Fatal("no tooltip on rest")
	}
	menu := NewDrawer("Menu", &Box{})
	closeMenu := u.Open(&Overlay{Widget: menu, Dismiss: func() {}, Place: func(*Ctx, Rect) Rect { return Rect{300, 200, 100, 100} }})
	if u.tooltip != "" {
		t.Fatal("the tooltip stayed over the menu")
	}
	h.run = nil
	u.setHover(nil, at)
	u.setHover(b, at)
	if h.run != nil {
		t.Fatal("a tooltip was armed under the open menu")
	}
	closeMenu()
	u.setHover(nil, at)
	u.setHover(b, at)
	if h.run == nil {
		t.Fatal("no tooltip after the menu closed")
	}
}
