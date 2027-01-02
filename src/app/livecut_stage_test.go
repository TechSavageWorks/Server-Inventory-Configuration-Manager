package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// lcStageFake reports sub-stages and a warning from every step, and records
// what the page would show at each report (rule 303).
type lcStageFake struct {
	lcFake
	r       *lcRunner
	t       *testing.T
	stageFn func(lcStage)
	warnFn  func(string)
	seen    []string
}

func (f *lcStageFake) SetStage(fn func(lcStage)) { f.stageFn = fn }
func (f *lcStageFake) SetWarn(fn func(string))   { f.warnFn = fn }

// look records the running step's sub-stage as the page reads it.
func (f *lcStageFake) look(t *testing.T) {
	for _, s := range f.r.View().Steps {
		if s.State != "running" {
			continue
		}
		if s.Stage == nil || s.Stage.Label == "" || s.Stage.Detail == "" {
			t.Fatalf("step %s runs with no sub-stage: %+v", s.ID, s.Stage)
		}
		f.seen = append(f.seen, s.ID+"/"+s.Stage.Name)
	}
}

func (f *lcStageFake) Cutover() error {
	f.look(f.t)
	f.stageFn(lcStage{Name: "services", Done: 1, Total: 3, Unit: "services"})
	f.look(f.t)
	f.stageFn(lcStage{Name: "round"})
	f.look(f.t)
	return f.step("cutover")
}

func (f *lcStageFake) FinalPass() error {
	f.look(f.t)
	f.stageFn(lcStage{Name: "copying", Done: 10, Total: 100, Unit: "bytes"})
	f.warnFn("E:\\Logs\\a.log: changed during the check")
	f.look(f.t)
	return f.step("drives")
}

func (f *lcStageFake) Shutdown() error {
	f.look(f.t)
	return f.step("shutdown")
}

func (f *lcStageFake) Prepare() error {
	f.look(f.t)
	f.stageFn(lcPrepareStage("bootdrivers", "Writing drive letters."))
	f.look(f.t)
	return f.step("prepare")
}

func TestLiveCutoverEveryRunningStepShowsASubStage(t *testing.T) {
	plan := lcTestPlan()
	var r lcRunner
	if err := r.Begin("a1", "j1", plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, s := range r.View().Steps {
		if len(s.Stages) == 0 {
			t.Fatalf("step %s lists no sub-stages", s.ID)
		}
	}
	f := &lcStageFake{r: &r, t: t}
	r.Run(f, func(string) {}, time.Now)
	want := "cutover/roles,cutover/services,cutover/round,drives/snapshot,drives/copying,shutdown/roles,prepare/check,prepare/bootdrivers"
	if got := strings.Join(f.seen, ","); got != want {
		t.Fatalf("seen %s\nwant %s", got, want)
	}
	v := r.View()
	if !v.Done {
		t.Fatalf("view %+v", v)
	}
	for _, s := range v.Steps {
		if s.Stage != nil {
			t.Fatalf("finished step %s still shows a sub-stage", s.ID)
		}
		for _, it := range s.Stages {
			if it.State == "running" || it.State == "pending" {
				t.Fatalf("finished step %s keeps %s %s", s.ID, it.Name, it.State)
			}
		}
	}
	cut := v.Steps[0].Stages
	// roles ran, network was not in this plan, request never reported:
	// skipped; services and round ran.
	states := map[string]string{}
	for _, it := range cut {
		states[it.Name] = it.State
	}
	if states["roles"] != "done" || states["request"] != "skipped" || states["services"] != "done" || states["round"] != "done" {
		t.Fatalf("cutover sub-stages %+v", cut)
	}
	w := v.Steps[1].Warnings
	if w == nil || w.Count != 1 || len(w.Items) != 1 || w.Link != "log" {
		t.Fatalf("warnings %+v", w)
	}
}

func TestLiveCutoverSubStageOrder(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s := lcStep{ID: "drives", Stages: lcStageDefs("drives", &vsPlan{SystemMethod: "files", Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`}}})}
	if len(s.Stages) != 6 {
		t.Fatalf("files drives stages %+v", s.Stages)
	}
	lcResetStages(&s, now)
	if s.Stage == nil || s.Stage.Name != "snapshot" || s.Stage.Detail == "" || !s.Stage.StartedAt.Equal(now) {
		t.Fatalf("seeded %+v", s.Stage)
	}
	// A sub-stage not in the list (the check of earlier copies) goes after
	// the last one that ran.
	if !lcApplyStage(&s, lcStage{Name: "keep"}, now.Add(time.Second)) {
		t.Fatal("a new sub-stage is a change")
	}
	if s.Stages[0].Name != "snapshot" || s.Stages[1].Name != "keep" || s.Stages[0].State != "done" || s.Stages[1].State != "running" {
		t.Fatalf("inserted %+v", s.Stages)
	}
	if s.Stages[1].Label != "Check earlier copies" {
		t.Fatalf("label %q", s.Stages[1].Label)
	}
	// The same sub-stage again keeps its start.
	if lcApplyStage(&s, lcStage{Name: "keep", Done: 1}, now.Add(5*time.Second)) || !s.Stage.StartedAt.Equal(now.Add(time.Second)) {
		t.Fatalf("same stage %+v", s.Stage)
	}
	lcApplyStage(&s, lcStage{Name: "permissions"}, now.Add(6*time.Second))
	for _, it := range s.Stages {
		if it.Name == "reading" && it.State != "skipped" {
			t.Fatalf("a sub-stage that never ran is skipped: %+v", s.Stages)
		}
	}
	// One that ended between two readings ran, and is not skipped.
	if !lcApplyStage(&s, lcStage{Name: "copying", Ran: true}, now.Add(7*time.Second)) || s.Stage.Name != "permissions" {
		t.Fatalf("noted %+v", s.Stage)
	}
	for _, it := range s.Stages {
		if it.Name == "copying" && it.State != "done" {
			t.Fatalf("a sub-stage that ran reads as %s", it.State)
		}
	}
	// Copying again after a check: later ones wait again.
	lcApplyStage(&s, lcStage{Name: "copying"}, now.Add(7*time.Second))
	for _, it := range s.Stages {
		if it.Name == "permissions" && it.State != "pending" {
			t.Fatalf("permissions after a new copy %+v", s.Stages)
		}
	}
	lcFinishStages(&s, "failed")
	for _, it := range s.Stages {
		if it.Name == "copying" && it.State != "failed" {
			t.Fatalf("failed %+v", s.Stages)
		}
	}
}

func TestLiveCutoverSubStageSavesAreThrottled(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/livecut.json"
	var r lcRunner
	r.Attach(path, time.Now())
	if err := r.Begin("a1", "j1", lcTestPlan(), time.Now()); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r.startStep("drives", t0)
	r.setStage("drives", lcStage{Name: "copying", Done: 1}, t0)
	before, _ := os.ReadFile(path)
	r.setStage("drives", lcStage{Name: "copying", Done: 2}, t0.Add(500*time.Millisecond))
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("a count within two seconds was written to disk")
	}
	if v := r.View(); v.Steps[1].Stage.Done != 2 {
		t.Fatalf("the page reads the newest count: %+v", v.Steps[1].Stage)
	}
	r.setStage("drives", lcStage{Name: "copying", Done: 3}, t0.Add(3*time.Second))
	later, _ := os.ReadFile(path)
	if string(later) == string(after) {
		t.Fatal("a count after two seconds was not written")
	}
	// A step that does not run takes no sub-stage.
	r.setStage("prepare", lcStage{Name: "boot"}, t0)
	if r.View().Steps[3].Stage != nil {
		t.Fatal("a pending step got a sub-stage")
	}
}

func TestLiveCutoverWarningsKeepTheFirstFifty(t *testing.T) {
	var s lcStep
	for i := 0; i < 70; i++ {
		lcAddWarning(&s, "item")
	}
	lcAddWarning(&s, "  ")
	if s.Warnings.Count != 70 || len(s.Warnings.Items) != lcWarnMax {
		t.Fatalf("%+v", s.Warnings)
	}
}

func TestLiveCutoverDrivesStageFromCards(t *testing.T) {
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	st, ok := lcDrivesStage([]lcDrive{
		{Letter: "C", State: "done"},
		{Letter: "D", State: "copying", Method: "journal", BytesDone: 1 << 30, BytesTotal: 4 << 30, RateBps: 50 << 20, EtaSec: 60, StartedAt: start},
		{Letter: "E", State: "copying", Method: "journal", BytesDone: 1 << 30, BytesTotal: 2 << 30, RateBps: 10 << 20, EtaSec: 100, StartedAt: start.Add(time.Second)},
	})
	if !ok || st.Name != "copying" || st.Unit != "bytes" || st.Done != 2<<30 || st.Total != 6<<30 || st.EtaSec != 100 || st.RatePerSec != 60<<20 || !st.StartedAt.Equal(start) {
		t.Fatalf("%+v", st)
	}
	if !strings.Contains(st.Detail, "D:, E:") || !strings.Contains(st.Detail, "1 of 3 drives finished") {
		t.Fatalf("detail %q", st.Detail)
	}
	// The earliest phase wins; a walk says it compares every file.
	st, _ = lcDrivesStage([]lcDrive{{Letter: "D", State: "copying"}, {Letter: "E", State: "reading", Method: "walk"}})
	if st.Name != "reading" || !strings.Contains(st.Detail, "Comparing every file of E:") {
		t.Fatalf("%+v", st)
	}
	st, _ = lcDrivesStage([]lcDrive{{Letter: "D", State: "verifying", FilesCopied: 40, Verified: 10}})
	if st.Name != "verifying" || st.Unit != "files" || st.Done != 10 || st.Total != 40 {
		t.Fatalf("%+v", st)
	}
	if _, ok := lcDrivesStage([]lcDrive{{Letter: "D", State: "done"}}); ok {
		t.Fatal("every drive finished: no sub-stage from the cards")
	}
}

func TestLiveCutoverDrivesStageNamesASilentServer(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 5, 0, 0, time.UTC)
	p := vsPair{Letter: "D", Dest: `E:\D`, State: "running", NoAnswer: now.Add(-time.Minute), Rate: 9 << 20, LastDurationSeconds: 4000, FinalRun: &vsFinalRun{Method: "walk", Phase: "copying", StartedAt: now.Add(-2 * time.Minute)}}
	d := lcDriveOf(p, now.Add(-time.Hour), now)
	if d.NoAnswer.IsZero() || d.EtaSec != -1 || d.RateBps != 0 {
		t.Fatalf("%+v", d)
	}
	st, ok := lcDrivesStage([]lcDrive{{Letter: "C", State: "done"}, d})
	if !ok || st.EtaSec != 0 || st.RatePerSec != 0 || !strings.Contains(st.Detail, "has not answered since "+uiClock(p.NoAnswer)) || !strings.Contains(st.Detail, "1 of 2 drives finished") {
		t.Fatalf("%+v", st)
	}
	p.NoAnswer = time.Time{}
	if d = lcDriveOf(p, now.Add(-time.Hour), now); d.EtaSec <= 0 || !d.NoAnswer.IsZero() {
		t.Fatalf("answering again: %+v", d)
	}
	// Rule 720: 100 MB in 20 seconds of copying and 100 of silence.
	p = vsPair{Letter: "D", Dest: `E:\D`, State: "running", FinalRun: &vsFinalRun{Method: "journal", Phase: "copying", BytesDone: 100 << 20, BytesTotal: 300 << 20, StartedAt: now.Add(-2 * time.Minute)}}
	p.silence(now.Add(-110*time.Second), now.Add(-95*time.Second))
	p.silence(time.Time{}, now.Add(-10*time.Second))
	if d = lcDriveOf(p, now.Add(-time.Hour), now); d.RateBps != 5<<20 || d.EtaSec != 40 || !p.Silenced {
		t.Fatalf("the silence counted as copying: %+v", d)
	}
	p.FinalRun.StartedAt = now.Add(-5 * time.Second)
	if d = lcDriveOf(p, now.Add(-time.Hour), now); d.RateBps != 20<<20 {
		t.Fatalf("a silence before the run counted: %+v", d)
	}
}

func TestLiveCutoverMeterStage(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	clock := t0
	m := &vsCheckMeter{Letter: "E", TotalFolders: 1000, Now: func() time.Time { return clock }}
	m.Start()
	for i := 0; i < 100; i++ {
		m.Tick(true)
	}
	clock = t0.Add(10 * time.Second)
	st := lcMeterStage(m, clock)
	if st.Name != "permissions" || st.Unit != "folders" || st.Done != 100 || st.Total != 1000 || st.RatePerSec != 10 || st.EtaSec != 90 {
		t.Fatalf("%+v", st)
	}
	if !strings.HasPrefix(st.Detail, "Permissions on E: 100 of about 1,000 folders checked") {
		t.Fatalf("detail %q", st.Detail)
	}
	if lcMeterStage(nil, clock).Name != "permissions" {
		t.Fatal("nil meter")
	}
}

func TestLiveCutoverOffStageCountsChecksAndTheLimit(t *testing.T) {
	clock := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	now := func() time.Time { return clock }
	sleep := func(d time.Duration) { clock = clock.Add(d) }
	answers := []string{"file sharing on 192.0.2.10", "", "", ""}
	n := 0
	var stages []lcStage
	_, err := lcWaitOffStaged(func() string { a := answers[n]; n++; return a }, nil, func(s lcStage) { stages = append(stages, s) }, "wait-off", lcOffWait, lcOffEvery, sleep, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(stages) != 4 {
		t.Fatalf("%d stages", len(stages))
	}
	first, last := stages[0], stages[3]
	if first.Done != 0 || first.Total != lcOffChecks || !strings.Contains(first.Detail, "Still answering: file sharing on 192.0.2.10 (1 checks so far)") || !strings.Contains(first.Detail, "up to 20 minutes left of the 20 minutes limit") {
		t.Fatalf("first %+v", first)
	}
	if last.Done != 3 || !strings.Contains(last.Detail, "No answer on 3 of 3 checks in a row (4 checks so far)") {
		t.Fatalf("last %+v", last)
	}
	if stages[1].EtaSec != int64(2*lcOffEvery/time.Second) {
		t.Fatalf("eta %+v", stages[1])
	}
}

func TestLiveCutoverAgentReportsEachService(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	p := replSvcProgressStart([]string{"W3SVC", "MSSQLSERVER", "SQLAgent"}, map[string]string{"mssqlserver": "SQL Server (MSSQLSERVER)"}, t0)
	if st, ok := lcServicesStage(p); !ok || st.Done != 0 || st.Total != 3 {
		t.Fatalf("%+v", st)
	}
	q := replSvcProgressStep(p, "W3SVC", "stopped", t0.Add(4*time.Second))
	q = replSvcProgressStep(q, "MSSQLSERVER", "stopping", t0.Add(4*time.Second))
	if p.Items[0].State != "waiting" {
		t.Fatal("a step changed the earlier view in place")
	}
	st, _ := lcServicesStage(q)
	if len(st.Items) != 3 || st.Items[0].State != "done" || st.Items[1].State != "running" || st.Items[1].Label != "SQL Server (MSSQLSERVER)" || st.Items[2].State != "pending" {
		t.Fatalf("items %+v", st.Items)
	}
	if st.Done != 1 || !strings.Contains(st.Detail, "Stopping SQL Server (MSSQLSERVER) on the old server (1 of 3 stopped)") || st.EtaSec != 8 {
		t.Fatalf("%+v", st)
	}
	q = replSvcProgressStep(q, "MSSQLSERVER", "failed", t0.Add(6*time.Second))
	st, _ = lcServicesStage(q)
	if !strings.Contains(st.Detail, "SQL Server (MSSQLSERVER) did not stop") {
		t.Fatalf("%q", st.Detail)
	}
	if _, ok := lcServicesStage(nil); ok {
		t.Fatal("nil progress")
	}
}

func TestLiveCutoverRoundStage(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	j := replJobView{}
	j.Status.LastStart = t0
	j.Status.CutoverAttempt = 2
	j.Status.Disks = []replDiskStatus{{WorkDone: 100 << 20, WorkTotal: 400 << 20}, {WorkDone: 0, WorkTotal: 100 << 20}}
	st := lcRoundStage(j, 50<<20, t0.Add(5*time.Second), t0.Add(10*time.Second))
	if st.Done != 100<<20 || st.Total != 500<<20 || st.RatePerSec != 10<<20 || st.EtaSec != 40 || !strings.Contains(st.Detail, "Attempt 2 of") {
		t.Fatalf("%+v", st)
	}
}

func TestLiveCutoverPrepareStagesComeFromTheScript(t *testing.T) {
	if got := lcStageOfLine("@@stage bootdrivers"); got != "bootdrivers" {
		t.Fatalf("%q", got)
	}
	for _, bad := range []string{"2026-12-16 10:00:00 Copying drivers.", "@@stage ", "@@stage two words"} {
		if lcStageOfLine(bad) != "" {
			t.Fatalf("%q read as a stage", bad)
		}
	}
	if st := lcPrepareStage("", ""); st.Name != "check" || st.Detail == "" {
		t.Fatalf("%+v", st)
	}
	data, err := os.ReadFile("Switch-ToCopy.ps1")
	if err != nil {
		t.Fatal(err)
	}
	marked := map[string]bool{}
	for _, m := range regexp.MustCompile(`Write-Stage '(\w+)'`).FindAllStringSubmatch(string(data), -1) {
		marked[m[1]] = true
	}
	files := &vsPlan{SystemMethod: "files", Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`}}}
	for _, plan := range []*vsPlan{files, nil} {
		for _, it := range lcStageDefs("prepare", plan) {
			if it.Name != "check" && !marked[it.Name] {
				t.Fatalf("Prepare's sub-stage %s is never marked by the script", it.Name)
			}
		}
	}
	for name := range marked {
		if lcStageLabels[name] == "" {
			t.Fatalf("the script marks %s, which has no label", name)
		}
	}
}

func TestLiveCutoverEverySubStageHasPlainWords(t *testing.T) {
	files := &vsPlan{SystemMethod: "files", Shutdown: true, Restart: true, DNS: true, Network: []liveNICPair{{}}, Pairs: []vsPair{{Letter: "C", System: true, Dest: `C:\Moved server\C\`}, {Letter: "D", Dest: `D:\`}}}
	for _, plan := range []*vsPlan{files, lcTestPlan(), nil} {
		for _, id := range []string{"cutover", "drives", "shutdown", "prepare", "dns", "restart"} {
			defs := lcStageDefs(id, plan)
			if len(defs) == 0 {
				t.Fatalf("%s has no sub-stages", id)
			}
			for _, it := range defs {
				if lcStageLabels[it.Name] == "" || lcStageWaits[it.Name] == "" && it.Name != "guestdrivers" && it.Name != "adddrivers" && it.Name != "mount" {
					t.Fatalf("%s/%s has no plain words", id, it.Name)
				}
			}
		}
	}
	if !strings.Contains(strings.Join(lcStageNames(lcStageDefs("cutover", files)), ","), "network") {
		t.Fatal("a plan with adapter settings checks them")
	}
}

func lcStageNames(items []lcStageItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

// Rule 392: a running round ends while the old server still works, unless it
// takes too long or sends nothing.
func TestACutoverLetsTheRunningRoundFinish(t *testing.T) {
	for _, c := range []struct {
		state  string
		idle   int64
		waited time.Duration
		want   bool
	}{
		{replStateSyncing, 0, 0, true},
		{replStateSyncing, 30, 9 * time.Minute, true},
		{replStateSyncing, 0, lcRoundWaitMax, false},
		{replStateSyncing, 60, time.Second, false},
		{replStateIdle, 0, 0, false},
		{replStatePaused, 0, 0, false},
		{replStateCutover, 0, 0, false},
	} {
		var j replJobView
		j.Status.State, j.IdleSeconds = c.state, c.idle
		left, wait := lcRoundWait(j, c.waited)
		if wait != c.want || wait && left != lcRoundWaitMax-c.waited {
			t.Errorf("%+v: wait %v, %v left", c, wait, left)
		}
	}
}

// Rule 394: the log says how long every sub-stage and every part of the
// request took, also of a step that fails.
func TestTheLogSaysWhereACutoversTimeGoes(t *testing.T) {
	at := time.Date(2026, 12, 22, 19, 44, 18, 0, time.UTC)
	var lines []string
	r := &lcRunner{log: func(s string) { lines = append(lines, s) }, view: &lcView{Steps: []lcStep{{ID: "prepare"}, {ID: "drives"}}}}
	r.startStep("prepare", at)
	r.setStage("prepare", lcStage{Name: "guard", Label: "Old server is off"}, at)
	r.setStage("prepare", lcStage{Name: "guard", Label: "Old server is off"}, at.Add(10*time.Second))
	r.setStage("prepare", lcStage{Name: "drivers", Label: "Drivers"}, at.Add(41*time.Second))
	r.endStep("prepare", "failed", "no", at.Add(50*time.Second))
	r.startStep("drives", at)
	r.setStage("drives", lcStage{Name: "copying", Label: "Copying"}, at)
	r.setStage("drives", lcStage{Name: "reading", Label: "Reading"}, at.Add(time.Second))
	want := []string{"Old server is off took 41.0 s.", "Drivers took 9.0 s."}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("got %q", lines)
	}
	lines = nil
	now := at
	took := lcPartTimes(func(s string) { lines = append(lines, s) }, "Cut over pressed", func() time.Time { return now })
	now = now.Add(5 * time.Second)
	took("asking the old server")
	if len(lines) != 1 || lines[0] != "Cut over pressed: asking the old server took 5.0 s." {
		t.Errorf("got %q", lines)
	}
}

// Rule 730: files that grew during the last copy pass the amount read at its
// start; the card then shows what was copied without a total under it, and
// the step goes by the files.
func TestAnAmountOverItsTotalIsNotShown(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	f := &vsFinalRun{Method: "journal", Phase: "copying", BytesDone: 315 << 20, BytesTotal: 214 << 20, FilesChanged: 40, FilesCopied: 30, StartedAt: now.Add(-time.Minute)}
	p := vsPair{Letter: "D", Dest: `E:\D`, State: "running", FinalRun: f}
	d := lcDriveOf(p, now.Add(-time.Hour), now)
	if d.BytesTotal != 0 || d.BytesDone != 315<<20 {
		t.Fatalf("amounts: %d of %d", d.BytesDone, d.BytesTotal)
	}
	if st, ok := lcDrivesStage([]lcDrive{d}); !ok || st.Unit != "files" || st.Done != 30 || st.Total != 40 {
		t.Fatalf("step: %+v", st)
	}
	f.BytesTotal = 400 << 20
	if d = lcDriveOf(p, now.Add(-time.Hour), now); d.BytesTotal != 400<<20 {
		t.Fatal("a right total was dropped")
	}
}
