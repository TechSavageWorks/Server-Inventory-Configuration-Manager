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

// An action's window stands in the middle, as tall as its content, and only
// its buttons, its Close or Escape close it.
func TestCenterWindowMatchesThePage(t *testing.T) {
	was := Motion
	Motion = &MotionPolicy{Setting: "off"}
	defer func() { Motion = was }()
	open := func(d *Drawer, win Size) *UI {
		u, _ := newTestUI(HBox(0))
		u.Resize(win)
		d.Open(&u.Ctx)
		u.Layout()
		return u
	}
	run, cancel := PrimaryButton("Cut over now", nil), SecondaryButton("Cancel", "", nil)
	why := Text("", 12, WeightNormal, ToneMuted)
	d := NewDrawer("Cut over FS01", Text("One line.", 12, WeightNormal, ToneText), run, cancel).Center(520)
	d.SetFootLead(why, nil)
	u := open(d, Size{1366, 768})
	b := d.Bounds
	if b.W != 520 || math.Abs(b.X-423) > 1 || math.Abs(b.Y+b.H/2-384) > 1 || b.H > 200 {
		t.Fatalf("window %v", b)
	}
	if r, c := run.Bounds, cancel.Bounds; r.X-b.X > 16 || c.X <= r.Right() || c.Bottom() > b.Bottom()-8 {
		t.Fatalf("buttons %v %v in %v", r, c, b)
	}
	// What stands in the way is said above the buttons, which stay put.
	h := b.H
	why.Text = "Type the job name to confirm."
	u.Layout()
	if d.Bounds.H <= h || why.Bounds.Bottom() > run.Bounds.Y {
		t.Fatalf("reason %v over %v", why.Bounds, run.Bounds)
	}
	u.Dispatch(&Event{Kind: MouseDown, Pos: Point{5, 5}, Button: ButtonLeft})
	if len(u.overlays) != 1 {
		t.Fatal("a click beside the window closes it")
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
	if len(u.overlays) != 0 {
		t.Fatal("Escape does not close it")
	}

	// A long one ends 16 px from the edges and keeps its buttons in view.
	var lines []Widget
	for i := 0; i < 80; i++ {
		lines = append(lines, Text("A line", 12, WeightNormal, ToneText))
	}
	run2, cancel2 := PrimaryButton("Delete", nil), SecondaryButton("Cancel", "", nil)
	d = NewDrawer("Delete the plan", VBox(4, lines...), run2, cancel2).Confirm(640)
	open(d, Size{800, 600})
	if b = d.Bounds; b.H != 568 || b.W != 640 || run2.Bounds.Bottom() > b.Bottom() {
		t.Fatalf("long window %v, button %v", b, run2.Bounds)
	}
	// A confirmation has Cancel first and its action last, at the right.
	if run2.Bounds.X <= cancel2.Bounds.X || b.Right()-run2.Bounds.Right() > 16 {
		t.Fatalf("confirmation buttons %v %v", cancel2.Bounds, run2.Bounds)
	}
}
