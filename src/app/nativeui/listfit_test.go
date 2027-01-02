package nativeui

import "testing"

// A list with FitCols gives each column the room its widest cell needs, also
// one that is painted, shares out what is left, and scrolls when there is
// not enough.
func TestFitColsFollowTheContent(t *testing.T) {
	words := map[string]string{"a": "short", "b": "a much longer state that must show whole"}
	l := NewList([]*ListColumn{
		{Key: "n", Title: "Name", Width: 400, Text: func(k string) string { return k }},
		{Key: "s", Title: "State", Width: 60, Text: func(k string) string { return words[k] }, Paint: func(x *Ctx, c Canvas, k string, cell Rect) {
			c.Text(x.Theme.SansFont(12, 400), x.Theme.Ink, cell.X, cell.Y, TextFits(c, x.Theme.SansFont(12, 400), words[k], cell.W))
		}},
		{Key: "b", Title: "Bar", Width: 90, Paint: func(_ *Ctx, c Canvas, _ string, cell Rect) { c.FillRect(cell, Hex("#123456")) }},
	}, func() []string { return []string{"a", "b"} })
	l.FitCols = true
	x := &Ctx{Theme: Light}
	need := x.Measure(Light.SansFont(12, 400), words["b"]).W
	l.Layout(x, Rect{W: 900, H: 200})
	w := l.colWidths(900)
	if w[1] < need || w[1] < w[0] {
		t.Errorf("columns at 900: %v, the state needs %v", w, need)
	}
	if sum := w[0] + w[1] + w[2]; sum < 890 || sum > 900 {
		t.Errorf("columns at 900 take %v", sum)
	}
	l.Layout(x, Rect{W: 200, H: 200})
	if w := l.colWidths(200); w[1] < need || w[2] != 90 || l.hmax() <= 0 {
		t.Errorf("columns at 200: %v, sideways %v", w, l.hmax())
	}
}
