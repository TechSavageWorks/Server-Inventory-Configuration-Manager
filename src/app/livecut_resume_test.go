package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lcResumeMark(at time.Time) (lcDriveMark, vsPair) {
	stopped := at.Add(-10 * time.Minute)
	cut := stopped.Add(-time.Minute)
	m := lcDriveMark{Letter: "E", State: "copied", CopiedAt: at, Method: "journal", Through: &vsCursor{ID: "1234abcd-x", Next: 900, Scope: "s"}, CutoverAt: cut, StoppedSeen: stopped}
	return m, vsPair{Letter: "E", Dest: `E:\`, FinalOK: true, FinalAt: at}
}

// A finished final copy is kept only with every piece of evidence, and each
// missing piece says in plain words why the drive is copied again.
func TestLiveCutoverKeepsAFinalCopyOnlyWhileNothingChanged(t *testing.T) {
	at := time.Date(2026, 12, 16, 10, 42, 0, 0, time.UTC)
	m, p := lcResumeMark(at)
	quiet := func(n int, why string) func(vsCursor) (int, string) {
		return func(c vsCursor) (int, string) {
			if c.Next != 900 {
				t.Fatalf("journal read from %d, want the copy's position", c.Next)
			}
			return n, why
		}
	}
	keep, text := lcKeepFinalCopy(m, p, m.CutoverAt, nil, quiet(0, ""))
	if !keep || !strings.Contains(text, "Copied at") || !strings.Contains(text, "kept") {
		t.Fatalf("kept %v %q", keep, text)
	}
	cases := []struct {
		name  string
		edit  func(*lcDriveMark, *vsPair, *time.Time, *[]string)
		quiet func(vsCursor) (int, string)
		want  string
	}{
		{"journal shows changes", nil, quiet(3, ""), "3 paths changed on the old server since the copy"},
		{"journal unreadable", nil, quiet(0, "the old server's agent cannot be reached"), "could not be confirmed that nothing changed since: the old server's agent cannot be reached"},
		{"journal invalid", nil, quiet(0, "the old drive's change journal was deleted and created again since the checkpoint"), "deleted and created again"},
		{"services restarted (recovery or rollback)", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) { *cut = time.Time{} }, quiet(0, ""), "services were started again"},
		{"a new cutover", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) { *cut = cut.Add(time.Hour) }, quiet(0, ""), "services were started again"},
		{"a service runs", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) { *r = []string{"MSSQLSERVER"} }, quiet(0, ""), "MSSQLSERVER runs again on the old server"},
		{"copied before the stop was seen", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) {
			m.StoppedSeen = m.CopiedAt.Add(time.Second)
		}, quiet(0, ""), "finished before the cutover saw"},
		{"record changed", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) { p.FinalAt = p.FinalAt.Add(time.Minute) }, quiet(0, ""), "copy record changed"},
		{"copy reset", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) { p.FinalOK = false }, quiet(0, ""), "copy record changed"},
		{"no journal position", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) { m.Through = nil }, quiet(0, ""), "no change-journal position"},
		{"last copy failed", func(m *lcDriveMark, p *vsPair, cut *time.Time, r *[]string) {
			m.State, m.Reason = "failed", "disk full."
		}, quiet(0, ""), "its last copy did not finish (disk full)"},
	}
	for _, c := range cases {
		m, p := lcResumeMark(at)
		cut, running := m.CutoverAt, []string(nil)
		if c.edit != nil {
			c.edit(&m, &p, &cut, &running)
		}
		keep, text := lcKeepFinalCopy(m, p, cut, running, c.quiet)
		if keep || !strings.Contains(text, c.want) {
			t.Errorf("%s: kept %v, %q (want %q)", c.name, keep, text, c.want)
		}
	}
}

func TestLiveCutoverCountsOnlyChangesAPassCopies(t *testing.T) {
	changes := []vsChange{{Path: `System Volume Information\x`}, {Path: `$RECYCLE.BIN\S-1\a`}, {Path: `pagefile.sys`}, {Path: `Data\a.txt`}, {Path: ""}}
	if n := lcCountChanges(changes, false); n != 1 {
		t.Fatalf("counted %d", n)
	}
	states := map[string]string{"mssqlserver": "Running", "w3svc": "Stopped"}
	if got := lcServicesRunning(states, []string{"MSSQLSERVER", "W3SVC", "Gone"}); len(got) != 1 || got[0] != "MSSQLSERVER" {
		t.Fatalf("running %v", got)
	}
}

// Only what failed or did not run is checked again: a passed permissions
// check of a kept drive and a passed shares check stay; a drive copied
// again is checked again; the copy check always runs.
func TestLiveCutoverRunsOnlyTheChecksThatDidNotPass(t *testing.T) {
	at := time.Now()
	prev := []lcCheck{
		{ID: "copy", State: "passed", At: at},
		{ID: "permissions", Letter: "D", State: "passed", Detail: "120 items checked", At: at},
		{ID: "permissions", Letter: "E", State: "failed", Detail: "an ACL differs", At: at},
		{ID: "permissions", Letter: "F", State: "passed", At: at},
		{ID: "shares", State: "passed", Detail: "4 shares", At: at},
	}
	got := lcFinalChecks(prev, []string{"F", "D", "E"}, true, map[string]bool{"F": true})
	var line []string
	for _, c := range got {
		line = append(line, c.ID+c.Letter+"="+c.State+map[bool]string{true: "(kept)"}[c.Kept])
	}
	if s := strings.Join(line, " "); s != "copy=pending permissionsD=passed(kept) permissionsE=pending permissionsF=pending shares=passed(kept)" {
		t.Fatalf("checks %s", s)
	}
	if lcCheckNeeded(got, "permissions", "D") || !lcCheckNeeded(got, "permissions", "e") || lcCheckNeeded(got, "shares", "") {
		t.Fatal("needed")
	}
	got = lcCheckSet(got, "permissions", "E", "failed", "Access to E:\\Data differs", at)
	text := lcChecksFailText(got, errors.New("Access to E:\\Data differs"))
	if !strings.Contains(text, "Passed and kept: ownership, access and auditing on D:; shares and their permissions") || !strings.Contains(text, "only what failed runs again") {
		t.Fatalf("text %q", text)
	}
	// The vhdx method has the copy check only.
	if got := lcFinalChecks(prev, []string{"D"}, false, nil); len(got) != 1 || got[0].ID != "copy" {
		t.Fatalf("vhdx checks %+v", got)
	}
}

func TestLiveCutoverMarksWhatEachDriveCopyCovers(t *testing.T) {
	started := time.Now().UTC()
	stopped, cut := started.Add(-time.Minute), started.Add(-2*time.Minute)
	p := vsPair{Letter: "d", FinalOK: true, FinalAt: started.Add(time.Minute), FinalRun: &vsFinalRun{Method: "journal", StartedAt: started, Through: &vsCursor{ID: "x", Next: 5}}}
	m := lcMarkAfterCopy(p, started, stopped, cut)
	if m.State != "copied" || m.Letter != "D" || m.Through == nil || m.Through.Next != 5 || !m.CutoverAt.Equal(cut) || !m.StoppedSeen.Equal(stopped) || m.Method != "journal" {
		t.Fatalf("mark %+v", m)
	}
	p.FinalOK, p.Error = false, "Files are still in use."
	if m := lcMarkAfterCopy(p, started, stopped, cut); m.State != "failed" || m.Reason != "Files are still in use." {
		t.Fatalf("failed mark %+v", m)
	}
	// The page: a kept drive shows done with when it was copied; a drive
	// copied again says why.
	drives := []lcDrive{{Letter: "D", State: "waiting", EtaSec: -1}, {Letter: "E", State: "copying", EtaSec: 60}}
	marks := []lcDriveMark{{Letter: "D", State: "kept", CopiedAt: stopped, Method: "journal"}, {Letter: "E", State: "again", Reason: "3 paths changed on the old server since the copy"}}
	out := lcDrivesWithMarks(drives, marks)
	if !out[0].Kept || out[0].State != "done" || !out[0].CopiedAt.Equal(stopped) || out[0].Method != "journal" {
		t.Fatalf("kept drive %+v", out[0])
	}
	if out[1].Kept || out[1].Again != "3 paths changed on the old server since the copy" || out[1].State != "copying" {
		t.Fatalf("again drive %+v", out[1])
	}
	if ev := lcCopyEvidence(marks[:1]); !strings.Contains(ev, "D: kept (copied at") {
		t.Fatalf("evidence %q", ev)
	}
}

// lcPartsFake is a drives step that keeps its parts like lcWindowsOps: it
// keeps drives whose copy lcKeepFinalCopy allows, copies the rest, and runs
// only the checks lcFinalChecks leaves.
type lcPartsFake struct {
	lcFake
	cp       lcCheckpoint
	cutAt    time.Time
	changed  map[string]int
	failPerm string
	copied   []string
	checked  []string
	pairs    map[string]vsPair
}

func (f *lcPartsFake) SetCheckpoint(cp lcCheckpoint) { f.cp = cp }
func (f *lcPartsFake) FinalPass() error {
	f.calls = append(f.calls, "drives")
	var marks []lcDriveMark
	recopied := map[string]bool{}
	for _, l := range []string{"D", "E"} {
		if m, ok := lcMarkOf(f.cp.Marks, l); ok {
			if keep, why := lcKeepFinalCopy(m, f.pairs[l], f.cutAt, nil, func(vsCursor) (int, string) { return f.changed[l], "" }); keep {
				m.State, m.Reason = "kept", why
				marks = lcMarkSet(marks, m)
				continue
			}
		}
		f.copied = append(f.copied, l)
		recopied[l] = true
		at := time.Now().UTC()
		f.pairs[l] = vsPair{Letter: l, FinalOK: true, FinalAt: at, FinalRun: &vsFinalRun{Method: "journal", StartedAt: at, Through: &vsCursor{ID: "j" + l, Next: 10}}}
		marks = lcMarkSet(marks, lcMarkAfterCopy(f.pairs[l], at.Add(-time.Second), f.cp.StoppedSeen, f.cutAt))
	}
	checks := lcFinalChecks(f.cp.Checks, []string{"D", "E"}, true, recopied)
	checks = lcCheckSet(checks, "copy", "", "passed", lcCopyEvidence(marks), time.Now())
	for _, l := range []string{"D", "E"} {
		if !lcCheckNeeded(checks, "permissions", l) {
			continue
		}
		f.checked = append(f.checked, l)
		if f.failPerm == l {
			checks = lcCheckSet(checks, "permissions", l, "failed", "an ACL differs", time.Now())
			f.cp.Save(marks, checks)
			return errors.New(lcChecksFailText(checks, errors.New("an ACL differs on "+l+":")))
		}
		checks = lcCheckSet(checks, "permissions", l, "passed", "checked", time.Now())
	}
	if lcCheckNeeded(checks, "shares", "") {
		f.checked = append(f.checked, "shares")
		checks = lcCheckSet(checks, "shares", "", "passed", "4 shares", time.Now())
	}
	f.cp.Save(marks, checks)
	return nil
}

// The 2026-12-16 incident: the final copy finished, then a check failed.
// Continue the cutover, even after the application restarted, keeps both
// drives (services still stopped, nothing changed) and runs only the
// failed and unrun checks; a drive whose journal shows changes is copied
// again and only its own permissions are checked again.
func TestLiveCutoverContinueRedoesOnlyWhatFailed(t *testing.T) {
	file := filepath.Join(t.TempDir(), "livecut.json")
	plan := lcTestPlan()
	plan.Pairs = plan.Pairs[:2]
	plan.Pairs[1].Letter = "E"
	cut := time.Now().Add(-time.Hour).UTC()
	var r lcRunner
	r.Attach(file, time.Now())
	if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	f := &lcPartsFake{cutAt: cut, failPerm: "E", pairs: map[string]vsPair{}}
	f.cutDone = true
	r.Run(f, func(string) {}, time.Now)
	if got := strings.Join(f.copied, ","); got != "D,E" {
		t.Fatalf("first attempt copied %s", got)
	}
	v := r.View()
	if v.Done || !strings.Contains(v.Error, "Passed and kept: every drive has its final copy; ownership, access and auditing on D:") {
		t.Fatalf("first attempt %+v", v.Error)
	}
	// The application restarts; the parts come back from livecut.json.
	var again lcRunner
	again.Attach(file, time.Now())
	if err := again.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	f2 := &lcPartsFake{cutAt: cut, pairs: f.pairs}
	f2.cutDone = true
	again.Run(f2, func(string) {}, time.Now)
	if len(f2.copied) != 0 || strings.Join(f2.checked, ",") != "E,shares" || !again.View().Done {
		t.Fatalf("continue copied %v checked %v view %+v", f2.copied, f2.checked, again.View())
	}
	var drives lcStep
	for _, s := range again.View().Steps {
		if s.ID == "drives" {
			drives = s
		}
	}
	for _, m := range drives.Marks {
		if m.State != "kept" || !strings.Contains(m.Reason, "kept") {
			t.Fatalf("mark %+v", m)
		}
	}
	// A later failure: the journal now shows a change on E:, so E: alone
	// is copied again and only its permissions are checked again.
	var third lcRunner
	third.Attach(file, time.Now())
	lcStopAtDrives(third.view)
	_ = third.Begin("a1", "j1", plan, time.Now())
	f3 := &lcPartsFake{cutAt: cut, pairs: f.pairs, changed: map[string]int{"E": 2}}
	f3.cutDone = true
	third.Run(f3, func(string) {}, time.Now)
	if strings.Join(f3.copied, ",") != "E" || strings.Join(f3.checked, ",") != "E" {
		t.Fatalf("third copied %v checked %v", f3.copied, f3.checked)
	}
	// After a recovery started the services again (a new cutover time),
	// every drive is copied again.
	var fourth lcRunner
	fourth.Attach(file, time.Now())
	lcStopAtDrives(fourth.view)
	_ = fourth.Begin("a1", "j1", plan, time.Now())
	f4 := &lcPartsFake{cutAt: cut.Add(30 * time.Minute), pairs: f.pairs}
	f4.cutDone = true
	fourth.Run(f4, func(string) {}, time.Now)
	if strings.Join(f4.copied, ",") != "D,E" {
		t.Fatalf("after a recovery copied %v", f4.copied)
	}
}

// lcStopAtDrives turns a record into one whose drives step failed (before
// the old server was asked to shut down).
func lcStopAtDrives(v *lcView) {
	v.Done, v.Error = false, "a check failed"
	after := false
	for i := range v.Steps {
		if v.Steps[i].ID == "drives" {
			v.Steps[i].State, after = "failed", true
		} else if after {
			v.Steps[i].State = ""
		}
	}
}

// Parts never carry to another job, a changed plan or a rolled-back move.
func TestLiveCutoverPartsCarryOnlyForTheSameStoppedCutover(t *testing.T) {
	prev := &lcView{Agent: "a1", Job: "j1", Error: "x", Steps: []lcStep{{ID: "drives", Marks: []lcDriveMark{{Letter: "D", State: "copied"}}, Checks: []lcCheck{{ID: "copy", State: "passed"}}}}}
	if m, c := lcCarryParts(prev, "a1", "j1", true); len(m) != 1 || len(c) != 1 {
		t.Fatal("same cutover did not carry")
	}
	if m, _ := lcCarryParts(prev, "a1", "j2", true); m != nil {
		t.Fatal("carried to another job")
	}
	if m, _ := lcCarryParts(prev, "a1", "j1", false); m != nil {
		t.Fatal("carried to a changed plan")
	}
	rolled := *prev
	rolled.RolledBack = time.Now()
	if m, _ := lcCarryParts(&rolled, "a1", "j1", true); m != nil {
		t.Fatal("carried after a rollback")
	}
	done := *prev
	done.Done = true
	if m, _ := lcCarryParts(&done, "a1", "j1", true); m != nil {
		t.Fatal("carried after a finished cutover")
	}
}

// The log never says the cutover finished: with no restart step the target
// server is prepared; with one, the after-cutover checks confirm it.
func TestLiveCutoverFinishWording(t *testing.T) {
	plan := lcTestPlan()
	plan.Restart = false
	var r lcRunner
	_ = r.Begin("a1", "j1", plan, time.Now())
	var logs []string
	r.Run(&lcFake{}, func(s string) { logs = append(logs, s) }, time.Now)
	all := strings.Join(logs, "\n")
	if strings.Contains(all, "The cutover finished") || !strings.Contains(all, "Prepared; restart the target server to finish.") {
		t.Fatalf("logs %s", all)
	}
	plan.Restart = true
	_ = r.Begin("a1", "j2", plan, time.Now())
	logs = nil
	r.Run(&lcFake{}, func(s string) { logs = append(logs, s) }, time.Now)
	if all := strings.Join(logs, "\n"); !strings.HasSuffix(all, "Restarting the target server as the moved server; the after-cutover checks confirm it.") {
		t.Fatalf("logs %s", all)
	}
	for _, s := range lcSteps(&vsPlan{SystemMethod: "files", Shutdown: true, DNS: true, Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`}, {Letter: "D", Dest: `D:\`}}}) {
		if !strings.Contains(s.Title, "old server") && !strings.Contains(s.Title, "target server") {
			t.Errorf("step %q does not name the machine it acts on", s.Title)
		}
		if s.About == "" {
			t.Errorf("step %q has no detail", s.Title)
		}
	}
}
