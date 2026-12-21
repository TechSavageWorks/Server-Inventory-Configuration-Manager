package nativeui

import (
	"math"
	"testing"
)

// The Log drawer at 1366x768 on the page: dialog at 686,0 680x768, head
// 53 px, Close at 1297.4,12 52.6x28, body content from 703,~70.
func TestDrawerMatchesThePage(t *testing.T) {
	was := Motion
	Motion = &MotionPolicy{Setting: "off"}
	defer func() { Motion = was }()
	first := SecondaryButton("Copy all", "", nil)
	d := NewDrawer("Log: DC01", HBox(6, first))
	d.Width = DrawerWide
	closed := 0
	d.OnClose = func() { closed++ }
	u, _ := newTestUI(HBox(0))
	u.Resize(Size{1366, 768})
	o := d.Overlay()
	d.OnClose = func() { closed++; u.CloseOverlay(o) }
	u.Open(o)
	if b := d.Bounds; b != (Rect{686, 0, 680, 768}) {
		t.Fatalf("drawer %v", b)
	}
	if b := d.close.Bounds; math.Abs(b.Right()-1350) > 1 || b.Y != 12 || b.H != 28 {
		t.Fatalf("Close %v", b)
	}
	if b := first.Bounds; b.X != 703 || math.Abs(b.Y-67) > 3 {
		t.Fatalf("body starts at %v", b)
	}
	if Visible(d.foot) {
		t.Fatal("no buttons, no footer")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
	if closed != 1 || len(u.overlays) != 0 {
		t.Fatalf("Escape: closed %d, overlays %d", closed, len(u.overlays))
	}
	// Narrow windows: 94% of the width.
	if r := d.Place(nil, Rect{0, 0, 600, 600}); r.W != 564 || r.X != 36 {
		t.Fatalf("narrow window %v", r)
	}
}

func TestDrawerFooterKeepsItsButtonsAtTheRight(t *testing.T) {
	was := Motion
	Motion = &MotionPolicy{Setting: "off"}
	defer func() { Motion = was }()
	save := SecondaryButton("Save", "", nil)
	d := NewDrawer("Rehearsal options", Text("x", 12, WeightNormal, ToneText), save)
	d.SetStatus("Not saved yet")
	u, _ := newTestUI(HBox(0))
	u.Resize(Size{1366, 768})
	u.Open(d.Overlay())
	if b := save.Bounds; math.Abs(b.Right()-1350) > 1 || b.Bottom() > 768-10+0.5 {
		t.Fatalf("Save at %v", b)
	}
	if !Visible(d.foot) {
		t.Fatal("footer hidden")
	}
}
