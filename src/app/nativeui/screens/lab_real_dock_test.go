package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// Replicate servers opens with its details at their least height and gives
// them the drive cards' height from the first cards on.
func TestReplicatePaneOpensLowUntilCards(t *testing.T) {
	if r := NewReplicate(&rpFilesAPI{agent4: true}); !r.pane.Low {
		t.Fatal("the pane opens low")
	}
	r, _, _, _ := newRpTest(t)
	r.list.Selected = "j|a1|j1"
	r.showPane()
	if r.pane.Low {
		t.Fatal("drive cards show, and the pane is still low")
	}
}

// A recovery point with a second line makes its row taller, so that line is
// never cut off.
func TestReplicateRowGrowsForLastKnown(t *testing.T) {
	r, _, _, _ := newRpTest(t)
	key := "j|a1|j1"
	was := r.list.More(key)
	r.state.Agents[0].Live.Jobs[0].Recovery = &RpRecovery{AgeSeconds: 2134080, Stale: true, VerifiedAgeSeconds: -1}
	if now := r.list.More(key); was != 0 || now <= was {
		t.Fatalf("%s: %v then %v", key, was, now)
	}
}

// The strip that says where a tool runs reads on after its bold words and
// follows text that changes.
func TestRunsOnFollowsItsText(t *testing.T) {
	l := formHelp("")
	w := runsOn("Bold words.", l)
	u := ui.NewUI(ui.Light, nativeuitest.NewHost(), w)
	u.Resize(ui.Size{W: 300, H: 200})
	before := ui.MeasureOf(&u.Ctx, w, ui.Size{W: 300, H: 200}).H
	l.Text = strings.Repeat("more words that wrap ", 8)
	if after := ui.MeasureOf(&u.Ctx, w, ui.Size{W: 300, H: 200}).H; after <= before {
		t.Fatalf("%v then %v", before, after)
	}
}
