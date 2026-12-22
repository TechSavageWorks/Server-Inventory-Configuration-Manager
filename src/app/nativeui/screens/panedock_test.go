package screens

import (
	"encoding/json"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// renderDocks draws a tool with its details pane docked right and hidden,
// checks where each part stands, and puts the pane back.
func renderDocks(t *testing.T, u *ui.UI, p *ui.DetailsPane, list ui.Widget, size ui.Size, name string) {
	t.Helper()
	was := p.State()
	defer func() { p.SetState(was); u.Layout() }()
	p.SetState(ui.PaneState{Right: true})
	u.Resize(size)
	u.Layout()
	pb, lb := p.Bounds, list.Base().Bounds
	if pb.X < lb.Right() || pb.W < 320 || pb.W > 620 {
		t.Fatalf("%s docked right: pane %v, list %v", name, pb, lb)
	}
	nativeuitest.Render(t, u, size, name+"-right")
	p.SetState(ui.PaneState{Hide: true})
	u.Layout()
	if h := p.Bounds.H; h > 50 {
		t.Fatalf("%s hidden: the pane is still %v tall", name, h)
	}
	nativeuitest.Render(t, u, size, name+"-hidden")
}

func TestPlacesPane(t *testing.T) {
	p := NewPlaces(&rbAPI{})
	p.SetRaw("pane", map[string]any{"sq": map[string]any{"h": 240, "other": "kept"}, "rb": map[string]any{"hide": true}})
	if s := p.Pane("sq"); s.H != 240 || s.Hide || s.Right {
		t.Fatal(s)
	}
	p.SetPane("sq", ui.PaneState{H: 300, W: 410, Right: true})
	if s := p.Pane("sq"); s != (ui.PaneState{H: 300, W: 410, Right: true}) {
		t.Fatal(s)
	}
	if !p.Pane("rb").Hide {
		t.Fatal("another pane's state is lost")
	}
	var all map[string]map[string]any
	_ = json.Unmarshal(p.m["pane"], &all)
	if all["sq"]["other"] != "kept" || all["sq"]["dock"] != "right" {
		t.Fatal(all)
	}
	var dock map[string]string
	_ = json.Unmarshal(p.m["dockPos"], &dock)
	if dock["sq"] != "right" {
		t.Fatal(dock)
	}
}
