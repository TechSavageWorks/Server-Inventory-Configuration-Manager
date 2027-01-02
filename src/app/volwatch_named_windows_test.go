//go:build windows

package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A quick check's old server whose short list of changes gives up, as after
// a restart of Windows, and whose complete list may not.
type watchNamedSource struct {
	asFakeAgent
	replSnapReader
	full  vsJournalReply
	err   error
	asked []int64
}

var _ interface {
	vsJournalReader
	vsFinalJournalReader
} = (*watchNamedSource)(nil)

func (s *watchNamedSource) Jobs(context.Context) (replAgentJobs, error) {
	return replAgentJobs{Jobs: []replJobView{{Spec: replJobSpec{ID: "j"}, Status: replJobStatus{State: replStateIdle}}}}, nil
}
func (s *watchNamedSource) fileJournal(_ context.Context, req vsJournalRequest) (vsJournalReply, error) {
	return vsJournalReply{Cursor: vsCursor{ID: req.Since.ID, Next: req.Since.Next + 100}}, nil
}
func (s *watchNamedSource) fileJournalFinal(_ context.Context, req vsJournalRequest) (vsJournalReply, error) {
	s.asked = append(s.asked, req.Since.Next)
	return s.full, s.err
}

// Rule 756 (lab, 2027-01-02): one change without a name stopped the quick
// copies of a drive until its next regular copy, up to 15 minutes.
func TestQuickCopiesGoOnPastAChangeWithoutAName(t *testing.T) {
	now := time.Now().UTC()
	p := vsTestWatchPlan(now).Pairs[0]
	id := p.Journal.ID
	full := vsJournalReply{Final: true, Incremental: true, Cursor: vsCursor{ID: id, Next: 210}, Changes: []vsChange{
		{`Data\new.txt`, 1, false}, {`Gone\old.tmp`, 0x200, false}, {`Data\second name.txt`, 0x10000, false}}}
	short := vsJournalReply{Cursor: vsCursor{ID: id, Next: 200}}
	source := &watchNamedSource{full: full}
	status := vsWatchStatus{Pending: -1, CheckedAt: now}
	reply, named, wait := vsWatchNamed(context.Background(), source, p, short, &status)
	if !named || wait || len(source.asked) != 1 || source.asked[0] != 100 {
		t.Fatalf("the complete list was not read: %v %v %v", named, wait, source.asked)
	}
	s := vsWatchSelect(p, reply, &status)
	vsWatchHold(&status)
	if len(s.files) != 1 && len(s.files) != 2 || s.files[0].Path != `Data\new.txt` || status.Mode != "pending" {
		t.Fatalf("the new file is not taken: %+v %+v", s.files, status)
	}
	vsWatchRecord(&p, status, reply.Cursor.Next, vsDeltaCounts{files: int64(len(s.files))}, true, now)
	if p.Journal.Next != 100 || p.WatchStatus.Mode != "deferred" || p.WatchStatus.Observed != 210 {
		t.Fatalf("the confirmed position must stay and the checks go on: %+v %+v", p.Journal, p.WatchStatus)
	}
	if !vsWatchCandidate(vsTestWatchPlan(now), p, now) || vsWatchPosition(p).Next != 210 {
		t.Fatal("the next check must start after the complete list")
	}
	// At most one a minute.
	next := *p.WatchStatus
	next.CheckedAt = now.Add(30 * time.Second)
	if _, named, wait := vsWatchNamed(context.Background(), source, p, vsJournalReply{Cursor: vsCursor{ID: id, Next: 300}}, &next); named || !wait || len(source.asked) != 1 {
		t.Fatal("a second complete list came too soon")
	}
	next.CheckedAt = now.Add(time.Minute)
	if _, named, _ := vsWatchNamed(context.Background(), source, p, vsJournalReply{Cursor: vsCursor{ID: id, Next: 300}}, &next); !named || source.asked[1] != 210 {
		t.Fatal("the next complete list must start where the last one ended")
	}
	// Anything else stays with the next regular copy.
	for name, c := range map[string]struct {
		source *watchNamedSource
		short  vsJournalReply
	}{
		"the journal wrapped":   {&watchNamedSource{full: full}, vsJournalReply{Short: true, Cursor: short.Cursor}},
		"another journal":       {&watchNamedSource{full: full}, vsJournalReply{Cursor: vsCursor{ID: "x", Next: 200}}},
		"no answer":             {&watchNamedSource{err: errors.New("x")}, short},
		"an older agent":        {&watchNamedSource{full: vsJournalReply{Incremental: true}}, short},
		"nor the complete list": {&watchNamedSource{full: vsJournalReply{Final: true, Why: "read"}}, short},
	} {
		q := vsTestWatchPlan(now).Pairs[0]
		st := vsWatchStatus{Pending: -1, CheckedAt: now}
		reply, named, wait := vsWatchNamed(context.Background(), c.source, q, c.short, &st)
		if named || wait {
			t.Fatalf("%s: taken", name)
		}
		if vsWatchSelect(q, reply, &st); st.Mode != "deferred" || st.Observed != 0 {
			t.Fatalf("%s: %+v", name, st)
		}
	}
}

// The whole check, with nothing to copy: the position it may go on from.
func TestAQuickCheckReadsTheCompleteListItself(t *testing.T) {
	a := &application{serviceMode: true}
	a.update.appDataRoot = t.TempDir()
	a.volsync.loaded = true
	a.volsync.plan = vsTestWatchPlan(time.Now().UTC())
	source := &watchNamedSource{full: vsJournalReply{Final: true, Incremental: true, Cursor: vsCursor{ID: a.volsync.plan.Pairs[0].Journal.ID, Next: 210}}}
	a.repl.console = &replConsole{agents: []*replAgentRecord{{ID: "a", key: "test"}}, newClient: func(*replAgentRecord) (replAgentAPI, error) { return source, nil }}
	for i := 0; i < 2; i++ {
		a.vsWatchSweep(context.Background())
		q := a.vsPlanCopy().Pairs[0]
		if q.WatchStatus == nil || q.WatchStatus.Mode != "deferred" || q.WatchStatus.Observed != 210 || q.Journal.Next != 100 || len(source.asked) != 1 {
			t.Fatalf("check %d: %+v, asked %v", i+1, q.WatchStatus, source.asked)
		}
	}
}

// Rule 754: the check before a cutover wrote the old drive's path without its
// last backslash, so every cutover compared every file first.
func TestTheSameDriveHasOneScopeHoweverItIsWritten(t *testing.T) {
	plan := vsTestWatchPlan(time.Now().UTC())
	p := plan.Pairs[0]
	with, without := vsJournalScope(plan, `\\OLDSRV\D$\`, p, "id", true), vsJournalScope(plan, `\\OLDSRV\D$`, p, "id", true)
	if with != without || with != `a|j|\\OLDSRV\D$\|D:\|id|false|true` {
		t.Fatalf("%q and %q", with, without)
	}
	p.FinalFrom = vsCursor{ID: p.Journal.ID, Next: 90, Scope: with}
	if vsCompareFirst(p, vsCursor{ID: p.Journal.ID, Next: 200, Scope: without}, true) {
		t.Fatal("a drive with a good position is compared whole before the cutover")
	}
}

// Rule 755.
func TestACopyOfWindowsWaitsForTheSwapCheck(t *testing.T) {
	set := func(on bool) {
		sfChecking.Lock()
		sfChecking.running = on
		sfChecking.Unlock()
	}
	set(true)
	defer set(false)
	done := make(chan struct{})
	go func() { sfWaitCheck(context.Background(), time.Minute); close(done) }()
	select {
	case <-done:
		t.Fatal("it did not wait")
	case <-time.After(200 * time.Millisecond):
	}
	set(false)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it waits on after the check")
	}
}
