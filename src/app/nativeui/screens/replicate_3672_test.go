package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// A target without a job offers its update too (rule 497): in its details
// and its row's menu, but not while it cuts over, nor when it is current.
func TestAnOlderTargetIsUpdatedWithoutAJob(t *testing.T) {
	r, _, u, _, _ := newCpTest(t, true)
	tg := &r.state.Targets[0]
	r.setView("targets")
	r.list.Selected = "t|" + tg.ID
	show := func() bool {
		r.refresh()
		r.showPane()
		u.Layout()
		return findButtonUI(u, "Update target") != nil
	}
	tg.Live.Info.Version = r.state.ConsoleVersion
	if show() || len(r.rowFixes("t|"+tg.ID)) != 0 {
		t.Fatal("a current target offers an update")
	}
	tg.Live.Info.Version = "3.6.20"
	if !show() {
		t.Fatal("an older target has no Update target in its details")
	}
	if f := r.rowFixes("t|" + tg.ID); len(f) != 1 || f[0].label != "Update target" {
		t.Fatalf("row menu %+v", f)
	}
	tg.Live.Info.LiveCutRunning = true
	if show() {
		t.Fatal("a target that cuts over offers an update")
	}
}

func TestVersionStripHoldsTheTargetsUpdate(t *testing.T) {
	b := &rpPeersW{Peers: []rpPeer{{Title: "Console"}, {Title: "Target Service"}}}
	b.setUpdate(ui.SecondaryButton("Update target", "", nil))
	if len(b.Children) != 1 {
		t.Fatal("no button")
	}
	b.setUpdate(nil)
	if len(b.Children) != 0 {
		t.Fatal("the button stays")
	}
}

func TestAFailoverSaysToKeepTheOldServerOff(t *testing.T) {
	j := FfJob{Source: "FS01.example.com"}
	if ffKeepOff(j) != "" {
		t.Fatal("said although nothing moves")
	}
	j.Failover.Name = "dns"
	if s := ffKeepOff(j); !strings.HasPrefix(s, "Keep FS01 off.") {
		t.Fatalf("%q", s)
	}
	if n := len(ffPlan(FfPreview{NameNote: "No account may do it."}, ffKeepOff(j))) - len(ffPlan(FfPreview{}, "")); n != 2 {
		t.Fatalf("%d notes in the preview", n)
	}
}
