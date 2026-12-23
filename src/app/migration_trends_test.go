package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func trendFixture(now time.Time) rdyInput {
	last := now.Add(-50 * time.Second)
	count := int64(840)
	p := vsPair{Letter: "C", Dest: "X", FileSystem: "NTFS", State: "done", LastPass: last, LastOK: last, PassBytes: &count, Bytes: 18000, Journal: vsCursor{ID: "original", Next: 100}, WatchStatus: &vsWatchStatus{Mode: "pending", Pending: 3, PendingBytes: 900, BytesKnown: true, CheckedAt: now}}
	return rdyInput{Now: now, Checked: now, Reachable: true, Agent: "A", View: replJobView{Spec: replJobSpec{ID: "J", RPOMinutes: 1, FilesOnly: true}, Status: replJobStatus{State: replStateIdle, RecoveryPoint: now}},
		Plan: &vsPlan{Agent: "A", Job: "J", Pairs: []vsPair{p}}}
}

func TestMigrationTrendOutagePauseAndJournalReset(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	in := trendFixture(now)
	store := &rdyStore{path: filepath.Join(t.TempDir(), "ready.json")}
	save := func(seconds int) {
		t.Helper()
		in.Now = now.Add(time.Duration(seconds) * time.Second)
		in.Checked = in.Now
		in.Plan.Pairs[0].WatchStatus.CheckedAt = in.Now
		s, f := trendObservation(in)
		if err := store.trendWrite(in, s, f); err != nil {
			t.Fatal(err)
		}
	}
	save(0)
	in.Plan.Pairs[0].WatchStatus.PendingBytes = 1200
	save(30)
	in.Reachable = false
	save(60)
	in.Reachable = true
	save(90)
	in.Plan.Paused = true
	save(120)
	in.Plan.Paused = false
	save(150)
	in.Plan.Pairs[0].Journal.ID = "replaced"
	save(180)
	in.Plan.Pairs[0].WatchStatus.Mode = "deferred"
	save(210)
	in.Plan.Pairs[0].WatchStatus.Mode = "idle"
	in.Plan.Pairs[0].WatchStatus.PendingBytes = 0
	in.Plan.Pairs[0].WatchStatus.Pending = 0
	save(240)
	save(1200)
	restart := &rdyStore{path: store.path}
	got := restart.trendRead(in)
	if len(got.Samples) != 10 || len(got.Passes) != 1 || got.Passes[0].Copied == nil || *got.Passes[0].Copied != 840 {
		t.Fatalf("series: %+v", got)
	}
	if got.Observed != 120 || got.Over != 110 || got.Unknown != 1080 {
		t.Fatalf("durations %d %d %d", got.Observed, got.Over, got.Unknown)
	}
	if *got.Samples[1].Age != 80 || *got.Samples[1].Delta != 300 {
		t.Fatal("missed backlog growth or used the agent heartbeat as the file recovery point")
	}
	for _, i := range []int{2, 4} {
		if got.Samples[i].Age != nil || got.Samples[i].Pending != nil {
			t.Fatal("fabricated an outage or paused measurement")
		}
	}
	for _, i := range []int{3, 5, 6, 7, 8, 9} {
		if got.Samples[i].Delta != nil {
			t.Fatal("connected a backlog across a gap", i)
		}
	}
	if got.Samples[7].Pending != nil || got.Samples[8].Pending == nil || *got.Samples[8].Pending != 0 || !got.Samples[9].Gap {
		t.Fatal("unknown backlog and a measured zero must remain distinct")
	}
	// A corrupt file is never overwritten by a fresh poll.
	path := store.trendPath("A", "J")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s, f := trendObservation(in)
	if err := store.trendWrite(in, s, f); err == nil || store.trendRead(in).Problem == "" {
		t.Fatal("damaged trend record was replaced")
	}
}

func TestMigrationTrendHybridOldestPointAndUnknowns(t *testing.T) {
	now := time.Now().UTC()
	in := trendFixture(now)
	in.View.Spec.FilesOnly = false
	in.View.Status.RecoveryPoint = now.Add(-8 * time.Minute)
	s, _ := trendObservation(in)
	if s.Point != in.View.Status.RecoveryPoint.Unix() {
		t.Fatal("newer file pass hid stale system disk")
	}
	in.Plan.Pairs[0].LastOK = time.Time{}
	s, _ = trendObservation(in)
	if s.Point != in.View.Status.RecoveryPoint.Unix() || !s.Estimated {
		t.Fatal("legacy completed pass was not labeled as an estimate")
	}
	in.Plan.Pairs[0].LastPass = time.Time{}
	s, _ = trendObservation(in)
	if s.Point != 0 || s.Pending != nil {
		t.Fatal("missing drive evidence became a pass")
	}
	in = trendFixture(now)
	in.Plan.Pairs[0].WatchStatus.CheckedAt = now.Add(-10 * time.Minute)
	s, _ = trendObservation(in)
	if s.Pending != nil {
		t.Fatal("stale file counters reported")
	}
	in.TargetProblem = "cannot confirm"
	s, _ = trendObservation(in)
	if s.Point != 0 || s.State != "unconfirmed" {
		t.Fatal("substituted an agent heartbeat for target information")
	}
	in = trendFixture(now)
	in.Plan = nil
	in.View.Spec.FilesOnly = false
	in.View.Status.State = replStateSyncing
	in.View.Spec.Disks = []replDiskMap{{Source: "0"}}
	in.View.Status.Disks = []replDiskStatus{{Transfer: &replTransferStats{SampledAt: now, Planned: 100, Confirmed: 60}}}
	s, _ = trendObservation(in)
	if s.Pending == nil || *s.Pending != 40 || s.Kind != "disk" {
		t.Fatal("no confirmed disk work")
	}
	in.View.Status.State = replStateIdle
	s, _ = trendObservation(in)
	if s.Pending != nil {
		t.Fatal("idle interpreted as no more writes")
	}
}

func TestMigrationTrendCancelledAndPartialDoNotAdvance(t *testing.T) {
	a, p, clock, r, _ := replTestSetup(t)
	v, err := a.SaveJob(replTestSpec(r))
	if err != nil {
		t.Fatal(err)
	}
	job := a.jobs[v.Spec.ID]
	run := func() { a.Tick(); v = replWaitIdle(t, a, v.Spec.ID) }
	run()
	first := v.Status.RecoveryPoint
	old := v.Status.RecentRounds[0]
	if first.IsZero() || old.Bytes == nil || old.Bytes.Written == nil || *old.Bytes.Written <= 0 || old.Bytes.Partial || old.Bytes.Sent != old.Sent || old.Bytes.Read != old.Read {
		t.Fatalf("first transfer %+v", old.Bytes)
	}
	clock.Add(10 * time.Minute)
	delete(p.disks, "1")
	run()
	recent := v.Status.RecentRounds[len(v.Status.RecentRounds)-1]
	if !v.Status.RecoveryPoint.Equal(first) || recent.Status != "warning" || recent.Bytes == nil || !recent.Bytes.Partial || !recent.RecoveryPoint.Equal(first) {
		t.Fatalf("partial advanced point: %+v", recent)
	}
	clock.Add(10 * time.Minute)
	p.disks["1"] = vmTestDiskBytes(36 << 20)
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if a.runRound(cancelled, job, job.spec, false, false, false, false) || !job.status.RecoveryPoint.Equal(first) {
		t.Fatal("cancelled pass changed the point")
	}
	if job.status.Disks[0].Transfer != nil {
		t.Fatal("a new round inherited a completed meter")
	}
	prev := trendPasses(replJobStatus{RecentRounds: []replRoundRecord{{FinishedAt: first, Status: "ok", Disks: []replRoundDiskRecord{{}}, Read: 7, Sent: 3}, {FinishedAt: first, Status: "failed", Read: 9, Sent: 9}}})
	if prev[0].Bytes.Written != nil || prev[1].Bytes != nil {
		t.Fatal("invented historical measurements")
	}
}

func TestMigrationTrendRTORequiresMovedOwnerWorkflows(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Second)
	cut := start.Add(time.Minute)
	now := cut.Add(30 * time.Minute)
	r := &mhCutoverRun{StartedAt: start, FinishedAt: cut, Status: "done", Phases: []mhCutoverPhase{{ID: mhPhaseTurnOffSource, Status: "done", StartedAt: start}, {ID: mhPhaseRebootDest, Status: "done", FinishedAt: cut}}}
	a, b := vrApp{Kind: "workflow", Target: "Billing"}, vrApp{Kind: "workflow", Target: "Reporting"}
	v := vrRecord{RTO: 10, Apps: []vrApp{a, b}}
	add := func(app vrApp, rev, phase, status string, n int) {
		v.AppResults = append(v.AppResults, vrAppResult{Check: app, Origin: "Application owner", Endpoint: "test-server", Revision: rev, Phase: phase, Cutover: cut, vrObservation: vrObservation{Owner: "Tester", At: cut.Add(time.Duration(n) * time.Minute), Status: status}})
	}
	check := func() *int64 { return trendAccessResult(v, "r", cut, now, r).Seconds }
	add(a, "r", "rehearsal", rdyPass, 1)
	add(a, "previous", "moved", rdyPass, 2)
	add(vrApp{Kind: "service", Target: "Index"}, "r", "moved", rdyPass, 3)
	add(b, "r", "moved", rdyPass, 4)
	add(a, "r", "moved", rdyFail, 5)
	if check() != nil {
		t.Fatal("server boot or a single workflow proved all client access")
	}
	add(a, "r", "moved", rdyPass, 7)
	add(a, "r", "moved", rdyPass, 18)
	if got := check(); got == nil || *got != 480 {
		t.Fatal("wrong time to first complete confirmation", got)
	}
	r.FinishedAt = cut.Add(4 * time.Minute)
	r.Phases[0].StartedAt = cut.Add(time.Minute)
	if got := check(); got == nil || *got != 360 {
		t.Fatal("live shutdown followed the agent's final copy", got)
	}
	r.Phases[0].StartedAt = r.FinishedAt.Add(time.Second)
	if check() != nil {
		t.Fatal("shutdown outside the same move was used")
	}
	r.Phases = nil
	if check() != nil {
		t.Fatal("cutover start alone proved the interruption time")
	}
}

func TestMigrationTrendMatchesPairedRecoveryAndDriveReceipt(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	in := trendFixture(now)
	p := &in.Plan.Pairs[0]
	p.PassCount = 2
	start := now.Add(-23 * time.Minute)
	p.Receipt = vsNewPassReceipt(vsPassScope(in.Plan, *p), *p, start, p.LastOK, false, p.Journal)
	row := replAgentRow{ID: in.Agent, Live: replAgentLive{Reachable: true, Checked: now}}
	rec := recoveryForJob(row, in.View, in.Plan, now)
	in.View.Recovery = &rec
	sample, _ := trendObservation(in)
	if sample.Estimated || sample.Point != start.Unix() || sample.At-sample.Point != rec.AgeSeconds {
		t.Fatal("chart used the end of a long copy", sample, rec)
	}
	p.Dest = "another"
	rec = recoveryForJob(row, in.View, in.Plan, now)
	sample, _ = trendObservation(in)
	if sample.Point != 0 || sample.Pending != nil {
		t.Fatal("remapped drive reused stale point", sample)
	}
	in.View.Spec.FilesOnly = false
	in.View.Status.RecoveryPoint = now.Add(-time.Minute)
	in.Plan = nil
	rec = replRecovery{Files: true, AgeSeconds: -1}
	sample, _ = trendObservation(in)
	if sample.Point != 0 || sample.State != "unconfirmed" {
		t.Fatal("missing mixed job plan appeared healthy", sample)
	}
	for _, ev := range []replRecovery{{AgeSeconds: 60, CopyAt: in.View.Status.RecoveryPoint, Stale: true}, {AgeSeconds: 60, CopyAt: in.View.Status.RecoveryPoint, ClockError: true}} {
		in.View.Recovery = &ev
		sample, _ = trendObservation(in)
		if sample.Point != 0 {
			t.Fatal("used an unconfirmed paired reading")
		}
	}
}

func TestMigrationTrendAdvancingCopyBounds(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		prev, point, goal, at, observed, over int64
		gap                                   bool
	}{
		{"on time throughout", 980, 1010, 60, 1030, 30, 0, false},
		{"late throughout", 870, 900, 60, 1030, 30, 30, false},
		{"advanced before it was seen", 955, 1015, 60, 1060, 15, 0, false},
		{"advance ends late", 955, 980, 60, 1060, 35, 20, false},
		{"unknown transition", 820, 1020, 60, 1060, 0, 0, false},
		{"missing previous", 0, 1010, 60, 1030, 0, 0, false},
		{"future previous", 1010, 1020, 60, 1030, 0, 0, false},
		{"goal change", 955, 980, 120, 1060, 0, 0, false},
		{"point went backwards", 955, 900, 60, 1060, 0, 0, true},
		{"missed polls", 955, 1045, 60, 1091, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := trendBuild(trendLog{Samples: []trendSample{
				{At: 1000, Point: tc.prev, Goal: 60, Scope: "same"},
				{At: tc.at, Point: tc.point, Goal: tc.goal, Scope: "same"},
			}})
			if got.Observed != tc.observed || got.Over != tc.over || got.Unknown != tc.at-1000-tc.observed || got.Samples[1].Gap != tc.gap {
				t.Fatalf("counted an uncertain interval: %+v", got)
			}
		})
	}
}

func TestMigrationTrendWindowRestartAndDamage(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	in := trendFixture(now)
	s := &rdyStore{path: filepath.Join(t.TempDir(), "ready.json")}
	path := s.trendPath(in.Agent, in.View.Spec.ID)
	add := func(i int) error {
		at := now.Add(time.Duration(i) * trendInterval)
		p := trendSample{At: at.Unix(), Point: at.Unix() - 10, Scope: "a", Goal: 60}
		return s.trendWrite(in, p, []trendPass{{At: at, Kind: "files", Drive: "C"}})
	}
	check := func(n int) {
		t.Helper()
		s = &rdyStore{path: s.path}
		l, err := s.trendLoad(in.Agent, in.View.Spec.ID)
		if err != nil || len(l.Samples) != n || len(l.Passes) != n {
			t.Fatalf("read %d samples, %d passes, expected %d of each: %v", len(l.Samples), len(l.Passes), n, err)
		}
		for i, p := range l.Passes {
			at := now.Add(time.Duration(i) * trendInterval)
			if !p.At.Equal(at) || l.Samples[i].At != at.Unix() {
				t.Fatal("missed or duplicated reading", i)
			}
		}
	}
	for i := 0; i < trendBatch; i++ {
		if err := add(i); err != nil {
			t.Fatal(err)
		}
	}
	previous, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = add(trendBatch); err != nil {
		t.Fatal(err)
	}
	check(trendBatch + 1)
	active, err := s.trendPart(in.Agent, in.View.Spec.ID, "")
	if err != nil || len(active.Samples) != 1 {
		t.Fatal("the active window did not rotate", err)
	}
	// Simulate an interruption after committing the larger file, just
	// before the atomic rename of the new active window.
	if err = os.WriteFile(path, previous, 0600); err != nil {
		t.Fatal(err)
	}
	check(trendBatch)
	for i := trendBatch; i < 2*trendBatch; i++ {
		if err = add(i); err != nil {
			t.Fatal(err)
		}
	}
	if err = add(0); err != nil {
		t.Fatal(err)
	}
	check(2 * trendBatch)
	if err = os.WriteFile(path+".history", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if add(2*trendBatch) == nil || s.trendRead(in).Problem == "" {
		t.Fatal("damaged history accepted")
	}
	if b, err := os.ReadFile(path + ".history"); err != nil || string(b) != "{" {
		t.Fatal("damaged history replaced")
	}
	if active, err = s.trendPart(in.Agent, in.View.Spec.ID, ""); err != nil || len(active.Samples) != trendBatch {
		t.Fatal("discarded the recent window")
	}
	prev := trendSample{At: 100, State: "recording unavailable"}
	if trendDue(prev, trendSample{At: 101}) || !trendDue(prev, trendSample{At: 130}) {
		t.Fatal("incorrect retry delay")
	}
}

func TestMigrationTrendExistingFullHistoryAndLimits(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	in := trendFixture(now)
	s := &rdyStore{path: filepath.Join(t.TempDir(), "ready.json")}
	l := trendLog{Agent: in.Agent, Job: in.View.Spec.ID}
	path := s.trendPath(l.Agent, l.Job)
	for i := 0; i < trendLimit; i++ {
		at := now.Add(time.Duration(i) * trendInterval)
		l.Samples = append(l.Samples, trendSample{At: at.Unix()})
		if i >= trendLimit-100 {
			l.Passes = append(l.Passes, trendPass{At: at, Kind: "files"})
		}
	}
	if err := trendSave(path, l); err != nil {
		t.Fatal(err)
	}
	at := now.Add(trendLimit * trendInterval)
	if err := s.trendWrite(in, trendSample{At: at.Unix()}, []trendPass{{At: at, Kind: "files"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.trendLoad(l.Agent, l.Job)
	if err != nil || len(got.Samples) != trendLimit || len(got.Passes) != 100 || !got.Passes[99].At.Equal(at) || got.Samples[0].At != l.Samples[1].At || got.Samples[trendLimit-1].At != at.Unix() {
		t.Fatal("failed to retain the newest readings and passes", err)
	}
	l.Samples[1].At = l.Samples[0].At
	if err = trendSave(path, l); err != nil {
		t.Fatal(err)
	}
	if _, err = s.trendLoad(l.Agent, l.Job); err == nil {
		t.Fatal("accepted out of order data")
	}
}

func TestMigrationTrendPeriodsClipMeasuredAndMissingTime(t *testing.T) {
	const end int64 = 220000
	reading := func(offset, age int64) trendSample {
		return trendSample{At: end + offset, Point: end + offset - age, Goal: 60, Scope: "a"}
	}
	// A 15 minute view starts midway through a 60 second interval.
	// The new copy was already 80 seconds old at the second reading.
	// Of the 30 seconds inside the view, 20 were late and 10 are unknown.
	l := trendLog{Samples: []trendSample{
		reading(-26000, 30), reading(-930, 110), reading(-870, 80), reading(-840, 110), reading(0, 45),
	}}
	got := trendBuild(l)
	if len(got.Periods) != 3 {
		t.Fatal("missing ranges")
	}
	for i, minutes := range []int{15, 60, 360} {
		p := got.Periods[i]
		if p.Minutes != minutes || p.Since != end-int64(minutes*60) || p.Observed+p.Unknown != int64(minutes*60) || p.Over > p.Observed {
			t.Fatal("range has the wrong duration", p)
		}
	}
	if p := got.Periods[0]; p.Over != 50 || p.Observed != 50 || p.Unknown != 850 {
		t.Fatal("transition crossed the selected range", p)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var ui struct {
		Observed, Over, Unknown int64
		Periods                 []trendPeriod
	}
	if err = json.Unmarshal(raw, &ui); err != nil || ui.Observed != got.Observed || ui.Unknown != got.Unknown || ui.Over != got.Over || len(ui.Periods) != 3 {
		t.Fatal("whole history totals disappeared")
	}
	// A short visible tail of a long gap is still unknown.
	l.Samples = []trendSample{reading(-1050, 30), reading(-870, 30), reading(0, 30)}
	if periods := trendBuild(l).Periods; len(periods) != 1 || periods[0].Unknown != 900 || periods[0].Observed != 0 {
		t.Fatal("zoom filled a gap", periods)
	}
	l.Samples = []trendSample{reading(-300, 30), reading(0, 30)}
	if len(trendBuild(l).Periods) != 0 {
		t.Fatal("duplicate ranges offered for a short history")
	}
}
