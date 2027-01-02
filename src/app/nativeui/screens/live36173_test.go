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

// Every drive copied as files can start as the server, so its failover shows
// like a disk copy's (rule 697).
func TestFailoverShowsForAJobOfFilesOnly(t *testing.T) {
	rpMotionOff(t)
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	_, j := jobOf(t, r)
	j.Spec.Disks, j.Status.State = nil, "idle"
	r.state.Monitors = map[string]RmView{"a1|j1": {CanFailNow: true, Settings: RmSettings{Mode: "oneclick"}}}
	for _, files := range []bool{false, true} {
		j.Spec.FilesOnly = files
		_, tasks := r.rmSection("a1", "j1", j)
		var texts []string
		for _, x := range tasks {
			texts = append(texts, x.Text)
		}
		if got := strings.Join(texts, " "); got != map[bool]string{true: "Failover monitoring… Fail over now…"}[files] {
			t.Errorf("files only %v: %q", files, got)
		}
		r.state.Agents[0].Live.Jobs[0] = j
		d := r.openMonitor("a1", "j1")
		u.Layout()
		offered := false
		ui.Walk(d, func(w ui.Widget) bool {
			if s, ok := w.(*ui.Select); ok && len(s.Options) > 2 && s.Options[2].Value == "oneclick" {
				offered = !s.Options[2].Disabled && s.Value == "oneclick"
			}
			return true
		})
		if offered != files {
			t.Errorf("files only %v: offered %v", files, offered)
		}
		u.CloseOverlay(u.Overlays()[0])
	}
}
