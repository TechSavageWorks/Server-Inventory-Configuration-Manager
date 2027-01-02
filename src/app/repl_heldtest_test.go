package main

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A cutover asked for while a test VM runs from the copies stops no service
// (rule 707); after the test the same request goes through.
func TestCutoverStopsNothingWhileATestRunsFromTheCopies(t *testing.T) {
	agent, platform, clock, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.StopServices = []string{"APPSVC"}
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	names := []string{"APP01-disk0.vhdx", "APP01-disk1.vhdx"}
	if err := receiver.Hold(names, "test failover APP01-TEST"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if len(platform.stopped) != 0 {
		t.Fatalf("services were stopped: %v", platform.stopped)
	}
	if view.Status.State == replStateCutDone || !strings.Contains(view.Status.Message, "no service was stopped") || !strings.Contains(view.Status.Message, "APP01-TEST") {
		t.Fatalf("held cutover: %+v", view.Status)
	}
	// The next round waits for the test like any other.
	clock.Add(2 * time.Minute)
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.State != replStateHeld {
		t.Fatalf("after the refused cutover: %+v", view.Status)
	}
	receiver.Release(names)
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.State != replStateCutDone {
		t.Fatalf("after the test: %+v", view.Status)
	}
}

func TestATestVMConcernsTheJobsOfItsCopies(t *testing.T) {
	job := func(id, state, target string) replJobView {
		return replJobView{Spec: replJobSpec{ID: id, Disks: []replDiskMap{{Source: "0", Target: target}}}, Status: replJobStatus{State: state}}
	}
	rows := []replAgentRow{{ID: "a1"}, {ID: "a2"}}
	rows[0].Live.Reachable = true
	rows[0].Live.Jobs = []replJobView{job("idle", replStateIdle, "APP01-disk0.vhdx"), job("paused", replStatePaused, "APP01-disk0.vhdx"), job("other", replStateIdle, "SQL01-disk0.vhdx"), job("held", replStateHeld, "WEB01-disk0.vhdx")}
	rows[1].Live.Jobs = []replJobView{job("away", replStateIdle, "APP01-disk0.vhdx")}
	if got := replJobsOnCopies(rows, []string{"app01-DISK0.vhdx"}); len(got) != 1 || strings.Join(got["a1"], ",") != "idle" {
		t.Fatalf("started: %v", got)
	}
	if got := replJobsOnCopies(rows, nil); len(got) != 1 || strings.Join(got["a1"], ",") != "held" {
		t.Fatalf("ended: %v", got)
	}
}

// A cutover pressed from an old view while a test VM runs names the test,
// not "1 disk reported an error" (fault 408, rule 711).
func TestARefusedCutoverNamesTheTestVM(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	held := func(reason string) rdyResult {
		in := rdyTestInput(now)
		in.View.Status.State, in.View.Status.LastError = replStateHeld, reason
		in.View.Status.Disks = []replDiskStatus{{Source: "0", Error: reason}}
		return rdyEvaluate(in)
	}
	r := held("APP01-disk0.vhdx is held: test failover APP01-TEST")
	if c := rdyFind(t, r, "latest-sync"); c.Status != rdyFail || !strings.Contains(c.Detail, "test failover") || !strings.HasPrefix(c.Fix, "End the test") {
		t.Fatalf("held by a test: %+v", c)
	}
	if err := rdyGate(r, ""); err == nil || !strings.Contains(err.Error(), "a test VM runs from the copies. End the test") || strings.Contains(err.Error(), "reported an error") {
		t.Fatalf("refusal: %v", err)
	}
	if err := rdyGate(held("APP01-disk0.vhdx is held: "+bhHoldReason), ""); err == nil || strings.Contains(err.Error(), "test VM") || !strings.Contains(err.Error(), "prepared to start") {
		t.Fatalf("refusal of a prepared target: %v", err)
	}
}

// A first copy stopped by an almost full target drive is in the history with
// what it sent, and its row says what it waits for (rule 711).
func TestAStoppedFirstCopyIsInTheHistory(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	var asked atomic.Int64
	var room atomic.Bool
	receiver.space = func() (uint64, uint64, bool) {
		receiver.spaceAt = time.Time{} // asked again for the next block, not after 5 s
		if room.Load() || asked.Add(1) < 6 {
			return 90 << 30, 100 << 30, true
		}
		return 1 << 20, 100 << 30, true
	}
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	rounds := view.Status.RecentRounds
	if len(rounds) != 1 || rounds[0].Status != "stopped" || rounds[0].Kind != "initial" || rounds[0].Sent == 0 {
		t.Fatalf("after the stop: %+v %+v", view.Status.LastError, rounds)
	}
	if run := mhReplRoundToSyncRun("a1", id, rounds[0], false); run.Status != "stopped" || run.Drives[0].Status != "stopped" || run.BytesTransferred != rounds[0].Sent {
		t.Fatalf("history: %+v", run)
	}
	in := asTestInput(clock.Now())
	row := asJobRow(replAgentRow{ID: "a1", Live: replAgentLive{Reachable: true}}, view, in)
	if row.State != asSeeding || !strings.Contains(row.Reason, "almost full") {
		t.Fatalf("row: %s %q", row.State, row.Reason)
	}
	room.Store(true)
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if rounds = view.Status.RecentRounds; len(rounds) != 2 || rounds[1].Status != "ok" || rounds[1].Kind != "initial" {
		t.Fatalf("after room was made: %+v", rounds)
	}
}

func TestAStoppedFirstCopyCountsTowardItsTime(t *testing.T) {
	at := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	run := func(kind, status string, seconds float64) mhSyncRun {
		at = at.Add(time.Hour)
		return mhSyncRun{Kind: kind, Status: status, StartedAt: at, FinishedAt: at.Add(time.Minute), Drives: []mhDriveSync{{Key: "0", Status: status, DurationSeconds: seconds}}}
	}
	m := mhMigration{Syncs: []mhSyncRun{run("initial", "stopped", 600), run("initial", "ok", 51), run("sync", "ok", 5), run("initial", "ok", 400)}}
	for i := 0; i < 2; i++ {
		mhRecomputeMigration(&m)
		if len(m.Drives) != 1 || m.Drives[0].InitialSeconds != 651 {
			t.Fatalf("first copy: %+v", m.Drives)
		}
	}
}

// A job changed from files to disks doesn't keep saying that this server has
// nothing to send until its next round.
func TestAChangedChoiceReplacesTheOldRoundsWords(t *testing.T) {
	_, _, _, receiver, _ := replTestSetup(t)
	disks := replTestSpec(receiver)
	files := disks
	files.Disks, files.FilesOnly = nil, true
	old := &replJob{spec: files, status: replJobStatus{State: replStateIdle, Rounds: 1, Message: "this server has nothing to send"}}
	if m := replStagedJob(old, disks).status.Message; !strings.Contains(m, "copies what is missing") {
		t.Fatalf("to disks: %q", m)
	}
	same := files
	same.IntervalMinutes = 15
	if m := replStagedJob(old, same).status.Message; m != old.status.Message {
		t.Fatalf("another interval: %q", m)
	}
}
