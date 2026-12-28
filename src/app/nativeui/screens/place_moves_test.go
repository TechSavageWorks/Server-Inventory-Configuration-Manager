package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func loadedPlaces(t *testing.T, saved string) *Places {
	t.Helper()
	api := newDiscAPI()
	api.get["/api/ui-place"] = `{"place":` + saved + `}`
	p := NewPlaces(api)
	p.After = func(time.Duration, func()) {}
	if err := p.Load(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTabOrderIsKeptAndPutBack(t *testing.T) {
	p := loadedPlaces(t, `{"order":{"top":["report","discovery"],"toolbar":["x"]}}`)
	ids := []string{"discovery", "migration", "report"}
	shown := func() []string {
		var out []string
		for _, i := range ui.SavedOrder(ids, p.Order("top")) {
			out = append(out, ids[i])
		}
		return out
	}
	// A tab the saved order does not know goes after the others.
	if got := strings.Join(shown(), " "); got != "report discovery migration" {
		t.Fatal(got)
	}
	m := p.TabMover("top", shown, func() []ui.Rect { return make([]ui.Rect, 3) })
	m.Move(2, 0)
	if got := strings.Join(shown(), " "); got != "migration report discovery" || !m.Saved() {
		t.Fatal(got)
	}
	m.Reset()
	if got := strings.Join(shown(), " "); got != "discovery migration report" || m.Saved() {
		t.Fatal(got)
	}
	if p.Order("toolbar") == nil {
		t.Error("another strip's order was lost")
	}
}

func TestLastTabAndToolsComeBack(t *testing.T) {
	p := loadedPlaces(t, `{"top":"migration","tools":{"discovery":"others","migration":"plans"}}`)
	area, tools := p.Shown()
	if area != "migration" || tools["discovery"] != "server" || tools["migration"] != "servers" {
		t.Fatal(area, tools)
	}
	// The page names Servers' views as tools: both windows open the same one.
	if p.Pick("srv") != "others" {
		t.Fatal(p.Pick("srv"))
	}
	p.SetPick("srv", "collection")
	p.SetShown("migration", tools)
	if s := string(p.Raw("tools")); s != `{"discovery":"collection","migration":"servers"}` {
		t.Fatal(s)
	}
	p.SetShown("report", map[string]string{"discovery": "hosts", "migration": "nonsense"})
	if area, tools = p.Shown(); area != "discovery" || tools["discovery"] != "hosts" || tools["migration"] != "" {
		t.Fatal(area, tools)
	}
}

// Reading a connection again, or opening it after another one, returns to
// the page, tab, tree view and searches it was left at (rule 104).
func TestInventoryReturnsToItsPlace(t *testing.T) {
	nativeuitest.LoadIcons(t)
	_, raw, _ := vmFixture(t)
	d := jvParse([]byte(raw))
	inv := d.o("inventory")
	s := NewVmPlatforms(newDiscAPI())
	s.Places = loadedPlaces(t, `{}`)
	q := make(uiThread, 64)
	s.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s)
	u.Resize(ui.Size{W: 1366, H: 768})
	s.setInventory(inv, nil, nil)
	u.Layout()
	v := s.inv
	id := inv.a("vms")[0].s("id")
	v.openRef(vmRef{kind: "vm", id: id}, "disks", true)
	v.view = "vms"
	v.search.SetValue("app")
	v.setFilter("ready")
	u.Layout()

	other := jv{"server": "hv09.example.com", "serverType": "Hyper-V host", "collectedAt": "2026-11-20T10:00:00Z"}
	s.setInventory(other, nil, nil)
	if v.current().kind != "root" {
		t.Fatalf("a new connection opened at %+v", v.current())
	}
	again := jv{}
	for k, x := range inv {
		again[k] = x
	}
	again["collectedAt"] = "2026-11-21T09:59:00Z"
	s.setInventory(again, nil, nil)
	if v.current().id != id || v.objTab["vm"] != "disks" || v.view != "vms" || v.search.Value != "app" || v.filter != "ready" {
		t.Fatalf("came back to %+v %v %s %q %q", v.current(), v.objTab, v.view, v.search.Value, v.filter)
	}
	// A fresh start reads the same place back.
	if p := v.placeOf(v.placeKey); p == nil || p.Stack[len(p.Stack)-1].id != id {
		t.Fatalf("saved %+v", p)
	}
}

func TestConnectionTabsMove(t *testing.T) {
	nativeuitest.LoadIcons(t)
	s := NewVmPlatforms(newDiscAPI())
	s.Places = loadedPlaces(t, `{}`)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), s.conn)
	conn := func(name string, on bool) jv { return jv{"server": name, "kind": "vsphere", "active": on} }
	s.conn.sync([]jv{conn("vc1.example.com", true), conn("vc2.example.com", false), {"server": "hv1.example.com", "kind": "hyperv"}})
	u.Resize(ui.Size{W: 1200, H: 200})
	names := func() string {
		var out []string
		for _, sp := range s.conn.spots {
			if sp.add == "" {
				out = append(out, sp.server[:3])
			}
		}
		return strings.Join(out, " ")
	}
	mouse := func(k ui.EventKind, p ui.Point, b int) { u.Dispatch(&ui.Event{Kind: k, Pos: p, Button: b}) }
	center := func(i int) ui.Point {
		r := s.conn.spots[i].r
		return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
	}
	from, to := center(0), center(1)
	to.X += 40
	mouse(ui.MouseDown, from, ui.ButtonLeft)
	mouse(ui.MouseMove, to, 0)
	mouse(ui.MouseUp, to, ui.ButtonLeft)
	if got := names(); got != "vc2 vc1 hv1" {
		t.Fatal(got)
	}
	// Ctrl+Shift+Left moves the selected one (vc1) back.
	u.SetFocus(s.conn)
	u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyArrowLeft, Mods: ui.ModCtrl | ui.ModShift})
	if got := names(); got != "vc1 vc2 hv1" {
		t.Fatal(got)
	}
	mouse(ui.MouseDown, center(0), ui.ButtonRight)
	mouse(ui.MouseUp, center(0), ui.ButtonRight)
	if len(u.Overlays()) != 1 {
		t.Fatal("no menu on a right-click")
	}
}
