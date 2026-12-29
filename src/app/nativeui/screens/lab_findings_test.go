package screens

import (
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// A row being cut over holds its words, bar and percent, so it is taller
// than a plain row, as is one with a second line under its last copy.
func TestJobsRowHeights(t *testing.T) {
	j := &Jobs{byKey: map[string]JobRow{
		"plain": {Key: "plain", Percent: -1, State: "insync"},
		"cut":   {Key: "cut", State: "cuttingover", Percent: 0},
		"known": {Key: "known", Percent: -1, State: "insync", Recovery: &RpRecovery{Stale: true}},
		"chip":  {Key: "chip", Percent: -1, State: "notconfigured", StateText: "Not configured"},
	}}
	if h := j.rowMore("plain"); h != 0 {
		t.Fatalf("plain row grows %v", h)
	}
	if !Now(j.byKey["cut"]).Stack {
		t.Fatal("a cutover shows its progress in the row")
	}
	// 12.075 + 2 + 4 + 2 + 12.075 px of content and the line under the row.
	if h := 32.5 + j.rowMore("cut"); h < 33.15+1 {
		t.Fatalf("a cutover's row is %v high", h)
	}
	if j.rowMore("known") <= j.rowMore("cut") || j.rowMore("chip") <= 0 {
		t.Fatal(j.rowMore("known"), j.rowMore("cut"), j.rowMore("chip"))
	}
}

// The picker says how many plans there are when there is more than one.
func TestPlanCount(t *testing.T) {
	s := NewPlanSettings(nil)
	s.state = &PlansState{Plans: []Plan{{ID: "a", Name: "A"}}}
	s.apply()
	if s.count.Text != "" {
		t.Fatal(s.count.Text)
	}
	s.state.Plans = append(s.state.Plans, Plan{ID: "b", Name: "B"})
	s.apply()
	if s.count.Text != "2 plans" {
		t.Fatal(s.count.Text)
	}
	no := false
	s.state.HyperVHere = &no
	s.apply()
	if s.blocked.Hidden || !strings.HasPrefix(s.blockedTxt.Text, "This computer is not a Hyper-V host. Choose New migration, then Another Hyper-V host or cluster,") || s.blockedTxt.Size != 12 {
		t.Fatal(s.blockedTxt.Text, s.blockedTxt.Size)
	}
	if e, ok := s.blocked.Children[0].(*ui.ErrLine); !ok || !e.Drawer {
		t.Fatal("the note folds behind Details")
	}
}
