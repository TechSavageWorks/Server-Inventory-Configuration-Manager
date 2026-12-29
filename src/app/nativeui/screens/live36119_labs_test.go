package screens

import (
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
	u.Resize(ui.Size{W: 800, H: 600})
	u.Layout()
	if b, l := r.alertBox.Bounds, r.list.Bounds; b.Bottom() > l.Y || l.H < 40 {
		t.Fatalf("800: box %v, list %v", b, l)
	}
	svg := nativeuitest.SVG(u, ui.Size{W: 800, H: 600})
	if !strings.Contains(svg, title) || strings.Contains(svg, "The receiver refused the connection. The") {
		t.Fatal("the pane's head at 800")
	}
	nativeuitest.Render(t, u, ui.Size{W: 800, H: 600}, "rp-alertbox-800")
	r.state.Agents[1].Live.Alerts, r.state.Agents[2].Live.Alerts = nil, nil
	r.refresh()
	if !r.alertBox.Hidden {
		t.Fatal("the box stays without alerts")
	}
}
