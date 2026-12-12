package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func vsTestWatchPlan(now time.Time) *vsPlan {
	return &vsPlan{Source: "SOURCE", Agent: "a", Job: "j", Every: 15, Watch: true, Pairs: []vsPair{{
		Letter: "D", Dest: "D:\\", FileSystem: "NTFS", State: "done", LastPass: now, LastOK: now, Journal: vsCursor{ID: "abcdef01-0000000000000001", Next: 100, Checked: now, Scope: "job"},
	}}}
}

func TestVSWatchOptInAndPriority(t *testing.T) {
	now := time.Now().UTC()
	plan := vsTestWatchPlan(now)
	yes, no := true, false
	plan.Watch = false
	p := plan.Pairs[0]
	if vsWatchCandidate(plan, p, now) {
		t.Fatal("enabled without opt in")
	}
	if msg := vsSetWatch(plan, "bind", "a", "j", &yes); msg != "" || !vsWatchCandidate(plan, p, now) {
		t.Fatal(msg)
	}
	if vsWatchCandidate(plan, p, now.Add(15*time.Minute)) {
		t.Fatal("watch displaced the normal pass")
	}
	for _, change := range []func(*vsPair){
		func(p *vsPair) { p.FinalOK = true }, func(p *vsPair) { p.LastFinal = true }, func(p *vsPair) { p.SnapMissed = true }, func(p *vsPair) { p.Failed = 1 }, func(p *vsPair) { p.Resume = true }, func(p *vsPair) { p.FileSystem = "ReFS" }, func(p *vsPair) { p.Dest = "" }, func(p *vsPair) { p.State = "running" }, func(p *vsPair) { p.Full = true }, func(p *vsPair) { p.LastOK = time.Time{} },
	} {
		q := p
		change(&q)
		if vsWatchCandidate(plan, q, now) {
			t.Fatal("ineligible drive", q)
		}
	}
	if msg := vsSetWatch(plan, "watch", "a", "other", &no); msg == "" || !plan.Watch {
		t.Fatal("stale job changed the plan")
	}
	fresh := vsMergeReadPlan(plan, plan.Source, "", plan.Agent, plan.Job, []vsPair{p}, now)
	if !fresh.Watch || !vsFinalizeReadPlan(plan, fresh, nil).Watch {
		t.Fatal("lost option on refresh")
	}
	plan.Pairs[0].WatchStatus = &vsWatchStatus{Pending: 9}
	if msg := vsSetWatch(plan, "bind", "a", "k", nil); msg != "" || plan.Watch || plan.Pairs[0].WatchStatus != nil {
		t.Fatal("watch followed another job")
	}
	plan.Every = 0
	if msg := vsSetWatch(plan, "watch", "a", "k", &yes); msg == "" || plan.Watch {
		t.Fatal("watch without reconciliation")
	}
}

func TestVSWatchJobRunning(t *testing.T) {
	jobs := replAgentJobs{Jobs: []replJobView{{Spec: replJobSpec{ID: "j"}}}}
	for _, state := range []string{replStateIdle, replStateSyncing, replStatePaused, replStateHeld, replStateError, replStateCutover, replStateCutDone, replStateNeverRun, "unknown"} {
		jobs.Jobs[0].Status.State = state
		if vsWatchJobRunning(jobs, "j") != (state == replStateIdle || state == replStateSyncing) || vsWatchJobRunning(jobs, "other") {
			t.Fatal(state)
		}
	}
	jobs.Jobs[0].Status = replJobStatus{State: replStateSyncing, PauseAfterRound: true}
	if vsWatchJobRunning(jobs, "j") {
		t.Fatal("pause ignored")
	}
}

func TestVSWatchDurableConfirmation(t *testing.T) {
	now := time.Now().UTC()
	plan := vsTestWatchPlan(now)
	p := &plan.Pairs[0]
	st := vsWatchStatus{CheckedAt: now}
	reply := vsJournalReply{Cursor: p.Journal, Incremental: true, Changes: []vsChange{{"folder\\one.txt", 1, false}}}
	reply.Cursor.Next = 200
	s := vsWatchSelect(*p, reply, &st)
	if len(s.files) != 1 || st.Mode != "pending" || st.Pending != 1 || !s.quick || st.Since != now {
		t.Fatal(s, st)
	}
	st.Mode = "copying"
	p.WatchStatus = &st
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	var loaded vsPlan
	if err = json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	vsNormalizeLoadedPlan(&loaded)
	recovered := loaded.Pairs[0]
	if recovered.WatchStatus.Mode != "pending" || vsWatchPosition(recovered).Next != 100 {
		t.Fatal("lost pending work")
	}
	vsWatchRecord(&recovered, *recovered.WatchStatus, 200, vsDeltaCounts{files: 1, wire: 1000}, false, now)
	if recovered.Journal.Next != 100 || recovered.WatchStatus.Files != 0 || recovered.WatchStatus.Pending != 1 {
		t.Fatal("acknowledged failed batch")
	}
	vsWatchRecord(p, st, 200, vsDeltaCounts{files: 1, wire: 8}, true, now.Add(1*time.Minute))
	if p.WatchStatus.Mode != "idle" || p.WatchStatus.Pending != 0 || p.WatchStatus.SentBytes != 8 || p.Journal.Next != 200 || p.Journal.Checked != now || p.LastPass != now || p.LastOK != now {
		t.Fatal("bad confirmation", p)
	}
	if !vsDue(*p, plan.Every, now.Add(15*time.Minute)) {
		t.Fatal("quick copy changed reconciliation deadline")
	}
	vsResetPairProgress(p, "Y:\\")
	if p.WatchStatus != nil || p.Journal.ID != "" {
		t.Fatal("stale state survived remap")
	}
}

func TestVSWatchDeferredMixedWindow(t *testing.T) {
	now := time.Now().UTC()
	plan := vsTestWatchPlan(now)
	p := &plan.Pairs[0]
	st := vsWatchStatus{CheckedAt: now}
	reply := vsJournalReply{Cursor: p.Journal, Incremental: true, Changes: []vsChange{{"folder\\old", 512, false}, {"file", 1, false}, {"pagefile.sys", 1, false}}}
	reply.Cursor.Next = 200
	s := vsWatchSelect(*p, reply, &st)
	if len(s.files) != 1 || s.files[0].Path != "file" || st.Pending != 2 || len(s.folders) != 0 {
		t.Fatal(s, st)
	}
	vsWatchRecord(p, st, 200, vsDeltaCounts{files: 1, wire: 12}, true, now)
	if p.Journal.Next != 100 || vsWatchPosition(*p).Next != 200 || p.WatchStatus.Mode != "deferred" || p.WatchStatus.Pending != 1 || !vsWatchCandidate(plan, *p, now) {
		t.Fatal("deferred change lost or blocked newer work", p.WatchStatus)
	}
	st = *p.WatchStatus
	reply.Changes = []vsChange{{"two", 1, false}}
	reply.Cursor.Next = 300
	vsWatchSelect(*p, reply, &st)
	vsWatchRecord(p, st, 300, vsDeltaCounts{files: 1, wire: 99}, true, now)
	if p.Journal.Next != 100 || vsWatchPosition(*p).Next != 300 || p.WatchStatus.SentBytes != 99 || p.WatchStatus.Pending != -1 {
		t.Fatal("old pending files incorrectly cleared", p)
	}
	p.WatchStatus = vsWatchAfterPass(p.WatchStatus, now, false)
	if vsWatchPosition(*p).Next != 100 || p.WatchStatus.SentBytes != 99 || p.WatchStatus.Mode != "waiting" {
		t.Fatal("stale cursor after regular copy")
	}
	if vsWatchAfterPass(p.WatchStatus, now, true) != nil {
		t.Fatal("quick checks survived cutover")
	}
}

func TestVSWatchJournalGapAndExclusions(t *testing.T) {
	now := time.Now().UTC()
	plan := vsTestWatchPlan(now)
	p := plan.Pairs[0]
	st := vsWatchStatus{CheckedAt: now}
	for _, reply := range []vsJournalReply{
		{Cursor: p.Journal}, {Incremental: true, Cursor: vsCursor{ID: "new", Next: 1000}},
		{Incremental: true, Cursor: vsCursor{ID: p.Journal.ID, Next: 99}},
		{Incremental: true, Cursor: p.Journal, Changes: []vsChange{{"bad", 1, false}}},
	} {
		s := vsWatchSelect(p, reply, &st)
		if st.Mode != "deferred" || len(s.files) != 0 || st.Pending != -1 || p.Journal.Next != 100 {
			t.Fatal(st, s)
		}
	}
	reply := vsJournalReply{Cursor: p.Journal, Incremental: true, Changes: []vsChange{{"pagefile.sys", 1, false}}}
	reply.Cursor.Next = 201
	vsWatchSelect(p, reply, &st)
	vsWatchRecord(&p, st, reply.Cursor.Next, vsDeltaCounts{}, true, now)
	if vsWatchPosition(p).Next != 201 || p.WatchStatus.Pending != 0 {
		t.Fatal("watch spins on excluded changes")
	}
}

func TestVSWatchQuickCopyBounds(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write := func(name string, size int64) {
		file, err := os.Create(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err = file.Truncate(size); err != nil {
			t.Fatal(err)
		}
		file.Close()
	}
	write("busy.txt", 50)
	write("small.txt", 11)
	write("large.dat", 64<<20)
	p := vsPair{Dest: dst, SnapFiles: []string{"busy.txt"}}
	s := vsSelection{quick: true, files: []vsChange{{"large.dat", 1, false}, {"small.txt", 1, false}, {"busy.txt", 1, false}}}
	calls := 0
	run := func(ctx context.Context, args []string) (vsRobocopySummary, error) {
		calls++
		if args[2] != "small.txt" || containsFold(args, "busy.txt") || containsFold(args, "large.dat") || containsFold(args, "/MIR") {
			t.Fatal(args)
		}
		var reply vsRobocopySummary
		reply.Files[1], reply.Bytes[1] = 1, 11
		return reply, nil
	}
	counts, err := vsApplySelection(context.Background(), nil, src, p, s, false, run)
	if err != nil || counts.wire != 11 || counts.files != 1 || counts.deferred != 2 || calls != 1 {
		t.Fatal(counts, err)
	}
	s.folders = map[string]bool{"dept": true}
	if _, err = vsApplySelection(context.Background(), nil, src, p, s, false, run); err == nil || calls != 1 {
		t.Fatal("unbounded mirror")
	}
}
