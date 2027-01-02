package shell

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func demoState() *State {
	return &State{
		Area:      AreaDiscovery,
		Tool:      map[Area]string{AreaDiscovery: "server", AreaMigration: "wizard"},
		Fixes:     1,
		Role:      "HV01 · Admin console",
		RoleTone:  "console",
		Connected: true,
		Activity:  "3 active · 1 needs attention",
		Attention: true,
		Computer:  "HV01",
		Agents:    "5 agents",
	}
}

func newFrame(t *testing.T, st *State) (*ui.UI, *Frame, *nativeuitest.Host) {
	t.Helper()
	nativeuitest.LoadIcons(t)
	h := nativeuitest.NewHost()
	var u *ui.UI
	var f *Frame
	f = New(st, Callbacks{
		SelectArea: func(a Area) { st.Area = a; u.Layout() },
		SelectTool: func(a Area, id string) { st.Tool[a] = id },
		ToggleRail: func() { st.RailOpen = !st.RailOpen; u.Layout() },
		ToggleTheme: func() {
			st.Dark = !st.Dark
			u.SetTheme(ui.ThemeNamed(map[bool]string{true: "dark", false: "light"}[st.Dark]))
		},
	}, nil)
	u = ui.NewUI(ui.Light, h, f)
	u.Resize(ui.Size{W: 1366, H: 768})
	return u, f, h
}

func click(u *ui.UI, p ui.Point) {
	u.Dispatch(&ui.Event{Kind: ui.MouseMove, Pos: p})
	u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: p, Button: ui.ButtonLeft})
	u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: p, Button: ui.ButtonLeft})
}

func center(r ui.Rect) ui.Point { return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }

// The frame keeps the web window's measured geometry at 1366x768.
func TestFrameMatchesTheWebWindowGeometry(t *testing.T) {
	u, f, _ := newFrame(t, demoState())
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "shell-discovery-light")
	if f.top.Bounds != (ui.Rect{X: 0, Y: 0, W: 1366, H: 40}) {
		t.Fatalf("top bar %v", f.top.Bounds)
	}
	if f.status.Bounds != (ui.Rect{X: 0, Y: 744, W: 1366, H: 24}) {
		t.Fatalf("status bar %v", f.status.Bounds)
	}
	if f.rail.Bounds != (ui.Rect{X: 0, Y: 40, W: 44, H: 704}) {
		t.Fatalf("left bar %v", f.rail.Bounds)
	}
	tab := ui.Find(f, "tab-discovery").Base().Bounds
	if tab.Y != 10 || tab.H != 22 {
		t.Fatalf("area tab %v", tab)
	}
	settings := ui.Find(f, "settings").Base().Bounds
	if settings.Right() != 1354 || settings.H != 26 {
		t.Fatalf("Settings %v", settings)
	}
	tool := ui.Find(f, "tool-server").Base().Bounds
	if tool != (ui.Rect{X: 5, Y: 77, W: 33, H: 32}) && tool != (ui.Rect{X: 5, Y: 77, W: 34, H: 32}) {
		t.Fatalf("first tool %v", tool)
	}
}

func TestAreaTabsSwitchTheLeftBar(t *testing.T) {
	st := demoState()
	u, f, _ := newFrame(t, st)
	click(u, center(ui.Find(f, "tab-migration").Base().Bounds))
	if st.Area != AreaMigration || ui.Find(f, "tool-wizard") == nil {
		t.Fatalf("area %s", st.Area)
	}
	click(u, center(ui.Find(f, "rail-toggle").Base().Bounds))
	if !st.RailOpen || f.rail.Bounds.W != RailOpenWidth {
		t.Fatalf("left bar did not open: %v", f.rail.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "shell-move-open-light")
	click(u, center(ui.Find(f, "tab-report").Base().Bounds))
	if f.rail.Bounds.W != 0 {
		t.Fatalf("Reports has no left bar, got %v", f.rail.Bounds)
	}
	click(u, center(ui.Find(f, "theme").Base().Bounds))
	if !st.Dark {
		t.Fatal("theme did not switch")
	}
	click(u, center(ui.Find(f, "tab-discovery").Base().Bounds))
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "shell-discovery-dark")
}

// The status bar's words say what they mean, as the page's titles do.
func TestStatusBarSaysWhatItsWordsMean(t *testing.T) {
	_, f, _ := newFrame(t, demoState())
	b := f.status.Bounds
	if got := f.status.TipAt(ui.Point{X: b.X + 20, Y: b.Y + 12}); !strings.HasSuffix(got, "this turns red.") {
		t.Errorf("Connected says %q", got)
	}
	name := f.status.texts[0]
	if got := f.status.TipAt(ui.Point{X: name.x + 4, Y: b.Y + 12}); got != "The application runs with administrator rights on this computer." {
		t.Errorf("the computer says %q", got)
	}
}

// Zoomed in as far as it goes, no control of the top bar lies over another
// (tools lab, 3.6.140).
func TestTopBarNeverOverlaps(t *testing.T) {
	for _, w := range []float64{267, 320, 341, 400, 480, 560, 720, 960, 1440} {
		st := &State{Area: AreaMigration, Fixes: 45, Role: "This server: receiving", Activity: "45 need attention", Bell: 3, Connected: true, Tool: map[Area]string{AreaMigration: "servers"}}
		f := New(st, Callbacks{}, ui.VBox(0))
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
		u.Resize(ui.Size{W: w, H: 700})
		end := 0.0
		for _, k := range f.top.Children {
			b := k.Base().Bounds
			if b.X < end || b.Right() > w {
				t.Errorf("%v px: %s at %v, the one before ends at %v", w, k.Base().ID, b, end)
			}
			end = b.Right()
		}
		for _, s := range f.top.tabs {
			c, tf := u.Ctx.Host.Measurer(), ui.Font{Family: "Segoe UI", Size: 11.5, Weight: 500}
			if got := tabText(c, tf, s.Label, s.Bounds.W, c.MeasureText(tf, s.Label).W+16); len([]rune(got)) < 3 {
				t.Errorf("%v px: the %s tab says only %q", w, s.Label, got)
			}
		}
		end = 0
		for _, k := range f.status.Children {
			b := k.Base().Bounds
			if b.W == 0 || k.Base().Hidden {
				continue
			}
			if b.X < end || b.Right() > w {
				t.Errorf("%v px: status bar's %s at %v, the one before ends at %v", w, k.Base().ID, b, end)
			}
			end = b.Right()
		}
	}
}
