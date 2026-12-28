package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

// A cutover that failed can leave the old database offline. The server then
// takes only Roll back, so its button must work (lab, 2026-12-27).
func TestSQLRollBackWhenTheOldDatabaseIsHeld(t *testing.T) {
	s := &SqlMove{}
	p := &SqPlan{ID: "p1", Name: "Sample"}
	for _, c := range []struct {
		db SqDB
		on bool
	}{
		{SqDB{Name: "APP", State: "done"}, true},
		{SqDB{Name: "APP", State: "failed", SourceHeld: "restoring"}, true},
		{SqDB{Name: "APP", State: "failed", SourceHeld: "secondary"}, true},
		{SqDB{Name: "APP", State: "failed", SourceHeld: "review"}, false},
		{SqDB{Name: "APP", State: "cutting", SourceHeld: "restoring"}, false},
		{SqDB{Name: "APP", State: "failed"}, false},
		{SqDB{Name: "APP", State: "ready"}, false},
	} {
		found := false
		for _, b := range s.dbActions(p, []SqDB{c.db}, false, false) {
			if strings.HasPrefix(b.Label, "Roll back") {
				found = true
				if b.Disabled == c.on {
					t.Errorf("%s, held %q: roll back on is %v", c.db.State, c.db.SourceHeld, !b.Disabled)
				}
			}
		}
		if !found {
			t.Fatal("no Roll back")
		}
	}
}

// "Suggested" beside the way a database moves is never cut, however narrow
// the window: the table scrolls sideways instead.
func TestSQLSuggestedIsWhole(t *testing.T) {
	s, _, u, _ := newSqTest(t, `"plans":[],"read":`+sqReadJSON)
	s.step = 1
	s.syncStepper()
	u.Layout()
	tb := s.dbBox.Children[0].(*vmTableW)
	x := &u.Ctx
	for _, w := range []float64{560, 700, 760, 900, 1100, 1600} {
		tb.Measure(x, ui.Size{W: w, H: 700})
		tb.Layout(x, ui.Rect{W: w, H: 700})
		for _, row := range tb.cells {
			box := row[4].Base()
			chip := box.Children[1].Base().Bounds
			if want := ui.MeasureOf(x, box.Children[1], ui.Size{W: 1e4, H: 1e4}).W; chip.W < want-.5 || chip.X+chip.W > box.Bounds.X+box.Bounds.W+.5 {
				t.Errorf("at %v the chip has %v of %v, its cell %v", w, chip, want, box.Bounds)
			}
		}
	}
}

// While the old database is held offline only Roll back goes on, and a set
// cutover whose time passed during a copy says that it starts after it.
func TestSQLHeldAndDue(t *testing.T) {
	s := &SqlMove{}
	held := SqDB{Name: "APP", Method: "logship", State: "failed", Seeded: "2026-12-21T13:00:00Z", SourceHeld: "restoring"}
	for _, b := range s.dbActions(&SqPlan{ID: "p1"}, []SqDB{held}, false, false) {
		if on := !b.Disabled; on != strings.HasPrefix(b.Label, "Roll back") {
			t.Errorf("%s is on: %v", b.Label, on)
		}
	}
	if _, next := sqTrack(held); next != "Roll back to bring the old database online" {
		t.Error(next)
	}
	p := &SqPlan{Databases: []SqDB{held, {Name: "HR", State: "done"}, {Name: "CRM", State: "failed", SourceHeld: "unsure"}}}
	for _, c := range []struct {
		names []string
		want  string
	}{
		{[]string{"APP"}, "The old database comes back online for the users, and copying goes on."},
		{[]string{"APP", "CRM"}, "The old databases come back online for the users, and copying goes on. If the cutover had already finished on the new server, the new database is kept instead and nothing is rolled back."},
		{[]string{"APP", "HR"}, sqCutTexts["rollback"]},
	} {
		if got := sqCutText("rollback", p, c.names); got != c.want {
			t.Errorf("%v: %q", c.names, got)
		}
	}
	past, later := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for at, want := range map[string]string{past: "Cuts over by itself after this copy", later: "Waiting for the first copy", "": "Waiting for the first copy"} {
		if _, next := sqTrack(SqDB{Method: "logship", State: "seeding", CutoverAt: at}); next != want {
			t.Errorf("cutover at %q: %q", at, next)
		}
	}
}

// What an action answered goes after a minute; an error stays.
func TestSQLAnswerStaysAMinute(t *testing.T) {
	s, _, _, _ := newSqTest(t, `"plans":[{"id":"s1","name":"A","databases":[]},{"id":"s2","name":"B","databases":[]}]`)
	s.setPlanStatus("s1")("Cutover started.", false)
	s.setPlanStatus("s2")("It was refused.", true)
	s.renderPlans()
	if s.planStatus["s1"] == "" {
		t.Fatal("gone at once")
	}
	s.planSaid["s1"], s.planSaid["s2"] = time.Now().Add(-2*time.Minute), time.Now().Add(-2*time.Minute)
	s.renderPlans()
	if s.planStatus["s1"] != "" || s.planStatus["s2"] == "" {
		t.Fatal(s.planStatus)
	}
}

// An adapter nobody picked by hand is picked again once its address is lost.
func TestLostAddressPicksItsAdapterAgain(t *testing.T) {
	g, _, _, _ := newGtTest(t, gtStateDirect, ui.Size{W: 1366, H: 768})
	show := func(missing string) {
		var out struct {
			Result *GtResult `json:"result"`
		}
		if err := readJSON([]byte(`{"result":{"State":{"ComputerName":"APP01","Adapters":[{"InterfaceIndex":7,"Name":"Ethernet","MacAddress":"00-15-5D-01-02-03"}]},
 "Capture":{"CapturedAt":"2026-12-20T15:00:00Z","State":{"Adapters":[{"Name":"Ethernet0","MacAddress":"M1","Static":true,"Addresses":[{"Address":"192.0.2.10","PrefixLength":24,"Origin":"Manual"}]}]}},
 "MissingAddresses":[`+missing+`]}}`), &out); err != nil {
			t.Fatal(err)
		}
		g.result = out.Result
		g.renderResult()
	}
	for _, c := range []struct {
		missing string
		want    int
	}{{`"192.0.2.10"`, 7}, {"", 0}, {`"192.0.2.10"`, 7}} {
		if show(c.missing); g.ipChoices["M1"].index != c.want {
			t.Fatalf("missing %q: %+v", c.missing, g.ipChoices["M1"])
		}
	}
	g.ipChoices["M1"].index, g.ipChoices["M1"].byHand = 0, true
	if show(""); g.ipChoices["M1"].index != 0 {
		t.Fatal("not kept")
	}
	if show(`"192.0.2.10"`); g.ipChoices["M1"].index != 0 {
		t.Fatal("a choice made by hand was changed")
	}
}

func TestStoppedAndEarlierTasks(t *testing.T) {
	j := &Jobs{}
	if got := j.nextText(JobRow{Kind: "task", State: "paused", StateText: "Stopped"}); got != "When you start it again" {
		t.Error(got)
	}
	for which, want := range map[string]string{"past:shares:17": "shares", "past:servermove:17": "restore", "past:diskcopy:1": "diskcopy"} {
		if got := TaskTool(which); got != want {
			t.Errorf("%s opens %s", which, got)
		}
	}
}
