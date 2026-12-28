package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Reading the same two servers again (Turn off AUTO_CLOSE) keeps every
// choice; another pair of servers clears them (rule 521).
func TestSQLReadingAgainKeepsTheChoices(t *testing.T) {
	s, _, _, _ := newSqTest(t, `"plans":[],"read":`+sqReadJSON)
	read := func(change func(v *SqRead)) {
		var v SqRead
		if err := json.Unmarshal([]byte(sqReadJSON), &v); err != nil {
			t.Fatal(err)
		}
		change(&v)
		s.state.Read = &v
		s.render()
	}
	read(func(*SqRead) {})
	s.pickAll.OnChange(true)
	all := len(s.picked())
	s.form.names["Finance"], s.form.waves["Finance"], s.form.methods["Finance"], s.form.touched["Finance"] = "Finance2", 3, "backup", true
	step := s.step
	read(func(v *SqRead) { v.Source.ReadAt = "2026-12-21T15:05:00Z" })
	if len(s.picked()) != all || s.form.names["Finance"] != "Finance2" || s.form.waves["Finance"] != 3 || s.methodFor("Finance") != "backup" || s.step != step {
		t.Fatalf("not kept: %d of %d, %+v, step %d", len(s.picked()), all, s.form, s.step)
	}
	// A database that can no longer move is named, never dropped silently.
	read(func(v *SqRead) {
		v.Source.ReadAt = "2026-12-21T15:10:00Z"
		v.Reasons["Finance"] = SqDbReason{Off: "The new server already has a database with this name."}
		v.Target.Databases = []SqDbFacts{{Name: "finance2"}}
	})
	if s.pick["Finance"] || len(s.picked()) != all-1 || s.startStatus.Hidden || !strings.HasPrefix(s.startStatus.Text, "Finance is no longer chosen: ") {
		t.Fatalf("said %q, %d picked", s.startStatus.Text, len(s.picked()))
	}
	read(func(v *SqRead) { v.Target.Server = "SQL03" })
	if len(s.picked()) != 0 || len(s.form.names) != 0 {
		t.Fatalf("another server keeps %v %v", s.pick, s.form.names)
	}
}

// A task that runs counts once, and one that a person stopped needs nobody
// (rule 520).
func TestATaskCountsOnce(t *testing.T) {
	a := NewActivity(nil)
	a.rows = []JobRow{{Kind: "task", State: "running"}, {Kind: "job", State: "seeding"}}
	items, _, _ := a.Items()
	a.rows = a.rows[1:]
	if one, _, _ := a.Items(); len(items) != len(one) || items[0].Name != one[0].Name {
		t.Fatalf("%+v, want %+v", items, one)
	}
	if NeedsYou(JobRow{Kind: "task", State: "paused", StateText: "Stopped"}) {
		t.Fatal("a stopped task has nothing to fix")
	}
	if !NeedsYou(JobRow{Kind: "job", State: "paused", StateText: "Stopped"}) || !NeedsYou(JobRow{Kind: "task", State: "paused", StateText: "Ready to start"}) {
		t.Fatal("other paused rows still need someone")
	}
}

// Restore opens on its choices only for a plan that has not started.
func TestOpenRestoreOnItsChoices(t *testing.T) {
	var said []bool
	j := &Jobs{OpenTask: func(string) {}, RestoreChoices: func(show bool) { said = append(said, show) }}
	for _, r := range []JobRow{{Key: "task:restore", StateText: "Ready to start"}, {Key: "task:restore", StateText: "Complete"}, {Key: "task:convert"}} {
		r.Kind = "task"
		j.openTask(r).OnClick()
	}
	if len(said) != 2 || !said[0] || said[1] {
		t.Fatalf("said %v", said)
	}
}

// An agent that does not answer promises no next round (rule 519).
func TestAStoppedAgentPromisesNothing(t *testing.T) {
	var j RpJob
	j.Status.State, j.Status.Message = "idle", "Next round at 3:00 PM."
	a := RpAgentRow{Name: "APP01"}
	a.Live.Jobs = []RpJob{j}
	a.Live.Error = "connectex: No connection could be made because the target machine actively refused it."
	if m := rpJobMessage(a, j, time.Now()); !strings.HasPrefix(m, "Nothing is copied now: the agent on APP01 is not running.") {
		t.Fatal(m)
	}
	a.Live.Error = "timeout"
	if m := rpJobMessage(a, j, time.Now()); !strings.Contains(m, "is not answering") {
		t.Fatal(m)
	}
	a.Live.Reachable = true
	if m := rpJobMessage(a, j, time.Now()); m != j.Status.Message {
		t.Fatal(m)
	}
}
