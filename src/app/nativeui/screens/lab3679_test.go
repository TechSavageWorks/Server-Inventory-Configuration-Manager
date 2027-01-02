package screens

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/shell"
)

// A held database that is worked on again shows the step, not the error of the
// step before, and a failed one says when its set cutover is due (rule 506).
func TestSqlMoveSetTimeAndOldError(t *testing.T) {
	plan := func(db string) string {
		return `"plans":[{"id":"s1","name":"SQL01 to SQL02","source":{"server":"SQL01"},"target":{"server":"SQL02"},"paused":true,"databases":[` + db + `]}]`
	}
	const old = "The database may still be read-only."
	s, _, _, _ := newSqTest(t, plan(`{"name":"Finance","method":"logship","state":"failed","seeded":"2026-12-21T13:00:00Z","error":"`+old+`","sourceHeld":"review","step":"Checking both servers before the old database is opened again."}`))
	got := hbTexts(s.paneBody)
	if !strings.Contains(got, "Checking both servers") || strings.Contains(got, old) {
		t.Fatalf("held database: %s", got)
	}
	if !s.state.plan("s1").Databases[0].working() {
		t.Fatal("the row must show the step")
	}
	s, _, _, _ = newSqTest(t, plan(`{"name":"Finance","method":"logship","state":"failed","seeded":"2026-12-21T13:00:00Z","cutoverAt":"2026-12-21T23:00:00Z"}`))
	got = hbTexts(s.paneBody)
	if !strings.Contains(got, "The cutover is set for ") || !strings.Contains(got, "The plan is paused.") || strings.Contains(got, "Nothing needs doing now") {
		t.Fatalf("set cutover: %s", got)
	}
	d := s.state.plan("s1").Databases[0]
	if _, next := sqTrack(d); !strings.HasPrefix(next, "See the error. Cuts over by itself after this copy") {
		t.Fatal(next)
	}
	// What the plan says once the application took the action.
	if m := s.started("s1", "cutover", []string{"Finance"}, nil); !strings.HasPrefix(m, "The last log copy failed.") {
		t.Fatal(m)
	}
	if m := s.started("s1", "rollback", nil, json.RawMessage(`{"message":"The cutover is still running."}`)); m != "The cutover is still running." {
		t.Fatal(m)
	}
	if m := s.started("s1", "rollback", nil, nil); m != "Roll back started." {
		t.Fatal(m)
	}
}

// The wheel reaches the last of many fixes and the alerts under them, while
// Done stays in view (rule 506).
func TestNeedsYouScrollsToTheEnd(t *testing.T) {
	was := ui.Motion
	ui.Motion = &ui.MotionPolicy{Setting: "off"}
	defer func() { ui.Motion = was }()
	var fixes []AlertFix
	for i := 0; i < 60; i++ {
		fixes = append(fixes, AlertFix{Key: fmt.Sprint(i), Name: fmt.Sprintf("APP%02d", i), Stage: "Failed", Text: "The old server did not answer."})
	}
	for _, size := range []ui.Size{{W: 1920, H: 1000}, {W: 1008, H: 690}} {
		q := make(uiThread, 256)
		st := &shell.State{Area: shell.AreaDiscovery, Tool: map[shell.Area]string{shell.AreaDiscovery: "server"}, Connected: true, Computer: "HV01"}
		u := ui.NewUI(ui.Light, nativeuitest.NewHost(), shell.New(st, shell.Callbacks{}, ui.VBox(0)))
		u.Resize(size)
		a := OpenAlerts(&u.Ctx, newAlAPI(), q.post, AlertsOpts{Fixes: func() []AlertFix { return fixes }})
		q.drain(func() bool { return a.state != nil })
		u.Layout()
		cards := a.fixList.Children
		if len(cards) != 60 {
			t.Fatalf("%d fixes", len(cards))
		}
		last := cards[59]
		at := ui.Point{X: size.W - 200, Y: size.H / 2}
		seen, alerts := false, false
		for i := 0; i < 400; i++ {
			u.Dispatch(&ui.Event{Kind: ui.MouseWheel, Pos: at, Wheel: -1})
			u.Layout()
			b := last.Base().Bounds
			seen = seen || (b.Y > 0 && b.Bottom() < size.H-50)
			e := a.enabled.Bounds
			alerts = alerts || (seen && e.H > 0 && e.Y > 0 && e.Bottom() < size.H-50)
		}
		if !seen {
			t.Fatalf("the wheel never reached the last fix at %v", size)
		}
		if !alerts {
			t.Fatalf("the alerts are not reached at %v", size)
		}
		a.Close()
	}
}

// While the old database is out of use, Roll back is the one blue step and
// stands first (rule 561).
func TestSqlHeldLeadsWithRollBack(t *testing.T) {
	s, _, u, _ := newSqTest(t, `"plans":[{"id":"q1","name":"Orders move","source":{"server":"SQL01"},"target":{"server":"SQL02"},"databases":[{"name":"Orders","method":"logship","state":"failed","seeded":"2026-12-27T10:00:00Z","sourceHeld":"unsure","error":"The old database is out of use."}]}]`)
	p, d, ok := s.db("q1", "Orders")
	if !ok || !d.heldDown() {
		t.Fatal("the old database is not held")
	}
	all := s.dbActions(p, []SqDB{d}, false, false)
	if b := all[0]; b.Label != "Roll back…" || !b.Primary || b.Danger || b.Disabled {
		t.Fatalf("first: %+v", b)
	}
	for _, b := range all[1:] {
		if b.Primary || b.Label == "Roll back…" {
			t.Errorf("a second main step: %+v", b)
		}
		if b.Label == "Cut over…" && !b.Disabled {
			t.Error("a cutover is offered")
		}
	}
	d.SourceHeld, d.Error = "", ""
	last := s.dbActions(p, []SqDB{d}, false, false)
	if b := last[len(last)-1]; b.Label != "Roll back…" || b.Primary || !b.Danger {
		t.Errorf("last: %+v", b)
	}
	u.Layout()
	nativeuitest.Render(t, u, ui.Size{W: 1366, H: 768}, "sql-held")
}
