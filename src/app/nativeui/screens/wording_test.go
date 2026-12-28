package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The capacity bar names its parts under the pointer, as the page does.
func TestCapBarTips(t *testing.T) {
	const gb = 1 << 30
	b := &capSeg{used: 40 * gb, growth: 20 * gb, free: 40 * gb, total: 100 * gb, reserve: 10 * gb, growthLabel: "Planned / growth"}
	b.Bounds = ui.Rect{W: 200, H: 10}
	for x, want := range map[float64]string{
		10:  "Used: " + BytesShort(40*gb),
		100: "Planned / growth: " + BytesShort(20*gb),
		150: "Free: " + BytesShort(40*gb),
		180: "Safety reserve floor: keep " + BytesShort(10*gb) + " free",
	} {
		if got := b.TipAt(ui.Point{X: x, Y: 5}); got != want {
			t.Errorf("at %v: %q, want %q", x, got, want)
		}
	}
	if got := b.TipAt(ui.Point{X: 300, Y: 5}); got != "" {
		t.Errorf("outside: %q", got)
	}
}

// A result typed and not recorded marks the tests view as a draft, so a
// finished cleanup doesn't redraw it away.
func TestVerificationTestDraft(t *testing.T) {
	v := &vrWin{r: &Replicate{}}
	v.data = &VrData{}
	w := v.testEntry(VrTest{ID: "t1"})
	if v.testDraft {
		t.Fatal("an untouched form counts as a draft")
	}
	var box *ui.Checkbox
	var walk func(ui.Widget)
	walk = func(w ui.Widget) {
		if c, ok := w.(*ui.Checkbox); ok {
			box = c
		}
		for _, k := range w.Base().Children {
			walk(k)
		}
	}
	walk(w)
	if box == nil {
		t.Fatal("no tick box in the form")
	}
	box.OnChange(true)
	if !v.testDraft {
		t.Error("a changed form is not kept as a draft")
	}
}
