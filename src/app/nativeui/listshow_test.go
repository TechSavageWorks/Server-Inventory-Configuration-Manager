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
