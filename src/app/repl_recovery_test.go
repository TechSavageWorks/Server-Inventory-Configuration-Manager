package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecoveryVerificationRestartAndIncompleteRound(t *testing.T) {
	a, p, clock, receiver, _ := replTestSetup(t)
	a.sourcePin = vmNormalizeThumbprint(strings.Repeat("A", 64))
	v, err := a.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := v.Spec.ID
	if a.Action(id, "verify-copy") == nil {
		t.Fatal("accepted before seeding")
	}
	a.Tick()
	first := replWaitIdle(t, a, id)
	cp := first.Status.Checkpoint
	if cp == nil || cp.Members != 2 || cp.Sequence != 1 || !cp.Verified.IsZero() || cp.Source != a.sourcePin || cp.Applied != cp.Durable || cp.Received != cp.Applied {
		t.Fatalf("first receipt %#v", cp)
	}
	clock.Add(time.Minute)
	if err := a.Action(id, "verify-copy"); err != nil {
		t.Fatal(err)
	}
	v = replWaitIdle(t, a, id)
	cp = v.Status.Checkpoint
	if cp == nil || cp.VerifiedSequence != 2 || cp.Sequence != cp.VerifiedSequence || !cp.Verified.Equal(clock.Now()) || len(p.stopped)+len(p.started)+p.shutdown != 0 {
		t.Fatalf("verification affected services or missed disks: %#v, %s", cp, v.Status.LastError)
	}
	for _, d := range v.Status.Disks {
		if !d.Verified || d.Transfer == nil || !d.Transfer.Complete || d.Transfer.Confirmed != d.Size {
			t.Fatal("incomplete verification", d)
		}
	}
	row := replAgentRow{ID: "agent", Thumbprint: a.sourcePin, Live: replAgentLive{Reachable: true, Checked: clock.Now()}}
	if r := recoveryForJob(row, v, nil, clock.Now()); !r.VerifiedCurrent || r.VerifiedAgeSeconds != 0 || r.AgeSeconds != 0 {
		t.Fatalf("just verified %#v", r)
	}
	if err := a.Action(id, "pause"); err != nil {
		t.Fatal(err)
	}
	clock.Add(time.Minute)
	a2, err := newReplAgent(a.dir, p)
	if err != nil {
		t.Fatal(err)
	}
	a2.now, a2.sourcePin = clock.Now, a.sourcePin
	v = a2.Jobs()[0]
	if r := recoveryForJob(row, v, nil, clock.Now()); r.VerifiedAgeSeconds != 60 || r.AgeSeconds != 60 || !r.VerifiedAt.Equal(cp.Verified) || !r.VerifiedCurrent {
		t.Fatal("paused age after restart", r)
	}
	if a2.Action(id, "verify-copy") == nil {
		t.Fatal("verification unpaused the job")
	}
	if err := a2.Action(id, "resume"); err != nil {
		t.Fatal(err)
	}
	delete(p.disks, "1")
	a2.Tick()
	v = replWaitIdle(t, a2, id)
	if r := recoveryForJob(row, v, nil, clock.Now()); r.VerifiedCurrent || !r.VerifiedAt.Equal(cp.Verified) || !r.CopyAt.Equal(cp.Point) || v.Status.Consistent {
		t.Fatal("partial copy advanced verification", r)
	}
	if err := a2.Action(id, "verify-copy"); err != nil {
		t.Fatal(err)
	}
	v = replWaitIdle(t, a2, id)
	if v.Status.State != replStateError || v.Status.Checkpoint.Sequence != 2 {
		t.Fatal("missing member accepted", v.Status)
	}
	a2.sourcePin = strings.Repeat("B", 64)
	if a2.Jobs()[0].Status.Checkpoint != nil {
		t.Fatal("receipt survived source replacement")
	}
}

func TestRecoveryObservationAcrossViews(t *testing.T) {
	now := time.Date(2026, 12, 13, 13, 30, 0, 0, time.UTC)
	input := asTestInput(now)
	row := input.Agents[0]
	row.Live.Checked, row.Live.Observed = now, now
	v := row.Live.Jobs[0]
	v.Status.RecoveryPoint = now.Add(2 * time.Minute)
	v.RPOSecond = 0
	row.Live.Jobs[0] = v
	job := asJobRow(row, v, input)
	r := job.Recovery
	if r == nil || !r.ClockError || r.AgeSeconds != -1 || job.LagSeconds != -1 || !r.CopyAt.Equal(v.Status.RecoveryPoint) || !job.UsableAt.IsZero() || asHas(job, asActCutover) {
		t.Fatalf("future copy %#v", job)
	}
	in := rdyInput{Agent: row.ID, View: v, Checked: now, Reachable: true, Now: now}
	if check := rdyFind(t, rdyEvaluate(in), "outstanding"); check.Status != rdyFail {
		t.Fatal(check)
	}
	model := asReportBuild([]asRow{job}, "", now)
	html, err := asReportHTML(model)
	if err != nil || !bytes.Contains(html, []byte(r.Hold)) {
		t.Fatal("HTML lost clock warning", err)
	}
	header, data := asReportCSV(model)
	if len(data) != 1 || len(data[0]) != len(header) || data[0][9] != "" || data[0][11] != "" || data[0][6] == "" || data[0][len(header)-1] != r.Hold {
		t.Fatal("CSV turned unknown into zero", data)
	}
	if !strings.Contains(alEventFromRow(alCleared, job, now).Reason, r.Hold) {
		t.Fatal("alert lost clock warning")
	}
	facts := replRunbookForAt([]replAgentRow{row}, nil, now)[0].Jobs[0].Facts
	if !strings.Contains(facts[len(facts)-1][1], r.Hold) {
		t.Fatal("runbook lost clock warning", facts)
	}
	v.Status.RecoveryPoint = now.Add(-16 * time.Minute)
	v.Status.State = replStatePaused
	row.Live.Reachable = false
	row.Live.Checked = now.Add(time.Hour)
	r2 := recoveryForJob(row, v, nil, now.Add(time.Minute))
	if !r2.Stale || r2.AgeSeconds != 1020 || !r2.Overdue || !r2.ObservedAt.Equal(now) || r2.VerifiedCurrent {
		t.Fatal("last successful observation lost", r2)
	}
	row.Live.AgentTime = now.Add(2 * time.Minute)
	if x := recoveryForJob(row, v, nil, now); x.AgeSeconds >= 0 || !x.ClockError {
		t.Fatal("agent skew looked current", x)
	}
}

func TestRecoveryBoundDriveCopiesOnly(t *testing.T) {
	now := time.Date(2026, 12, 13, 13, 30, 0, 0, time.UTC)
	row := replAgentRow{ID: "source", Live: replAgentLive{Reachable: true, Checked: now}}
	v := replJobView{Spec: replJobSpec{ID: "files", FilesOnly: true}, Status: replJobStatus{RecoveryPoint: now}}
	p := &vsPlan{Agent: row.ID, Job: v.Spec.ID, Pairs: []vsPair{
		{Letter: "D", Dest: "E", State: "done", LastOK: now.Add(-10 * time.Minute), LastPass: now.Add(-10 * time.Minute)},
		{Letter: "L", Dest: "F", State: "done", LastOK: now.Add(-7 * time.Minute), LastPass: now.Add(-7 * time.Minute)},
	}}
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != 600 || r.VerifiedAgeSeconds != -1 || r.VerifiedCurrent {
		t.Fatal(r)
	}
	p.Pairs[1].LastPass = now
	p.Pairs[1].Failed = 1
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != 600 || !strings.Contains(r.Hold, "unfinished") {
		t.Fatal(r)
	}
	p.Pairs[1].LastOK = time.Time{}
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != -1 {
		t.Fatal("partial set", r)
	}
	p.Pairs[1].LastOK = now.Add(time.Minute)
	if r := recoveryForJob(row, v, p, now); !r.ClockError || r.AgeSeconds != -1 {
		t.Fatal("future second member", r)
	}
	p.Pairs[1].LastOK = now
	p.Agent = "other"
	for _, plan := range []*vsPlan{nil, p} {
		if r := recoveryForJob(row, v, plan, now); r.AgeSeconds != -1 || !r.CopyAt.IsZero() {
			t.Fatal("copied the dummy round or another agent", r)
		}
	}
	p.Agent = row.ID
	v.Spec.Receiver.Thumbprint = strings.Repeat("B", 64)
	target := replTargetRow{Thumbprint: v.Spec.Receiver.Thumbprint, Live: replTargetLive{Checked: now.Add(-time.Hour), Info: &replTargetInfo{VolSyncPlan: p}}}
	if r := recoveryAtTarget(row, v, nil, target, true, now); !r.Stale || r.AgeSeconds != 600 {
		t.Fatal("lost target history", r)
	}
	target.Thumbprint = strings.Repeat("C", 64)
	if r := recoveryAtTarget(row, v, nil, target, true, now); r.AgeSeconds >= 0 || !r.CopyAt.IsZero() {
		t.Fatal("accepted a different target", r)
	}
}

func TestRecoveryMixedPlanCannotBecomeDiskOnly(t *testing.T) {
	now := time.Now().UTC()
	v, req, _ := rmFixture(now)
	row := replAgentRow{ID: req.Agent, Thumbprint: req.Source, Live: replAgentLive{Checked: now, Observed: now, Reachable: true}}
	at := now.Add(-time.Minute)
	v.Status.RecoveryPoint, v.Status.Consistent, v.Status.RoundSeq = at, true, 1
	v.Status.Checkpoint = &replDiskCheckpoint{Job: req.Job, Source: req.Source, Identity: replCopyIdentity(v.Spec),
		Received: 1, Durable: 1, Applied: 1, Sequence: 1, Members: 1, Point: at, Finished: at, Verified: at, VerifiedSequence: 1}
	plan := &vsPlan{Agent: req.Agent, Job: req.Job, Pairs: []vsPair{{Letter: "D", Dest: "E:", State: "done", LastOK: at.Add(-9 * time.Minute), LastPass: at.Add(-9 * time.Minute)}}}
	info := &replTargetInfo{}
	target := replTargetRow{Thumbprint: req.Target, Live: replTargetLive{Reachable: true, Checked: now, Info: info}}
	if r := recoveryAtTarget(row, v, nil, target, true, now); r.AgeSeconds != 60 || !r.VerifiedCurrent {
		t.Fatal("pure disk job should still show its verified copy", r)
	}
	// A matching local plan proves that this is a mixed job. The target
	// answered, but its copy of that plan is gone.
	if r := recoveryAtTarget(row, v, plan, target, true, now); r.AgeSeconds >= 0 || r.VerifiedCurrent || !r.CopyAt.IsZero() || !strings.Contains(r.Hold, "drive plan") {
		t.Fatal("lost a required file drive", r)
	}
	info.VolSyncPlan = plan
	if r := recoveryAtTarget(row, v, nil, target, true, now); r.AgeSeconds != 600 || r.VerifiedCurrent {
		t.Fatal("matching disk and file plan", r)
	}
	target.Live.Reachable = false
	if r := recoveryAtTarget(row, v, nil, target, true, now); !r.Stale || r.AgeSeconds != 600 || r.VerifiedCurrent {
		t.Fatal("lost known drive age while offline", r)
	}
	target.Live.Reachable = true
	plan.Agent = "another-console"
	if r := recoveryAtTarget(row, v, nil, target, true, now); r.AgeSeconds >= 0 || r.VerifiedCurrent || !r.Files {
		t.Fatal("a different source record was treated as a disk-only job", r)
	}
}

func TestRecoveryUncommittedReceipt(t *testing.T) {
	a, _, clock, receiver, _ := replTestSetup(t)
	v, err := a.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v = replWaitIdle(t, a, v.Spec.ID)
	cp := v.Status.Checkpoint
	if cp == nil {
		t.Fatal("no first receipt")
	}
	clock.Add(6 * time.Minute)
	if err := os.Mkdir(filepath.Join(a.dir, "jobs.json.tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	v = replWaitIdle(t, a, v.Spec.ID)
	if v.Status.Checkpoint != cp || v.Status.Consistent || v.Status.State != replStateError || v.Status.Rounds != 1 {
		t.Fatal("uncommitted point exposed", v.Status.Checkpoint)
	}
}

func TestRecoveryDrivePassIdentityAndLongCopy(t *testing.T) {
	now := time.Now().UTC()
	row := replAgentRow{ID: "source", Live: replAgentLive{Reachable: true, Checked: now}}
	v := replJobView{Spec: replJobSpec{ID: "job", FilesOnly: true, RPOMinutes: 15}}
	p := &vsPlan{Agent: "source", Job: "job", Source: "server-one", Pairs: []vsPair{{Letter: "C"}, {Letter: "D", Dest: "E", State: "done", LastPass: now, LastOK: now, PassCount: 3}}}
	q := &p.Pairs[1]
	q.Receipt = vsNewPassReceipt(vsPassScope(p, *q), *q, now.Add(-time.Hour), now, false, vsCursor{})
	rec := recoveryForJob(row, v, p, now)
	if rec.AgeSeconds != 3600 || !rec.Overdue || !rec.CompletedAt.Equal(now) || rec.VerifiedAgeSeconds != -1 {
		t.Fatal("long file copy", rec)
	}
	q.Receipt = vsNewPassReceipt(vsPassScope(p, *q), *q, now.Add(-time.Minute), now, true, vsCursor{})
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != -1 {
		t.Fatal("journal without a position", r)
	}
	q.Receipt = vsNewPassReceipt(vsPassScope(p, *q), *q, now.Add(-time.Minute), now, true, vsCursor{ID: "journal", Next: 50})
	q.Journal = vsCursor{ID: "journal", Next: 100}
	if r := recoveryForJob(row, v, p, now.Add(time.Minute)); r.AgeSeconds != 120 || r.VerifiedCurrent {
		t.Fatal("quick update advanced recovery", r)
	}
	p.Source = "server-two"
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != -1 || !strings.Contains(r.Hold, "plan changed") {
		t.Fatal("source swap", r)
	}
	p.Source = "server-one"
	q.Dest = "G"
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != -1 {
		t.Fatal("remapped target kept point", r)
	}
	vsResetPairProgress(q, "F")
	if q.Receipt != nil {
		t.Fatal("lost reset")
	}
}

func TestRecoveryQueueAndRatesNeedFreshMeasurements(t *testing.T) {
	now := time.Now().UTC()
	row := replAgentRow{ID: "source", Live: replAgentLive{Reachable: true, Checked: now}}
	view := replJobView{Spec: replJobSpec{ID: "job", FilesOnly: true}}
	w := &vsWatchStatus{Mode: "copying", Pending: 3, PendingBytes: 99, BytesKnown: true, CheckedAt: now}
	p := &vsPlan{Agent: row.ID, Job: view.Spec.ID, Watch: true, Every: 15, Pairs: []vsPair{{FileSystem: "NTFS", Letter: "D", Dest: "E", WatchStatus: w, LastPass: now, LastOK: now, State: "done"}}}
	r := recoveryForJob(row, view, p, now)
	if r.PendingPaths == nil || *r.PendingPaths != 3 || r.PendingBytes == nil || *r.PendingBytes != 99 || r.VerifiedCurrent {
		t.Fatal(r)
	}
	w.BytesKnown = false
	if x := recoveryForJob(row, view, p, now); x.PendingPaths == nil || x.PendingBytes != nil {
		t.Fatal("unknown sizes became zero", x)
	}
	if x := recoveryForJob(row, view, p, now.Add(3*time.Minute)); x.PendingPaths != nil || x.PendingBytes != nil {
		t.Fatal("stale queue", x)
	}
	view.Spec.FilesOnly = false
	view.Spec.Disks = []replDiskMap{{Source: "0"}, {Source: "1"}}
	view.Status = replJobStatus{State: replStateSyncing, LastStart: now.Add(-time.Minute), Disks: []replDiskStatus{
		{Transfer: &replTransferStats{SampledAt: now, Remaining: 900, ReadRate: 10, RateKnown: true}},
		{},
	}}
	if x := recoveryForJob(row, view, nil, now); x.Rate == nil || x.QueueBytes != nil {
		t.Fatal("partial measurement", x)
	}
	view.Status.Disks[1].Transfer = &replTransferStats{SampledAt: now, Remaining: 123}
	if x := recoveryForJob(row, view, nil, now); x.QueueBytes == nil || *x.QueueBytes != 1023 || x.Rate == nil || *x.Rate != 10 {
		t.Fatal("disk queue", x)
	}
}

// Rule 700: a files-only job changed so that Windows goes as a disk keeps
// the copies of its other drives, and what is left of the copy of Windows as
// files is no drive that waits.
func TestChangingHowWindowsGoesKeepsTheOtherDrivesCopies(t *testing.T) {
	now := time.Now().UTC()
	files := func() *vsPlan {
		p := &vsPlan{Agent: "source", Job: "job", Source: "server-one", SystemMethod: "files", Pairs: []vsPair{
			{Letter: "C", Dest: `C:\Staged`, System: true, State: "done", LastPass: now, LastOK: now, PassCount: 2},
			{Letter: "D", Dest: "E", State: "done", LastPass: now, LastOK: now, PassCount: 3},
			{Letter: "F", Dest: "G", State: "done", LastPass: now, LastOK: now, PassCount: 1}}}
		for i := range p.Pairs {
			p.Pairs[i].Receipt = vsNewPassReceipt(vsPassScope(p, p.Pairs[i]), p.Pairs[i], now.Add(-time.Minute), now, false, vsCursor{})
		}
		p.Pairs[2].Receipt.Scope = "of another plan"
		return p
	}
	asDisk := files()
	asDisk.SystemMethod, asDisk.SystemSet = "vhdx", true
	asDisk.Pairs[0].Dest, asDisk.Pairs[0].State = "", ""

	p := files()
	started := *p
	started.Pairs = append([]vsPair(nil), p.Pairs...)
	vsApplySystemChoiceToPlan(p, asDisk)
	if d := p.Pairs[1]; !d.Receipt.matches(p, d) {
		t.Fatal("the other drive lost its copy", d.Receipt)
	}
	if f := p.Pairs[2]; f.Receipt.matches(p, f) {
		t.Fatal("a receipt of another plan became good")
	}
	if vsPassScopeAfter(&started, p, p.Pairs[1]) != vsPassScope(p, p.Pairs[1]) {
		t.Fatal("a pass that ran during the change has no good receipt")
	}
	p.Pairs[0].State = "waiting"
	if d := p.Pairs[1]; !d.Receipt.matches(p, d) {
		t.Fatal("the state of Windows, which goes as a disk, ended the other drive's copy")
	}
	p.Pairs[0].State = ""
	moved := *p
	moved.Pairs = append([]vsPair(nil), p.Pairs...)
	moved.Pairs[1].Dest = "H"
	if vsPassScopeAfter(&started, &moved, moved.Pairs[1]) == vsPassScope(&moved, moved.Pairs[1]) {
		t.Fatal("a pass to the old drive counts for the new one")
	}

	// An older version left the receipt of Windows as files in the plan.
	p.Pairs = p.Pairs[:2]
	p.Pairs[1].Receipt = vsNewPassReceipt(vsPassScope(p, p.Pairs[1]), p.Pairs[1], now.Add(-time.Minute), now, false, vsCursor{})
	if p.Pairs[0].Receipt == nil {
		t.Fatal("the test needs the old receipt")
	}
	row := replAgentRow{ID: "source", Live: replAgentLive{Reachable: true, Checked: now}}
	v := replJobView{Spec: replJobSpec{ID: "job", RPOMinutes: 15, Disks: make([]replDiskMap, 1)}}
	v.Status.RecoveryPoint, v.Status.Rounds = now.Add(-2*time.Minute), 1
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != 120 {
		t.Fatal("age of a job with a disk and a drive", r.AgeSeconds, r.Hold)
	}
	v = replJobView{Spec: replJobSpec{ID: "job", RPOMinutes: 15, FilesOnly: true}}
	if r := recoveryForJob(row, v, p, now); r.AgeSeconds != -1 {
		t.Fatal("a job without a disk forgot Windows", r)
	}
}
