package nativeui

import (
	"reflect"
	"testing"
)

type memList struct {
	widths map[string]float64
	title  string
	desc   bool
}

func (m *memList) ListWidths() map[string]float64     { return m.widths }
func (m *memList) SetListWidths(w map[string]float64) { m.widths = w }
func (m *memList) ListSort() (string, bool)           { return m.title, m.desc }
func (m *memList) SetListSort(t string, d bool)       { m.title, m.desc = t, d }

func threeCols() []*ListColumn {
	text := func(k string) string { return k }
	return []*ListColumn{{Key: "a", Title: "A", Width: 200, Text: text}, {Key: "b", Title: "B", Width: 200, Text: text}, {Key: "c", Title: "C", Width: 200, Text: text}}
}

// Untouched columns narrow together before the list scrolls sideways.
func TestColumnsNarrowToFit(t *testing.T) {
	l := NewList(threeCols(), func() []string { return []string{"x"} })
	u, _ := newTestUI(l)
	u.Resize(Size{480, 200})
	if l.hmax() != 0 || l.colRects()[0].W != 160 {
		t.Fatalf("at 480: hmax %v, first %v", l.hmax(), l.colRects()[0].W)
	}
	u.Resize(Size{300, 200})
	if w := l.colRects()[0].W; l.hmax() <= 0 || w != 144 {
		t.Fatalf("at 300: hmax %v, first %v", l.hmax(), w)
	}
	u.Resize(Size{900, 200})
	if r := l.colRects(); r[0].W != 200 || r[2].W != 500 {
		t.Fatalf("at 900: %v", r)
	}
}

// A resized list always fits: the last column gives its room first, then
// the columns to the right (tcSet), and the widths come back.
func TestResizedColumnsAlwaysFit(t *testing.T) {
	mem := &memList{}
	l := NewList(threeCols(), func() []string { return []string{"x"} })
	l.Memory = mem
	u, _ := newTestUI(l)
	u.Resize(Size{600, 200})
	l.setWidth(0, 300)
	if r := l.colRects(); r[0].W != 300 || r[1].W != 200 || r[2].W != 100 {
		t.Fatalf("after 300: %v", r)
	}
	l.setWidth(0, 420)
	if r := l.colRects(); r[0].W != 420 || r[1].W != 140 || r[2].W != 40 {
		t.Fatalf("after 420: %v", r)
	}
	l.saveWidths()
	if want := map[string]float64{"A": 420, "B": 140}; !reflect.DeepEqual(mem.widths, want) {
		t.Fatalf("saved %v", mem.widths)
	}
	again := NewList(threeCols(), l.Rows)
	again.Memory = mem
	v, _ := newTestUI(again)
	v.Resize(Size{400, 200})
	if r := again.colRects(); again.hmax() != 0 || r[0].W != 270 {
		t.Fatalf("restored narrower: %v", r)
	}
}

// Headings sort lowest first, highest first, then the usual order again.
func TestHeadingSortCycle(t *testing.T) {
	mem := &memList{}
	l := NewList(threeCols(), func() []string { return []string{"m", "z", "a"} })
	l.Memory = mem
	u, _ := newTestUI(l)
	u.Resize(Size{600, 200})
	for i, want := range [][]string{{"a", "m", "z"}, {"z", "m", "a"}, {"m", "z", "a"}} {
		l.sortBy(l.Columns[1])
		if got := l.Order(); !reflect.DeepEqual(got, want) {
			t.Fatalf("press %d: %v", i+1, got)
		}
		if on := i < 2; on != (mem.title == "B") || mem.desc != (i == 1) {
			t.Fatalf("press %d kept %q %v", i+1, mem.title, mem.desc)
		}
	}
	mem.title, mem.desc = "C", true
	u.Layout()
	if l.SortKey != "c" || !l.SortDesc {
		t.Fatalf("kept sort not taken up: %q %v", l.SortKey, l.SortDesc)
	}
}

// Cells sort by what they are, and empty ones stay last both ways.
func TestCellsSortByValue(t *testing.T) {
	for _, c := range []struct {
		title    string
		in, want []string
	}{
		{"Size", []string{"2 TB", "—", "900 GB", "1,024 MB"}, []string{"1,024 MB", "900 GB", "2 TB", "—"}},
		{"Last copy", []string{"2 hours ago", "under a minute ago", "never", "3 days ago"}, []string{"3 days ago", "2 hours ago", "under a minute ago", "never"}},
		{"Read", []string{"5:01 PM", "11:20 AM"}, []string{"11:20 AM", "5:01 PM"}},
		{"Address", []string{"192.0.2.100", "192.0.2.20"}, []string{"192.0.2.20", "192.0.2.100"}},
		{"State", []string{"Finished", "Ready", "Failed", "In sync"}, []string{"Failed", "Ready", "In sync", "Finished"}},
		{"Took", []string{"1h30m", "45 min", "20 s"}, []string{"20 s", "45 min", "1h30m"}},
		{"Name", []string{"Wave 10", "wave 2", ""}, []string{"wave 2", "Wave 10", ""}},
	} {
		col := &ListColumn{Title: c.title, Text: func(k string) string { return k }}
		rows := append([]string(nil), c.in...)
		sortRows(rows, col, false)
		if !reflect.DeepEqual(rows, c.want) {
			t.Errorf("%s: %q", c.title, rows)
		}
		sortRows(rows, col, true)
		if b := c.want[len(c.want)-1]; sortBlank.MatchString(b) && rows[len(rows)-1] != b {
			t.Errorf("%s highest first: %q", c.title, rows)
		}
	}
}

// Headings are never cut while no column was resized: the others give way,
// then the list scrolls sideways. Spread shares spare room among all.
func TestHeadingsAreNeverCut(t *testing.T) {
	cols := threeCols()
	cols[1].Title, cols[1].Width = "Recovery point", 110
	l := NewList(cols, func() []string { return []string{"x"} })
	u, _ := newTestUI(l)
	for w := 900.0; w >= 200; w -= 50 {
		u.Resize(Size{w, 200})
		for i, r := range l.colRects() {
			if r.W < l.heads[i] {
				t.Fatalf("at %v column %d is %v wide, its heading needs %v", w, i, r.W, l.heads[i])
			}
		}
	}
	u.Resize(Size{480, 200})
	if l.hmax() != 0 {
		t.Fatalf("scrolls at 480 by %v though the other columns can give way", l.hmax())
	}
	s := NewList(threeCols(), func() []string { return []string{"x"} })
	s.Spread = true
	v, _ := newTestUI(s)
	v.Resize(Size{900, 200})
	if r := s.colRects(); r[0].W != 300 || r[2].W != 300 {
		t.Fatalf("spread: %v", r)
	}
}
