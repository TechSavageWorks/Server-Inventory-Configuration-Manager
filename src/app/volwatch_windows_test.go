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
	if !vsWatchCandidate(plan, p, now) {
		t.Fatal("not automatic for a bound job with a schedule")
	}
	if msg := vsSetWatch(plan, "watch", "a", "j", &no); msg != "" || vsWatchCandidate(plan, p, now) || !plan.WatchOff {
		t.Fatal("explicit off ignored", msg)
	}
	if fresh := vsMergeReadPlan(plan, plan.Source, "", plan.Agent, plan.Job, []vsPair{p}, now); vsWatchOn(fresh) || vsWatchOn(vsFinalizeReadPlan(plan, fresh, nil)) {
		t.Fatal("explicit off lost on refresh")
	}
	if msg := vsSetWatch(plan, "bind", "a", "j", &yes); msg != "" || !vsWatchCandidate(plan, p, now) || plan.WatchOff {
		t.Fatal(msg)
	}
	for _, off := range []*vsPlan{{Every: 15, Agent: "a"}, {Every: 15, Job: "j"}, nil} {
		if vsWatchOn(off) {
			t.Fatal("automatic without a bound job and schedule", off)
		}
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
	plan.WatchOff = true
	if msg := vsSetWatch(plan, "bind", "a", "k", nil); msg != "" || plan.Watch || plan.WatchOff || plan.Pairs[0].WatchStatus != nil {
		t.Fatal("watch followed another job")
	}
	plan.Every = 0
	if msg := vsSetWatch(plan, "watch", "a", "k", &yes); msg != "" || !vsWatchOn(plan) {
		t.Fatal("quick copies need no full-check schedule (rule 272)", msg)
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
	reply := vsJournalReply{Cursor: p.Journal, Incremental: true, Changes: []vsChange{{"folder\\old", 512, true}, {"file", 1, false}, {"pagefile.sys", 1, false}}} // a folder delete waits; a file delete is quick (rule 273)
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

func TestVSWatchApplyAndReplay(t *testing.T) {
	for _, kind := range []string{"success", "pause", "cutover", "cancel", "remap", "stale", "regular", "write-error", "missing-account", "schedule-due"} {
		t.Run(kind, func(t *testing.T) {
			now := time.Now().UTC()
			a := &application{}
			a.update.appDataRoot = t.TempDir()
			a.volsync.plan, a.volsync.loaded = vsTestWatchPlan(now), true
			plan := a.vsPlanCopy()
			p := plan.Pairs[0]
			status := vsWatchStatus{Mode: "pending", Pending: 1, CheckedAt: now, Since: now}
			s := vsSelection{quick: true, files: []vsChange{{"test", 1, false}}}
			live := &a.volsync.plan.Pairs[0]
			called := false
			switch kind {
			case "remap":
				live.Dest = "X:\\"
			case "stale":
				live.Journal.Next = 150
			case "regular":
				a.volsync.active = map[string]context.CancelFunc{"D": func() {}}
			case "missing-account":
				a.serviceMode = true
			}
			transfer := func(ctx context.Context, plan *vsPlan, p vsPair, selection vsSelection, user, password string) (vsDeltaCounts, error) {
				called = true
				if !a.volsync.running || !a.vsActiveLocked(p.Letter) {
					t.Fatal("missing exclusive drive claim")
				}
				// Reload the actual stored marker, as a second process would on restart.
				restarted := &application{}
				restarted.update.appDataRoot = a.update.appDataRoot
				recovered := restarted.vsPlanCopy()
				if recovered == nil || recovered.Pairs[0].WatchStatus.Mode != "pending" || recovered.Pairs[0].Journal.Next != 100 {
					t.Fatal("sent before persisting old cursor")
				}
				switch kind {
				case "pause":
					return vsDeltaCounts{}, context.Canceled
				case "cancel":
					a.volsync.active["D"]()
				case "cutover":
					if err := a.livecut.Begin(plan.Agent, plan.Job, plan, now); err != nil {
						t.Fatal(err)
					}
				case "schedule-due":
					live.LastPass = now.Add(-time.Hour)
					live.LastOK = live.LastPass
				case "write-error":
					if err := os.Mkdir(a.vsPlanPath()+".tmp", 0700); err != nil {
						t.Fatal(err)
					}
				}
				return vsDeltaCounts{files: 1, wire: 1234}, nil
			}
			a.vsWatchApply(context.Background(), plan, p, s, 200, status, transfer)
			if a.volsync.running || kind != "regular" && a.vsActiveLocked(p.Letter) {
				t.Fatal("drive still active")
			}
			if called != (kind != "remap" && kind != "stale" && kind != "regular" && kind != "missing-account") {
				t.Fatal("incorrect transfer admission")
			}
			if kind == "success" {
				restarted := &application{}
				restarted.update.appDataRoot = a.update.appDataRoot
				q := restarted.vsPlanCopy().Pairs[0]
				if q.Journal.Next != 200 || q.WatchStatus.SentBytes != 1234 || q.WatchStatus.Mode != "idle" {
					t.Fatal(q)
				}
			} else if live.Journal.Next == 200 || live.WatchStatus != nil && live.WatchStatus.Mode == "copying" {
				t.Fatal("lost a pending change or held stale lock", live)
			}
		})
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
	// Rule 751: a folder under a file's name keeps only itself back.
	if err := os.Mkdir(filepath.Join(src, "odd"), 0o755); err != nil {
		t.Fatal(err)
	}
	odd := vsSelection{quick: true, undone: map[string]bool{}, files: []vsChange{{"odd", 1, false}, {"small.txt", 1, false}}}
	if counts, err := vsApplySelection(context.Background(), nil, src, p, odd, false, run); err != nil || counts.files != 1 || len(odd.undone) != 1 {
		t.Fatal(counts, err, odd.undone)
	}
	calls = 1
	s.folders = map[string]bool{"dept": true}
	if _, err = vsApplySelection(context.Background(), nil, src, p, s, false, run); err == nil || calls != 1 {
		t.Fatal("unbounded mirror")
	}
}

// Rule 278: the pending bytes add up the changed files' sizes when the agent
// read them all, go down with a confirmed quick copy, and stay unknown when
// an older agent or a slow volume gives no sizes.
func TestVSWatchPendingBytes(t *testing.T) {
	now := time.Now().UTC()
	p := vsTestWatchPlan(now).Pairs[0]
	reply := vsJournalReply{Cursor: p.Journal, Incremental: true, Sized: true,
		Changes: []vsChange{{"Data\\a.mdb", 2, false}, {"Data\\b.txt", 2, false}, {"Data\\gone.tmp", 0x200, false}},
		Sizes:   map[string]int64{"Data\\a.mdb": 3 << 20, "Data\\b.txt": 1 << 20}}
	reply.Cursor.Next = 150
	st := vsWatchStatus{CheckedAt: now}
	vsWatchSelect(p, reply, &st)
	if !st.BytesKnown || st.PendingBytes != 4<<20 || st.Pending != 3 {
		t.Fatalf("sized: %+v", st)
	}
	vsWatchRecord(&p, st, 150, vsDeltaCounts{files: 2, bytes: 4 << 20, wire: 1 << 20}, true, now)
	if w := p.WatchStatus; !w.BytesKnown || w.PendingBytes != 0 || w.Pending != 1 {
		t.Fatalf("after a partial copy: %+v", w)
	}
	old := reply
	old.Sized, old.Sizes = false, nil
	st = vsWatchStatus{CheckedAt: now}
	vsWatchSelect(vsTestWatchPlan(now).Pairs[0], old, &st)
	if st.BytesKnown || st.PendingBytes != 0 || st.Pending != 3 {
		t.Fatalf("an older agent leaves the bytes unknown: %+v", st)
	}
	if after := vsWatchAfterPass(&vsWatchStatus{PendingBytes: 9, BytesKnown: true}, now, false); after.BytesKnown || after.PendingBytes != 0 {
		t.Fatalf("a scheduled copy clears the estimate: %+v", after)
	}
}

func TestVSSizeChangesReadsTheLiveVolume(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.bin"), make([]byte, 5000), 0o600); err != nil {
		t.Fatal(err)
	}
	sizes, ok := vsSizeChanges(root, []vsChange{{"a.bin", 2, false}, {"missing.bin", 2, false}, {"dir", 2, true}}, time.Now().Add(time.Minute))
	if !ok || sizes["a.bin"] != 5000 || len(sizes) != 1 {
		t.Fatalf("%v %v", ok, sizes)
	}
	if sizes, ok := vsSizeChanges(root, []vsChange{{"a.bin", 2, false}}, time.Now().Add(-time.Second)); ok || sizes != nil {
		t.Fatal("past the budget the sizes stay unknown")
	}
}

// Rule 273: a deleted or renamed-away file is removed on the target by
// name; a folder of that name, or a quick copy without remove, waits.
func TestVSWatchQuickDeletesAndRenames(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, name := range []string{"gone.txt", "old.txt", "new.txt"} {
		if err := os.WriteFile(filepath.Join(dst, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "new.txt"), []byte("renamed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dst, "folder.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	var removed []string
	s := vsSelection{quick: true, files: []vsChange{{"gone.txt", 0x80000200, false}, {"old.txt", 0x1000, false}, {"new.txt", 0x80002000, false}, {"never.txt", 0x80000200, false}},
		remove: func(ctx context.Context, dst string) error {
			removed = append(removed, filepath.Base(dst))
			return os.Remove(dst)
		}}
	run := func(ctx context.Context, args []string) (vsRobocopySummary, error) {
		if args[2] != "new.txt" {
			t.Fatal(args)
		}
		var reply vsRobocopySummary
		reply.Files[1], reply.Bytes[1] = 1, 7
		return reply, nil
	}
	counts, err := vsApplySelection(context.Background(), nil, src, vsPair{Dest: dst}, s, false, run)
	if err != nil || counts.files != 4 || len(removed) != 2 {
		t.Fatal(counts, err, removed)
	}
	for _, name := range []string{"gone.txt", "old.txt"} {
		if _, err := os.Stat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			t.Fatal(name, "still on the target")
		}
	}
	s.files = []vsChange{{"folder.txt", 0x80000200, false}}
	if _, err := vsApplySelection(context.Background(), nil, src, vsPair{Dest: dst}, s, false, run); err == nil {
		t.Fatal("a folder removed by a file's name")
	}
	// Rule 714: a server that is gone reads like a deleted file to Go.
	lost, before := `\\no-such-server.invalid\share`, len(removed)
	s.files = []vsChange{{"new.txt", 0x80002000, false}}
	if _, err := vsApplySelection(context.Background(), nil, lost, vsPair{Dest: dst}, s, false, run); err == nil || len(removed) != before {
		t.Fatal("removed a file because the old server was gone", err, removed)
	}
	if _, err := os.Stat(filepath.Join(dst, "new.txt")); err != nil {
		t.Fatal(err)
	}
	s.files, s.remove = []vsChange{{"gone.txt", 0x80000200, false}}, nil
	if _, err := vsApplySelection(context.Background(), nil, src, vsPair{Dest: dst}, s, false, run); err == nil {
		t.Fatal("removed without the quick remover")
	}
	if !vsQuickNameChange(vsChange{"a", 0x200, false}) || vsQuickNameChange(vsChange{"a", 0x200, true}) || vsQuickNameChange(vsChange{"a", 0x10200, false}) || vsQuickNameChange(vsChange{"a", 0x2, false}) {
		t.Fatal("name change rules")
	}
}
