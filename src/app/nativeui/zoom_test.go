package nativeui

import "testing"

func TestZoomAsTheBrowser(t *testing.T) {
	for _, c := range []struct {
		from float64
		dir  int
		want float64
	}{{1, 1, 1.1}, {1.1, 1, 1.25}, {1, -1, 0.9}, {0.5, -1, 0.5}, {3, 1, 3}, {1.75, 0, 1}} {
		if got := NextZoom(c.from, c.dir); got != c.want {
			t.Errorf("%v %d: %v, want %v", c.from, c.dir, got, c.want)
		}
	}
	u, _ := newTestUI(NewScroll(VBox(0)))
	u.Resize(Size{400, 300})
	var got []int
	u.ZoomKey = func(d int) { got = append(got, d) }
	for _, k := range []Key{0xBB, 0x6B, 0xBD, 0x6D, '0', 0x60} {
		u.Dispatch(&Event{Kind: KeyDown, Key: k, Mods: ModCtrl})
	}
	u.Dispatch(&Event{Kind: KeyDown, Key: 0xBB}) // without Ctrl
	want := []int{1, 1, -1, -1, 0, 0}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal(got)
		}
	}
}
