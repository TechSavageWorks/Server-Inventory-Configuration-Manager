package screens

import (
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
)

const drGB = int64(1) << 30

// A job that copies drives as files shows its drives' state, progress and
// advice, not the agent's disk rounds.
func TestFilesJobShowsItsDrives(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	ok, old := now.Add(-5*time.Minute).Format(time.RFC3339), now.Add(-2*time.Hour).Format(time.RFC3339)
	pair := func(letter, state string) VSPair {
		return VSPair{Letter: letter, Dest: letter + `:\`, FileSystem: "NTFS", State: state, UsedBytes: 100 * drGB, SourceBytes: 100 * drGB}
	}
	done := pair("D", "done")
	done.LastOK, done.SyncedBytes = ok, 100*drGB
	stale := done
	stale.LastOK = old
	copying := pair("E", "running")
	copying.DestUsed, copying.Rate = 25*drGB, 100<<20
	again := done
	again.State = "running"
	failed := pair("E", "failed")
	failed.Error = "The network path was not found"
	full := failed
	full.State, full.Full, full.Error, full.Note = "waiting", true, "", "D: of TGT01 needs 12 GB more."
	inUse := done
	inUse.Letter, inUse.LastOK, inUse.Failed = "E", "", 1
	inUse.FailedDetails = []VSFailedFile{{Path: `E:\app\data.db`, Reason: "in use by a program on the old server", Code: "32"}}
	a := RpAgentRow{ID: "a1", Name: "FS01"}
	a.Live.Reachable = true
	for _, c := range []struct {
		name, state    string
		pl             VSPlan
		bucket, word   string
		progress, tone string
		advice         string
		seeded         bool
	}{
		{"first copy", "idle", VSPlan{Pairs: []VSPair{done, copying}}, "seeding", "Copying", "Initial copy", "active", "The drives are still copying as files.", false},
		{"changes", "idle", VSPlan{Pairs: []VSPair{again}}, "syncing", "Copying", "Checking changes", "active", "Drives are copying changes as files to TGT01.", true},
		{"copied", "idle", VSPlan{Pairs: []VSPair{done}}, "healthy", "In sync", "Ready to cut over", "good", "", true},
		{"late", "idle", VSPlan{Pairs: []VSPair{stale}}, "behind", "Behind", "Ready to cut over", "warning", "The oldest copied drive is ", true},
		{"failed", "idle", VSPlan{Pairs: []VSPair{failed, copying}}, "failing", "Failed · copying", "Drive copy failed · copying", "danger", "Error: The network path was not found. One or more drives did not finish copying. Another drive is still copying.", false},
		{"no room", "idle", VSPlan{Pairs: []VSPair{full, copying}}, "failing", "Waiting for room", "Waiting for room", "warning", "D: of TGT01 needs 12 GB more.", false},
		{"in use", "idle", VSPlan{Pairs: []VSPair{inUse}}, "failing", "Files in use", "1 file in use", "warning", "1 file held open on the old server", false},
		{"no plan", "idle", VSPlan{}, "behind", "Waiting", "Waiting for the first copy", "warning", "Waiting for the first file copy", false},
		{"pausing", "paused", VSPlan{Paused: true, Pairs: []VSPair{copying}}, "paused", "Pausing", "Pausing", "", "Paused. Open the job", false},
		{"unconfirmed", "paused", VSPlan{Pairs: []VSPair{done}}, "paused", "Source paused", "Source paused", "", "Paused. Open the job", true},
		{"held back", "idle", VSPlan{JobUnavailable: true, Pairs: []VSPair{done}}, "healthy", "Waiting for source", "Waiting for source", "good", "", true},
	} {
		j := RpJob{Spec: RpSpec{ID: "j1", FilesOnly: true, RPOMinutes: 15}}
		j.Status.State = c.state
		pl := c.pl
		j.files = rpPlanDrives(&pl, c.state, now)
		j.files.dest = "TGT01"
		p := rpProgressOf(j, nil, now)
		if b, w := rpJobBucket(j), rpStateText(j); b != c.bucket || w != c.word || p.Word != c.progress || rpTone(j) != c.tone || rpSeeded(j) != c.seeded {
			t.Errorf("%s: bucket %q, state %q, progress %q, tone %q, seeded %v", c.name, b, w, p.Word, rpTone(j), rpSeeded(j))
		}
		if got := rpJobAdvice(a, j, "", false, now); !strings.HasPrefix(got, c.advice) || c.advice == "" && got != "" {
			t.Errorf("%s: advice %q", c.name, got)
		}
	}
	// The bar, speed and time left follow the drives.
	pl := VSPlan{Pairs: []VSPair{done, copying}}
	pl.Pairs[1].SampledAt = now.Format(time.RFC3339)
	j := RpJob{Spec: RpSpec{ID: "j1", FilesOnly: true}}
	j.files = rpPlanDrives(&pl, "idle", now)
	if p := rpProgressOf(j, nil, now); p.Pct != 62 || strings.Join(p.Keep, " | ") != "62% | 125 GB of 200 GB | 100 MB/s | "+XferDuration(768)+" left" {
		t.Errorf("progress %d %v", p.Pct, p.Keep)
	}
}

// A job with disks and drives is ready only when both are.
func TestMixedJobWaitsForItsDrives(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	at := now.Add(-time.Minute).Format(time.RFC3339)
	j := RpJob{Spec: RpSpec{ID: "j1", Disks: []RpDiskMap{{Source: "0"}}}}
	j.Status.State, j.Status.Rounds, j.Status.RecoveryPoint = "idle", 3, at
	if !rpSeeded(j) || rpJobBucket(j) != "healthy" {
		t.Fatal("the disks alone")
	}
	j.mixed = rpPlanDrives(&VSPlan{Pairs: []VSPair{{Letter: "D", Dest: `D:\`, State: "running", UsedBytes: drGB}}}, "idle", now)
	if rpSeeded(j) || rpJobBucket(j) != "seeding" || rpStateText(j) != "Copying" || rpTone(j) != "active" {
		t.Fatalf("copying: %q %q", rpJobBucket(j), rpStateText(j))
	}
	j.mixed = rpPlanDrives(&VSPlan{Pairs: []VSPair{{Letter: "D", Dest: `D:\`, State: "failed", Error: "Access is denied."}}}, "idle", now)
	if got := rpJobAdvice(RpAgentRow{}, j, "", false, now); got != "Error: Access is denied. One or more drives copied as files did not finish cleanly. Open the job to inspect the drives." {
		t.Fatal(got)
	}
	if s, next := rpJobTrack(j, false); s[0] != trkFailed || next != "Drive copy failed" {
		t.Fatalf("%v %q", s, next)
	}
}

// The job list, the details and the one-time notice use the plan the
// target service reports.
func TestListTakesTheTargetsPlan(t *testing.T) {
	r, _, u, _, j := newCpTest(t, true)
	j.Spec.FilesOnly, j.Spec.Disks = true, nil
	j.Status.State, j.Recovery = "idle", nil
	said := ""
	u.Notice = func(s string, _ bool) { said = s }
	r.seenSeeded = nil
	r.vs.Plan.Pairs[0] = VSPair{Letter: "D", Dest: `X:\`, State: "running", UsedBytes: drGB}
	r.refresh()
	r.noticeSeeded()
	if _, jj, _ := r.job("a1", "j1"); rpStateText(jj) != "Copying" || said != "" {
		t.Fatalf("%q %q", rpStateText(jj), said)
	}
	r.vs.Plan.Pairs[0].State, r.vs.Plan.Pairs[0].LastOK = "done", r.Now().Format(time.RFC3339)
	r.refresh()
	r.noticeSeeded()
	if !strings.HasPrefix(said, "Initial copy complete: "+j.Spec.Name+" on ") {
		t.Fatalf("notice %q", said)
	}
	said = ""
	r.noticeSeeded()
	if said != "" {
		t.Fatal("said twice")
	}
	// A copy that fails and recovers is not an initial copy (rule 696).
	good := r.vs.Plan.Pairs[0]
	r.vs.Plan.Pairs[0] = VSPair{Letter: "D", Dest: `X:\`, State: "running", UsedBytes: drGB}
	r.refresh()
	r.noticeSeeded()
	r.vs.Plan.Pairs[0] = good
	r.refresh()
	r.noticeSeeded()
	if said != "" {
		t.Fatal("said again after a failed copy")
	}
	if _, jj, _ := r.job("a1", "j1"); rpStateText(jj) != "In sync" {
		t.Fatal(rpStateText(jj))
	}
	_ = ui.Light
}
