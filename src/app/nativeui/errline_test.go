package nativeui

import (
	"strings"
	"testing"
)

func TestErrLineOpensInPlace(t *testing.T) {
	if _, ok := NewErrLine(Text("The host did not answer.", 12, WeightNormal, ToneBad)).(*Label); !ok {
		t.Fatal("a short text gets a Details link")
	}
	whole := "The copy of SQL01 stopped. " + strings.Repeat("The host esx01.example.com closed the connection while disk 2 was read. ", 3)
	show := func() (*ErrLine, *UI) {
		e := NewErrLine(Text(whole, 12, WeightNormal, ToneBad)).(*ErrLine)
		u, _ := newTestUI(VBox(0, e))
		u.Resize(Size{300, 600})
		return e, u
	}
	e, u := show()
	short := e.Bounds.H
	if e.Shown() != "The copy of SQL01 stopped." || e.link.Text != "Details" || e.link.Bounds.W <= 0 {
		t.Fatalf("%q, link %q %v", e.Shown(), e.link.Text, e.link.Bounds)
	}
	clickAt(u, Point{e.link.Bounds.X + 4, e.link.Bounds.Y + 6})
	if e.Shown() != whole || e.link.Text != "Less" || e.Bounds.H <= short {
		t.Fatalf("open: %q, link %q, %v tall (short %v)", e.Shown(), e.link.Text, e.Bounds.H, short)
	}
	// A screen drawn again keeps it open.
	if e, u = show(); !e.Open() {
		t.Fatal("closed when drawn again")
	}
	clickAt(u, Point{e.link.Bounds.X + 4, e.link.Bounds.Y + 6})
	if e.Open() {
		t.Fatal("Less left it open")
	}
}
