package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// replTrackingPlatform tells the engine that only the given ranges changed,
// as change tracking does.
type replTrackingPlatform struct {
	*replFakePlatform
	ranges  []vmCopyRange
	results map[string]*vmCopyResult
	rescan  bool
}

func (p *replTrackingPlatform) OpenDisks(ctx context.Context, job string, sources []string, allowLive bool, log func(string)) (*replOpenedDisks, error) {
	opened, err := p.replFakePlatform.OpenDisks(ctx, job, sources, allowLive, log)
	if err != nil {
		return nil, err
	}
	opened.Ranges = map[string][]vmCopyRange{}
	for _, id := range sources {
		opened.Ranges[id] = p.ranges
	}
	opened.Commit = func(results map[string]*vmCopyResult) error {
		p.results, p.rescan = results, opened.Rescanned
		return nil
	}
	return opened, nil
}

func replTrackingSetup(t *testing.T) (*replAgent, *replTrackingPlatform, string, string, func(string) replJobView) {
	t.Helper()
	agent, base, _, receiver, folder := replTestSetup(t)
	// Rounds are named by the second, so each gets its own.
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	base.snapshot = func() time.Time { at = at.Add(time.Minute); return at }
	platform := &replTrackingPlatform{replFakePlatform: base}
	agent.platform = platform
	spec := replTestSpec(receiver)
	spec.Disks = spec.Disks[:1]
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	run := func(action string) replJobView {
		t.Helper()
		if action != "" {
			if err := agent.Action(id, action); err != nil {
				t.Fatal(action, err)
			}
		}
		agent.Tick()
		return replWaitIdle(t, agent, id)
	}
	if v := run(""); v.Status.Rounds != 1 || len(v.Status.KnownRounds) != 1 {
		t.Fatalf("first round: %+v", v.Status)
	}
	platform.ranges = []vmCopyRange{{Start: 0, Length: 4 << 20}}
	return agent, platform, id, filepath.Join(folder, "APP01-disk0.vhdx"), run
}

// Lab, 2026-12-23: a server restored from a Hyper-V checkpoint has changes its
// own journal knows nothing about. They must reach the target in the next
// round, not at the next tracking check (rule 412).
func TestAServerRestoredFromACheckpointIsComparedWhole(t *testing.T) {
	agent, platform, id, target, run := replTrackingSetup(t)
	old := append([]byte{}, platform.disks["0"]...)
	agent.mu.Lock()
	oldKnown := append([]string{}, agent.jobs[id].status.KnownRounds...)
	agent.mu.Unlock()

	platform.disks["0"][30<<20] ^= 1
	platform.ranges = []vmCopyRange{{Start: 28 << 20, Length: 4 << 20}}
	run("sync")
	if r := platform.results["0"]; r == nil || r.Unfamiliar || r.Progress.BytesRead != 4<<20 {
		t.Fatalf("an ordinary round: %+v", r)
	}

	// The checkpoint brings back the disk and the job file, not the target.
	platform.disks["0"] = old
	agent.mu.Lock()
	agent.jobs[id].status.KnownRounds = oldKnown
	agent.mu.Unlock()
	platform.ranges = []vmCopyRange{{Start: 0, Length: 4 << 20}}
	run("sync")
	if r := platform.results["0"]; r == nil || !r.Unfamiliar || r.Progress.BytesRead != int64(len(old)) {
		t.Fatalf("the round after the checkpoint: %+v", r)
	}
	if !bytes.Equal(vmReadVHDX(t, target), old) {
		t.Fatal("the copy misses what the checkpoint brought back")
	}
	if log := replJobLog(agent, id); !strings.Contains(log, "restored from a checkpoint or a backup") {
		t.Fatal(log)
	}
	run("sync")
	if r := platform.results["0"]; r.Unfamiliar || r.Progress.BytesRead != 4<<20 {
		t.Fatalf("the round after that: %+v", r)
	}
}

// A round that ended after the target took it, before this server recorded it,
// is one of its own.
func TestARoundThatWasTriedIsKnown(t *testing.T) {
	known := replAddKnownRound([]string{"base"}, "a")
	if !vmCopyKnowsRound("a", known) || !vmCopyKnowsRound("base", known) || vmCopyKnowsRound("later", known) {
		t.Fatal(known)
	}
	if !vmCopyKnowsRound("x", nil) || !vmCopyKnowsRound("", known) {
		t.Fatal("a job or copy from an older version must go on as before")
	}
	for i := 0; i < 50; i++ {
		known = replAddKnownRound(known, "r"+string(rune('A'+i%26)))
	}
	if len(known) != replKnownRoundsMax || known[0] != "base" {
		t.Fatal(len(known), known[0])
	}
}

// What the moved server wrote to the target is no miss of the source's change
// tracking. Before, a check in that round turned tracking off (rule 411).
func TestAComparisonAfterARollbackDoesNotJudgeTracking(t *testing.T) {
	agent, platform, id, target, run := replTrackingSetup(t)
	disk, err := openVHDX(target, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disk.WriteAt([]byte{99}, 5<<20); err != nil {
		t.Fatal(err)
	}
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}
	// The receiver trusts its record only while the file looks untouched.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	job := agent.jobs[id]
	job.status.RescanNext = true
	agent.mu.Unlock()
	run("sync")
	r := platform.results["0"]
	if r == nil || len(replMissedChunks([]vmCopyRange{{Start: 0, Length: 4 << 20}}, r.ChangedChunks, r.State.ChunkSize)) == 0 {
		t.Fatalf("this does not reproduce the false miss: %+v", r)
	}
	if !platform.rescan {
		t.Fatal("the round after a rollback is not marked")
	}
	run("sync")
	if platform.rescan {
		t.Fatal("an ordinary round is marked")
	}
}

func TestTrackingComesBackOnlyWhenWholeComparisonsProveIt(t *testing.T) {
	now := time.Date(2026, 12, 22, 7, 48, 0, 0, time.UTC)
	var retry replTrackRetry
	log := []string{}
	judge := func(disabled string, changed int, missed ...int) (string, time.Time) {
		now = now.Add(10 * time.Minute)
		return replJudgeTracking("C:", disabled, &retry, changed, missed, 4<<20, now, func(s string) { log = append(log, s) })
	}
	off, _ := judge("", 20, 7, 9)
	if off == "" || retry.Strikes != 1 {
		t.Fatal(off, retry)
	}
	if off, _ = judge(off, 0); off == "" || retry.Clean != 0 {
		t.Fatal("a round without changes proves nothing", retry)
	}
	if off, _ = judge(off, 5); off == "" {
		t.Fatal("one comparison is not enough")
	}
	if off, _ = judge(off, 5, 3); off == "" || retry.Clean != 0 || retry.Strikes != 1 {
		t.Fatal("a miss starts over", retry)
	}
	judge(off, 5)
	off, check := judge(off, 5)
	if off != "" || !strings.Contains(strings.Join(log, "\n"), "is on again") {
		t.Fatal(off, log)
	}
	if due := check.Add(replTrackCheckEvery).Sub(now); due != time.Hour {
		t.Fatal("the next check is due in", due)
	}
	// A second time it stays off for a day.
	off, _ = judge("", 5, 1)
	for i := 0; i < 100; i++ {
		if off, _ = judge(off, 5); off == "" {
			t.Fatal("back after", i, "rounds")
		}
	}
	now = now.Add(24 * time.Hour)
	if off, _ = judge(off, 5); off != "" || retry.Strikes != 2 {
		t.Fatal(off, retry)
	}
}

// A new field in the saved base must not void the resume proofs of an agent
// that is updated in the middle of a round.
func TestTheTrackingRecordKeepsItsForm(t *testing.T) {
	raw, _ := json.Marshal(replVolumeTrack{JournalID: 1, Mark: 2, ClusterSize: 3, Clusters: 4})
	if want := `{"journalId":1,"mark":2,"clusterSize":3,"clusters":4,"lastCheck":"0001-01-01T00:00:00Z"}`; string(raw) != want {
		t.Fatal(string(raw))
	}
}

func TestAStoppedRoundSaysWhetherItResumes(t *testing.T) {
	o := &replOpenedDisks{Sources: map[string]vmCopySource{"0": nil}, Ranges: map[string][]vmCopyRange{"0": nil}, Passes: map[string]*replPassWriter{}}
	if !o.startsOver() || !strings.Contains(replStoppedText(true), "from the start") {
		t.Fatal("tracking off")
	}
	o.Passes["0"] = &replPassWriter{}
	if o.startsOver() || !strings.Contains(replStoppedText(false), "resumes where it stopped") {
		t.Fatal("tracking on")
	}
}
