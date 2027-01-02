package nativeui

import (
	"fmt"
	"testing"
)

// Asking for each row's second line can cost a lot (Jobs reads the row's
// whole state for it), so one drawing asks a few times for a row, however
// many rows lie above it.
func TestListAsksForEachRowsHeightAFewTimes(t *testing.T) {
	const rows = 60
	var keys []string
	for i := 0; i < rows; i++ {
		keys = append(keys, fmt.Sprintf("row%02d", i))
	}
	asked, tall := 0, 5.0
	l := NewList([]*ListColumn{{Key: "a", Title: "Name", Width: 200, NoSort: true, Text: func(k string) string { return k }}}, func() []string { return keys })
	l.More = func(k string) float64 { asked++; return tall }
	u, _ := newTestUI(l)
	u.Resize(Size{600, 400})
	asked = 0
	u.Layout()
	u.Paint(&rec{})
	if asked > 4*rows {
		t.Errorf("a drawing of %d rows asked %d times", rows, asked)
	}
	// Between drawings, and in the next one, the rows are where they are now.
	if got, want := l.rowTop(10), 10*(l.RowH+5); got != want {
		t.Errorf("row 10 at %v, not %v", got, want)
	}
	tall = 9
	if got, want := l.rowTop(10), 10*(l.RowH+9); got != want {
		t.Errorf("row 10 at %v after a change, not %v", got, want)
	}
	u.Layout()
	if got, want := l.fullH(), rows*(l.RowH+9); got != want {
		t.Errorf("the rows take %v, not %v", got, want)
	}
}
