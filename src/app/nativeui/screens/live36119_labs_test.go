package screens

import (
	"math"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// TestReplicateOpenAlertsBox: open alerts stand in a box over the list
// (#rpAlertsBox), and the Alerts tile is red while there is one.
func TestReplicateOpenAlertsBox(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	if !r.alertBox.Hidden {
		t.Fatal("box without an alert")
	}
	ag := r.state.Agents
	r.state.Summary.Alerts = 2
	ag[2].Live.Alerts = []RpAlert{{ID: 1, Time: "2026-12-21T15:40:00Z", Job: "j3", Level: "error", Kind: "failing", Text: "5 copy rounds in a row failed."},
		{ID: 3, Time: "2026-12-21T12:00:00Z", Job: "j3", Level: "warning", Text: "Old.", Cleared: true}}
	ag[1].Live.Alerts = []RpAlert{{ID: 2, Time: "2026-12-21T15:50:00Z", Job: "j2", Level: "warning", Kind: "rpo", Text: "The newest copy is 45 minutes old."}}
	r.refresh()
	u.Layout()
	if r.alertBox.Hidden || len(r.alertBox.lines.Children) != 2 {
		t.Fatal("no box, or the wrong lines", len(r.alertBox.lines.Children))
	}
	first := r.alertBox.lines.Children[0].(*rpAlertLine).Children[0].(*mvRichW)
	if first.lead != "LEGACY-ERP:" || first.leadHex != "#74551f" {
		t.Fatalf("first line %q %q", first.lead, first.leadHex)
	}
	if b, l := r.alertBox.Bounds, r.list.Bounds; b.H < 60 || b.Bottom() > l.Y {
		t.Fatalf("box %v, list %v", b, l)
	}
	if tl := RpTiles[len(RpTiles)-1]; tl[0] != "alerts" || tl[2] != "danger" {
		t.Fatal(tl)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "rp-alertbox")
	// A small window keeps the list, the pane and the box apart, and the
	// pane's head keeps the job's name instead of the long line.
	title := r.pane.Title()
	r.pane.SetHead(title, strings.Repeat("The receiver refused the connection. ", 6))
	u.Resize(ui.Size{W: 750, H: 520}) // the screen's room in an 800x600 window
	u.Layout()
	if r.alertBox.Bounds.H > 40 || r.alertBox.first.Text != "LEGACY-ERP: The newest copy is 45 minutes old." || r.alertBox.more.Text != "Show all 2" {
		t.Fatal("no short line", r.alertBox.Bounds, r.alertBox.first.Text)
	}
	if b, l := r.alertBox.Bounds, r.list.Bounds; b.Bottom() > l.Y || l.H < 40 {
		t.Fatalf("800: box %v, list %v", b, l)
	}
	if n := r.count.Bounds; n.Bottom() > 520 {
		t.Fatal("the count line is cut off", n)
	}
	svg := nativeuitest.SVG(u, ui.Size{W: 750, H: 520})
	if !strings.Contains(svg, title) || strings.Contains(svg, "The receiver refused the connection. The") {
		t.Fatal("the pane's head at 800")
	}
	nativeuitest.Render(t, u, ui.Size{W: 750, H: 520}, "rp-alertbox-800")
	r.alertBox.more.OnClick()
	if r.alertWin == nil || r.alertWin.closed {
		t.Fatal("Show all does not open the alerts")
	}
	r.alertWin.dlg.Close()
	r.state.Agents[1].Live.Alerts, r.state.Agents[2].Live.Alerts = nil, nil
	r.refresh()
	if !r.alertBox.Hidden {
		t.Fatal("the box stays without alerts")
	}
}

// Six alerts leave the list and the details their room at 1024x768 too, and
// two still show whole.
func TestManyOpenAlertsInAMiddleWindow(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	add := func(n int) {
		r.state.Agents[2].Live.Alerts = nil
		for i := 0; i < n; i++ {
			r.state.Agents[2].Live.Alerts = append(r.state.Agents[2].Live.Alerts, RpAlert{ID: i, Time: "2026-12-21T15:4" + itoa(i) + ":00Z", Level: "error", Text: "5 copy rounds in a row failed. The target has no room."})
		}
		r.refresh()
		u.Layout()
	}
	u.Resize(ui.Size{W: 974, H: 634}) // the room in a 1024x768 window with a taskbar
	if add(6); !r.alertBox.low || r.alertBox.more.Text != "Show all 6" || r.list.Bounds.H < 130 {
		t.Fatal(r.alertBox.Bounds, r.list.Bounds, r.pane.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 974, H: 634}, "rp-alertbox-1024")
	if add(2); r.alertBox.low {
		t.Fatal("two alerts have room", r.alertBox.Bounds)
	}
	u.Resize(ui.Size{W: 1866, H: 980})
	if add(6); r.alertBox.low || r.alertBox.Bounds.H < 130 {
		t.Fatal("a large window shows all", r.alertBox.Bounds)
	}
}

// Beside details docked right, the open alerts stand over the list only.
func TestOpenAlertsBesideTheDetails(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.state.Agents[2].Live.Alerts = []RpAlert{{ID: 1, Time: "2026-12-21T15:40:00Z", Job: "j3", Level: "error", Text: "5 copy rounds in a row failed."}}
	r.refresh()
	findButtonUI(u, "Dock right").OnClick()
	u.Layout()
	if b, p, l := r.alertBox.Bounds, r.pane.Bounds, r.list.Bounds; b.Right() > p.X || b.W != l.W || p.Y > b.Y+1 {
		t.Fatalf("box %v, pane %v, list %v", b, p, l)
	}
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "rp-alertbox-right")
}

// Choosing "A different account" puts the cursor in its first box.
func TestADifferentAccountGetsTheCursor(t *testing.T) {
	for _, toPass := range []bool{false, true} {
		user, pass := formInput("User", 0), formInput("Password", 0)
		s := &installSignIn{key: "t", user: user, pass: pass, userF: user, passF: pass, nearby: true, toPass: toPass}
		s.build()
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), ui.VBox(8, s.box, user, pass))
		u.Resize(ui.Size{W: 600, H: 300})
		s.late = true
		user.SetValue("")
		press := func(o *radioOpt) {
			u.Layout()
			p := ui.Point{X: o.Bounds.X + 5, Y: o.Bounds.Y + 5}
			u.Dispatch(&ui.Event{Kind: ui.MouseDown, Pos: p})
			if toPass && o == s.oth {
				s.user.SetValue(`EXAMPLE\admin`)
			}
			u.Dispatch(&ui.Event{Kind: ui.MouseUp, Pos: p})
		}
		press(s.oth)
		want := ui.Widget(user)
		if toPass {
			want = pass
		}
		if u.Focus() != want {
			t.Fatalf("toPass %v: focus %T", toPass, u.Focus())
		}
	}
}

// In a narrow window the toolbar's Network now goes to a line of its own, at
// the left and without its small bar, as in the page.
func TestNetworkNowInANarrowWindow(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.net.w.Hidden = false
	u.Resize(ui.Size{W: 1366, H: 700})
	u.Layout()
	wide, right := r.net.w.Bounds, r.list.Bounds.Right()
	if wide.Right() < right-20 || wide.Y > r.views.Bounds.Y+10 {
		t.Fatal("wide: at the right end", wide, right)
	}
	u.Resize(ui.Size{W: 750, H: 560})
	u.Layout()
	if b := r.net.w.Bounds; math.Abs(b.X-r.views.Bounds.X) > 1 || b.Y < r.views.Bounds.Bottom() {
		t.Fatal("narrow: at the left of its own line", b, r.views.Bounds)
	}
	nativeuitest.Render(t, u, ui.Size{W: 750, H: 560}, "rp-net-narrow")
}
