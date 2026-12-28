package nativeui

import (
	"math"
	"testing"
)

func clickAt(u *UI, p Point) {
	u.Dispatch(&Event{Kind: MouseMove, Pos: p})
	u.Dispatch(&Event{Kind: MouseDown, Pos: p, Button: ButtonLeft})
	u.Dispatch(&Event{Kind: MouseUp, Pos: p, Button: ButtonLeft})
}

// The page at 1366x768: #asSummary at 51,48, 1307 wide, seven tiles
// 179.8-179.9 wide and 73.9 high, 8 px apart.
func TestStageTilesMatchThePage(t *testing.T) {
	var tiles []*StageTile
	for _, k := range []string{"all", "copy", "sync", "test", "cut", "fix", "need"} {
		tiles = append(tiles, &StageTile{Key: k, Value: "3", Label: k, Sub: "servers"})
	}
	tiles[6].Alert = true
	tiles[1].Need = "1 needs you"
	s := NewStageTiles(tiles...)
	picked := ""
	s.OnPick = func(k string) { picked = k }
	root := VBox(0, s)
	root.Style.Padding = Insets{Top: 48, Left: 51, Right: 8}
	u, _ := newTestUI(root)
	u.Resize(Size{1366, 768})
	if s.Bounds.W != 1307 || s.Bounds.H != StageTileH {
		t.Fatalf("strip %v", s.Bounds)
	}
	for i, r := range s.rects {
		if math.Abs(r.W-179.857) > 0.1 || (i > 0 && math.Abs(r.X-s.rects[i-1].Right()-8) > 0.01) {
			t.Fatalf("tile %d %v", i, r)
		}
	}
	clickAt(u, Point{s.rects[3].X + 20, s.rects[3].Y + 20})
	if picked != "test" || s.Selected != "test" {
		t.Fatalf("picked %q", picked)
	}
	u.SetFocus(s)
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyArrowRight})
	if s.Selected != "cut" {
		t.Fatalf("arrow: %q", s.Selected)
	}
	u.Paint(&rec{})
}

// #asToolbar: Jobs | Servers 28 px with 26 px buttons, the search box 28 px
// with its text from 26 px, selects 28 px.
func TestToolbarPieces(t *testing.T) {
	sw := NewSegSwitch([]string{"Jobs", "Servers"}, nil)
	got := -1
	sw.OnPick = func(i int) { got = i }
	q := NewTextField("Search servers", nil)
	q.Search = true
	q.FixedW = 200
	sel := NewSelect([]Option{{Value: "", Text: "All"}, {Value: "vm", Text: "VMs"}}, "", nil)
	sel.PageLook = true
	row := HBox(6, sw, q, sel)
	row.Align = AlignCenter
	u, _ := newTestUI(VBox(0, row))
	u.Resize(Size{1366, 768})
	if sw.Bounds.H != 28 || len(sw.rects) != 2 || sw.rects[0].H != 26 {
		t.Fatalf("switch %v %v", sw.Bounds, sw.rects)
	}
	if q.Bounds.H != 28 || q.inner().X-q.Bounds.X != 27 || sel.Bounds.H != 28 {
		t.Fatalf("search %v inner %v select %v", q.Bounds, q.inner(), sel.Bounds)
	}
	clickAt(u, Point{sw.rects[1].X + 4, sw.rects[1].Y + 4})
	if got != 1 || sw.Active != 1 {
		t.Fatalf("switch picked %d", got)
	}
	u.Paint(&rec{})
}

// Network now opens its panel right-aligned 6 px below the pill, or above it
// at the bottom of the window (the page opens it off screen there).
func TestNetNowPanel(t *testing.T) {
	was := Motion
	Motion = &MotionPolicy{Setting: "off"}
	defer func() { Motion = was }()
	n := NewNetNow()
	n.Total, n.Link, n.Percent = "In 603 Mbit/s · Out 7.1 Mbit/s", "6% of 10.0 Gbit/s", 6
	n.Samples = []NetSample{{100, 2}, {600, 7}, {603, 7.1}}
	n.Rows = []NetRow{{"DC01 drive C:", "603 Mbit/s (6%)"}}
	top := VBox(0, HBox(0, Spacer(), n))
	u, _ := newTestUI(top)
	u.Resize(Size{1366, 768})
	if math.Abs(n.Bounds.H-26.6) > 0.1 {
		t.Fatalf("pill %v", n.Bounds)
	}
	clickAt(u, Point{n.Bounds.X + 10, n.Bounds.Y + 10})
	if !n.IsOpen() {
		t.Fatal("did not open")
	}
	p := n.panel.Bounds
	if p.W != 380 || math.Abs(p.Right()-n.Bounds.Right()) > 0.01 || math.Abs(p.Y-(n.Bounds.Bottom()+6)) > 0.01 {
		t.Fatalf("panel %v below %v", p, n.Bounds)
	}
	u.Paint(&rec{})
	u.Dispatch(&Event{Kind: KeyDown, Key: KeyEscape})
	if n.IsOpen() || len(u.overlays) != 0 {
		t.Fatal("Escape did not close")
	}
	// At the bottom: above the pill.
	bottom := VBox(0, Spacer(), HBox(0, Spacer(), n))
	u2, _ := newTestUI(bottom)
	u2.Resize(Size{1366, 768})
	n.Toggle(&u2.Ctx)
	if p := n.panel.Bounds; p.Bottom() > n.Bounds.Y-5.9 || p.Y < 0 {
		t.Fatalf("panel %v above %v", p, n.Bounds)
	}
	n.Toggle(&u2.Ctx)
	if n.IsOpen() {
		t.Fatal("toggle did not close")
	}
}
