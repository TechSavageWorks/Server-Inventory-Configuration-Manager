package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two plans with the same one-off task: each keeps its own run (rule 512).
func TestASecondRestorePlanLeavesTheFirstItsResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan-groups.json")
	s := newPlanGroupStore(path)
	one, err := s.Create("First", nil)
	if err != nil {
		t.Fatal(err)
	}
	two, err := s.Create("Second", nil)
	if err != nil {
		t.Fatal(err)
	}
	const key = "task:restore"
	list := func(live ...asRow) map[string]asRow {
		t.Helper()
		groups := s.Snapshot()
		rows := planTaskRows(live, groups)
		rows = append(rows, asPlannedTaskStubs(rows, groups)...)
		asApplyGroups(rows, nil, groups)
		out := map[string]asRow{}
		for _, r := range rows {
			if _, double := out[r.GroupName]; double {
				t.Fatalf("two rows in plan %q: %+v", r.GroupName, rows)
			}
			out[r.GroupName] = r
		}
		return out
	}
	finished := func(name string) asRow {
		time.Sleep(2 * time.Millisecond)
		row, ok := asTaskRow("restore", "Restore", name, "Restore package", false, false, false, "Restored "+name+".", -1, 0, time.Now(), time.Now())
		if !ok {
			t.Fatal("no row")
		}
		time.Sleep(2 * time.Millisecond)
		return row
	}
	assign := func(plan string) {
		t.Helper()
		s.StartTasks([]string{key}, plan)
		if _, err := s.Assign([]string{key}, plan); err != nil {
			t.Fatal(err)
		}
	}
	assign(one.ID)
	if got := list(); got["First"].StateText != "Ready to start" || len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	first := finished("APP01")
	s.Remember([]asRow{first})
	if got := list(first); got["First"].Name != "APP01" || got["First"].Key != key {
		t.Fatalf("%+v", got)
	}
	// The second plan starts empty although this computer still shows the first run.
	assign(two.ID)
	s.Remember([]asRow{first})
	for _, live := range [][]asRow{{first}, {}} {
		if got := list(live...); got["First"].Name != "APP01" || got["First"].State != asFinished || got["Second"].StateText != "Ready to start" || got["Second"].Key != key || len(got) != 2 {
			t.Fatalf("%+v", got)
		}
	}
	running, _ := asTaskRow("restore", "Restore", "WEB02", "Restore package", true, false, false, "", -1, 0, time.Time{}, time.Now())
	if got := list(running); got["First"].Name != "APP01" || got["Second"].State != asRunning {
		t.Fatalf("%+v", got)
	}
	second := finished("WEB02")
	s.Remember([]asRow{second})
	if got := list(second); got["First"].Name != "APP01" || got["Second"].Name != "WEB02" || len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	// Both stay after a restart of the application.
	s = newPlanGroupStore(path)
	if got := list(); got["First"].Name != "APP01" || got["Second"].Name != "WEB02" || got["Second"].Key != key || len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	// A deleted plan takes its run with it.
	if _, err := s.Delete(one.ID); err != nil {
		t.Fatal(err)
	}
	if got := list(); got["Second"].Name != "WEB02" || len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	assign(two.ID)
	if n := len(s.Snapshot().Past); n != 1 {
		t.Fatalf("%d runs kept", n)
	}
}

// Moving a finished run by hand moves that run, not only the task's name.
func TestAFinishedTaskMovedByHandKeepsItsResult(t *testing.T) {
	s := newPlanGroupStore(filepath.Join(t.TempDir(), "plan-groups.json"))
	g, err := s.Create("Plan", nil)
	if err != nil {
		t.Fatal(err)
	}
	row, _ := asTaskRow("shares", "Move file shares", "FS01", "File shares", false, false, false, "Done.", -1, 0, time.Now(), time.Now())
	if _, err := s.Assign([]string{row.Key}, g.ID); err != nil {
		t.Fatal(err)
	}
	rows := planTaskRows([]asRow{row}, s.Snapshot())
	if len(rows) != 1 || rows[0].Name != "FS01" {
		t.Fatalf("%+v", rows)
	}
}

// A task that someone stopped is not a failure and needs no fix (rule 512).
func TestAStoppedTaskIsNotAFailedOne(t *testing.T) {
	now := time.Now()
	row, ok := asTaskRow("convert", "Disk conversion", "app.vmdk", "To app.vhdx", false, false, true, "Stopped.", 40, 0, now, now)
	if !ok || row.State != asPaused || row.StateText != "Stopped" {
		t.Fatalf("%+v", row)
	}
	_, sum := asBuild(asInput{Tasks: []asRow{row}, Now: now})
	if sum.States[asFailed] != 0 {
		t.Fatalf("%+v", sum)
	}
}

// Restore again on an earlier plan's row: the new run is that plan's, and a
// plan that never ran stays ready to start (rule 524).
func TestAnEarlierRestoreRunAgainStaysWithItsPlan(t *testing.T) {
	s := newPlanGroupStore(filepath.Join(t.TempDir(), "plan-groups.json"))
	const key = "task:restore"
	fast, _ := s.Create("Fast plan", nil)
	third, _ := s.Create("Third plan", nil)
	list := func(live ...asRow) map[string]asRow {
		groups := s.Snapshot()
		rows := planTaskRows(live, groups)
		rows = append(rows, asPlannedTaskStubs(rows, groups)...)
		asApplyGroups(rows, nil, groups)
		out := map[string]asRow{}
		for _, r := range rows {
			if _, double := out[r.GroupName]; double {
				t.Fatalf("two rows in plan %q: %+v", r.GroupName, rows)
			}
			out[r.GroupName] = r
		}
		return out
	}
	run := func(name string) asRow {
		time.Sleep(2 * time.Millisecond)
		row, _ := asTaskRow("restore", "Restore", name, "Restore package", false, false, false, "Restored "+name+".", -1, 0, time.Now(), time.Now())
		s.Remember([]asRow{row})
		time.Sleep(2 * time.Millisecond)
		return row
	}
	assign := func(plan string) {
		s.StartTasks([]string{key}, plan)
		if _, err := s.Assign([]string{key}, plan); err != nil {
			t.Fatal(err)
		}
	}
	assign(fast.ID)
	first := run("APP01")
	assign(third.ID)
	past := list(first)["Fast plan"].Key
	if ok, err := s.Rerun(past); !ok || err != nil {
		t.Fatal(ok, err)
	}
	again := run("APP02")
	for _, live := range [][]asRow{{again}, {}} {
		got := list(live...)
		if got["Fast plan"].Name != "APP02" || got["Fast plan"].Key != key || got["Third plan"].StateText != "Ready to start" || len(got) != 2 {
			t.Fatalf("%+v", got)
		}
	}
	if ok, _ := s.Rerun(past); ok {
		t.Fatal("the replaced run is still kept")
	}
	// The waiting plan can start in the same way.
	if ok, err := s.Rerun(list(again)["Third plan"].Key); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := list(run("WEB03")); got["Fast plan"].Name != "APP02" || got["Third plan"].Name != "WEB03" || len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	// New migration on the same plan again leaves no second waiting row.
	assign(third.ID)
	assign(third.ID)
	if got := s.Snapshot().Past; len(got) != 2 {
		t.Fatalf("%+v", got)
	}
}

// Two plans that take a task within one tick of the clock stay two (rule 524).
func TestPlansThatTakeATaskAtTheSameTimeStayApart(t *testing.T) {
	s := newPlanGroupStore(filepath.Join(t.TempDir(), "plan-groups.json"))
	const key = "task:restore"
	a, _ := s.Create("A", nil)
	b, _ := s.Create("B", nil)
	s.StartTasks([]string{key}, a.ID)
	if _, err := s.Assign([]string{key}, a.ID); err != nil {
		t.Fatal(err)
	}
	last := time.Now().Add(time.Hour).UTC()
	s.data.Since[key] = last // the clock has not moved on
	s.StartTasks([]string{key}, b.ID)
	if got := s.data.Since[key]; !got.After(last) || len(s.data.Past) != 1 || s.data.Members[s.data.Past[0].rowKey()] != a.ID {
		t.Fatalf("since %v, past %+v", got, s.data.Past)
	}
}

// The restore is the last part of a live server move, so the move's own row
// says how it ended (rule 545).
func TestServerMoveRowSaysHowTheRestoreEnded(t *testing.T) {
	now := time.Now()
	read := now.Add(-time.Hour)
	for _, c := range []struct {
		what      string
		busy, bad bool
		restoring bool
		restored  asMoveRestore
		state     string
		text      string
		reason    string
		last      time.Time
	}{
		{what: "copying", busy: true, state: asRunning, text: "Running", reason: "move"},
		{what: "read failed", bad: true, state: asFailed, text: "Failed", reason: "move", last: read},
		{what: "only copied", state: asPaused, text: "Ready to restore", reason: "move", last: read},
		{what: "restoring", restoring: true, restored: asMoveRestore{Message: "Restoring."}, state: asRunning, text: "Running", reason: "Restoring."},
		{what: "restored", restored: asMoveRestore{"succeeded", "Done.", now}, state: asFinished, text: "Finished", reason: "Done.", last: now},
		{what: "restore failed", restored: asMoveRestore{"failed", "Bad.", now}, state: asFailed, text: "Failed", reason: "Bad.", last: now},
		{what: "restore stopped", restored: asMoveRestore{"canceled", "Stopped.", now}, state: asPaused, text: "Stopped", reason: "Stopped.", last: now},
		{what: "a later step failed", bad: true, restored: asMoveRestore{"succeeded", "Done.", now}, state: asFailed, text: "Failed", reason: "move", last: read},
	} {
		row, ok := asServerMoveRow("OLD01", "NEW01", c.busy, c.bad, "move", read, c.restoring, c.restored, now)
		if !ok || row.Key != "task:servermove" || row.State != c.state || row.StateText != c.text || row.Reason != c.reason {
			t.Fatalf("%s: %v %+v", c.what, ok, row)
		}
		if !c.last.IsZero() && !row.LastSync.Equal(c.last) {
			t.Fatalf("%s: ended %v", c.what, row.LastSync)
		}
	}
}

// Reading another server without Start leaves a plan its finished move, and a
// server that was only looked at never replaces a result (rule 555).
func TestLookingAtAnotherServerLeavesThePlanItsMove(t *testing.T) {
	for _, c := range []struct{ key, method, history string }{{"task:shares", "Move file shares", "shares:fs01"}, {"task:servermove", "Move a server live", ""}} {
		s := newPlanGroupStore(filepath.Join(t.TempDir(), "plan-groups.json"))
		g, err := s.Create("Plan", nil)
		if err != nil {
			t.Fatal(err)
		}
		s.StartTasks([]string{c.key}, g.ID)
		if _, err := s.Assign([]string{c.key}, g.ID); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
		run := func(name string, failed bool, history string) asRow {
			time.Sleep(2 * time.Millisecond)
			row, _ := asTaskRow(strings.TrimPrefix(c.key, "task:"), c.method, name, "", false, failed, false, "", -1, 0, time.Now(), time.Now())
			row.History = history
			return row
		}
		// A mistyped name that failed stays the plan's own run.
		s.Remember([]asRow{run("FS0", true, "")})
		s.Leave(c.key, "FS01")
		if s.Snapshot().Members[c.key] != g.ID {
			t.Fatalf("%s: a failed first try left the plan", c.key)
		}
		s.Remember([]asRow{run("FS01", false, c.history)})
		if c.history != "" {
			s.Remember([]asRow{run("FS01", true, "")})
		}
		s.Leave(c.key, "fs01.example.com")
		if s.Snapshot().Members[c.key] != g.ID {
			t.Fatalf("%s: the same server left the plan", c.key)
		}
		look := run("FS01", false, "")
		look.StateText, look.NoResult = "Pick what to move", true
		s.Remember([]asRow{look})
		if rows := planTaskRows([]asRow{look}, s.Snapshot()); len(rows) != 1 || rows[0].StateText != look.StateText {
			t.Fatalf("%+v", rows)
		}
		look.Name = "FS02"
		if rows := planTaskRows([]asRow{look}, s.Snapshot()); len(rows) != 1 || rows[0].Name != "FS01" || rows[0].State != asFinished {
			t.Fatalf("%+v", rows)
		}
		s.Leave(c.key, "FS02")
		other := run("FS02", true, "")
		s.Remember([]asRow{other})
		groups := s.Snapshot()
		rows := planTaskRows([]asRow{other}, groups)
		rows = append(rows, asPlannedTaskStubs(rows, groups)...)
		asApplyGroups(rows, nil, groups)
		if len(rows) != 2 {
			t.Fatalf("%+v", rows)
		}
		for _, r := range rows {
			if r.Name == "FS01" && (r.State != asFinished || r.GroupName != "Plan") || r.Name == "FS02" && r.GroupName != "" {
				t.Fatalf("%+v", rows)
			}
		}
	}
}
