package screens

import (
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// The actions of a ticked row name it, also when the clicked row has none of
// its own (rule 528).
func TestTickedRowIsNamedWhenItsActionsStandAlone(t *testing.T) {
	for g, want := range map[string]string{
		"For the selected: APP02": "For the selected: APP02",
		"For the 1,204 selected":  "For the 1,204 selected",
		"This VM":                 "",
	} {
		j := &Jobs{tasks: &ui.TaskList{}}
		j.arrange([]paneTask{{Task: &ui.Task{Text: "Add to plan…", Sel: true}, group: g}})
		if len(j.tasks.Groups) != 1 || j.tasks.Groups[0].Name != want {
			t.Errorf("%s: the groups are %+v", g, j.tasks.Groups)
		}
	}
}

// A database with a part of its log missing offers Copy again and no cutover
// (rule 549).
func TestSqlLogGapOffersCopyAgain(t *testing.T) {
	d := SqDB{Name: "Payroll", Method: "logship", State: "failed", Seeded: "2026-12-27T10:00:00Z", Gap: true, Error: "A part of the log of Payroll is missing."}
	if d.canCut() {
		t.Error("a cutover is offered")
	}
	if _, next := sqTrack(d); next != "Copy again" {
		t.Errorf("the next step is %q", next)
	}
	s, _, _, _ := newSqTest(t, `"plans":[{"id":"q1","name":"Payroll move","source":{"server":"SQL01"},"target":{"server":"SQL02"},"databases":[{"name":"Payroll","method":"logship","state":"failed","seeded":"2026-12-27T10:00:00Z","gap":true}]}]`)
	p, one, ok := s.db("q1", "Payroll")
	if !ok || !one.Gap {
		t.Fatal("the plan is not read")
	}
	seen := 0
	for _, b := range s.dbActions(p, []SqDB{one}, false, false) {
		switch b.Label {
		case "Cut over…", "Schedule cutover…":
			seen++
			if !b.Disabled || b.Tooltip != "A part of the log is missing. Choose Copy again first." {
				t.Errorf("%s: off %v, %q", b.Label, b.Disabled, b.Tooltip)
			}
		case "Copy again":
			seen++
			if b.Disabled || !b.Primary {
				t.Errorf("Copy again: off %v, main %v", b.Disabled, b.Primary)
			}
		}
	}
	if seen != 3 {
		t.Errorf("%d of 3 buttons", seen)
	}
}

// Up to 1200 px wide a list has no room for Start agent of a server that
// just doesn't answer; its details keep it (rule 548).
func TestNarrowListLeavesStartAgentToTheDetails(t *testing.T) {
	r, _, u, _ := newRpTest(t)
	r.ctx = &u.Ctx
	a := &r.state.Agents[0]
	a.OS, a.Live.Platform = "Windows", "Windows Server 2022"
	a.Live.Reachable, a.Live.Pending, a.Live.Error, a.Live.LastContact = false, false, "dial tcp 192.0.2.5:44390: i/o timeout", ""
	r.attachFlows()
	key := "j|" + a.ID + "|" + a.Live.Jobs[0].Spec.ID
	for w, want := range map[float64]bool{1008: false, 1200: false, 1440: true} {
		u.Resize(ui.Size{W: w, H: 768})
		u.Layout()
		got := false
		for _, f := range r.rowFixes(key) {
			got = got || f.label == "Start agent"
		}
		if got != want {
			t.Errorf("%v px: offered in the list %v", w, got)
		}
	}
	if text, _ := r.agentFix(*a); text != "Start agent" {
		t.Errorf("the details offer %q", text)
	}
}
