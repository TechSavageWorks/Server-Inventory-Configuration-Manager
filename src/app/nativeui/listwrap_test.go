package nativeui

import (
	"strings"
	"testing"
)

// A Wrap column shows all of a long text on more lines, its row grows, and the
// rows under it move down with it.
func TestListWrapsLongText(t *testing.T) {
	long := "Rolled back in the migration plan Branch servers, second weekend. Choose Migrate again on its row in Jobs"
	text := map[string]string{"a": long, "b": "Short"}
	l := NewList([]*ListColumn{{Key: "vm", Title: "VM", Width: 160, Text: func(k string) string { return k }},
		{Key: "note", Title: "Notes", Width: 200, Wrap: true, Text: func(k string) string { return text[k] }}},
		func() []string { return []string{"a", "b"} })
	u, _ := newTestUI(l)
	u.Resize(Size{420, 400})
	lines := l.wrapped[cellID{"a", 1}].lines
	if len(lines) < 2 || strings.Join(lines, " ") != long {
		t.Fatalf("lines %q", lines)
	}
	if want := l.RowH + float64(len(lines)-1)*l.wrapLineH(l.Columns[1]); l.rowHOf("a") != want || l.rowTop(1) != want || l.rowHOf("b") != l.RowH {
		t.Fatalf("a %v b at %v, want %v", l.rowHOf("a"), l.rowTop(1), want)
	}
	if i := l.rowUnder(l.rowHOf("a") - 1); i != 0 {
		t.Fatal("a press on the second line picks row", i)
	}
	u.Resize(Size{1600, 400})
	if l.rowHOf("a") != l.RowH {
		t.Fatal("a wide list still breaks the text")
	}
	// MaxH caps the list, which then scrolls.
	l.MaxH = l.HeadH() + 10
	if h := l.Measure(&u.Ctx, Size{420, 400}).H; h != l.MaxH {
		t.Fatal("height", h)
	}
}
