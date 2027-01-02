package nativeui

import (
	"strconv"
	"testing"
)

// A row chosen before the list has a size is in view once it has one.
func TestSelectBeforeTheFirstLayout(t *testing.T) {
	var keys []string
	for i := 0; i < 60; i++ {
		keys = append(keys, "k"+strconv.Itoa(i))
	}
	for _, middle := range []bool{false, true} {
		l := NewList([]*ListColumn{{Title: "Name", Width: 200, Text: func(k string) string { return k }}}, func() []string { return keys })
		l.Order()
		if middle {
			l.SelectMiddle("k30")
		} else {
			l.Select("k30")
		}
		u := NewUI(Light, nil, l)
		u.Resize(Size{400, 300})
		top := l.rowTop(30) - l.offset
		if top < 0 || top+l.rowHOf("k30") > l.body().H {
			t.Errorf("middle %v: the row is at %v of %v", middle, top, l.body().H)
		}
	}
}

// A list comes back where it was left, but shows the row that was picked
// because the last one is gone (rule 639).
func TestRestoredScrollShowsTheRowPickedAnew(t *testing.T) {
	var keys []string
	for i := 0; i < 60; i++ {
		keys = append(keys, "k"+strconv.Itoa(i))
	}
	for _, anew := range []bool{false, true} {
		l := NewList([]*ListColumn{{Title: "Name", Width: 200, Text: func(k string) string { return k }}}, func() []string { return keys })
		u := NewUI(Light, nil, l)
		u.Resize(Size{400, 300})
		l.Selected = "k2"
		if anew {
			l.PickedAnew = "k2"
		}
		l.SetScrollTop(900)
		u.Layout()
		if anew != (l.offset == l.rowTop(2)) || !anew && l.offset != 900 {
			t.Errorf("anew %v: %v", anew, l.offset)
		}
	}
}

// Tab goes through a list as the page's: a heading's buttons, its rows'
// buttons, the next heading, those out of view too, which scroll in; Shift
// goes back the same way (labs, 3.6.138, point 55).
func TestTabWalksHeadingsAndRows(t *testing.T) {
	var keys []string
	for i := 0; i < 40; i++ {
		keys = append(keys, "k"+strconv.Itoa(i))
	}
	wide := &ListColumn{Title: "Next", Width: 900, Paint: func(x *Ctx, c Canvas, k string, cell Rect) {
		RowButton(x, Rect{X: cell.Right() - 60, Y: cell.Y, W: 60, H: 20})
	}}
	l := NewList([]*ListColumn{{Title: "Name", Width: 200, Text: func(k string) string { return k }}, wide}, func() []string { return keys })
	l.GroupOf = func(k string) string {
		if n, _ := strconv.Atoi(k[1:]); n < 20 {
			return "a"
		}
		return "b"
	}
	heads := map[string]Widget{"a": SecondaryButton("Open a", "", nil), "b": SecondaryButton("Open b", "", nil)}
	l.GroupHead = func(g string) Widget { return heads[g] }
	after := SecondaryButton("After", "", nil)
	box := VBox(0, l, after)
	l.FixedH = 260
	u := NewUI(Light, nil, box)
	u.Resize(Size{400, 300})
	l.Selected = "k0"
	paint := func() { u.Layout(); u.Paint(noInk{&u.Ctx}) }
	paint()
	at := func() string {
		switch f := u.Focus().(type) {
		case *Button:
			return f.Text
		case *List:
			if f.spotKey == "" {
				return "row"
			}
			s := f.onSpot(f.spots)
			if b := f.body(); s == nil || s.r.Y < b.Y || s.r.Bottom() > b.Bottom() || s.r.X < b.X || s.r.Right() > b.Right() {
				t.Errorf("%s is not in view: %v in %v", f.spotKey, s, b)
			}
			return f.spotKey
		}
		return "?"
	}
	want := []string{"Open a", "row"}
	for i, k := range keys {
		if i == 20 {
			want = append(want, "Open b")
		}
		want = append(want, k)
	}
	want = append(want, "After")
	tab := func(m Mods) { u.Dispatch(&Event{Kind: KeyDown, Key: KeyTab, Mods: m}); paint() }
	for i, w := range want {
		if tab(0); at() != w {
			t.Fatalf("stop %d is %s, not %s", i, at(), w)
		}
	}
	for i := len(want) - 2; i >= 0; i-- {
		if tab(ModShift); at() != want[i] {
			t.Fatalf("back to %d is %s, not %s", i, at(), want[i])
		}
	}
}
