package shell

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func (s *statusBar) find(id string) *spot {
	for _, c := range s.Children {
		if p, ok := c.(*spot); ok && p.ID == id {
			return p
		}
	}
	return nil
}

func (s *statusBar) says() string {
	var out []string
	for _, t := range s.texts {
		out = append(out, t.text)
	}
	return strings.Join(out, "|")
}

// The status bar says who and what as the page's does: administrator
// rights, agents, the open consoles and the shortcuts.
func TestStatusBarItems(t *testing.T) {
	st := demoState()
	u, f, _ := newFrame(t, st)
	var did []string
	f.Do.Elevate = func() { did = append(did, "elevate") }
	f.Do.OpenConsoles = func() { did = append(did, "consoles") }
	f.Do.OpenShortcuts = func() { did = append(did, "shortcuts") }
	u.Layout()
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	if f.status.find("elevate") != nil || !strings.Contains(f.status.says(), "HV01") || !strings.Contains(f.status.says(), "5 agents") {
		t.Fatalf("status bar %q", f.status.says())
	}
	st.NotAdmin, st.Consoles = true, 2
	u.Layout()
	nativeuitest.SVG(u, ui.Size{W: 1366, H: 768})
	if !strings.Contains(f.status.says(), "Not running as administrator") {
		t.Fatalf("status bar %q", f.status.says())
	}
	for _, id := range []string{"elevate", "consoles", "shortcuts"} {
		s := f.status.find(id)
		if s == nil {
			t.Fatalf("no %s", id)
		}
		click(u, center(s.Bounds))
	}
	if strings.Join(did, " ") != "elevate consoles shortcuts" {
		t.Fatalf("did %v", did)
	}
	// Nothing of the bar runs over its neighbor on a small window.
	u.Resize(ui.Size{W: 800, H: 600})
	nativeuitest.SVG(u, ui.Size{W: 800, H: 600})
	last := 0.0
	for _, c := range f.status.Children {
		if p, ok := c.(*spot); ok && p.ID != "" && ui.Visible(p) {
			if p.Bounds.Right() > 800 || p.Bounds.W > 0 && p.Bounds.X < 0 {
				t.Fatalf("%s at %v", p.ID, p.Bounds)
			}
			last = p.Bounds.Right()
		}
	}
	_ = last
	// At the largest zoom the words end before the theme (tools lab, 3.6.138).
	st.NotAdmin = false
	u.Resize(ui.Size{W: 330, H: 260})
	for _, w := range f.status.texts {
		if th := f.status.find("theme"); w.w > 0 && w.x+w.w > th.Bounds.X {
			t.Errorf("%q runs into the theme", w.text)
		}
	}
}

// The strip over the migration tools moves the screen down, there only.
func TestNoticeOverTheMigrationTools(t *testing.T) {
	st := &State{Area: AreaMigration, Tool: map[Area]string{AreaMigration: "servers"}}
	f := New(st, Callbacks{}, ui.VBox(0))
	n := ui.VBox(0)
	n.FixedH = 40
	f.SetNotice(n)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	if f.body.Bounds.Y != 40+48 || f.body.Bounds.Bottom() != 744 {
		t.Fatalf("screen at %v", f.body.Bounds)
	}
	st.Area = AreaDiscovery
	u.Layout()
	if f.body.Bounds.Y != 40 {
		t.Fatalf("another tab's screen at %v", f.body.Bounds)
	}
	st.Area, n.Hidden = AreaMigration, true
	u.Layout()
	if f.body.Bounds.Y != 40 {
		t.Fatalf("screen without a strip at %v", f.body.Bounds)
	}
}

// The number beside the bell opens Alerts like the bell itself.
func TestTheNumberBesideTheBellOpensAlerts(t *testing.T) {
	st := &State{Area: AreaDiscovery, Tool: map[Area]string{AreaDiscovery: "server"}, Connected: true, Bell: 3}
	f := New(st, Callbacks{}, ui.VBox(0))
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 768})
	b := ui.Find(f, "alerts").Base().Bounds
	for i, x := range []float64{b.X + 8, b.X + bellW + 8} {
		p := ui.Point{X: x, Y: b.Y + b.H/2}
		if ui.HitTest(f, p) != ui.Find(f, "alerts") {
			t.Fatal(i, "takes no click", b)
		}
	}
	if b.W <= bellW {
		t.Fatal(b)
	}
}
