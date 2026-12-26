package nativeui

import "testing"

type tallBox struct {
	Node
	h float64
}

func (b *tallBox) Measure(*Ctx, Size) Size { return Size{W: 100, H: b.h} }
func (b *tallBox) Layout(_ *Ctx, r Rect)   { b.Bounds = r }
func (b *tallBox) Paint(*Ctx, Canvas)      {}
func (b *tallBox) Event(*Ctx, *Event) bool { return false }

func TestScrollComesBackOnceTheScreenIsTall(t *testing.T) {
	inner := &tallBox{h: 900}
	s := NewScroll(inner)
	u := NewUI(Light, nil, VBox(0, s))
	s.Grow = 1
	u.Resize(Size{W: 200, H: 300})
	s.Offset = 250
	kept := ScrollPlaces(u.Root)
	if len(kept) != 1 || kept[0].Top != 250 {
		t.Fatalf("kept %+v", kept)
	}
	// Opened again: short at first, tall once its figures are in.
	s.Offset, inner.h = 0, 400
	u.Layout()
	r := NewScrollRestore(u.Root, kept)
	r.Try(&u.Ctx)
	if s.Offset != 100 {
		t.Fatalf("scrolled to %v of 100", s.Offset)
	}
	inner.h = 900
	r.Try(&u.Ctx)
	if s.Offset != 250 {
		t.Fatalf("scrolled to %v", s.Offset)
	}
	// Someone scrolls: it is left alone.
	s.Offset = 30
	r.Try(&u.Ctx)
	r.Try(&u.Ctx)
	if s.Offset != 30 {
		t.Fatalf("moved to %v", s.Offset)
	}
}
