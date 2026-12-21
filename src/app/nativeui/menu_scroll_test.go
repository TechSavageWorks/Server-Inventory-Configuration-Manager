package nativeui

import "testing"

func TestLongMenuKeepsLastItemReachable(t *testing.T) {
	chosen := false
	m := &Menu{Active: -1}
	for i := 0; i < 26; i++ {
		m.Items = append(m.Items, MenuItem{Text: "Command"})
	}
	m.Items = append(m.Items, MenuItem{Divider: true}, MenuItem{Text: "Settings", Action: func() { chosen = true }})
	m.Layout(nil, Rect{X: 8, Y: 8, W: 242, H: 384})

	m.Event(nil, &Event{Kind: KeyDown, Key: KeyEnd})
	last := len(m.Items) - 1
	if m.Active != last || m.rows()[last].Bottom() > m.Bounds.Bottom()-4 {
		t.Fatal("End must reveal the final action")
	}
	m.Event(nil, &Event{Kind: KeyDown, Key: KeyHome})
	if m.scroll != 0 || m.Active != 0 {
		t.Fatal("Home must restore the first action")
	}

	p := Point{X: 24, Y: m.Bounds.Bottom() - 12}
	m.Event(nil, &Event{Kind: MouseWheel, Wheel: -100, Pos: p})
	if m.indexAt(p) != last {
		t.Fatal("the final action must be reachable with the wheel")
	}
	m.Event(nil, &Event{Kind: MouseUp, Pos: p})
	if !chosen {
		t.Fatal("the visible last row must activate its action")
	}
	if m.indexAt(Point{X: 24, Y: 0}) != -1 {
		t.Fatal("clipped rows cannot receive a pointer selection")
	}
}
