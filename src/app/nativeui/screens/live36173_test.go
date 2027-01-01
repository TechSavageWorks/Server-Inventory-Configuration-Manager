package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// A VM made from a copy takes its network answers with it, so the next one
// asks again, and one that was not started says so (live 3.6.173).
func TestEachVMFromACopyAsksForItsNetwork(t *testing.T) {
	rpMotionOff(t)
	f := NewCopiesFailover(&fvAPI{})
	q := make(uiThread, 64)
	f.Post = q.post
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), f)
	u.Resize(ui.Size{W: 1366, H: 1400})
	f.load(true, false)
	q.drain(func() bool { return f.st != nil })
	u.Layout()
	f.adapters.SetValue("2")
	f.renderMoreNets()
	f.sw.Value = "LAN"
	f.vlan.SetValue("20")
	f.moreSw[0].Value = "LAN"
	f.moreVlan[0].SetValue("30")
	f.join.Checked, f.without.Checked, f.sourceOff.Checked = true, true, true
	f.startNow()
	q.drain(func() bool { return strings.Contains(f.status.Text, "was created") })
	q.flush()
	if f.sw.Value != "" || f.vlan.Value != "" || f.moreSw[0].Value != "" || f.moreVlan[0].Value != "" || f.join.Checked || f.without.Checked || f.sourceOff.Checked {
		t.Fatal("kept:", f.sw.Value, f.vlan.Value, f.moreSw[0].Value, f.moreVlan[0].Value, f.join.Checked, f.without.Checked, f.sourceOff.Checked)
	}
	runs := []FvRun{{ID: "1", Name: "APP01-TEST", Mode: "test", Copies: []string{"a.vhdx"}, Started: "2027-01-01T15:00:00Z", NotStarted: true}}
	f.renderRuns(runs)
	if s := hbTexts(f); !strings.Contains(s, ". Created ") || !strings.Contains(s, ", not started by the application.") || strings.Contains(s, ". Started ") {
		t.Error(s)
	}
	runs[0].NotStarted = false
	f.renderRuns(runs)
	f.renderNext(runs)
	if s := hbTexts(f); !strings.Contains(s, ". Started ") || !strings.Contains(s, "Test VM: APP01-TEST") {
		t.Error(s)
	}
}

// The list beside the drives calls only files in use "in-use" (rule 696).
func TestFilesThatFailedAreNotCalledInUse(t *testing.T) {
	for want, kind := range map[string]ErrKind{"In-use files waiting for cut over (2)": {InUse: 2, Total: 2}, "Files not copied yet (2)": {InUse: 1, Denied: 1, Total: 2}} {
		g := &DriveGrid{Items: []DriveItem{{Key: "file:D", Name: "D:", Waiting: 2, ErrKind: kind}}}
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), g)
		u.Resize(ui.Size{W: 900, H: 400})
		if svg := nativeuitest.SVG(u, ui.Size{W: 900, H: 400}); !strings.Contains(svg, want) {
			t.Errorf("lacks %q", want)
		}
	}
}
