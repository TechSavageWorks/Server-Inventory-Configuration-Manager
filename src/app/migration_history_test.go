package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func mhAssertFloatClose(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Fatalf("%s: got %.6f, want %.6f (tol %.6f)", label, got, want, tol)
	}
}

// 1. Atomic save/reload via vmReplaceRecord & vmReadRecordFile + corrupt/missing resilience + nil safety.
func TestMigrationHistoryAtomicSaveReloadAndCorruptResilience(t *testing.T) {
	// Empty dir must return nil and every method must be nil-safe.
	if s := mhStoreForDir(""); s != nil {
		t.Fatalf("expected nil store for empty dir, got %v", s)
	}
	if s := mhStoreForDir("   "); s != nil {
		t.Fatalf("expected nil store for whitespace dir, got %v", s)
	}
	var nilStore *mhStore
	if got := nilStore.List(); len(got) != 0 {
		t.Fatalf("nilStore.List = %v", got)
	}
	if _, ok := nilStore.Get("job:a|b"); ok {
		t.Fatal("nilStore.Get returned true")
	}
	if _, ok := nilStore.Find("job:a|b", "a", "b", "", "", "SRV"); ok {
		t.Fatal("nilStore.Find returned true")
	}
	if sum := nilStore.Summary(); sum.TotalMigrations != 0 {
		t.Fatalf("nilStore.Summary = %+v", sum)
	}
	if err := nilStore.RecordSync(mhMigrationMeta{ID: "job:a|b"}, mhSyncRun{}); err != nil {
		t.Fatalf("nilStore.RecordSync error: %v", err)
	}
	if err := nilStore.RecordSyncDrive(mhMigrationMeta{ID: "job:a|b"}, "b1", "sync", "manual", mhDriveSync{Key: "C:"}, nil); err != nil {
		t.Fatalf("nilStore.RecordSyncDrive error: %v", err)
	}
	if err := nilStore.RecordCutover(mhMigrationMeta{ID: "job:a|b"}, mhCutoverRun{}); err != nil {
		t.Fatalf("nilStore.RecordCutover error: %v", err)
	}
	if err := nilStore.Backfill(); err != nil {
		t.Fatalf("nilStore.Backfill error: %v", err)
	}

	root := t.TempDir()
	// Verify process-wide directory-keyed cache returns identical instance.
	cached1 := mhStoreForDir(root)
	cached2 := mhStoreForDir(root + string(os.PathSeparator))
	if cached1 == nil || cached1 != cached2 {
		t.Fatal("mhStoreForDir did not return the same instance for equivalent cleaned paths")
	}

	store := newMHStore(root)
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	meta := mhMigrationMeta{
		ID:      "job:agent1|job1",
		Kind:    "livetarget",
		Name:    "APP01",
		Source:  "APP01",
		Target:  "TARGET01",
		AgentID: "agent1",
		JobID:   "job1",
		Method:  "files",
		State:   "active",
	}
	err := store.RecordSync(meta, mhSyncRun{
		DedupeKey:        "sync-a",
		Kind:             "initial",
		Trigger:          "manual",
		StartedAt:        t0,
		FinishedAt:       t0.Add(5 * time.Minute),
		DurationSeconds:  300,
		Status:           "ok",
		BytesRead:        10 << 20,
		BytesTransferred: 10 << 20,
		Drives: []mhDriveSync{{
			Key:              "C:",
			Label:            "System",
			Kind:             "volume",
			Method:           "files",
			Dest:             `C:\Moved server\C`,
			StartedAt:        t0,
			FinishedAt:       t0.Add(5 * time.Minute),
			DurationSeconds:  300,
			CopySeconds:      280,
			ShadowSeconds:    20,
			BytesTotal:       50 << 20,
			BytesRead:        10 << 20,
			BytesTransferred: 10 << 20,
			Status:           "ok",
		}},
	})
	if err != nil {
		t.Fatalf("RecordSync failed: %v", err)
	}
	raw, err := vmReadRecordFile(store.Path())
	if err != nil {
		t.Fatalf("history file not saved at %s: %v", store.Path(), err)
	}
	var disk mhFile
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatalf("invalid JSON written: %v", err)
	}
	if disk.Version != mhSchemaVersion || len(disk.Migrations) != 1 {
		t.Fatalf("unexpected persisted file: version=%d count=%d", disk.Version, len(disk.Migrations))
	}

	// Reload in a fresh store and verify deep survival.
	reloaded := newMHStore(root)
	got, ok := reloaded.Get("job:agent1|job1")
	if !ok || got.SyncCount != 1 || got.TotalActiveSeconds != 300 || len(got.Drives) != 1 || got.Drives[0].InitialSeconds != 300 {
		t.Fatalf("reloaded mismatch: ok=%v got=%+v", ok, got)
	}

	// Corrupt JSON on disk -> fresh store recovers cleanly without panic and accepts new writes.
	if err := os.WriteFile(store.Path(), []byte(`{"version":1,"migrations":[{broken`), 0600); err != nil {
		t.Fatal(err)
	}
	recovered := newMHStore(root)
	if list := recovered.List(); len(list) != 0 {
		t.Fatalf("corrupt store expected empty recovery, got %d", len(list))
	}
	if err := recovered.RecordSync(meta, mhSyncRun{
		DedupeKey:       "sync-after-corrupt",
		Kind:            "sync",
		StartedAt:       t0.Add(time.Hour),
		FinishedAt:      t0.Add(time.Hour + time.Minute),
		DurationSeconds: 60,
		Status:          "ok",
	}); err != nil {
		t.Fatalf("write after corrupt recovery failed: %v", err)
	}
	if m, ok := newMHStore(root).Get("job:agent1|job1"); !ok || m.SyncCount != 1 {
		t.Fatalf("store did not persist after corrupt recovery: ok=%v m=%+v", ok, m)
	}
}

// 2. Parallel drive batch (overlapping C:, D:, E:) verifying interval-union active time vs wall vs drive sum + rolling mhDriveSummary.
func TestMigrationHistoryParallelDriveBatchMetricsAndRollups(t *testing.T) {
	store := newMHStore(t.TempDir())
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	meta := mhMigrationMeta{
		ID:      "job:a1|j1",
		Kind:    "livetarget",
		Name:    "DEPOTMAINNEW",
		Source:  "DEPOTMAINNEW",
		Target:  "TARGET01",
		AgentID: "a1",
		JobID:   "j1",
		Method:  "files",
	}

	// Batch 1 (initial): C: [10:00, 10:05] (300s), D: [10:00, 10:10] (600s), E: [10:02, 10:12] (600s)
	// Interval union = [10:00, 10:12] = 720s; sum of drive durations = 1500s.
	batch1 := "volsync:batch-1"
	if err := store.RecordSyncDrive(meta, batch1, "initial", "manual", mhDriveSync{
		Key: "C:", Label: "System", Method: "files", Dest: `C:\Moved server\C`,
		StartedAt: t0, FinishedAt: t0.Add(5 * time.Minute), DurationSeconds: 300,
		CopySeconds: 290, ShadowSeconds: 10, BytesTotal: 60 << 30, BytesRead: 300 << 20, BytesTransferred: 300 << 20,
		UsedBytes: 60 << 30, ShadowStorage: 4 << 30, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSyncDrive(meta, batch1, "initial", "manual", mhDriveSync{
		Key: "D:", Label: "Data", Method: "files", Dest: `D:\`,
		StartedAt: t0, FinishedAt: t0.Add(10 * time.Minute), DurationSeconds: 600,
		CopySeconds: 600, BytesTotal: 200 << 30, BytesRead: 600 << 20, BytesTransferred: 600 << 20, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSyncDrive(meta, batch1, "initial", "manual", mhDriveSync{
		Key: "E:", Label: "Archive", Method: "files", Dest: `E:\`,
		StartedAt: t0.Add(2 * time.Minute), FinishedAt: t0.Add(12 * time.Minute), DurationSeconds: 600,
		CopySeconds: 600, BytesTotal: 500 << 30, BytesRead: 600 << 20, BytesTransferred: 600 << 20, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}

	m, ok := store.Get("job:a1|j1")
	if !ok {
		t.Fatal("migration missing")
	}
	if m.SyncCount != 1 || len(m.Syncs) != 1 || len(m.Syncs[0].Drives) != 3 {
		t.Fatalf("expected 1 merged batch with 3 drives, got syncCount=%d drives=%d", m.SyncCount, len(m.Syncs[0].Drives))
	}
	mhAssertFloatClose(t, "batch1 active", m.TotalActiveSeconds, 720, 0.01)
	mhAssertFloatClose(t, "batch1 wall", m.TotalWallSeconds, 720, 0.01)
	mhAssertFloatClose(t, "batch1 drive sum", m.TotalDriveSeconds, 1500, 0.01)

	// Overlapping delta batch on C: during [10:08, 10:10] (120s) while E: was still running.
	// Active union MUST remain 720s (fully covered by [10:00, 10:12]), while drive sum increases by 120s!
	if err := store.RecordSyncDrive(meta, "volsync:batch-overlap", "sync", "scheduled", mhDriveSync{
		Key: "C:", Method: "files", StartedAt: t0.Add(8 * time.Minute), FinishedAt: t0.Add(10 * time.Minute),
		DurationSeconds: 120, CopySeconds: 120, BytesRead: 120 << 20, BytesTransferred: 120 << 20, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}
	m, _ = store.Get("job:a1|j1")
	mhAssertFloatClose(t, "overlapping batch active stays 720", m.TotalActiveSeconds, 720, 0.01)
	mhAssertFloatClose(t, "overlapping batch drive sum", m.TotalDriveSeconds, 1620, 0.01)

	// Disjoint delta batch at [12:00, 12:01] (60s) on C: with 1 file warning error, and [12:00, 12:03] (180s) on D:.
	t2 := t0.Add(2 * time.Hour)
	if err := store.RecordSyncDrive(meta, "volsync:batch-2", "sync", "scheduled", mhDriveSync{
		Key: "C:", Method: "files", StartedAt: t2, FinishedAt: t2.Add(60 * time.Second),
		DurationSeconds: 60, CopySeconds: 60, BytesRead: 60 << 20, BytesTransferred: 60 << 20, FilesFailed: 1,
		Status: "warning", Error: "1 file was still in use",
	}, []mhError{{At: t2.Add(60 * time.Second), Scope: "file", Drive: "C:", Code: "32", Message: "1 file was still in use", FilesCount: 1, SampleFiles: []string{`C:\Data\app.lock`}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSyncDrive(meta, "volsync:batch-2", "sync", "scheduled", mhDriveSync{
		Key: "D:", Method: "files", StartedAt: t2, FinishedAt: t2.Add(180 * time.Second),
		DurationSeconds: 180, CopySeconds: 180, BytesRead: 180 << 20, BytesTransferred: 180 << 20, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}

	m, _ = store.Get("job:a1|j1")
	mhAssertFloatClose(t, "total wall 10:00..12:03", m.TotalWallSeconds, 2*3600+180, 0.01)
	mhAssertFloatClose(t, "total active 720+180", m.TotalActiveSeconds, 900, 0.01)
	mhAssertFloatClose(t, "total drive 1620+60+180", m.TotalDriveSeconds, 1860, 0.01)

	var cSum *mhDriveSummary
	for i := range m.Drives {
		if m.Drives[i].Key == "C:" {
			cSum = &m.Drives[i]
		}
	}
	if cSum == nil {
		t.Fatal("missing C: summary")
	}
	mhAssertFloatClose(t, "C: InitialSeconds", cSum.InitialSeconds, 300, 0.01)
	mhAssertFloatClose(t, "C: LastSeconds", cSum.LastSeconds, 60, 0.01)
	mhAssertFloatClose(t, "C: MedianDeltaSeconds (median of 120, 60)", cSum.MedianDeltaSeconds, 90, 0.01)
	if cSum.SyncCount != 3 || cSum.DeltaCount != 2 || cSum.ErrorCount != 1 {
		t.Fatalf("C: counts got sync=%d delta=%d err=%d", cSum.SyncCount, cSum.DeltaCount, cSum.ErrorCount)
	}
	if cSum.MedianRateBps <= 0 || cSum.ShadowStorageBytes != 4<<30 {
		t.Fatalf("C: rate/shadow got rate=%f shadow=%d", cSum.MedianRateBps, cSum.ShadowStorageBytes)
	}
}

type mhFakeReplAPI struct {
	hello replAgentHello
	jobs  replAgentJobs
}

func (f *mhFakeReplAPI) Hello(ctx context.Context) (replAgentHello, error) { return f.hello, nil }
func (f *mhFakeReplAPI) Disks(ctx context.Context) ([]replDiskInfo, error) { return nil, nil }
func (f *mhFakeReplAPI) Jobs(ctx context.Context) (replAgentJobs, error) {
	raw, _ := json.Marshal(f.jobs)
	var cp replAgentJobs
	_ = json.Unmarshal(raw, &cp)
	return cp, nil
}
func (f *mhFakeReplAPI) SaveJob(ctx context.Context, spec replJobSpec) (replJobView, error) {
	return replJobView{Spec: spec}, nil
}
func (f *mhFakeReplAPI) Action(ctx context.Context, id, action string) error          { return nil }
func (f *mhFakeReplAPI) Schedule(ctx context.Context, id string, at *time.Time) error { return nil }
func (f *mhFakeReplAPI) Log(ctx context.Context, id string) ([]string, error)         { return nil, nil }
func (f *mhFakeReplAPI) CheckReceiver(ctx context.Context, link replReceiverLink) (replReceiverCheck, error) {
	return replReceiverCheck{}, nil
}

// 3. Dedupe zero-disk-write fast path + replConsole ingestion for new (RecentRounds) and older (<= 3.5.60) agents.
func TestMigrationHistoryDedupeNoDiskChurnAndReplConsoleIngestion(t *testing.T) {
	root := t.TempDir()
	store := newMHStore(root)
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	// Set up replConsole with two fake agents: one new (RecentRounds) and one older (<= 3.5.60).
	newAPI := &mhFakeReplAPI{
		hello: replAgentHello{Version: "3.5.61", Computer: "SQL01", Platform: "windows"},
		jobs: replAgentJobs{Jobs: []replJobView{
			{
				Spec: replJobSpec{ID: "job-block", Name: "SQL01", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State:  replStateIdle,
					Rounds: 1,
					RecentRounds: []replRoundRecord{{
						Seq:             1,
						Round:           1,
						Kind:            "initial",
						Status:          "ok",
						StartedAt:       t0,
						FinishedAt:      t0.Add(100 * time.Second),
						DurationSeconds: 100,
						Read:            200 << 20,
						Sent:            150 << 20,
						Disks: []replRoundDiskRecord{{
							Source:          "0",
							Target:          "SQL01-disk0.vhdx",
							Size:            50 << 30,
							Read:            200 << 20,
							Sent:            150 << 20,
							StartedAt:       t0,
							FinishedAt:      t0.Add(95 * time.Second),
							DurationSeconds: 95,
							VerifySeconds:   15,
						}},
					}},
				},
			},
			{
				// FilesOnly job with empty 0-byte tick: MUST NOT record spurious 0-byte block syncs.
				Spec: replJobSpec{ID: "job-files", Name: "FILES01", FilesOnly: true},
				Status: replJobStatus{
					State:  replStateIdle,
					Rounds: 3,
					RecentRounds: []replRoundRecord{{
						Seq: 1, Round: 3, Kind: "sync", Status: "ok", StartedAt: t0, FinishedAt: t0.Add(time.Second), DurationSeconds: 1,
					}},
				},
			},
		}},
	}
	oldAPI := &mhFakeReplAPI{
		hello: replAgentHello{Version: "3.5.60", Computer: "LEGACY01", Platform: "windows"},
		jobs: replAgentJobs{Jobs: []replJobView{{
			Spec: replJobSpec{ID: "job-old", Name: "LEGACY01", Receiver: replReceiverLink{Address: "HV01:44391"}, StopServices: []string{"MSSQLSERVER"}},
			Status: replJobStatus{
				State:        replStateIdle,
				Rounds:       1,
				LastStart:    t0,
				LastEnd:      t0.Add(50 * time.Second),
				LastDuration: 50,
				LastRead:     80 << 20,
				LastSent:     40 << 20,
				Disks:        []replDiskStatus{{Source: "0", Target: "LEGACY01-disk0.vhdx", Size: 40 << 30, Read: 80 << 20, Sent: 40 << 20}},
			},
		}}},
	}

	console, err := newReplConsole(filepath.Join(root, "Replication", "agents.json"), replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	console.agents = []*replAgentRecord{
		{ID: "ag-new", Name: "SQL01", Address: "sql01:44390", key: "k1"},
		{ID: "ag-old", Name: "LEGACY01", Address: "legacy01:44390", key: "k2"},
	}
	console.newClient = func(rec *replAgentRecord) (replAgentAPI, error) {
		if rec.ID == "ag-new" {
			return newAPI, nil
		}
		return oldAPI, nil
	}
	console.onHistory = func(agent replAgentRecord, prev, cur *replAgentLive) {
		mhIngestReplLive(store, agent, prev, cur)
	}

	ctx := context.Background()
	console.RefreshOne(ctx, "ag-new")
	console.RefreshOne(ctx, "ag-old")

	// Verify FilesOnly 0-byte tick was skipped.
	if _, ok := store.Get("job:ag-new|job-files"); ok {
		t.Fatal("FilesOnly 0-byte no-op tick should not create a history entry")
	}
	// Verify new agent round recorded with per-disk verify and copy seconds.
	mNew, ok := store.Get("job:ag-new|job-block")
	if !ok || mNew.SyncCount != 1 || len(mNew.Syncs[0].Drives) != 1 {
		t.Fatalf("new agent history unexpected: ok=%v m=%+v", ok, mNew)
	}
	d0 := mNew.Syncs[0].Drives[0]
	mhAssertFloatClose(t, "disk VerifySeconds", d0.VerifySeconds, 15, 0.01)
	mhAssertFloatClose(t, "disk CopySeconds", d0.CopySeconds, 80, 0.01)

	// Set file mtime in the past and poll again with identical state -> ZERO disk writes!
	oldMtime := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(store.Path(), oldMtime, oldMtime); err != nil {
		t.Fatal(err)
	}
	console.RefreshOne(ctx, "ag-new")
	console.RefreshOne(ctx, "ag-old")
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(oldMtime) {
		t.Fatalf("repeated identical poll rewrote disk file! old=%v new=%v", oldMtime, info.ModTime())
	}

	// Older agent transitions: round 2 -> failure -> cutover.
	oldAPI.jobs.Jobs[0].Status.Rounds = 2
	oldAPI.jobs.Jobs[0].Status.LastStart = t0.Add(15 * time.Minute)
	oldAPI.jobs.Jobs[0].Status.LastEnd = t0.Add(15*time.Minute + 20*time.Second)
	oldAPI.jobs.Jobs[0].Status.LastDuration = 20
	console.RefreshOne(ctx, "ag-old")

	oldAPI.jobs.Jobs[0].Status.State = replStateError
	oldAPI.jobs.Jobs[0].Status.Failures = 1
	oldAPI.jobs.Jobs[0].Status.LastEnd = t0.Add(30 * time.Minute)
	oldAPI.jobs.Jobs[0].Status.LastError = "receiver timed out"
	console.RefreshOne(ctx, "ag-old")

	oldAPI.jobs.Jobs[0].Status.State = replStateCutDone
	oldAPI.jobs.Jobs[0].Status.Failures = 0
	oldAPI.jobs.Jobs[0].Status.LastError = ""
	oldAPI.jobs.Jobs[0].Status.Rounds = 3
	oldAPI.jobs.Jobs[0].Status.LastStart = t0.Add(45 * time.Minute)
	oldAPI.jobs.Jobs[0].Status.LastEnd = t0.Add(46 * time.Minute)
	oldAPI.jobs.Jobs[0].Status.LastDuration = 60
	oldAPI.jobs.Jobs[0].Status.CutoverAt = t0.Add(46 * time.Minute)
	console.RefreshOne(ctx, "ag-old")

	mOld, ok := store.Get("job:ag-old|job-old")
	if !ok {
		t.Fatal("missing older agent migration")
	}
	if mOld.SyncCount != 4 || mOld.FailedSyncCount != 1 || len(mOld.Cutovers) != 1 || mOld.State != "completed" {
		t.Fatalf("older agent delta transitions mismatch: syncs=%d failed=%d cutovers=%d state=%s",
			mOld.SyncCount, mOld.FailedSyncCount, len(mOld.Cutovers), mOld.State)
	}
}

// 4. Error redaction via supportRedactString + clipping + support bundle History ZIP inclusion.
func TestMigrationHistoryRedactionClippingAndSupportBundle(t *testing.T) {
	root := t.TempDir()
	store := newMHStore(root)
	t0 := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)

	longTail := strings.Repeat("x", 600)
	secretMsg := "connect failed password=SuperSecret123! Authorization: Bearer secret-tok-999 product ABCDE-12345-FGHIJ-67890-KLMNO " + longTail
	err := store.RecordSync(mhMigrationMeta{
		ID: "job:a1|j1", Kind: "livetarget", Name: "APP01", Source: "APP01", Method: "files",
	}, mhSyncRun{
		DedupeKey:  "sec-1",
		Kind:       "sync",
		StartedAt:  t0,
		FinishedAt: t0.Add(30 * time.Second),
		Status:     "failed",
		Drives: []mhDriveSync{{
			Key: "C:", StartedAt: t0, FinishedAt: t0.Add(30 * time.Second), DurationSeconds: 30,
			Status: "failed", Error: secretMsg,
		}},
		Errors: []mhError{{
			At:          t0.Add(30 * time.Second),
			Scope:       "copy",
			Drive:       "C:",
			Code:        "5",
			Message:     secretMsg,
			SampleFiles: []string{`C:\temp\token=TopSecretTokenValue\file.txt`},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	raw, err := vmReadRecordFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	diskText := string(raw)
	for _, secret := range []string{"SuperSecret123!", "secret-tok-999", "ABCDE-12345-FGHIJ-67890-KLMNO", "TopSecretTokenValue"} {
		if strings.Contains(diskText, secret) {
			t.Fatalf("unredacted secret %q persisted on disk", secret)
		}
	}
	m, _ := store.Get("job:a1|j1")
	if len(m.Syncs[0].Errors[0].Message) > mhMaxTextLen+10 {
		t.Fatalf("error message not clipped: len=%d", len(m.Syncs[0].Errors[0].Message))
	}

	// Build support bundle ZIP and verify LocalAppData/History/migration-history.json is included and redacted.
	zipPath := filepath.Join(t.TempDir(), "support.zip")
	files, err := supportBuild(zipPath, root, nil, t0, nil)
	if err != nil {
		t.Fatalf("supportBuild failed: %v", err)
	}
	if files != 1 {
		t.Fatalf("expected 1 file in support bundle (History/migration-history.json), got %d", files)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	foundHist := false
	for _, f := range zr.File {
		if f.Name == "LocalAppData/History/migration-history.json" {
			foundHist = true
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(rc)
			rc.Close()
			text := string(body)
			if !strings.Contains(text, `"job:a1|j1"`) || !strings.Contains(text, `"APP01"`) {
				t.Fatalf("expected migration identity inside bundle, got: %s", text)
			}
			for _, secret := range []string{"SuperSecret123!", "secret-tok-999", "TopSecretTokenValue"} {
				if strings.Contains(text, secret) {
					t.Fatalf("secret %q leaked into support bundle", secret)
				}
			}
		}
	}
	if !foundHist {
		t.Fatal("LocalAppData/History/migration-history.json missing from support bundle ZIP")
	}
}

// 5. Retention pruning (> 500 syncs) preserves initial/cutover/error runs and NEVER shrinks cumulative totals.
func TestMigrationHistoryRetentionPruningNeverShrinksTotals(t *testing.T) {
	root := t.TempDir()
	store := newMHStore(root)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	meta := mhMigrationMeta{ID: "job:a1|j-big", Kind: "livetarget", Name: "BIGSRV", Source: "BIGSRV", Method: "files"}

	totalRuns := 525
	var expectActive, expectDrive float64
	var expectBytes int64
	var expectErrors int

	// Build in memory quickly through RecordSync (525 runs: #0 initial, #100/#200/#300 error, #450 cutover).
	// Each run is 10s long separated by 5 minutes so intervals are disjoint.
	for i := 0; i < totalRuns; i++ {
		st := base.Add(time.Duration(i) * 5 * time.Minute)
		en := st.Add(10 * time.Second)
		kind := "sync"
		status := "ok"
		var errs []mhError
		switch i {
		case 0:
			kind = "initial"
		case 100, 200, 300:
			status = "failed"
			errs = []mhError{{At: en, Scope: "copy", Drive: "C:", Message: fmt.Sprintf("transient err %d", i)}}
			expectErrors++
		case 450:
			kind = "cutover"
		}
		run := mhSyncRun{
			DedupeKey:        fmt.Sprintf("run-%d", i),
			Kind:             kind,
			Trigger:          "scheduled",
			StartedAt:        st,
			FinishedAt:       en,
			DurationSeconds:  10,
			Status:           status,
			BytesRead:        1024,
			BytesTransferred: 1024,
			Drives: []mhDriveSync{{
				Key: "C:", Method: "files", StartedAt: st, FinishedAt: en,
				DurationSeconds: 10, BytesRead: 1024, BytesTransferred: 1024, Status: status,
			}},
			Errors: errs,
		}
		store.ensureLoaded()
		store.mu.Lock()
		mhRecordSyncInFile(&store.file, meta, run, en)
		store.mu.Unlock()
		expectActive += 10
		expectDrive += 10
		expectBytes += 1024

		if i == 499 {
			// Verify pre-pruning exact count.
			m500, _ := store.Get("job:a1|j-big")
			if len(m500.Syncs) != 500 || m500.SyncCount != 500 {
				t.Fatalf("at 500 expected 500 syncs, got len=%d count=%d", len(m500.Syncs), m500.SyncCount)
			}
		}
	}
	if err := store.persist(); err != nil {
		t.Fatal(err)
	}

	// Reload from disk to verify pruned-carry accumulators survive persistence.
	reloaded := newMHStore(root)
	m, ok := reloaded.Get("job:a1|j-big")
	if !ok {
		t.Fatal("missing migration after reload")
	}
	if len(m.Syncs) != mhMaxSyncsPerMigration {
		t.Fatalf("expected len(Syncs)==%d, got %d", mhMaxSyncsPerMigration, len(m.Syncs))
	}
	if m.SyncCount != totalRuns {
		t.Fatalf("SyncCount shrank: got %d, want %d", m.SyncCount, totalRuns)
	}
	if m.ErrorCount != expectErrors {
		t.Fatalf("ErrorCount shrank: got %d, want %d", m.ErrorCount, expectErrors)
	}
	mhAssertFloatClose(t, "TotalActiveSeconds never shrank", m.TotalActiveSeconds, expectActive, 0.01)
	mhAssertFloatClose(t, "TotalDriveSeconds never shrank", m.TotalDriveSeconds, expectDrive, 0.01)
	if m.TotalBytesTransferred != expectBytes {
		t.Fatalf("TotalBytesTransferred shrank: got %d, want %d", m.TotalBytesTransferred, expectBytes)
	}
	expectWall := time.Duration(totalRuns-1)*5*time.Minute + 10*time.Second
	mhAssertFloatClose(t, "TotalWallSeconds never shrank", m.TotalWallSeconds, expectWall.Seconds(), 0.01)

	// Verify initial, cutover, and all 3 error runs were preserved in m.Syncs!
	seen := map[string]bool{}
	for _, s := range m.Syncs {
		seen[s.DedupeKey] = true
	}
	for _, mustKeep := range []string{"run-0", "run-100", "run-200", "run-300", "run-450", "run-524"} {
		if !seen[mustKeep] {
			t.Fatalf("retention pruning evicted preserved run %q", mustKeep)
		}
	}
	if len(m.Drives) != 1 || m.Drives[0].SyncCount != totalRuns || m.Drives[0].DeltaCount != totalRuns-1 {
		t.Fatalf("drive rollup shrank: %+v", m.Drives)
	}
	mhAssertFloatClose(t, "drive TotalSeconds never shrank", m.Drives[0].TotalSeconds, expectDrive, 0.01)
}

// 6. Key resolution (exact, agent+job, plan+vm, re-paired job, ffSameServer, empty guard) & volsync->job coalescing.
func TestMigrationHistoryKeyResolutionAndCoalescing(t *testing.T) {
	store := newMHStore(t.TempDir())
	t0 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

	// Record standalone volsync entry first.
	if err := store.RecordSync(mhMigrationMeta{
		ID: "volsync:fs01", Kind: "livetarget", Name: "FS01", Source: "FS01", Method: "files",
	}, mhSyncRun{
		DedupeKey: "vol-1", Kind: "initial", StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
	}); err != nil {
		t.Fatal(err)
	}

	// Now record bound job:<agent>|<job> with FQDN source "fs01.corp.local" -> MUST coalesce!
	if err := store.RecordSync(mhMigrationMeta{
		ID: "job:agentA|job9", Kind: "livetarget", Name: "FS01", Source: "fs01.corp.local", AgentID: "agentA", JobID: "job9", Method: "files",
	}, mhSyncRun{
		DedupeKey: "job-2", Kind: "sync", StartedAt: t0.Add(10 * time.Minute), FinishedAt: t0.Add(11 * time.Minute), DurationSeconds: 60, Status: "ok",
	}); err != nil {
		t.Fatal(err)
	}

	list := store.List()
	if len(list) != 1 {
		t.Fatalf("expected coalescing into 1 migration, got %d: %+v", len(list), list)
	}
	if list[0].ID != "job:agentA|job9" || list[0].SyncCount != 2 {
		t.Fatalf("coalesced migration unexpected: id=%s syncs=%d", list[0].ID, list[0].SyncCount)
	}

	// Record a migration plan VM as well.
	if err := store.RecordSync(mhMigrationMeta{
		ID: "plan:p1|vm-42", Kind: "plan", Name: "WEB01", Source: "vc01.corp.local", PlanID: "p1", VMID: "vm-42",
	}, mhSyncRun{
		DedupeKey: "plan-1", Kind: "initial", StartedAt: t0, FinishedAt: t0.Add(2 * time.Minute), DurationSeconds: 120, Status: "ok",
	}); err != nil {
		t.Fatal(err)
	}

	// Verify all Find resolution paths.
	if m, ok := store.Find("job:agentA|job9", "", "", "", "", ""); !ok || m.ID != "job:agentA|job9" {
		t.Fatalf("exact key Find failed: %v %+v", ok, m)
	}
	if m, ok := store.Find("", "agentA", "job9", "", "", ""); !ok || m.ID != "job:agentA|job9" {
		t.Fatalf("agent+job Find failed: %v %+v", ok, m)
	}
	// Re-paired agent: different agentID, same job9!
	if m, ok := store.Find("job:agentRePaired|job9", "", "", "", "", ""); !ok || m.ID != "job:agentA|job9" {
		t.Fatalf("re-paired job suffix Find failed: %v %+v", ok, m)
	}
	if m, ok := store.Find("", "", "", "p1", "vm-42", ""); !ok || m.ID != "plan:p1|vm-42" {
		t.Fatalf("plan+vm Find failed: %v %+v", ok, m)
	}
	// Short vs FQDN source match via ffSameServer.
	if m, ok := store.Find("", "", "", "", "", "FS01"); !ok || m.ID != "job:agentA|job9" {
		t.Fatalf("short source Find failed: %v %+v", ok, m)
	}
	// Empty-string guard: ffSameServer("", "") is true, so Find with all blanks MUST NOT match!
	if m, ok := store.Find("", "", "", "", "", ""); ok {
		t.Fatalf("empty Find must return false, matched %+v", m)
	}
}

// 7. Backfill from all 6 structured JSON sources + idempotency with live ingestion.
func TestMigrationHistoryBackfillAllSixJSONSourcesAndIdempotency(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	writeFile := func(rel string, v any) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		var data []byte
		if s, ok := v.(string); ok {
			data = []byte(s)
		} else {
			var err error
			data, err = json.MarshalIndent(v, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(full, data, 0600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Replication/volsync.json
	writeFile("Replication/volsync.json", vsPlan{
		Source:       "LIVE01",
		Agent:        "ag1",
		Job:          "j1",
		SystemMethod: "files",
		ReadAt:       t0,
		Pairs: []vsPair{{
			Letter: "D", Label: "Data", Dest: `D:\`, UsedBytes: 20 << 30, ShadowStorageBytes: 2 << 30,
			State: "done", StartedAt: t0, LastPass: t0.Add(5 * time.Minute), LastOK: t0.Add(5 * time.Minute),
			Files: 1000, Copied: 100, Bytes: 500 << 20, SourceBytes: 20 << 30, SnapBytes: 10 << 20,
		}},
	})

	// 2. Replication/agents-live.json + agents.json (with SealedKey that must NEVER be copied)
	writeFile("Replication/agents.json", map[string]any{
		"agents": []map[string]any{{"id": "ag2", "name": "BLK01", "address": "blk01:44390", "sealedKey": "TOP-SECRET-DPAPI-BLOB"}},
	})
	liveMap := map[string]*replAgentLive{
		"ag2": {
			Computer: "BLK01",
			Version:  "3.5.60",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j2", Name: "BLK01", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateIdle, Rounds: 4, InitialCopyAt: t0,
					LastStart: t0.Add(time.Hour), LastEnd: t0.Add(time.Hour + 45*time.Second),
					LastDuration: 45, LastRead: 100 << 20, LastSent: 50 << 20,
					Disks: []replDiskStatus{{Source: "0", Target: "BLK01-disk0.vhdx", Size: 80 << 30, Read: 100 << 20, Sent: 50 << 20}},
				},
			}},
		},
	}
	writeFile("Replication/agents-live.json", liveMap)

	// 3. VMware/migration-plans.json (bare JSON array!)
	writeFile("VMware/migration-plans.json", []*mbPlan{{
		ID: "plan1", Name: "Wave 1", Server: "vc01.lab.local", Created: t0,
		Settings: mbSettings{Node: "HV-NODE2"},
		VMs: []*mbVM{{
			ID: "vm-100", Name: "ERP01", State: mbReady, Seeded: true, Rounds: 2,
			LastSync: t0.Add(2 * time.Hour), LastSeconds: 120, LastRead: 400 << 20, LastWritten: 80 << 20,
			LastVia: "vddk", Disks: []string{`D:\Copies\ERP01\disk0.vhdx`},
		}},
	}})

	// 4. FileJobs/file-jobs.json
	writeFile("FileJobs/file-jobs.json", map[string]any{
		"jobs": []ffJob{{
			ID: "fj1", Name: "Dept Shares", Source: "FS-OLD", Target: "FS-NEW",
			CreatedAt: t0, LastSync: t0.Add(3 * time.Hour),
			Items: []ffItem{{Name: "Finance", Share: "Finance", DestPath: `E:\Finance`, Status: "succeeded", Files: 500, Copied: 12, Bytes: 2 << 30, LastSync: t0.Add(3 * time.Hour)}},
		}},
	})

	// 5. Migrations/OLDSHARE/state.json (plus a corrupt sibling that must be skipped)
	writeFile("Migrations/OLDSHARE/state.json", mhBackfillMigrateSaved{
		Source: "OLDSHARE",
		Plan: []mhBackfillMigrateShare{{
			Name: "Accounting", DestName: "Accounting", DestPath: `F:\Accounting`,
			Status: "done", PreviouslySynced: true, LastSyncUnixMs: t0.Add(4 * time.Hour).UnixMilli(),
			CreatedShare: true, Verified: true,
			Check: &mhBackfillMigrateCheck{Kind: "cutover", Result: "pass", Expected: 300, Copied: 10, Same: 290, BytesExpected: 1 << 30, BytesCopied: 50 << 20},
		}},
	})
	writeFile("Migrations/CORRUPT/state.json", `{broken-json`)

	// 6. Receiver/autostart.json -> external receiver-history.json (bare JSON array!)
	recvDir := t.TempDir()
	writeFile("Receiver/autostart.json", map[string]string{"folder": recvDir})
	recvHist, _ := json.Marshal([]vmTransfer{{
		ID: "tr-99", Kind: "receive", Label: "Disk 0", Source: "STANDALONE-SRC", Target: `E:\Recv\disk0.vhdx`,
		Peer: "STANDALONE-SRC", Size: 100 << 30, Pass: 1, BytesRead: 10 << 30, BytesSent: 5 << 30,
		Started: t0, Finished: t0.Add(10 * time.Minute), State: "done", Verified: true,
	}})
	if err := os.WriteFile(filepath.Join(recvDir, "receiver-history.json"), recvHist, 0600); err != nil {
		t.Fatal(err)
	}

	// Lazy first open runs backfill and persists History/migration-history.json.
	store := newMHStore(root)
	migs := store.List()
	if len(migs) != 6 {
		t.Fatalf("expected 6 backfilled migrations, got %d: %+v", len(migs), migs)
	}
	for _, wantID := range []string{"job:ag1|j1", "job:ag2|j2", "plan:plan1|vm-100", "files:fj1", "shares:oldshare", "receiver:standalone-src"} {
		m, ok := store.Get(wantID)
		if !ok {
			t.Fatalf("missing backfilled migration %q", wantID)
		}
		if !m.Backfilled || m.SyncCount < 1 {
			t.Fatalf("migration %q unexpected backfill state: backfilled=%v syncs=%d", wantID, m.Backfilled, m.SyncCount)
		}
	}
	// Verify SealedKey never leaked into migration-history.json.
	raw, _ := vmReadRecordFile(store.Path())
	if strings.Contains(string(raw), "TOP-SECRET-DPAPI-BLOB") {
		t.Fatal("SealedKey leaked into migration-history.json")
	}

	// Re-running Backfill() AND live mhIngestReplLive for ag2 must produce ZERO duplicates!
	if err := store.Backfill(); err != nil {
		t.Fatal(err)
	}
	mhIngestReplLive(store, replAgentRecord{ID: "ag2", Name: "BLK01"}, nil, liveMap["ag2"])
	m2, _ := store.Get("job:ag2|j2")
	if m2.SyncCount != 1 {
		t.Fatalf("idempotent backfill + live ingest duplicated syncs: got %d, want 1", m2.SyncCount)
	}
}

// 8. Robocopy log backfill: localized (German FEHLER), >24h Times (38:14:05), /J retry concatenation, >200 cap, Hashes/ & corrupt skip.
func TestMigrationHistoryBackfillRobocopyLogsLocaleRetryAndCaps(t *testing.T) {
	root := t.TempDir()
	logDir := filepath.Join(root, "Logs", "Data-Drives")
	if err := os.MkdirAll(filepath.Join(logDir, "Hashes", "D"), 0700); err != nil {
		t.Fatal(err)
	}
	// Subdirectory file that must be skipped.
	_ = os.WriteFile(filepath.Join(logDir, "Hashes", "D", "links.json"), []byte(`[]`), 0600)
	// Empty and malformed logs that must be gracefully skipped.
	_ = os.WriteFile(filepath.Join(logDir, "C-20261208-010101.log"), []byte(""), 0600)
	_ = os.WriteFile(filepath.Join(logDir, "C-20261208-010102.log"), []byte("truncated header only\r\n"), 0600)

	// German localized log with >24h Times (38:14:05 = 137645s) and FEHLER 32 with secret-looking path.
	germanLog := strings.Join([]string{
		"-------------------------------------------------------------------------------",
		"   ROBOCOPY     ::     Robustes Dateikopieren für Windows",
		"-------------------------------------------------------------------------------",
		`  Quelle : \\DE-SRV01\E$\`,
		`    Ziel : E:\`,
		"2026/12/09 10:00:00 FEHLER 32 (0x00000020) Kopieren von Datei \\\\DE-SRV01\\E$\\db\\password=LeakMe\\data.mdf",
		"Der Prozess kann nicht auf die Datei zugreifen.",
		"               Insgesamt   Kopiert Übersprungen Keine Übereinstimmung    FEHLER    Extras",
		"Verzeichnisse :       120         2       118         0         0         0",
		"      Dateien :     50000        40     49959         0         1         0",
		"        Bytes : 10737418240 536870912 10200547328         0         0         0",
		"       Zeiten :  38:14:05   0:05:12                       0:00:00  38:08:53",
	}, "\r\n")
	if err := os.WriteFile(filepath.Join(logDir, "E-20261209-101500.log"), []byte(germanLog), 0600); err != nil {
		t.Fatal(err)
	}

	// /J retry concatenated log: attempt 1 copied 1000 bytes in 0:02:00 (120s), retry copied 500 bytes in 0:01:00 (60s).
	retryLog := strings.Join([]string{
		`  Source : \\DE-SRV01\D$\`,
		`    Dest : D:\`,
		"2026/12/09 11:00:00 ERROR 1450 (0x000005AA) Copying File \\\\DE-SRV01\\D$\\big.bin",
		"    Dirs :        10         0        10         0         0         0",
		"   Files :       100        10        89         0         1         0",
		"   Bytes :      5000      1000      3500         0       500         0",
		"   Times :   0:02:00   0:01:30                       0:00:00   0:00:30",
		mhRobocopyRetrySeparator,
		`  Source : \\DE-SRV01\D$\`,
		`    Dest : D:\`,
		"    Dirs :        10         0        10         0         0         0",
		"   Files :       100         1        99         0         0         0",
		"   Bytes :      5000       500      4500         0         0         0",
		"   Times :   0:01:00   0:00:45                       0:00:00   0:00:15",
	}, "\r\n")
	if err := os.WriteFile(filepath.Join(logDir, "D-20261209-111500.log"), []byte(retryLog), 0600); err != nil {
		t.Fatal(err)
	}

	f := mhBackfillFromDir(root)
	if len(f.Migrations) != 1 {
		t.Fatalf("expected 1 migration for DE-SRV01, got %d", len(f.Migrations))
	}
	m := f.Migrations[0]
	if m.SyncCount != 2 {
		t.Fatalf("expected 2 valid logs parsed, got %d", m.SyncCount)
	}
	// Check German log (>24h, FEHLER 32, redacted path).
	var eSync, dSync *mhSyncRun
	for i := range m.Syncs {
		if len(m.Syncs[i].Drives) == 1 && m.Syncs[i].Drives[0].Key == "E:" {
			eSync = &m.Syncs[i]
		}
		if len(m.Syncs[i].Drives) == 1 && m.Syncs[i].Drives[0].Key == "D:" {
			dSync = &m.Syncs[i]
		}
	}
	if eSync == nil || dSync == nil {
		t.Fatalf("missing E: or D: log syncs: %+v", m.Syncs)
	}
	mhAssertFloatClose(t, "German 38:14:05 duration", eSync.DurationSeconds, 38*3600+14*60+5, 0.01)
	if eSync.Status != "warning" || len(eSync.Errors) != 1 || eSync.Errors[0].Code != "32" {
		t.Fatalf("German FEHLER 32 parsing failed: status=%s errs=%+v", eSync.Status, eSync.Errors)
	}
	if len(eSync.Errors[0].SampleFiles) == 0 || strings.Contains(eSync.Errors[0].SampleFiles[0], "LeakMe") {
		t.Fatalf("German error sample not redacted: %+v", eSync.Errors[0].SampleFiles)
	}
	// Check /J retry summed duration (120 + 60 = 180) and summed copied bytes (1000 + 500 = 1500), with 0 final failed files.
	mhAssertFloatClose(t, "/J retry summed duration", dSync.DurationSeconds, 180, 0.01)
	if dSync.BytesTransferred != 1500 || dSync.FilesCopied != 11 || dSync.FilesFailed != 0 || dSync.Status != "ok" {
		t.Fatalf("/J retry counts mismatch: bytes=%d copied=%d failed=%d status=%s", dSync.BytesTransferred, dSync.FilesCopied, dSync.FilesFailed, dSync.Status)
	}

	// Verify 200-file cap keeps newest 200 logs.
	capRoot := t.TempDir()
	capDir := filepath.Join(capRoot, "Logs", "Data-Drives")
	if err := os.MkdirAll(capDir, 0700); err != nil {
		t.Fatal(err)
	}
	baseTS := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	simpleLog := "\\\\CAPSRV\\F$\\\r\n    Dirs : 1 0 1 0 0 0\r\n   Files : 5 1 4 0 0 0\r\n   Bytes : 500 100 400 0 0 0\r\n   Times : 0:00:10 0:00:05 0:00:00 0:00:05\r\n"
	for i := 0; i < 205; i++ {
		name := "F-" + baseTS.Add(time.Duration(i)*time.Minute).Format("20060102-150405") + ".log"
		if err := os.WriteFile(filepath.Join(capDir, name), []byte(simpleLog), 0600); err != nil {
			t.Fatal(err)
		}
	}
	capFile := mhBackfillFromDir(capRoot)
	if len(capFile.Migrations) != 1 || capFile.Migrations[0].SyncCount != mhBackfillMaxRobocopyLogs {
		t.Fatalf("expected 200-file cap, got migrations=%d syncs=%d", len(capFile.Migrations), capFile.Migrations[0].SyncCount)
	}
}

type mhLiveCutRestartSpy struct {
	lcFake
	onRestart func()
	tick      func(time.Duration)
}

func (s *mhLiveCutRestartSpy) Cutover() error { s.tick(30 * time.Second); return s.lcFake.Cutover() }
func (s *mhLiveCutRestartSpy) FinalPass() error {
	s.tick(45 * time.Second)
	return s.lcFake.FinalPass()
}
func (s *mhLiveCutRestartSpy) Shutdown() error { s.tick(20 * time.Second); return s.lcFake.Shutdown() }
func (s *mhLiveCutRestartSpy) Prepare() error  { s.tick(60 * time.Second); return s.lcFake.Prepare() }
func (s *mhLiveCutRestartSpy) Restart() error {
	if s.onRestart != nil {
		s.onRestart()
	}
	s.tick(2 * time.Second)
	return s.lcFake.Restart()
}

// 9a. lcRunner flushes 4-phase cutover to migration-history.json BEFORE ops.Restart() executes!
func TestMigrationHistoryLiveCutFlushesBeforeRestart(t *testing.T) {
	root := t.TempDir()
	store := newMHStore(root)
	cur := time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)
	clock := func() time.Time { return cur }
	advance := func(d time.Duration) { cur = cur.Add(d) }

	plan := &vsPlan{
		Source: "PROD01", Agent: "ag1", Job: "j1", SystemMethod: "files", Shutdown: true, Restart: true,
		Pairs: []vsPair{{Letter: "C", Dest: `C:\Moved server\C`, System: true}, {Letter: "D", Dest: `D:\`}},
	}
	var runner lcRunner
	runner.target = "TARGET01"
	runner.onHistory = func(ev lcHistoryEvent) {
		mhRecordLiveCut(store, ev)
	}
	if err := runner.Begin("ag1", "j1", plan, clock()); err != nil {
		t.Fatal(err)
	}

	verifiedBeforeRestart := false
	spy := &mhLiveCutRestartSpy{
		tick: advance,
		onRestart: func() {
			// Read straight from disk inside Restart() to prove synchronous flush happened BEFORE reboot!
			diskStore := newMHStore(root)
			m, ok := diskStore.Get("job:ag1|j1")
			if !ok || len(m.Cutovers) != 1 {
				t.Fatalf("cutover not flushed to disk before Restart(): ok=%v m=%+v", ok, m)
			}
			c := m.Cutovers[0]
			if c.Status != "running" || len(c.Phases) != 4 {
				t.Fatalf("unexpected pre-restart cutover state: %+v", c)
			}
			// Phase 1 = cutover(30s) + drives(45s) = 75s
			mhAssertFloatClose(t, "pre-restart phase1", c.Phases[0].DurationSeconds, 75, 0.01)
			mhAssertFloatClose(t, "pre-restart phase2", c.Phases[1].DurationSeconds, 20, 0.01)
			mhAssertFloatClose(t, "pre-restart phase3", c.Phases[2].DurationSeconds, 60, 0.01)
			if c.Phases[0].Status != "done" || c.Phases[1].Status != "done" || c.Phases[2].Status != "done" || c.Phases[3].Status != "running" {
				t.Fatalf("pre-restart phase statuses wrong: %+v", c.Phases)
			}
			verifiedBeforeRestart = true
		},
	}

	runner.Run(spy, func(string) {}, clock)
	if !verifiedBeforeRestart {
		t.Fatal("Restart() spy never ran")
	}

	// After Run completes, the SAME cutover entry is updated to done (deduped, not 2 entries).
	m, ok := newMHStore(root).Get("job:ag1|j1")
	if !ok || len(m.Cutovers) != 1 {
		t.Fatalf("expected 1 deduped cutover after finish, got ok=%v count=%d", ok, len(m.Cutovers))
	}
	if m.Cutovers[0].Status != "done" || m.Cutovers[0].Phases[3].Status != "done" || m.State != "completed" {
		t.Fatalf("post-finish cutover state unexpected: %+v state=%s", m.Cutovers[0], m.State)
	}
	mhAssertFloatClose(t, "post-finish phase4", m.Cutovers[0].Phases[3].DurationSeconds, 2, 0.01)
}

type mhMemSource struct {
	data []byte
}

func (m *mhMemSource) Describe() string { return "mem-disk" }
func (m *mhMemSource) Size() int64      { return int64(len(m.data)) }
func (m *mhMemSource) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(m.data)) {
		return 0, io.EOF
	}
	n := copy(p, m.data[off:])
	return n, nil
}
func (m *mhMemSource) Close() error { return nil }

type mhFakeRemoteSink struct {
	state       *vmCopyState
	finishDelay time.Duration
}

func (s *mhFakeRemoteSink) Open(source string, size, chunkSize int64) (*vmCopyState, bool, error) {
	chunks := int((size + chunkSize - 1) / chunkSize)
	s.state = &vmCopyState{Version: vmCopyStateVersion, Source: source, Size: size, ChunkSize: chunkSize, Hashes: make([]string, chunks)}
	return vmCopyStateClone(s.state), false, nil
}
func (s *mhFakeRemoteSink) Write(index int, data []byte, hash string) (int64, error) {
	return int64(len(data)), nil
}
func (s *mhFakeRemoteSink) Checkpoint(state *vmCopyState) error { return nil }
func (s *mhFakeRemoteSink) Finish(ctx context.Context, state *vmCopyState, verify bool) (*vmCopyState, error) {
	// Intentionally do NOT invoke vmVerifyProgressKey (mirroring vmRemoteSink).
	if s.finishDelay > 0 {
		time.Sleep(s.finishDelay)
	}
	out := vmCopyStateClone(state)
	out.Complete = true
	out.Verified = verify
	return out, nil
}
func (s *mhFakeRemoteSink) Close() error { return nil }

// 9b. vmCopyTo populates StartedAt, FinishedAt, DurationSeconds, and VerifySeconds (including remote-sink fallback).
func TestMigrationHistoryVMCopyTimingsAndRemoteVerifyFallback(t *testing.T) {
	src := &mhMemSource{data: make([]byte, 2*vhdxLogicalSector)}
	src.data[0] = 0xAB
	sink := &mhFakeRemoteSink{finishDelay: 5 * time.Millisecond}
	res, err := vmCopyTo(context.Background(), src, sink, vmCopyOptions{
		ChunkSize: vhdxLogicalSector,
		Verify:    true,
	})
	if err != nil {
		t.Fatalf("vmCopyTo failed: %v", err)
	}
	if res.StartedAt.IsZero() || res.FinishedAt.IsZero() || res.FinishedAt.Before(res.StartedAt) {
		t.Fatalf("invalid timestamps: start=%v end=%v", res.StartedAt, res.FinishedAt)
	}
	if res.DurationSeconds <= 0 || res.VerifySeconds <= 0 || res.VerifySeconds > res.DurationSeconds {
		t.Fatalf("unexpected durations: dur=%f verify=%f", res.DurationSeconds, res.VerifySeconds)
	}
}

// 9c. mbRunner round + cutover onHistory hooks record syncs and 4-phase cutovers without changing plans JSON.
func TestMigrationHistoryMoveBatchHooks(t *testing.T) {
	store := newMHStore(t.TempDir())
	var mu sync.Mutex
	cur := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	advance := func(d time.Duration) {
		mu.Lock()
		cur = cur.Add(d)
		mu.Unlock()
	}

	target := &mbFakeTarget{}
	runner := newMBRunner(filepath.Join(t.TempDir(), "migration-plans.json"), target)
	runner.now = nowFn
	runner.onHistory = func(ev mbHistoryEvent) {
		mhRecordMoveBatch(store, ev, "HV-LOCAL")
	}
	if err := runner.Load(); err != nil {
		t.Fatal(err)
	}
	plan, err := runner.Create("Wave A", "vc01.corp.local", mbSettings{StartVMs: true, SyncMinutes: 30, Concurrency: 1}, mbVMs("APP01"))
	if err != nil {
		t.Fatal(err)
	}

	// Run initial sync round directly via runner.run.
	advance(10 * time.Second)
	runner.run(context.Background(), mbWork{Plan: plan, VM: plan.VMs[0], Cutover: false})

	// Run cutover via runner.run.
	advance(10 * time.Minute)
	runner.run(context.Background(), mbWork{Plan: plan, VM: plan.VMs[0], Cutover: true})

	m, ok := store.Find("", "", "", plan.ID, plan.VMs[0].ID, "")
	if !ok {
		t.Fatal("movebatch migration not recorded in history")
	}
	if m.SyncCount != 2 || len(m.Cutovers) != 1 || m.State != "completed" {
		t.Fatalf("unexpected movebatch history: syncs=%d cutovers=%d state=%s", m.SyncCount, len(m.Cutovers), m.State)
	}
	if m.Syncs[0].Kind != "initial" || m.Syncs[1].Kind != "cutover" {
		t.Fatalf("unexpected sync kinds: %s, %s", m.Syncs[0].Kind, m.Syncs[1].Kind)
	}
	if len(m.Cutovers[0].Phases) != 4 || m.Cutovers[0].Phases[3].Status != "done" {
		t.Fatalf("unexpected cutover phases: %+v", m.Cutovers[0].Phases)
	}
}

type mhFakeFileEngine struct {
	advance func(time.Duration)
}

func (e *mhFakeFileEngine) Engine(ctx context.Context, j ffJob, mode string, plan []byte, c ffCreds, line func(string)) ([]byte, int, error) {
	for _, it := range j.Items {
		line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"copying"}`)
		e.advance(40 * time.Second)
		if mode == "Sync" {
			line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"succeeded"}`)
		} else {
			line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"succeeded"}`)
			line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"sharing"}`)
			e.advance(5 * time.Second)
			line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"verifying"}`)
			e.advance(10 * time.Second)
			line(`@@MIGRATE@@{"event":"share","share":"` + it.Name + `","status":"done"}`)
		}
	}
	res := ffEngineResult{}
	for _, it := range j.Items {
		st := "succeeded"
		if mode == "Cutover" {
			st = "done"
		}
		res.Shares = append(res.Shares, ffShareResult{
			Name:     it.Name,
			Status:   st,
			ExitCode: 1,
			Files:    []uint64{100, 15, 84, 0, 1, 0},
			Bytes:    []uint64{10 << 20, 2 << 20, 8 << 20, 0, 0, 0},
			Message:  st,
			Verify: &ffShareVerify{
				Result:      "warn",
				FailedTotal: 1,
				FailedFiles: []ffFailedFile{{Path: `E:\Shares\locked.tmp`, Code: 32, Error: "in use"}},
			},
		})
		if mode == "Cutover" {
			res.Created = append(res.Created, struct {
				Name       string   `json:"name"`
				DestName   string   `json:"destName"`
				DestPath   string   `json:"destPath"`
				NotApplied []string `json:"notApplied"`
			}{Name: it.Name, DestName: it.DestName, DestPath: it.DestPath})
			res.Verification = append(res.Verification, struct {
				Name      string `json:"name"`
				Verified  bool   `json:"verified"`
				Files     uint64 `json:"files"`
				Different uint64 `json:"different,omitempty"`
				Extra     uint64 `json:"extra,omitempty"`
				SharePath string `json:"sharePath,omitempty"`
				Reachable bool   `json:"reachable,omitempty"`
			}{Name: it.Name, Verified: true, Files: 100, Reachable: true})
		}
	}
	data, _ := json.Marshal(res)
	return data, 0, nil
}
func (e *mhFakeFileEngine) Failover(ctx context.Context, j ffJob, mode string, req map[string]any, c ffCreds) (map[string]any, error) {
	if mode == "Probe" {
		e.advance(5 * time.Second)
		return map[string]any{"answers": false}, nil
	}
	e.advance(15 * time.Second)
	return map[string]any{"ok": true}, nil
}
func (e *mhFakeFileEngine) DNSRead(server string, items []cxDNSItem) ([]cxDNSPreview, error) {
	return nil, nil
}
func (e *mhFakeFileEngine) DNSApply(server string, changes []cxDNSChange) ([]cxDNSChange, error) {
	return nil, nil
}

// 9d. ffRunner sync + failover onHistory recording with @@MIGRATE@@ timing extraction.
func TestMigrationHistoryFileJobHooksAndTracker(t *testing.T) {
	store := newMHStore(t.TempDir())
	var mu sync.Mutex
	cur := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	advance := func(d time.Duration) {
		mu.Lock()
		cur = cur.Add(d)
		mu.Unlock()
	}

	eng := &mhFakeFileEngine{advance: advance}
	runner := newFFRunner(filepath.Join(t.TempDir(), "file-jobs.json"), eng)
	runner.now = nowFn
	runner.onHistory = func(ev ffHistoryEvent) {
		mhRecordFileJob(store, ev, "FS-NEW")
	}
	job, err := runner.Save(ffJob{
		Name: "HR Folders", Source: "FS-OLD", Target: "FS-NEW", Minutes: 30,
		Failover: ffFailover{Shutdown: true},
		Items:    []ffItem{{Name: "HR", Share: "HR", Path: `D:\HR`, DestPath: `E:\HR`, DestName: "HR"}},
	}, &ffCreds{}, "FS-NEW")
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.RunSync(job.ID); err != nil {
		t.Fatalf("RunSync failed: %v", err)
	}

	m, ok := store.Get("files:" + job.ID)
	if !ok || m.SyncCount != 1 || len(m.Syncs[0].Drives) != 1 {
		t.Fatalf("file job sync not recorded: ok=%v m=%+v", ok, m)
	}
	mhAssertFloatClose(t, "folder CopySeconds from @@MIGRATE@@", m.Syncs[0].Drives[0].CopySeconds, 40, 0.01)
	if m.Syncs[0].Status != "warning" || len(m.Syncs[0].Errors) != 1 || len(m.Syncs[0].Errors[0].SampleFiles) != 1 {
		t.Fatalf("expected failed file sample captured: status=%s errs=%+v", m.Syncs[0].Status, m.Syncs[0].Errors)
	}

	// Exercise failover synchronously via runFailover.
	preview := ffPreview{
		Steps: []ffStep{
			{ID: "copy", Title: "Final copy and shares", State: "todo"},
			{ID: "shutdown", Title: "Shut down source", State: "todo"},
		},
	}
	runner.mu.Lock()
	if live := runner.findLocked(job.ID); live != nil {
		live.Steps = append([]ffStep(nil), preview.Steps...)
		live.StepsKind = "failover"
	}
	runner.mu.Unlock()
	runner.runFailover(context.Background(), job, ffCreds{}, preview)

	m, _ = store.Get("files:" + job.ID)
	if len(m.Cutovers) != 1 || m.Cutovers[0].Status != "done" || m.State != "completed" {
		t.Fatalf("file job failover not recorded: cutovers=%+v state=%s", m.Cutovers, m.State)
	}
	// Phase 1 = copy (40s), Phase 2 = shutdown (15s) + probe wait (5s) = 20s, Phase 3 = share (5s) + verify (10s) = 15s, Phase 4 = skipped (0s).
	mhAssertFloatClose(t, "failover phase1 copy", m.Cutovers[0].Phases[0].DurationSeconds, 40, 0.01)
	mhAssertFloatClose(t, "failover phase2 shutdown", m.Cutovers[0].Phases[1].DurationSeconds, 20, 0.01)
	mhAssertFloatClose(t, "failover phase3 share+verify", m.Cutovers[0].Phases[2].DurationSeconds, 15, 0.01)
	if m.Cutovers[0].Phases[3].Status != "skipped" {
		t.Fatalf("expected phase4 skipped, got %s", m.Cutovers[0].Phases[3].Status)
	}
}

// 9e. swapSystem and permRunOffline populate StartedAt and DurationSeconds in result JSON.
func TestMigrationHistorySwapSystemAndPermanentTimings(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)

	swapRoot := swapTestVolume(t, true)
	sRes := swapSystem(swapRoot, sfTestMarker, now, nil)
	if !sRes.OK || sRes.StartedAt.IsZero() || sRes.At.Before(sRes.StartedAt) || sRes.DurationSeconds <= 0 {
		t.Fatalf("swapSystem timing missing: %+v", sRes)
	}
	var diskSwap swapResult
	rawSwap, err := os.ReadFile(filepath.Join(swapRoot, vsStageFolderName, "swap-result.json"))
	if err != nil || json.Unmarshal(rawSwap, &diskSwap) != nil {
		t.Fatalf("swap-result.json unreadable: %v", err)
	}
	if diskSwap.StartedAt.IsZero() || diskSwap.DurationSeconds <= 0 {
		t.Fatalf("swap-result.json missing timing fields: %+v", diskSwap)
	}

	hostRoot, srcRoot := permTestSetupVolumes(t, true)
	ops := &fakePermOps{srcRoot: srcRoot}
	pRes := permRunOffline(hostRoot, permTestMarker, now, ops, nil)
	if !pRes.OK || pRes.StartedAt.IsZero() || pRes.At.Before(pRes.StartedAt) || pRes.DurationSeconds <= 0 {
		t.Fatalf("permRunOffline timing missing: %+v", pRes)
	}
	var diskPerm permResult
	rawPerm, err := os.ReadFile(filepath.Join(permDir(hostRoot), "permanent-result.json"))
	if err != nil || json.Unmarshal(rawPerm, &diskPerm) != nil {
		t.Fatalf("permanent-result.json unreadable: %v", err)
	}
	if diskPerm.StartedAt.IsZero() || diskPerm.DurationSeconds <= 0 {
		t.Fatalf("permanent-result.json missing timing fields: %+v", diskPerm)
	}
}

// 9f. Concurrent mhStore reads and writes under -race.
func TestMigrationHistoryConcurrentAccessRace(t *testing.T) {
	store := newMHStore(t.TempDir())
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		worker := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			meta := mhMigrationMeta{
				ID:     fmt.Sprintf("job:ag%d|job%d", worker, worker),
				Kind:   "livetarget",
				Name:   fmt.Sprintf("SRV%d", worker),
				Source: fmt.Sprintf("SRV%d", worker),
				Method: "files",
			}
			for i := 0; i < 10; i++ {
				st := t0.Add(time.Duration(worker*100+i) * time.Minute)
				_ = store.RecordSyncDrive(meta, fmt.Sprintf("b-%d-%d", worker, i), "sync", "scheduled", mhDriveSync{
					Key: "C:", StartedAt: st, FinishedAt: st.Add(10 * time.Second), DurationSeconds: 10, Status: "ok",
				}, nil)
				_ = store.List()
				_, _ = store.Get(meta.ID)
				_, _ = store.Find("", "", "", "", "", meta.Source)
				_ = store.Summary()
			}
			_ = store.RecordCutover(meta, mhCutoverRun{
				DedupeKey:       fmt.Sprintf("cut-%d", worker),
				StartedAt:       t0.Add(time.Hour),
				FinishedAt:      t0.Add(time.Hour + time.Minute),
				DurationSeconds: 60,
				Status:          "done",
			})
		}()
	}
	wg.Wait()

	sum := store.Summary()
	if sum.TotalMigrations != 6 || sum.TotalSyncs != 60 || sum.Completed != 6 {
		t.Fatalf("concurrent summary unexpected: %+v", sum)
	}
}

// 9g. replAgent populates per-disk timings, RecentRounds, cutover final round, and deep-copies in viewLocked.
func TestMigrationHistoryReplAgentRecentRoundsAndCutover(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.StopServices = []string{"MSSQLSERVER"}
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID

	// Round 1 (initial)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if len(view.Status.RecentRounds) != 1 {
		t.Fatalf("expected 1 recent round, got %d", len(view.Status.RecentRounds))
	}
	r0 := view.Status.RecentRounds[0]
	if r0.Seq != 1 || r0.Kind != "initial" || r0.Status != "ok" || len(r0.Disks) != 2 {
		t.Fatalf("unexpected initial round record: %+v", r0)
	}
	if r0.Disks[0].StartedAt.IsZero() || r0.Disks[0].FinishedAt.IsZero() || r0.Disks[0].DurationSeconds <= 0 {
		t.Fatalf("expected disk timing populated: %+v", r0.Disks[0])
	}

	// Verify viewLocked deep-copies RecentRounds and nested Disks.
	origTarget := r0.Disks[0].Target
	view.Status.RecentRounds[0].Disks[0].Target = "MUTATED"
	view2 := agent.Jobs()[0]
	if view2.Status.RecentRounds[0].Disks[0].Target != origTarget {
		t.Fatal("viewLocked did not deep-copy RecentRounds.Disks")
	}

	// Cutover round (final, verified)
	clock.Add(time.Minute)
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.State != replStateCutDone {
		t.Fatalf("cutover did not finish: %+v", view.Status)
	}
	if len(view.Status.RecentRounds) != 2 {
		t.Fatalf("expected 2 recent rounds after cutover, got %d", len(view.Status.RecentRounds))
	}
	cutRec := view.Status.RecentRounds[1]
	if !cutRec.Final || cutRec.Kind != "cutover" || cutRec.CutoverAttempt != 1 || len(cutRec.Disks) != 2 {
		t.Fatalf("unexpected cutover round record: %+v", cutRec)
	}
	if !cutRec.Disks[0].Verified || cutRec.Disks[0].VerifySeconds <= 0 {
		t.Fatalf("expected verified cutover disk with VerifySeconds > 0: %+v", cutRec.Disks[0])
	}

	// Ingest the real agent's view into mhStore via mhIngestReplLive.
	store := newMHStore(t.TempDir())
	mhIngestReplLive(store, replAgentRecord{ID: "ag-real", Name: "APP01"}, nil, &replAgentLive{
		Reachable: true,
		Computer:  "APP01",
		Jobs:      []replJobView{view},
	})
	m, ok := store.Get("job:ag-real|" + id)
	if !ok || m.SyncCount != 2 || len(m.Cutovers) != 1 || m.State != "completed" {
		t.Fatalf("ingested agent history mismatch: ok=%v m=%+v", ok, m)
	}
}

// 10. Fix 1 regression: fresh mhStore with pre-existing backfill sources hammered concurrently under -race.
func TestMigrationHistoryEnsureLoadedBackfillRace(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

	writeJSONFile := func(rel string, v any) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	writeJSONFile("VMware/migration-plans.json", []*mbPlan{{
		ID: "plan-race", Name: "Prod Plan", Server: "esx01.lab.local", Created: t0,
		Settings: mbSettings{Node: "HV01"},
		VMs: []*mbVM{{
			ID: "vm-race", Name: "DB01", State: mbReady, Seeded: true, Rounds: 2,
			LastSync: t0.Add(2 * time.Minute), LastSeconds: 120,
			LastRead: 100 << 20, LastWritten: 50 << 20,
			LastVia: "vddk", Disks: []string{`D:\Copies\DB01\disk0.vhdx`},
		}},
	}})
	writeJSONFile("Replication/volsync.json", vsPlan{
		Source: "FILES01",
		Agent:  "ag-race",
		Job:    "job-race",
		Pairs: []vsPair{{
			Letter: "D", Label: "Data", Dest: `D:\`, State: "done",
			StartedAt: t0, LastPass: t0.Add(time.Minute), LastOK: t0.Add(time.Minute),
			LastDurationSeconds: 60, UsedBytes: 10 << 30,
		}},
	})

	store := newMHStore(root)
	var wg sync.WaitGroup
	startCh := make(chan struct{})
	for g := 0; g < 8; g++ {
		worker := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startCh
			meta := mhMigrationMeta{
				ID:     fmt.Sprintf("job:ag-race|live-%d", worker),
				Kind:   "livetarget",
				Name:   fmt.Sprintf("SRV-%d", worker),
				Source: fmt.Sprintf("SRV-%d", worker),
				Method: "files",
			}
			backfillPlanMeta := mhMigrationMeta{ID: "plan:plan-race|vm-race", Kind: "vmplan", Name: "DB01", Source: "esx01.lab.local", Target: "HV01", PlanID: "plan-race", VMID: "vm-race"}
			backfillVolMeta := mhMigrationMeta{ID: "job:ag-race|job-race", Kind: "livetarget", Name: "FILES01", Source: "FILES01", AgentID: "ag-race", JobID: "job-race", Method: "files"}
			for i := 0; i < 6; i++ {
				st := t0.Add(time.Duration(worker*20+i+5) * time.Minute)
				switch i % 3 {
				case 0:
					_ = store.RecordSync(backfillPlanMeta, mhSyncRun{
						DedupeKey: fmt.Sprintf("race-plan-%d-%d", worker, i),
						Kind:      "sync", Trigger: "scheduled",
						StartedAt: st, FinishedAt: st.Add(15 * time.Second), DurationSeconds: 15, Status: "ok",
					})
				case 1:
					_ = store.RecordSyncDrive(backfillVolMeta, fmt.Sprintf("race-vol-%d-%d", worker, i), "sync", "scheduled", mhDriveSync{
						Key: "D:", StartedAt: st, FinishedAt: st.Add(12 * time.Second), DurationSeconds: 12, Status: "ok",
					}, nil)
				default:
					_ = store.RecordSync(meta, mhSyncRun{
						DedupeKey: fmt.Sprintf("race-sync-%d-%d", worker, i),
						Kind:      "sync", Trigger: "scheduled",
						StartedAt: st, FinishedAt: st.Add(15 * time.Second), DurationSeconds: 15, Status: "ok",
					})
				}
				_ = store.List()
				_, _ = store.Get("plan:plan-race|vm-race")
				_, _ = store.Get("job:ag-race|job-race")
			}
		}()
	}
	close(startCh)
	wg.Wait()

	reloaded := newMHStore(root)
	if m, ok := reloaded.Get("plan:plan-race|vm-race"); !ok || m.SyncCount < 17 {
		t.Fatalf("backfilled VMware plan unexpected after concurrent ensureLoaded: ok=%v syncCount=%d", ok, m.SyncCount)
	}
	if m, ok := reloaded.Get("job:ag-race|job-race"); !ok || m.SyncCount < 17 {
		t.Fatalf("backfilled volsync record unexpected after concurrent ensureLoaded: ok=%v syncCount=%d", ok, m.SyncCount)
	}
	if sum := reloaded.Summary(); sum.TotalMigrations != 10 {
		t.Fatalf("expected 10 migrations (2 backfilled + 8 live), got %+v", sum)
	}
}

// 11. Fix 2 regression: sub-1KB scan-dominated deltas must not corrupt MedianRateBps.
func TestMigrationHistoryMedianRateSkipsSub1KBDeltas(t *testing.T) {
	store := newMHStore(t.TempDir())
	meta := mhMigrationMeta{ID: "job:ag-rate|j-rate", Kind: "livetarget", Name: "RATE01", Source: "RATE01", Method: "files"}
	t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	// Two normal transfers at 80 MB/s.
	const wantRate = 80 * 1024 * 1024
	for i := 0; i < 2; i++ {
		st := t0.Add(time.Duration(i*30) * time.Minute)
		if err := store.RecordSync(meta, mhSyncRun{
			DedupeKey: fmt.Sprintf("bulk-%d", i),
			Kind:      "sync", Trigger: "scheduled", Status: "ok",
			StartedAt: st, FinishedAt: st.Add(5 * time.Second), DurationSeconds: 5,
			BytesTransferred: 5 * wantRate,
			Drives: []mhDriveSync{{
				Key: "D:", StartedAt: st, FinishedAt: st.Add(5 * time.Second),
				DurationSeconds: 5, BytesTransferred: 5 * wantRate, Status: "ok",
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Five tiny scan-dominated Robocopy deltas (200 bytes in 120s -> ~1.67 B/s).
	for i := 0; i < 5; i++ {
		st := t0.Add(time.Duration(2+i) * time.Hour)
		if err := store.RecordSync(meta, mhSyncRun{
			DedupeKey: fmt.Sprintf("tiny-%d", i),
			Kind:      "sync", Trigger: "scheduled", Status: "ok",
			StartedAt: st, FinishedAt: st.Add(120 * time.Second), DurationSeconds: 120,
			BytesTransferred: 200,
			Drives: []mhDriveSync{{
				Key: "D:", StartedAt: st, FinishedAt: st.Add(120 * time.Second),
				DurationSeconds: 120, BytesTransferred: 200, Status: "ok",
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Separate drive with explicit RateBps and omitted (0) byte counters must still be accepted.
	if err := store.RecordSync(meta, mhSyncRun{
		DedupeKey: "explicit-rate-e",
		Kind:      "sync", Trigger: "scheduled", Status: "ok",
		StartedAt: t0.Add(10 * time.Hour), FinishedAt: t0.Add(10*time.Hour + 10*time.Second), DurationSeconds: 10,
		Drives: []mhDriveSync{{
			Key: "E:", StartedAt: t0.Add(10 * time.Hour), FinishedAt: t0.Add(10*time.Hour + 10*time.Second),
			DurationSeconds: 10, RateBps: 50 * 1024 * 1024, Status: "ok",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	m, ok := store.Get(meta.ID)
	if !ok {
		t.Fatal("migration missing")
	}
	var dRate, eRate float64
	for _, d := range m.Drives {
		if d.Key == "D:" {
			dRate = d.MedianRateBps
		}
		if d.Key == "E:" {
			eRate = d.MedianRateBps
		}
	}
	mhAssertFloatClose(t, "D: MedianRateBps unskewed by sub-1KB deltas", dRate, wantRate, 1.0)
	mhAssertFloatClose(t, "E: explicit RateBps with zero byte counters preserved", eRate, 50*1024*1024, 1.0)
}

// 12. Fix 3 regression: mhCleanText sanitizes invalid CP1252 UTF-8 without catastrophic truncation.
func TestMigrationHistoryCleanTextInvalidUTF8(t *testing.T) {
	// Short invalid CP1252 byte (0xDC = German 'Ü'): valid UTF-8 in memory & reload-identical.
	shortRaw := "Kopieren fehlgeschlagen: C:\\\xdcber\\file.txt"
	shortClean := mhCleanText(shortRaw, mhMaxTextLen)
	if !utf8.ValidString(shortClean) {
		t.Fatalf("short mhCleanText returned invalid UTF-8: %x", shortClean)
	}
	if !strings.Contains(shortClean, "\ufffdber") {
		t.Fatalf("expected replacement rune in short clean text, got %q", shortClean)
	}

	// Long (>400B) error with early CP1252 0xDC byte must preserve ~400 bytes, not truncate to 15 bytes.
	longRaw := "Error on C:\\\xdcber\\dir: " + strings.Repeat("important diagnostic detail ", 20)
	longClean := mhCleanText(longRaw, mhMaxTextLen)
	if !utf8.ValidString(longClean) {
		t.Fatalf("long mhCleanText returned invalid UTF-8")
	}
	if len(longClean) < 380 || !strings.HasSuffix(longClean, "...") {
		t.Fatalf("long invalid-UTF8 error catastrophically truncated: len=%d val=%q", len(longClean), longClean)
	}

	// Invalid byte at index 0 must also preserve diagnostic payload.
	leadBad := "\xdc" + strings.Repeat("diagnostic payload text ", 20)
	leadClean := mhCleanText(leadBad, mhMaxTextLen)
	if !utf8.ValidString(leadClean) || len(leadClean) < 380 {
		t.Fatalf("leading invalid-UTF8 error truncated: len=%d val=%q", len(leadClean), leadClean)
	}

	// Verify round-trip equality between in-memory and disk reload on a store sync.
	root := t.TempDir()
	store := newMHStore(root)
	meta := mhMigrationMeta{ID: "job:utf8|j1", Kind: "livetarget", Name: "UTF8", Source: "UTF8"}
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	run := mhSyncRun{
		DedupeKey: "utf8-run", Kind: "sync", Trigger: "scheduled", Status: "failed",
		StartedAt: t0, FinishedAt: t0.Add(10 * time.Second), DurationSeconds: 10,
		Errors: []mhError{{At: t0, Scope: "file", Drive: "C:", Message: shortRaw, Detail: longRaw}},
	}
	if err := store.RecordSync(meta, run); err != nil {
		t.Fatal(err)
	}
	inMem, _ := store.Get(meta.ID)
	reloaded := newMHStore(root)
	fromDisk, _ := reloaded.Get(meta.ID)
	if !mhEqualSyncRun(inMem.Syncs[0], fromDisk.Syncs[0]) {
		t.Fatalf("in-memory and reloaded UTF-8 sync diverged:\nmem=%+v\ndisk=%+v", inMem.Syncs[0], fromDisk.Syncs[0])
	}
}

// 13. Fix 4 regression: lcRunner.BeginFailover clears stale r.source & mhRecordLiveCut preserves existing Name/Method.
func TestMigrationHistoryLiveCutBeginFailoverSourceAndMetadataPreserved(t *testing.T) {
	store := newMHStore(t.TempDir())
	t0 := time.Date(2026, 12, 10, 13, 0, 0, 0, time.UTC)

	// Pre-populate existing migration for Server B with friendly Name "SQL01" and Method "vhdx".
	if err := store.UpsertMigration(mhMigrationMeta{
		ID:      "job:agB|jobB",
		Kind:    "agent",
		Name:    "SQL01",
		Source:  "SQL01",
		AgentID: "agB",
		JobID:   "jobB",
		Method:  "vhdx",
		State:   "active",
	}); err != nil {
		t.Fatal(err)
	}

	var cur time.Time
	var runner lcRunner
	var capturedEvents []lcHistoryEvent
	runner.onHistory = func(ev lcHistoryEvent) {
		capturedEvents = append(capturedEvents, ev)
		mhRecordLiveCut(store, ev)
	}

	// First run Begin() for SERVER-A on this singleton runner.
	cur = t0
	planA := &vsPlan{Source: "SERVER-A", SystemMethod: "files"}
	if err := runner.Begin("agA", "jobA", planA, cur); err != nil {
		t.Fatal(err)
	}
	runner.Run(&lcFake{}, func(string) {}, func() time.Time { cur = cur.Add(10 * time.Second); return cur })

	// Now run BeginFailover() for agB/jobB on the SAME lcRunner.
	capturedEvents = nil
	cur = t0.Add(time.Hour)
	if err := runner.BeginFailover("agB", "jobB", true, cur); err != nil {
		t.Fatal(err)
	}
	runner.Run(&lcFake{}, func(string) {}, func() time.Time { cur = cur.Add(15 * time.Second); return cur })

	if len(capturedEvents) == 0 {
		t.Fatal("expected failover history events")
	}
	for _, ev := range capturedEvents {
		if ev.Source != "" {
			t.Fatalf("BeginFailover leaked stale r.source=%q from prior Begin()", ev.Source)
		}
	}

	mB, ok := store.Get("job:agB|jobB")
	if !ok {
		t.Fatal("missing job:agB|jobB")
	}
	if mB.Source == "SERVER-A" || mB.Name != "SQL01" || mB.Method != "vhdx" {
		t.Fatalf("failover corrupted existing migration metadata: Name=%q Source=%q Method=%q", mB.Name, mB.Source, mB.Method)
	}
	if len(mB.Cutovers) != 1 || mB.Cutovers[0].Mode != "failover" {
		t.Fatalf("expected 1 failover cutover with Mode=failover, got %+v", mB.Cutovers)
	}
}

// 14. Fix 5 regression: mhParseRobocopyLog catches Dirs.Failed > 0 and omits transient retried errors on ok runs.
func TestMigrationHistoryRobocopyDirFailureAndTransientRetry(t *testing.T) {
	fin := time.Date(2026, 12, 10, 15, 5, 0, 0, time.UTC)

	// French Robocopy log with Dirs.Failed = 1, Files.Failed = 0, Files.Copied = 25, ERREUR 5.
	frenchDirFail := strings.Join([]string{
		`  Source : \\FR-DIRFAIL\F$\`,
		`    Dest : F:\`,
		`2026/12/10 15:00:00 ERREUR 5 (0x00000005) Analyse du répertoire source \\FR-DIRFAIL\F$\Restricted\`,
		"Accès refusé.",
		"               Total    Copié   Ignoré Discordance     ÉCHEC    Extras",
		"      Rép. :      80         4        75         0         1         0",
		"  Fichiers :    3000        25      2975         0         0         0",
		"    Octets :  100000     25000     75000         0         0         0",
		"    Heures : 0:02:00   0:00:30                       0:00:00   0:01:30",
	}, "\r\n")
	parsed, ok := mhParseRobocopyLog(frenchDirFail, "F", fin)
	if !ok {
		t.Fatal("expected French Robocopy log to parse")
	}
	if parsed.status == "ok" {
		t.Fatalf("expected non-ok status for Dirs.Failed=1, got %q", parsed.status)
	}
	if parsed.status != "warning" {
		t.Fatalf("expected warning status when filesCopied=25 and dirsFailed=1, got %q", parsed.status)
	}
	if parsed.errorSummary == "" || len(parsed.errors) != 1 || parsed.errors[0].Code != "5" {
		t.Fatalf("expected ERREUR 5 captured with errorSummary, got summary=%q errs=%+v", parsed.errorSummary, parsed.errors)
	}

	// Directory failure with 0 copied files -> status == "failed".
	dirFailZeroCopied := strings.Join([]string{
		`  Source : \\FR-DIRFAIL\G$\`,
		`    Dest : G:\`,
		`2026/12/10 15:00:00 ERREUR 5 (0x00000005) Analyse du répertoire source \\FR-DIRFAIL\G$\Locked\`,
		"      Rép. :       1         0         0         0         1         0",
		"  Fichiers :       0         0         0         0         0         0",
		"    Octets :       0         0         0         0         0         0",
		"    Heures : 0:00:05   0:00:00                       0:00:00   0:00:05",
	}, "\r\n")
	parsedFail, ok := mhParseRobocopyLog(dirFailZeroCopied, "G", fin)
	if !ok || parsedFail.status != "failed" || parsedFail.errorSummary == "" {
		t.Fatalf("expected failed status and errorSummary for 0-copied dir fail, got ok=%v parsed=%+v", ok, parsedFail)
	}

	// Transient retry-recovered error in lastSection (Dirs.Failed=0, Files.Failed=0) -> status "ok" and NO errors attached.
	recoveredLog := strings.Join([]string{
		`  Source : \\OK-SRV\H$\`,
		`    Dest : H:\`,
		`2026/12/10 15:00:00 ERROR 32 (0x00000020) Copying File \\OK-SRV\H$\temp.dat`,
		"Waiting 30 seconds... Retrying...",
		"    Dirs :        10         0        10         0         0         0",
		"   Files :       100         5        95         0         0         0",
		"   Bytes :     50000      5000     45000         0         0         0",
		"   Times :   0:01:00   0:00:10                       0:00:00   0:00:50",
	}, "\r\n")
	parsedOK, ok := mhParseRobocopyLog(recoveredLog, "H", fin)
	if !ok || parsedOK.status != "ok" || parsedOK.errorSummary != "" || len(parsedOK.errors) != 0 {
		t.Fatalf("transient retried error must not attach to ok pass: ok=%v parsed=%+v", ok, parsedOK)
	}
}

// 15. Fix 6 regression: sharing failure after copy succeeded preserves CopyDur and attributes failure to Phase 3.
func TestMigrationHistoryFileJobSharingFailurePhase3Attribution(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	cur := t0
	tracker := newFFRunTracker(func() time.Time { return cur })
	wrap := tracker.Wrap(nil)

	wrap(`@@MIGRATE@@{"event":"share","share":"HR","status":"copying"}`)
	cur = t0.Add(30 * time.Second)
	wrap(`@@MIGRATE@@{"event":"share","share":"HR","status":"succeeded"}`)
	wrap(`@@MIGRATE@@{"event":"share","share":"HR","status":"sharing"}`)
	cur = t0.Add(42 * time.Second)
	wrap(`@@MIGRATE@@{"event":"share","share":"HR","status":"failed","message":"New-SmbShare failed: duplicate share"}`)

	timings := tracker.Snapshot()
	st, ok := timings["hr"]
	if !ok {
		t.Fatal("missing hr share timing")
	}
	mhAssertFloatClose(t, "CopyDur preserved at 30s", st.CopyEnd.Sub(st.CopyStart).Seconds(), 30, 0.01)
	mhAssertFloatClose(t, "ShareDur captured at 12s", st.ShareEnd.Sub(st.ShareStart).Seconds(), 12, 0.01)

	store := newMHStore(t.TempDir())
	mhRecordFileJob(store, ffHistoryEvent{
		Kind: "failover",
		Job: ffJob{
			ID: "fj-sharefail", Name: "HR Share", Source: "FS-OLD", Target: "FS-NEW",
			Items: []ffItem{{Name: "HR", Share: "HR", DestPath: `E:\HR`, DestName: "HR"}},
		},
		StartedAt:  t0,
		FinishedAt: t0.Add(42 * time.Second),
		Status:     "failed",
		Error:      "New-SmbShare failed: duplicate share",
		HasResult:  true,
		Result: ffEngineResult{
			Failed: true,
			Shares: []ffShareResult{{Name: "HR", Status: "succeeded", Files: []uint64{10, 2, 8, 0, 0, 0}, Bytes: []uint64{4096, 2048, 2048, 0, 0, 0}}},
		},
		Timings: timings,
		Steps: []ffStep{
			{ID: "copy", Title: "Final copy and shares", State: "failed", StartedAt: t0, At: t0.Add(42 * time.Second), DurationSeconds: 42, Message: "New-SmbShare failed"},
		},
	}, "FS-NEW")

	m, ok := store.Get("files:fj-sharefail")
	if !ok || len(m.Cutovers) != 1 {
		t.Fatalf("expected 1 failover cutover, got ok=%v m=%+v", ok, m)
	}
	phases := m.Cutovers[0].Phases
	if phases[0].Status != "done" {
		t.Fatalf("Phase 1 (final_copy_source) must stay done when failure happened in sharing, got %q", phases[0].Status)
	}
	mhAssertFloatClose(t, "Phase 1 copy duration", phases[0].DurationSeconds, 30, 0.01)
	if phases[2].Status != "failed" {
		t.Fatalf("Phase 3 (final_copy_destination) must be failed, got %q", phases[2].Status)
	}
	mhAssertFloatClose(t, "Phase 3 share failure duration", phases[2].DurationSeconds, 12, 0.01)
}

// 16. Fix 7 regression: coalescing persists on UpsertMigration, dedupes sync/cutover IDs, and preserves PrunedLastSyncAt/PrunedLastOKAt.
func TestMigrationHistoryCoalescePersistsAndDedupesIDs(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	prunedSyncAt := t0.Add(-2 * time.Hour)
	prunedOKAt := t0.Add(-3 * time.Hour)

	// Seed disk directly with two separate migrations: volsync:coal (sync-1, cut-1) and job:ag1|j1 (sync-1, cut-1).
	initial := mhFile{
		Version:   mhSchemaVersion,
		UpdatedAt: t0,
		Migrations: []mhMigration{
			{
				ID: "job:ag1|j1", Kind: "livetarget", Name: "COAL", Source: "COAL", AgentID: "ag1", JobID: "j1", Method: "files", State: "active",
				NextSeq: 1,
				Drives:  []mhDriveSummary{{Key: "C:", PrunedSyncCount: 2, PrunedLastSyncAt: t0.Add(-5 * time.Hour), PrunedLastOKAt: t0.Add(-5 * time.Hour)}},
				Syncs: []mhSyncRun{{
					ID: "sync-1", DedupeKey: "job-sync-1", Seq: 1, Kind: "initial", Trigger: "scheduled",
					StartedAt: t0, FinishedAt: t0.Add(30 * time.Second), DurationSeconds: 30, Status: "ok",
				}},
				Cutovers: []mhCutoverRun{{
					ID: "cut-1", DedupeKey: "job-cut-1", StartedAt: t0.Add(time.Minute), FinishedAt: t0.Add(2 * time.Minute), DurationSeconds: 60, Status: "failed",
				}},
			},
			{
				ID: "volsync:coal", Kind: "livetarget", Name: "COAL", Source: "COAL", Method: "files", State: "active",
				NextSeq: 1,
				Drives:  []mhDriveSummary{{Key: "C:", PrunedSyncCount: 3, PrunedLastSyncAt: prunedSyncAt, PrunedLastOKAt: prunedOKAt}},
				Syncs: []mhSyncRun{{
					ID: "sync-1", DedupeKey: "vol-sync-1", Seq: 1, Kind: "sync", Trigger: "scheduled",
					StartedAt: t0.Add(5 * time.Minute), FinishedAt: t0.Add(6 * time.Minute), DurationSeconds: 60, Status: "ok",
				}},
				Cutovers: []mhCutoverRun{{
					ID: "cut-1", DedupeKey: "vol-cut-1", StartedAt: t0.Add(10 * time.Minute), FinishedAt: t0.Add(11 * time.Minute), DurationSeconds: 60, Status: "done",
				}},
			},
		},
	}
	raw, err := json.MarshalIndent(initial, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	histPath := filepath.Join(root, "History", "migration-history.json")
	if err := os.MkdirAll(filepath.Dir(histPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(histPath, raw, 0600); err != nil {
		t.Fatal(err)
	}

	store := newMHStore(root)
	// UpsertMigration with identical metadata to job:ag1|j1 — ONLY coalescing changes f.Migrations.
	if err := store.UpsertMigration(mhMigrationMeta{
		ID: "job:ag1|j1", Kind: "livetarget", Name: "COAL", Source: "COAL", AgentID: "ag1", JobID: "j1", Method: "files", State: "active",
	}); err != nil {
		t.Fatal(err)
	}

	// Reload fresh store from disk to verify coalescing was persisted!
	reloaded := newMHStore(root)
	migs := reloaded.List()
	if len(migs) != 1 || migs[0].ID != "job:ag1|j1" {
		t.Fatalf("coalescing did not persist single job:ag1|j1 migration: %+v", migs)
	}
	m := migs[0]
	if len(m.Syncs) != 2 || m.Syncs[0].ID == m.Syncs[1].ID {
		t.Fatalf("expected 2 unique sync IDs after coalesce, got %+v", m.Syncs)
	}
	if len(m.Cutovers) != 2 || m.Cutovers[0].ID == m.Cutovers[1].ID {
		t.Fatalf("expected 2 unique cutover IDs after coalesce, got %+v", m.Cutovers)
	}
	if len(m.Drives) != 1 || !m.Drives[0].PrunedLastSyncAt.Equal(prunedSyncAt) || !m.Drives[0].PrunedLastOKAt.Equal(prunedOKAt) {
		t.Fatalf("pruned drive timestamps lost in merge: %+v", m.Drives)
	}
}

// 17. Fix 8 regression: post-backfill identical live poll performs ZERO disk writes for both 3.5.61 and <=3.5.60 agents.
func TestMigrationHistoryPostBackfillIdenticalPollZeroDiskWrites(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)

	newJob := replJobView{
		Spec: replJobSpec{ID: "j-new", Name: "SQL3561", Receiver: replReceiverLink{Address: "HV01:44391"}},
		Status: replJobStatus{
			State:         replStateCutDone,
			Rounds:        2,
			InitialCopyAt: t0,
			LastStart:     t0.Add(time.Hour),
			LastEnd:       t0.Add(time.Hour + 40*time.Second),
			LastDuration:  40,
			CutoverAt:     t0.Add(time.Hour + 40*time.Second),
			RecentRounds: []replRoundRecord{
				{
					Seq: 1, Round: 1, Kind: "initial", Status: "ok",
					StartedAt: t0, FinishedAt: t0.Add(100 * time.Second), DurationSeconds: 100,
					Read: 200 << 20, Sent: 150 << 20,
				},
				{
					Seq: 2, Round: 2, Kind: "cutover", Status: "ok", Final: true, CutoverAttempt: 1, StopServicesSeconds: 8,
					StartedAt: t0.Add(time.Hour), FinishedAt: t0.Add(time.Hour + 40*time.Second), DurationSeconds: 40,
					Read: 50 << 20, Sent: 20 << 20,
				},
			},
		},
	}
	oldJob := replJobView{
		Spec: replJobSpec{ID: "j-old", Name: "OLD3560", Receiver: replReceiverLink{Address: "HV01:44391"}},
		Status: replJobStatus{
			State:         replStateCutDone,
			Rounds:        3,
			InitialCopyAt: t0,
			LastStart:     t0.Add(2 * time.Hour),
			LastEnd:       t0.Add(2*time.Hour + 30*time.Second),
			LastDuration:  30,
			LastRead:      60 << 20,
			LastSent:      30 << 20,
			CutoverAt:     t0.Add(2*time.Hour + 30*time.Second),
		},
	}

	liveNew := &replAgentLive{Reachable: true, Version: "3.5.61", Computer: "SQL3561", Platform: "windows", Jobs: []replJobView{newJob}}
	liveOld := &replAgentLive{Reachable: true, Version: "3.5.60", Computer: "OLD3560", Platform: "windows", Jobs: []replJobView{oldJob}}

	replDir := filepath.Join(root, "Replication")
	if err := os.MkdirAll(replDir, 0700); err != nil {
		t.Fatal(err)
	}
	liveRaw, _ := json.MarshalIndent(map[string]*replAgentLive{"ag-new": liveNew, "ag-old": liveOld}, "", "  ")
	if err := os.WriteFile(filepath.Join(replDir, "agents-live.json"), liveRaw, 0600); err != nil {
		t.Fatal(err)
	}
	agentsRaw, _ := json.MarshalIndent(map[string]any{
		"agents": []map[string]any{
			{"id": "ag-new", "name": "SQL3561", "address": "sql3561:44390"},
			{"id": "ag-old", "name": "OLD3560", "address": "old3560:44390"},
		},
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(replDir, "agents.json"), agentsRaw, 0600); err != nil {
		t.Fatal(err)
	}

	// First load runs backfill and persists History/migration-history.json.
	store := newMHStore(root)
	if len(store.List()) != 2 {
		t.Fatalf("expected 2 backfilled migrations, got %d", len(store.List()))
	}

	// Backdate mtime to 2025-01-01.
	past := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(store.Path(), past, past); err != nil {
		t.Fatal(err)
	}

	// 1) Identical replConsole.RefreshOne for both 3.5.61 and <=3.5.60 agents.
	console, err := newReplConsole(filepath.Join(replDir, "agents.json"), replTestSeal, replTestSeal)
	if err != nil {
		t.Fatal(err)
	}
	console.agents = []*replAgentRecord{
		{ID: "ag-new", Name: "SQL3561", Address: "sql3561:44390", key: "k1"},
		{ID: "ag-old", Name: "OLD3560", Address: "old3560:44390", key: "k2"},
	}
	console.newClient = func(rec *replAgentRecord) (replAgentAPI, error) {
		if rec.ID == "ag-new" {
			return &mhFakeReplAPI{
				hello: replAgentHello{Version: "3.5.61", Computer: "SQL3561", Platform: "windows"},
				jobs:  replAgentJobs{Jobs: []replJobView{newJob}},
			}, nil
		}
		return &mhFakeReplAPI{
			hello: replAgentHello{Version: "3.5.60", Computer: "OLD3560", Platform: "windows"},
			jobs:  replAgentJobs{Jobs: []replJobView{oldJob}},
		}, nil
	}
	console.onHistory = func(agent replAgentRecord, prev, cur *replAgentLive) {
		mhIngestReplLive(store, agent, prev, cur)
	}
	ctx := context.Background()
	console.RefreshOne(ctx, "ag-new")
	console.RefreshOne(ctx, "ag-old")

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().UTC().Equal(past) {
		t.Fatalf("RefreshOne rewrote migration-history.json after identical backfill: mtime %v != %v", info.ModTime().UTC(), past)
	}

	// 2) Direct mhIngestReplLive with prev == nil for both agents -> still ZERO disk writes.
	mhIngestReplLive(store, replAgentRecord{ID: "ag-new", Name: "SQL3561", Address: "sql3561:44390"}, nil, liveNew)
	mhIngestReplLive(store, replAgentRecord{ID: "ag-old", Name: "OLD3560", Address: "old3560:44390"}, nil, liveOld)

	info, err = os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().UTC().Equal(past) {
		t.Fatalf("mhIngestReplLive(prev=nil) rewrote migration-history.json after identical backfill: mtime %v != %v", info.ModTime().UTC(), past)
	}
}

// 18. Fix 9 regression: Backfill() twice on timestamp-less failed file-jobs and legacy shares stays idempotent (count == 1).
func TestMigrationHistoryBackfillZeroTimestampIdempotency(t *testing.T) {
	root := t.TempDir()
	writeFile := func(rel string, v any) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.MarshalIndent(v, "", "  ")
		if err := os.WriteFile(full, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	writeFile("FileJobs/file-jobs.json", map[string]any{
		"jobs": []ffJob{{
			ID:            "fj-fail",
			Name:          "Legacy Fail",
			Source:        "FS-OLD",
			Target:        "FS-NEW",
			FailoverError: "share creation failed",
		}},
	})
	writeFile("Migrations/LEGACY/state.json", mhBackfillMigrateSaved{
		Source: "LEGACY",
		Plan: []mhBackfillMigrateShare{{
			Name: "Docs", DestName: "Docs", DestPath: `D:\Docs`,
			Status: "copied", PreviouslySynced: true,
		}},
	})

	cur := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	store := newMHStore(root)
	store.now = func() time.Time { return cur }

	// First lazy load triggers backfill at T1.
	if len(store.List()) != 2 {
		t.Fatalf("expected 2 backfilled migrations, got %d", len(store.List()))
	}
	past := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(store.Path(), past, past); err != nil {
		t.Fatal(err)
	}

	// Second Backfill() 5 minutes later must produce ZERO duplicates and ZERO disk rewrites.
	cur = cur.Add(5 * time.Minute)
	if err := store.Backfill(); err != nil {
		t.Fatal(err)
	}
	mFJ, ok := store.Get("files:fj-fail")
	if !ok || len(mFJ.Cutovers) != 1 {
		t.Fatalf("expected exactly 1 failover cutover for timestamp-less file-job, got ok=%v cutovers=%d", ok, len(mFJ.Cutovers))
	}
	mSh, ok := store.Get("shares:legacy")
	if !ok || mSh.SyncCount != 1 {
		t.Fatalf("expected exactly 1 sync for timestamp-less legacy share migration, got ok=%v syncCount=%d", ok, mSh.SyncCount)
	}
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().UTC().Equal(past) {
		t.Fatalf("second Backfill() rewrote disk for timestamp-less sources: mtime %v != %v", info.ModTime().UTC(), past)
	}
}

// 19. Fix 10 regression: mhUnionIntervalSeconds ignores inverted intervals and inverted syncs clamp LastSyncAt >= FirstSyncAt.
func TestMigrationHistoryInvertedIntervalAndSyncTimestampClamping(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	got := mhUnionIntervalSeconds([]mhInterval{
		{start: t0.Add(100 * time.Second), end: t0.Add(50 * time.Second)},  // inverted (-50s)
		{start: t0.Add(200 * time.Second), end: t0.Add(260 * time.Second)}, // valid (+60s)
	})
	mhAssertFloatClose(t, "mhUnionIntervalSeconds skips inverted interval", got, 60.0, 0.001)

	onlyInverted := mhUnionIntervalSeconds([]mhInterval{
		{start: t0.Add(100 * time.Second), end: t0.Add(50 * time.Second)},
		{start: time.Time{}, end: t0.Add(20 * time.Second)},
	})
	mhAssertFloatClose(t, "mhUnionIntervalSeconds all-invalid returns 0", onlyInverted, 0.0, 0.001)

	store := newMHStore(t.TempDir())
	meta := mhMigrationMeta{ID: "job:skew|j1", Kind: "livetarget", Name: "SKEW", Source: "SKEW"}
	if err := store.RecordSync(meta, mhSyncRun{
		DedupeKey:  "skew-1",
		Kind:       "sync",
		Trigger:    "scheduled",
		StartedAt:  t0.Add(100 * time.Second),
		FinishedAt: t0.Add(50 * time.Second),
		Status:     "ok",
	}); err != nil {
		t.Fatal(err)
	}
	m, ok := store.Get(meta.ID)
	if !ok {
		t.Fatal("missing skew migration")
	}
	if m.LastSyncAt.Before(m.FirstSyncAt) {
		t.Fatalf("inverted sync produced LastSyncAt (%v) < FirstSyncAt (%v)", m.LastSyncAt, m.FirstSyncAt)
	}
}

// 20. Fix 12 regression: older-agent (<= 3.5.60) cutover final sync is classified as Kind="cutover", Trigger="cutover".
func TestMigrationHistoryLegacyAgentCutoverKindAndTrigger(t *testing.T) {
	store := newMHStore(t.TempDir())
	t0 := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	agent := replAgentRecord{ID: "ag-leg", Name: "LEG01"}

	// First normal round (round 1).
	prev := &replAgentLive{
		Reachable: true, Version: "3.5.60", Computer: "LEG01",
		Jobs: []replJobView{{
			Spec: replJobSpec{ID: "j-leg", Name: "LEG01", Receiver: replReceiverLink{Address: "HV01:44391"}},
			Status: replJobStatus{
				State: replStateIdle, Rounds: 1,
				LastStart: t0, LastEnd: t0.Add(60 * time.Second), LastDuration: 60,
			},
		}},
	}
	mhIngestReplLive(store, agent, nil, prev)

	// Cutover transition (round 2, replStateCutDone, CutoverAt set).
	cur := &replAgentLive{
		Reachable: true, Version: "3.5.60", Computer: "LEG01",
		Jobs: []replJobView{{
			Spec: replJobSpec{ID: "j-leg", Name: "LEG01", Receiver: replReceiverLink{Address: "HV01:44391"}},
			Status: replJobStatus{
				State: replStateCutDone, Rounds: 2,
				LastStart: t0.Add(time.Hour), LastEnd: t0.Add(time.Hour + 25*time.Second), LastDuration: 25,
				CutoverAt: t0.Add(time.Hour + 25*time.Second),
			},
		}},
	}
	mhIngestReplLive(store, agent, prev, cur)

	m, ok := store.Get("job:ag-leg|j-leg")
	if !ok || len(m.Syncs) != 2 {
		t.Fatalf("expected 2 sync runs for legacy agent, got ok=%v syncs=%+v", ok, m.Syncs)
	}
	finalSync := m.Syncs[1]
	if finalSync.Kind != "cutover" || finalSync.Trigger != "cutover" {
		t.Fatalf("legacy agent cutover final sync misclassified: Kind=%q Trigger=%q (want cutover/cutover)", finalSync.Kind, finalSync.Trigger)
	}
}

// 21. Fix 13 regression: multi-attempt agent cutover preserves attempt 1 StopServicesSeconds + mhRecordSyncDriveInFile normalizes kind/trigger.
func TestMigrationHistoryMultiAttemptCutoverStopServicesAndNormalize(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 17, 0, 0, 0, time.UTC)
	job := replJobView{
		Spec: replJobSpec{
			ID: "j-retry", Name: "RETRY01",
			Receiver:     replReceiverLink{Address: "HV01:44391"},
			StopServices: []string{"MSSQLSERVER"},
		},
		Status: replJobStatus{
			State:     replStateCutDone,
			Rounds:    3,
			CutoverAt: t0.Add(90 * time.Second),
			RecentRounds: []replRoundRecord{
				{
					Seq: 1, Round: 1, Kind: "initial", Status: "ok",
					StartedAt: t0.Add(-time.Hour), FinishedAt: t0.Add(-50 * time.Minute), DurationSeconds: 600,
				},
				{
					Seq: 2, Round: 2, Kind: "cutover", Status: "failed", Final: true,
					CutoverAttempt: 1, StopServicesSeconds: 12.0,
					StartedAt: t0, FinishedAt: t0.Add(30 * time.Second), DurationSeconds: 30, Error: "stalled",
				},
				{
					Seq: 3, Round: 3, Kind: "cutover", Status: "ok", Final: true,
					CutoverAttempt: 2, StopServicesSeconds: 0,
					StartedAt: t0.Add(50 * time.Second), FinishedAt: t0.Add(90 * time.Second), DurationSeconds: 40,
				},
			},
		},
	}

	cut := mhReplCutoverRun("ag-retry", job, false)
	mhAssertFloatClose(t, "Phase 2 turn_off_source recovers 12s from attempt 1", cut.Phases[1].DurationSeconds, 12.0, 0.01)
	if cut.Phases[1].Status != "done" {
		t.Fatalf("expected Phase 2 status=done, got %q", cut.Phases[1].Status)
	}
	mhAssertFloatClose(t, "total cutover duration includes stopDur + finalDur", cut.DurationSeconds, 52.0, 0.01)

	// Verify mhRecordSyncDriveInFile normalizes kind and trigger case/whitespace.
	store := newMHStore(t.TempDir())
	meta := mhMigrationMeta{ID: "job:ag-norm|j-norm", Kind: "livetarget", Name: "NORM", Source: "NORM"}
	if err := store.RecordSyncDrive(meta, "norm-batch", "  CUTOVER ", "  Manual ", mhDriveSync{
		Key: "c", StartedAt: t0, FinishedAt: t0.Add(10 * time.Second), DurationSeconds: 10, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}
	m, ok := store.Get(meta.ID)
	if !ok || len(m.Syncs) != 1 {
		t.Fatalf("expected 1 sync run, got ok=%v m=%+v", ok, m)
	}
	if m.Syncs[0].Kind != "cutover" || m.Syncs[0].Trigger != "manual" {
		t.Fatalf("mhRecordSyncDriveInFile did not normalize kind/trigger: kind=%q trigger=%q", m.Syncs[0].Kind, m.Syncs[0].Trigger)
	}
}

// 22. Iter 3 Fix 1 regression: livetarget Kind and vhdx/files Method are never downgraded by agent/block polls.
func TestMigrationHistoryLiveTargetVHDXPreservedOnReplPoll(t *testing.T) {
	t.Run("backfilled_volsync_vhdx_and_agents_live_zero_writes", func(t *testing.T) {
		root := t.TempDir()
		t0 := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
		replDir := filepath.Join(root, "Replication")
		if err := os.MkdirAll(replDir, 0700); err != nil {
			t.Fatal(err)
		}

		// volsync.json with SystemMethod == "" -> Kind="livetarget", Method="vhdx".
		vsRaw, err := json.MarshalIndent(vsPlan{
			Source: "VHDX01",
			Agent:  "ag-vhdx",
			Job:    "job-vhdx",
			ReadAt: t0,
			Pairs: []vsPair{{
				Letter: "D", Label: "Data", Dest: `D:\`, State: "done",
				StartedAt: t0, LastPass: t0.Add(2 * time.Minute), LastOK: t0.Add(2 * time.Minute),
				LastDurationSeconds: 120, UsedBytes: 50 << 30,
			}},
		}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(replDir, "volsync.json"), vsRaw, 0600); err != nil {
			t.Fatal(err)
		}

		vhdxJob := replJobView{
			Spec: replJobSpec{
				ID:        "job-vhdx",
				Name:      "VHDX01",
				FilesOnly: false,
				Receiver:  replReceiverLink{Address: "NEW-SRV:44391"},
			},
			Status: replJobStatus{
				State:         replStateIdle,
				Rounds:        1,
				InitialCopyAt: t0,
				LastStart:     t0,
				LastEnd:       t0.Add(5 * time.Minute),
				LastDuration:  300,
				RecentRounds: []replRoundRecord{{
					Seq: 1, Round: 1, Kind: "initial", Status: "ok",
					StartedAt: t0, FinishedAt: t0.Add(5 * time.Minute), DurationSeconds: 300,
					Read: 400 << 20, Sent: 200 << 20,
				}},
			},
		}
		live := &replAgentLive{
			Reachable: true, Version: "3.5.61", Computer: "VHDX01", Platform: "windows",
			Jobs: []replJobView{vhdxJob},
		}
		liveRaw, err := json.MarshalIndent(map[string]*replAgentLive{"ag-vhdx": live}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(replDir, "agents-live.json"), liveRaw, 0600); err != nil {
			t.Fatal(err)
		}
		agentsRaw, err := json.MarshalIndent(map[string]any{
			"agents": []map[string]any{{"id": "ag-vhdx", "name": "VHDX01", "address": "vhdx01:44390"}},
		}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(replDir, "agents.json"), agentsRaw, 0600); err != nil {
			t.Fatal(err)
		}

		store := newMHStore(root)
		m, ok := store.Get("job:ag-vhdx|job-vhdx")
		if !ok {
			t.Fatal("missing backfilled VHDX livetarget migration")
		}
		if m.Kind != "livetarget" || m.Method != "vhdx" || !m.Backfilled {
			t.Fatalf("unexpected backfilled VHDX state: Kind=%q Method=%q Backfilled=%v", m.Kind, m.Method, m.Backfilled)
		}

		// Backdate mtime and run identical live replConsole poll + direct mhIngestReplLive.
		past := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(store.Path(), past, past); err != nil {
			t.Fatal(err)
		}
		console, err := newReplConsole(filepath.Join(replDir, "agents.json"), replTestSeal, replTestSeal)
		if err != nil {
			t.Fatal(err)
		}
		console.agents = []*replAgentRecord{{ID: "ag-vhdx", Name: "VHDX01", Address: "vhdx01:44390", key: "k1"}}
		console.newClient = func(rec *replAgentRecord) (replAgentAPI, error) {
			return &mhFakeReplAPI{
				hello: replAgentHello{Version: "3.5.61", Computer: "VHDX01", Platform: "windows"},
				jobs:  replAgentJobs{Jobs: []replJobView{vhdxJob}},
			}, nil
		}
		console.onHistory = func(agent replAgentRecord, prev, cur *replAgentLive) {
			mhIngestReplLive(store, agent, prev, cur)
		}
		console.RefreshOne(context.Background(), "ag-vhdx")
		mhIngestReplLive(store, replAgentRecord{ID: "ag-vhdx", Name: "VHDX01", Address: "vhdx01:44390"}, nil, live)

		mAfter, ok := store.Get("job:ag-vhdx|job-vhdx")
		if !ok {
			t.Fatal("missing VHDX migration after live poll")
		}
		if mAfter.Kind != "livetarget" || mAfter.Method != "vhdx" {
			t.Fatalf("identical live poll corrupted VHDX livetarget: Kind=%q Method=%q", mAfter.Kind, mAfter.Method)
		}
		info, err := os.Stat(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().UTC().Equal(past) {
			t.Fatalf("identical live poll on backfilled VHDX livetarget rewrote disk: mtime %v != %v", info.ModTime().UTC(), past)
		}
	})

	t.Run("live_non_backfilled_vhdx_zero_flip_flop", func(t *testing.T) {
		root := t.TempDir()
		t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		store := newMHStore(root)

		// Live volsync records non-backfilled VHDX livetarget.
		if err := store.RecordSyncDrive(mhMigrationMeta{
			ID:      "job:ag-live|job-live",
			Kind:    "livetarget",
			Name:    "LIVEVHDX",
			Source:  "LIVEVHDX",
			Target:  "NEW-SRV:44391",
			AgentID: "ag-live",
			JobID:   "job-live",
			Method:  "vhdx",
			State:   "active",
		}, "vs-batch-1", "initial", "scheduled", mhDriveSync{
			Key: "D:", StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
		}, nil); err != nil {
			t.Fatal(err)
		}

		live := &replAgentLive{
			Reachable: true, Version: "3.5.61", Computer: "LIVEVHDX", Platform: "windows",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "job-live", Name: "LIVEVHDX", FilesOnly: false, Receiver: replReceiverLink{Address: "NEW-SRV:44391"}},
				Status: replJobStatus{
					State: replStateIdle, Rounds: 1, InitialCopyAt: t0, LastStart: t0, LastEnd: t0.Add(2 * time.Minute), LastDuration: 120,
					RecentRounds: []replRoundRecord{{
						Seq: 1, Round: 1, Kind: "initial", Status: "ok",
						StartedAt: t0, FinishedAt: t0.Add(2 * time.Minute), DurationSeconds: 120,
					}},
				},
			}},
		}
		agent := replAgentRecord{ID: "ag-live", Name: "LIVEVHDX"}
		mhIngestReplLive(store, agent, nil, live)

		m, ok := store.Get("job:ag-live|job-live")
		if !ok {
			t.Fatal("missing live VHDX migration")
		}
		if m.Kind != "livetarget" || m.Method != "vhdx" || m.Backfilled {
			t.Fatalf("live replConsole poll overwrote VHDX livetarget: Kind=%q Method=%q Backfilled=%v", m.Kind, m.Method, m.Backfilled)
		}

		// Second identical poll must NOT rewrite disk or flip-flop Method.
		past := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(store.Path(), past, past); err != nil {
			t.Fatal(err)
		}
		mhIngestReplLive(store, agent, live, live)
		m2, _ := store.Get("job:ag-live|job-live")
		if m2.Kind != "livetarget" || m2.Method != "vhdx" {
			t.Fatalf("repeat poll flip-flopped VHDX livetarget: Kind=%q Method=%q", m2.Kind, m2.Method)
		}
		info, err := os.Stat(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().UTC().Equal(past) {
			t.Fatalf("repeat identical replConsole poll on live VHDX rewrote disk: mtime %v != %v", info.ModTime().UTC(), past)
		}
	})
}

// 23. Iter 3 Fix 2 regression: post-prune coalescing + subsequent live RecordSync / RecordSyncDrive keep 100% unique sync IDs.
func TestMigrationHistoryPostPruneCoalesceUniqueSyncIDs(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// Build a post-prune volsync:<src> with 500 kept runs ending at sync-502 (after 2 pruned).
	volSyncs := make([]mhSyncRun, 0, mhMaxSyncsPerMigration)
	volSyncs = append(volSyncs, mhSyncRun{
		ID: "sync-1", DedupeKey: "v-0", Seq: 1, Kind: "initial", Trigger: "scheduled",
		StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
	})
	for seq := 4; seq <= 502; seq++ {
		st := t0.Add(time.Duration(seq) * 30 * time.Minute)
		volSyncs = append(volSyncs, mhSyncRun{
			ID: fmt.Sprintf("sync-%d", seq), DedupeKey: fmt.Sprintf("v-%d", seq-1), Seq: seq,
			Kind: "sync", Trigger: "scheduled",
			StartedAt: st, FinishedAt: st.Add(time.Minute), DurationSeconds: 60, Status: "ok",
		})
	}

	initial := mhFile{
		Version:   mhSchemaVersion,
		UpdatedAt: t0.Add(300 * time.Hour),
		Migrations: []mhMigration{
			{
				ID: "job:ag-prune|j-prune", Kind: "livetarget", Name: "PRUNE01", Source: "PRUNE01",
				AgentID: "ag-prune", JobID: "j-prune", Method: "files", State: "active", NextSeq: 1,
				Syncs: []mhSyncRun{{
					ID: "sync-1", DedupeKey: "job-init-1", Seq: 1, Kind: "initial", Trigger: "scheduled",
					StartedAt: t0.Add(-time.Hour), FinishedAt: t0.Add(-59 * time.Minute), DurationSeconds: 60, Status: "ok",
				}},
			},
			{
				ID: "volsync:prune01", Kind: "livetarget", Name: "PRUNE01", Source: "PRUNE01",
				Method: "files", State: "active", NextSeq: 502, PrunedSyncCount: 2,
				Syncs: volSyncs,
			},
		},
	}
	raw, err := json.MarshalIndent(initial, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	histPath := filepath.Join(root, "History", "migration-history.json")
	if err := os.MkdirAll(filepath.Dir(histPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(histPath, raw, 0600); err != nil {
		t.Fatal(err)
	}

	store := newMHStore(root)
	meta := mhMigrationMeta{
		ID: "job:ag-prune|j-prune", Kind: "livetarget", Name: "PRUNE01", Source: "PRUNE01",
		AgentID: "ag-prune", JobID: "j-prune", Method: "files", State: "active",
	}
	// Trigger coalescing.
	if err := store.UpsertMigration(meta); err != nil {
		t.Fatal(err)
	}
	// Record live syncs via BOTH RecordSync and RecordSyncDrive immediately after coalescing.
	after1 := t0.Add(400 * time.Hour)
	if err := store.RecordSync(meta, mhSyncRun{
		DedupeKey: "live-after-coalesce-1", Kind: "sync", Trigger: "scheduled",
		StartedAt: after1, FinishedAt: after1.Add(30 * time.Second), DurationSeconds: 30, Status: "ok",
	}); err != nil {
		t.Fatal(err)
	}
	after2 := t0.Add(401 * time.Hour)
	if err := store.RecordSyncDrive(meta, "live-drive-after-coalesce-2", "sync", "scheduled", mhDriveSync{
		Key: "D:", StartedAt: after2, FinishedAt: after2.Add(45 * time.Second), DurationSeconds: 45, Status: "ok",
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Reload from disk and verify 100% unique mhSyncRun.ID values across all retained syncs.
	reloaded := newMHStore(root)
	m, ok := reloaded.Get("job:ag-prune|j-prune")
	if !ok {
		t.Fatal("missing coalesced migration after reload")
	}
	if len(m.Syncs) != mhMaxSyncsPerMigration {
		t.Fatalf("expected %d retained syncs, got %d", mhMaxSyncsPerMigration, len(m.Syncs))
	}
	seen := make(map[string]mhSyncRun, len(m.Syncs))
	for _, s := range m.Syncs {
		if s.ID == "" {
			t.Fatalf("empty sync ID in retained syncs: %+v", s)
		}
		if prev, dup := seen[s.ID]; dup {
			t.Fatalf("duplicate mhSyncRun.ID %q after post-prune coalesce + live syncs:\n  first:  seq=%d dedupe=%q\n  second: seq=%d dedupe=%q",
				s.ID, prev.Seq, prev.DedupeKey, s.Seq, s.DedupeKey)
		}
		seen[s.ID] = s
	}
}

// 24. Iter 3 Fix 3 regression: coalescing a completed volsync:<src> into an active job:<agent>|<job> preserves State/CompletedAt/Backfilled and Summary counts.
func TestMigrationHistoryCoalesceCompletedStatePropagated(t *testing.T) {
	completedAt := time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)
	cases := []struct {
		name      string
		metaState string
	}{
		{name: "empty_meta_state", metaState: ""},
		{name: "active_meta_state_poll", metaState: "active"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t0 := completedAt.Add(-2 * time.Hour)
			initial := mhFile{
				Version:   mhSchemaVersion,
				UpdatedAt: completedAt,
				Migrations: []mhMigration{
					{
						ID: "job:ag-comp|j-comp", Kind: "agent", Name: "COMP01", Source: "COMP01",
						AgentID: "ag-comp", JobID: "j-comp", Method: "block", State: "active", Backfilled: true,
						NextSeq: 1,
						Syncs: []mhSyncRun{{
							ID: "sync-1", DedupeKey: "j-sync-1", Seq: 1, Kind: "initial", Trigger: "scheduled",
							StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok", Backfilled: true,
						}},
					},
					{
						ID: "volsync:comp01", Kind: "livetarget", Name: "COMP01", Source: "COMP01",
						Method: "vhdx", State: "completed", CompletedAt: completedAt, Backfilled: false,
						NextSeq: 1,
						Syncs: []mhSyncRun{{
							ID: "sync-1", DedupeKey: "v-sync-1", Seq: 1, Kind: "cutover", Trigger: "cutover",
							StartedAt: completedAt.Add(-5 * time.Minute), FinishedAt: completedAt, DurationSeconds: 300, Status: "ok",
						}},
						Cutovers: []mhCutoverRun{{
							ID: "cut-1", DedupeKey: "v-cut-1",
							StartedAt: completedAt.Add(-10 * time.Minute), FinishedAt: completedAt, DurationSeconds: 600, Status: "done", Mode: "vhdx",
						}},
					},
				},
			}
			raw, err := json.MarshalIndent(initial, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			histPath := filepath.Join(root, "History", "migration-history.json")
			if err := os.MkdirAll(filepath.Dir(histPath), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(histPath, raw, 0600); err != nil {
				t.Fatal(err)
			}

			store := newMHStore(root)
			if err := store.UpsertMigration(mhMigrationMeta{
				ID: "job:ag-comp|j-comp", Kind: "agent", Name: "COMP01", Source: "COMP01",
				AgentID: "ag-comp", JobID: "j-comp", Method: "block", State: tc.metaState,
			}); err != nil {
				t.Fatal(err)
			}

			reloaded := newMHStore(root)
			m, ok := reloaded.Get("job:ag-comp|j-comp")
			if !ok {
				t.Fatal("missing coalesced migration")
			}
			if m.State != "completed" {
				t.Fatalf("expected State=completed after coalescing completed volsync, got %q", m.State)
			}
			if !m.CompletedAt.Equal(completedAt) {
				t.Fatalf("expected CompletedAt=%v, got %v", completedAt, m.CompletedAt)
			}
			if m.Backfilled {
				t.Fatalf("expected Backfilled=false after coalescing non-backfilled volsync")
			}
			if m.Kind != "livetarget" || m.Method != "vhdx" {
				t.Fatalf("expected Kind=livetarget Method=vhdx preserved across coalesce, got Kind=%q Method=%q", m.Kind, m.Method)
			}
			sum := reloaded.Summary()
			if sum.Completed != 1 || sum.Active != 0 {
				t.Fatalf("expected Summary Completed=1 Active=0, got %+v", sum)
			}
		})
	}
}

// 25. Iter 3 Fix 4 regression: mhRecordFileJob guards Phase 3 residual duration when copy fails before dest work, and puts copyFailedInDest detail on Phase 3.
func TestMigrationHistoryFileJobPhase3ResidualGuardAndDetail(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)

	t.Run("phase1_copy_failure_with_powershell_overhead", func(t *testing.T) {
		store := newMHStore(t.TempDir())
		mhRecordFileJob(store, ffHistoryEvent{
			Kind: "failover",
			Job: ffJob{
				ID: "fj-p1fail", Name: "Finance", Source: "FS-OLD", Target: "FS-NEW",
				Items: []ffItem{{Name: "Finance", Share: "Finance", DestPath: `E:\Finance`, DestName: "Finance"}},
			},
			StartedAt:  t0,
			FinishedAt: t0.Add(19 * time.Second),
			Status:     "failed",
			Error:      "Robocopy access denied",
			HasResult:  true,
			Result: ffEngineResult{
				Failed: true,
				Shares: []ffShareResult{{Name: "Finance", Status: "failed", Message: "Access denied"}},
			},
			Timings: map[string]ffShareTiming{
				"finance": {CopyStart: t0.Add(2 * time.Second), CopyEnd: t0.Add(17 * time.Second)}, // 15s copy, 4s PS startup/teardown
			},
			Steps: []ffStep{
				{ID: "copy", Title: "Final copy and shares", State: "failed", StartedAt: t0, At: t0.Add(19 * time.Second), DurationSeconds: 19, Message: "Robocopy access denied"},
			},
		}, "FS-NEW")

		m, ok := store.Get("files:fj-p1fail")
		if !ok || len(m.Cutovers) != 1 {
			t.Fatalf("expected 1 failover cutover, got ok=%v m=%+v", ok, m)
		}
		phases := m.Cutovers[0].Phases
		if phases[0].Status != "failed" || phases[0].Detail != "Robocopy access denied" {
			t.Fatalf("unexpected Phase 1: %+v", phases[0])
		}
		mhAssertFloatClose(t, "Phase 1 duration", phases[0].DurationSeconds, 15.0, 0.01)
		if phases[2].Status != "skipped" || phases[2].Detail != "" {
			t.Fatalf("Phase 3 must remain skipped with empty detail when dest never started: %+v", phases[2])
		}
		mhAssertFloatClose(t, "Phase 3 skipped duration must be 0", phases[2].DurationSeconds, 0.0, 0.001)
	})

	t.Run("copy_failed_in_dest_routes_detail_to_phase3", func(t *testing.T) {
		store := newMHStore(t.TempDir())
		mhRecordFileJob(store, ffHistoryEvent{
			Kind: "failover",
			Job: ffJob{
				ID: "fj-p3detail", Name: "HR", Source: "FS-OLD", Target: "FS-NEW",
				Items: []ffItem{{Name: "HR", Share: "HR", DestPath: `E:\HR`, DestName: "HR"}},
			},
			StartedAt:  t0,
			FinishedAt: t0.Add(42 * time.Second),
			Status:     "failed",
			Error:      "New-SmbShare failed: duplicate share",
			HasResult:  true,
			Result: ffEngineResult{
				Failed: true,
				Shares: []ffShareResult{{Name: "HR", Status: "succeeded"}},
			},
			Timings: map[string]ffShareTiming{
				"hr": {
					CopyStart:  t0,
					CopyEnd:    t0.Add(30 * time.Second),
					ShareStart: t0.Add(30 * time.Second),
					ShareEnd:   t0.Add(42 * time.Second),
				},
			},
			Steps: []ffStep{
				{ID: "copy", Title: "Final copy and shares", State: "failed", StartedAt: t0, At: t0.Add(42 * time.Second), DurationSeconds: 42, Message: "New-SmbShare failed: duplicate share"},
			},
		}, "FS-NEW")

		m, ok := store.Get("files:fj-p3detail")
		if !ok || len(m.Cutovers) != 1 {
			t.Fatalf("expected 1 failover cutover, got ok=%v m=%+v", ok, m)
		}
		phases := m.Cutovers[0].Phases
		if phases[0].Status != "done" || phases[0].Detail != "" {
			t.Fatalf("Phase 1 succeeded and must have empty Detail, got %+v", phases[0])
		}
		mhAssertFloatClose(t, "Phase 1 duration", phases[0].DurationSeconds, 30.0, 0.01)
		if phases[2].Status != "failed" || phases[2].Detail != "New-SmbShare failed: duplicate share" {
			t.Fatalf("Phase 3 must receive copyStep.Message when copyFailedInDest, got %+v", phases[2])
		}
		mhAssertFloatClose(t, "Phase 3 duration", phases[2].DurationSeconds, 12.0, 0.01)
	})
}

// 26. Iter 3 Fix 5 regression: mhReplCutoverRun enforces strictly decreasing CutoverAttempt boundary across back-to-back cutovers.
func TestMigrationHistoryReplCutoverBackToBackAttemptBoundary(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 19, 0, 0, 0, time.UTC)

	// Cutover #1 failed on attempt 1 with StopServicesSeconds=12.0 and rolled back;
	// Cutover #2 started immediately with NO intervening regular sync: attempt 1 failed (0s), attempt 2 ok (0s).
	jobBackToBack := replJobView{
		Spec: replJobSpec{ID: "j-b2b", Name: "B2B01", Receiver: replReceiverLink{Address: "HV01:44391"}},
		Status: replJobStatus{
			State:     replStateCutDone,
			Rounds:    4,
			CutoverAt: t0.Add(150 * time.Second),
			RecentRounds: []replRoundRecord{
				{
					Seq: 1, Round: 1, Kind: "initial", Status: "ok",
					StartedAt: t0.Add(-time.Hour), FinishedAt: t0.Add(-50 * time.Minute), DurationSeconds: 600,
				},
				{
					Seq: 2, Round: 2, Kind: "cutover", Status: "failed", Final: true,
					CutoverAttempt: 1, StopServicesSeconds: 12.0,
					StartedAt: t0, FinishedAt: t0.Add(30 * time.Second), DurationSeconds: 30, Error: "cutover 1 rolled back",
				},
				{
					Seq: 3, Round: 3, Kind: "cutover", Status: "failed", Final: true,
					CutoverAttempt: 1, StopServicesSeconds: 0,
					StartedAt: t0.Add(60 * time.Second), FinishedAt: t0.Add(90 * time.Second), DurationSeconds: 30, Error: "cutover 2 att1 stalled",
				},
				{
					Seq: 4, Round: 4, Kind: "cutover", Status: "ok", Final: true,
					CutoverAttempt: 2, StopServicesSeconds: 0,
					StartedAt: t0.Add(110 * time.Second), FinishedAt: t0.Add(150 * time.Second), DurationSeconds: 40,
				},
			},
		},
	}

	cut := mhReplCutoverRun("ag-b2b", jobBackToBack, false)
	mhAssertFloatClose(t, "Cutover #2 Phase 2 must NOT leak 12s from Cutover #1", cut.Phases[1].DurationSeconds, 0.0, 0.001)
	if cut.Phases[1].Status != "skipped" {
		t.Fatalf("expected Cutover #2 Phase 2 status=skipped when no services stopped, got %q", cut.Phases[1].Status)
	}
	mhAssertFloatClose(t, "Cutover #2 total duration equals finalDur only", cut.DurationSeconds, 40.0, 0.001)

	// Confirm 3-attempt single cutover (att1 12s -> att2 0s -> att3 ok 0s) still recovers attempt 1's 12s.
	job3Att := replJobView{
		Spec: replJobSpec{ID: "j-3att", Name: "ATT3", Receiver: replReceiverLink{Address: "HV01:44391"}, StopServices: []string{"MSSQLSERVER"}},
		Status: replJobStatus{
			State:     replStateCutDone,
			Rounds:    4,
			CutoverAt: t0.Add(180 * time.Second),
			RecentRounds: []replRoundRecord{
				{
					Seq: 1, Round: 1, Kind: "cutover", Status: "failed", Final: true,
					CutoverAttempt: 1, StopServicesSeconds: 12.0,
					StartedAt: t0, FinishedAt: t0.Add(20 * time.Second), DurationSeconds: 20,
				},
				{
					Seq: 2, Round: 2, Kind: "cutover", Status: "failed", Final: true,
					CutoverAttempt: 2, StopServicesSeconds: 0,
					StartedAt: t0.Add(40 * time.Second), FinishedAt: t0.Add(60 * time.Second), DurationSeconds: 20,
				},
				{
					Seq: 3, Round: 3, Kind: "cutover", Status: "ok", Final: true,
					CutoverAttempt: 3, StopServicesSeconds: 0,
					StartedAt: t0.Add(140 * time.Second), FinishedAt: t0.Add(180 * time.Second), DurationSeconds: 40,
				},
			},
		},
	}
	cut3 := mhReplCutoverRun("ag-3att", job3Att, false)
	mhAssertFloatClose(t, "3-attempt cutover recovers attempt 1 StopServicesSeconds", cut3.Phases[1].DurationSeconds, 12.0, 0.001)
	mhAssertFloatClose(t, "3-attempt cutover total duration", cut3.DurationSeconds, 52.0, 0.001)
}

// 27. Iter 4 Fix 1 regression: mhRecordCutoverInFile never persists duplicate cut.ID values
// across Backfill() merges or direct RecordCutover calls with a colliding pre-filled ID.
func TestMigrationHistoryBackfillCutoverIDCollisionUnique(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	writeJSON := func(t *testing.T, root, rel string, v any) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	assertUniqueCutoverIDs := func(t *testing.T, label string, m *mhMigration, wantCount int, wantIDs []string) {
		t.Helper()
		if len(m.Cutovers) != wantCount {
			t.Fatalf("%s: expected %d cutovers, got %d (%+v)", label, wantCount, len(m.Cutovers), m.Cutovers)
		}
		seen := map[string]bool{}
		gotIDs := map[string]bool{}
		for _, c := range m.Cutovers {
			if c.ID == "" {
				t.Fatalf("%s: empty cutover ID in %+v", label, c)
			}
			if seen[c.ID] {
				t.Fatalf("%s: duplicate mhCutoverRun.ID %q in %+v", label, c.ID, m.Cutovers)
			}
			seen[c.ID] = true
			gotIDs[c.ID] = true
		}
		for _, id := range wantIDs {
			if !gotIDs[id] {
				t.Fatalf("%s: expected cutover ID %q among %+v", label, id, m.Cutovers)
			}
		}
	}

	t.Run("live_plan_cutover_then_backfill_unique_ids", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(time.Hour) }

		meta := mhMigrationMeta{
			ID:       "plan:p1|vm1",
			Kind:     "plan",
			Name:     "ERP01",
			Source:   "ERP01",
			Target:   "HV-NODE2",
			PlanID:   "p1",
			PlanName: "Wave 1",
			VMID:     "vm1",
			Method:   "live",
		}
		liveCut := mhCutoverRun{
			DedupeKey:       "plan:p1|vm1|cut|live-1",
			StartedAt:       t0.Add(30 * time.Minute),
			FinishedAt:      t0.Add(35 * time.Minute),
			DurationSeconds: 300,
			Status:          "done",
			Mode:            "live",
		}
		if err := store.RecordCutover(meta, liveCut); err != nil {
			t.Fatal(err)
		}

		writeJSON(t, dir, "VMware/migration-plans.json", []*mbPlan{{
			ID: "p1", Name: "Wave 1", Server: "vc01.lab.local", Created: t0,
			Settings: mbSettings{Node: "HV-NODE2"},
			VMs: []*mbVM{{
				ID: "vm1", Name: "ERP01", State: mbDone, Seeded: true, Rounds: 2,
				CutOver: t0, LastSync: t0, LastSeconds: 90,
				LastVia: "vddk", Disks: []string{`D:\Copies\ERP01\disk0.vhdx`},
			}},
		}})

		if err := store.Backfill(); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("plan:p1|vm1")
		if !ok {
			t.Fatal("expected plan:p1|vm1 after reload")
		}
		assertUniqueCutoverIDs(t, "plan live+backfill", m, 2, []string{"cut-1", "cut-2"})
	})

	t.Run("live_filejob_cutover_then_backfill_unique_ids", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(time.Hour) }

		meta := mhMigrationMeta{
			ID:     "files:fj1",
			Kind:   "files",
			Name:   "Dept Shares",
			Source: "FS-OLD",
			Target: "FS-NEW",
			Method: "files",
		}
		liveCut := mhCutoverRun{
			DedupeKey:       "filejob:fj1|cut|live-1",
			StartedAt:       t0.Add(30 * time.Minute),
			FinishedAt:      t0.Add(32 * time.Minute),
			DurationSeconds: 120,
			Status:          "done",
			Mode:            "files",
		}
		if err := store.RecordCutover(meta, liveCut); err != nil {
			t.Fatal(err)
		}

		writeJSON(t, dir, "FileJobs/file-jobs.json", map[string]any{
			"jobs": []ffJob{{
				ID:           "fj1",
				Name:         "Dept Shares",
				Source:       "FS-OLD",
				Target:       "FS-NEW",
				CreatedAt:    t0,
				LastSync:     t0,
				FailedOverAt: t0,
				Items:        []ffItem{{Name: "Finance", Share: "Finance", DestPath: `E:\Finance`, Status: "succeeded", Files: 100, Copied: 10, Bytes: 1 << 20, LastSync: t0}},
			}},
		})

		if err := store.Backfill(); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("files:fj1")
		if !ok {
			t.Fatal("expected files:fj1 after reload")
		}
		assertUniqueCutoverIDs(t, "filejob live+backfill", m, 2, []string{"cut-1", "cut-2"})
	})

	t.Run("direct_record_cutover_colliding_preset_id", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(time.Hour) }

		meta := mhMigrationMeta{
			ID:     "job:ag-col|j-col",
			Kind:   "agent",
			Name:   "COL01",
			Source: "COL01",
			Method: "block",
		}
		if err := store.RecordCutover(meta, mhCutoverRun{
			DedupeKey:       "cut-a",
			StartedAt:       t0,
			FinishedAt:      t0.Add(2 * time.Minute),
			DurationSeconds: 120,
			Status:          "failed",
			Mode:            "block",
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordCutover(meta, mhCutoverRun{
			ID:              "cut-1", // collides with existing cut-1
			DedupeKey:       "cut-b",
			StartedAt:       t0.Add(10 * time.Minute),
			FinishedAt:      t0.Add(12 * time.Minute),
			DurationSeconds: 120,
			Status:          "done",
			Mode:            "block",
		}); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("job:ag-col|j-col")
		if !ok {
			t.Fatal("expected job:ag-col|j-col after reload")
		}
		assertUniqueCutoverIDs(t, "direct RecordCutover collision", m, 2, []string{"cut-1", "cut-2"})
	})
}

// 28. Iter 4 Fix 2 regression: passive replStatePaused polls never downgrade a completed
// livetarget/agent migration (and write 0 bytes to disk), while real operator cutover
// rollbacks (repl_job.go:1363-1364) cleanly transition completed -> rolled-back and persist.
func TestMigrationHistoryCompletedGuardPausedVsRollback(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	t.Run("passive_paused_poll_preserves_completed_and_zero_disk_writes", func(t *testing.T) {
		cases := []struct {
			name      string
			kind      string
			method    string
			filesOnly bool
		}{
			{name: "livetarget", kind: "livetarget", method: "files", filesOnly: true},
			{name: "agent", kind: "agent", method: "block", filesOnly: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				store := newMHStore(dir)
				store.now = func() time.Time { return t0.Add(2 * time.Hour) }

				agent := replAgentRecord{ID: "ag-p", Name: "SRV-P", Address: "10.0.0.10:44380"}
				round1 := replRoundRecord{
					Seq: 1, Round: 1, Kind: "initial", Status: "ok",
					StartedAt: t0, FinishedAt: t0.Add(10 * time.Minute), DurationSeconds: 600,
					Disks: []replRoundDiskRecord{{Source: "0", Target: "disk0.vhdx", Size: 40 << 30, Read: 10 << 30, Sent: 10 << 30, DurationSeconds: 600}},
				}
				meta := mhMigrationMeta{
					ID:          "job:ag-p|j-p",
					Kind:        tc.kind,
					Name:        "SRV-P",
					Source:      "SRV-P",
					AgentID:     agent.ID,
					JobID:       "j-p",
					Method:      tc.method,
					State:       "completed",
					CreatedAt:   t0,
					CompletedAt: t0.Add(time.Hour),
				}
				if err := store.RecordSync(meta, mhReplRoundToSyncRun(agent.ID, "j-p", round1, false)); err != nil {
					t.Fatal(err)
				}
				if err := store.RecordCutover(meta, mhCutoverRun{
					DedupeKey:       "livecut:ag-p|j-p|1",
					StartedAt:       t0.Add(55 * time.Minute),
					FinishedAt:      t0.Add(time.Hour),
					DurationSeconds: 300,
					Status:          "done",
					Mode:            tc.method,
				}); err != nil {
					t.Fatal(err)
				}

				histPath := filepath.Join(dir, "History", "migration-history.json")
				backdated := t0.Add(-2 * time.Hour)
				if err := os.Chtimes(histPath, backdated, backdated); err != nil {
					t.Fatal(err)
				}
				beforeInfo, err := os.Stat(histPath)
				if err != nil {
					t.Fatal(err)
				}
				beforeBytes, err := os.ReadFile(histPath)
				if err != nil {
					t.Fatal(err)
				}

				// Passive pause poll (NOT a rollback: RescanNext=false, normal pause message).
				pausedJob := replJobView{
					Spec: replJobSpec{ID: "j-p", Name: "SRV-P", FilesOnly: tc.filesOnly},
					Status: replJobStatus{
						State:        replStatePaused,
						Message:      "Paused. Resume to replicate again.",
						RescanNext:   false,
						Rounds:       1,
						RecentRounds: []replRoundRecord{round1},
					},
				}
				liveSnap := &replAgentLive{
					Reachable: true,
					Computer:  "SRV-P",
					Jobs:      []replJobView{pausedJob},
				}
				if gotMeta := mhReplJobMeta(agent, liveSnap, pausedJob, false); gotMeta.State != "paused" {
					t.Fatalf("expected passive replStatePaused to map to paused, got %q", gotMeta.State)
				}

				mhIngestReplLive(store, agent, nil, liveSnap)
				if err := store.UpsertMigration(mhMigrationMeta{
					ID:      "job:ag-p|j-p",
					Kind:    tc.kind,
					AgentID: agent.ID,
					JobID:   "j-p",
					State:   "paused",
				}); err != nil {
					t.Fatal(err)
				}

				m, ok := store.Get("job:ag-p|j-p")
				if !ok {
					t.Fatal("expected migration to exist")
				}
				if m.State != "completed" {
					t.Fatalf("%s: passive paused poll downgraded completed migration to %q", tc.name, m.State)
				}
				sum := store.Summary()
				if sum.Completed != 1 || sum.Active != 0 {
					t.Fatalf("%s: expected Summary Completed=1 Active=0, got %+v", tc.name, sum)
				}

				afterInfo, err := os.Stat(histPath)
				if err != nil {
					t.Fatal(err)
				}
				afterBytes, err := os.ReadFile(histPath)
				if err != nil {
					t.Fatal(err)
				}
				if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) || string(afterBytes) != string(beforeBytes) {
					t.Fatalf("%s: passive paused poll unexpectedly rewrote disk (mtime %v -> %v)", tc.name, beforeInfo.ModTime(), afterInfo.ModTime())
				}
			})
		}
	})

	t.Run("agent_cutover_rollback_transitions_completed_to_rolled_back", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		now := t0.Add(2 * time.Hour)
		store.now = func() time.Time { return now }

		agent := replAgentRecord{ID: "ag-rb", Name: "APP-RB", Address: "10.0.0.20:44380"}
		cutAt := t0.Add(time.Hour)
		rounds := []replRoundRecord{
			{
				Seq: 1, Round: 1, Kind: "initial", Status: "ok",
				StartedAt: t0, FinishedAt: t0.Add(15 * time.Minute), DurationSeconds: 900,
				Disks: []replRoundDiskRecord{{Source: "0", Target: "disk0.vhdx", Size: 50 << 30, Read: 20 << 30, Sent: 20 << 30, DurationSeconds: 900}},
			},
			{
				Seq: 2, Round: 2, Kind: "cutover", Status: "ok", Final: true, CutoverAttempt: 1,
				StartedAt: t0.Add(58 * time.Minute), FinishedAt: cutAt, DurationSeconds: 120,
				Disks: []replRoundDiskRecord{{Source: "0", Target: "disk0.vhdx", Size: 50 << 30, Read: 1 << 30, Sent: 200 << 20, DurationSeconds: 120}},
			},
		}

		// 1. Complete cutover on agent.
		cutSnap := &replAgentLive{
			Reachable: true,
			Computer:  "APP-RB",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-rb", Name: "APP-RB", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State:        replStateCutDone,
					Rounds:       2,
					CutoverAt:    cutAt,
					RecentRounds: rounds,
				},
			}},
		}
		mhIngestReplLive(store, agent, nil, cutSnap)

		m, ok := store.Get("job:ag-rb|j-rb")
		if !ok || m.State != "completed" || len(m.Cutovers) != 1 {
			t.Fatalf("expected completed migration with 1 cutover before rollback, got ok=%v m=%+v", ok, m)
		}

		// 2. Real operator rollback (repl_job.go:1362-1364): State=paused, RescanNext=true,
		// Message="Rolled back: ...", CutoverAt still non-zero.
		rbJob := replJobView{
			Spec: replJobSpec{ID: "j-rb", Name: "APP-RB", Receiver: replReceiverLink{Address: "HV01:44391"}},
			Status: replJobStatus{
				State:        replStatePaused,
				RescanNext:   true,
				Message:      "Rolled back: this server runs again and the job is paused. To migrate again, remove the new VM on the Hyper-V host, then Resume: the first round rescans the copies, so only what differs is sent.",
				Rounds:       2,
				CutoverAt:    cutAt,
				RecentRounds: rounds,
			},
		}
		rbSnap := &replAgentLive{Reachable: true, Computer: "APP-RB", Jobs: []replJobView{rbJob}}

		if gotMeta := mhReplJobMeta(agent, rbSnap, rbJob, false); gotMeta.State != "rolled-back" {
			t.Fatalf("expected real agent rollback to map to rolled-back, got %q", gotMeta.State)
		}
		// Also verify RescanNext && !CutoverAt.IsZero() triggers rolled-back even without prefix.
		rbAltJob := rbJob
		rbAltJob.Status.Message = "Paused after operator intervention."
		if gotMeta := mhReplJobMeta(agent, rbSnap, rbAltJob, false); gotMeta.State != "rolled-back" {
			t.Fatalf("expected RescanNext+CutoverAt to map to rolled-back, got %q", gotMeta.State)
		}

		now = now.Add(5 * time.Minute)
		mhIngestReplLive(store, agent, cutSnap, rbSnap)

		// Verify persisted cleanly to disk.
		reloaded := newMHStore(dir)
		m, ok = reloaded.Get("job:ag-rb|j-rb")
		if !ok {
			t.Fatal("expected migration after rollback reload")
		}
		if m.State != "rolled-back" {
			t.Fatalf("expected State=rolled-back after agent rollback, got %q", m.State)
		}
		if sum := reloaded.Summary(); sum.Completed != 0 || sum.Active != 1 {
			t.Fatalf("expected Summary Completed=0 Active=1 after rollback, got %+v", sum)
		}

		// 3. Repeated identical rollback poll must perform ZERO disk writes.
		histPath := filepath.Join(dir, "History", "migration-history.json")
		backdated := t0.Add(-time.Hour)
		if err := os.Chtimes(histPath, backdated, backdated); err != nil {
			t.Fatal(err)
		}
		beforeInfo, err := os.Stat(histPath)
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(5 * time.Minute)
		mhIngestReplLive(store, agent, rbSnap, rbSnap)
		afterInfo, err := os.Stat(histPath)
		if err != nil {
			t.Fatal(err)
		}
		if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
			t.Fatalf("repeated identical rollback poll unexpectedly rewrote disk (%v -> %v)", beforeInfo.ModTime(), afterInfo.ModTime())
		}

		// 4. Operator clicks Resume and runs a new sync (CutoverAt still holds prior cutover time):
		// must transition rolled-back -> active without resurrecting old cutover to completed.
		resumedRound := replRoundRecord{
			Seq: 3, Round: 3, Kind: "sync", Status: "ok",
			StartedAt: t0.Add(3 * time.Hour), FinishedAt: t0.Add(3*time.Hour + 2*time.Minute), DurationSeconds: 120,
		}
		resumedSnap := &replAgentLive{
			Reachable: true,
			Computer:  "APP-RB",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-rb", Name: "APP-RB", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State:        replStateIdle,
					Message:      "Resumed.",
					Rounds:       3,
					CutoverAt:    cutAt,
					RecentRounds: append(append([]replRoundRecord(nil), rounds...), resumedRound),
				},
			}},
		}
		now = now.Add(time.Hour)
		mhIngestReplLive(store, agent, rbSnap, resumedSnap)
		m, _ = store.Get("job:ag-rb|j-rb")
		if m.State != "active" {
			t.Fatalf("expected resumed post-rollback migration to be active, got %q", m.State)
		}

		// 5. Second cutover completes: must transition back to completed with unique IDs cut-1, cut-2.
		cutAt2 := t0.Add(4 * time.Hour)
		cut2Round := replRoundRecord{
			Seq: 4, Round: 4, Kind: "cutover", Status: "ok", Final: true, CutoverAttempt: 1,
			StartedAt: cutAt2.Add(-2 * time.Minute), FinishedAt: cutAt2, DurationSeconds: 120,
		}
		cut2Snap := &replAgentLive{
			Reachable: true,
			Computer:  "APP-RB",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-rb", Name: "APP-RB", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State:        replStateCutDone,
					Rounds:       4,
					CutoverAt:    cutAt2,
					RecentRounds: append(append([]replRoundRecord(nil), rounds...), resumedRound, cut2Round),
				},
			}},
		}
		now = now.Add(time.Hour)
		mhIngestReplLive(store, agent, resumedSnap, cut2Snap)
		m, _ = store.Get("job:ag-rb|j-rb")
		if m.State != "completed" || len(m.Cutovers) != 2 {
			t.Fatalf("expected completed with 2 cutovers after second cutover, got state=%q cutovers=%+v", m.State, m.Cutovers)
		}
		if m.Cutovers[0].ID == m.Cutovers[1].ID {
			t.Fatalf("expected unique cutover IDs after second cutover, got %+v", m.Cutovers)
		}
	})

	t.Run("legacy_agent_without_recent_rounds_still_transitions_on_rollback", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(2 * time.Hour) }

		agent := replAgentRecord{ID: "ag-leg-rb", Name: "LEG-RB", Address: "10.0.0.21:44380"}
		cutAt := t0.Add(time.Hour)
		cutSnap := &replAgentLive{
			Reachable: true,
			Version:   "3.5.60",
			Computer:  "LEG-RB",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg-rb", Name: "LEG-RB", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateCutDone, Rounds: 2,
					LastStart: t0.Add(55 * time.Minute), LastEnd: cutAt, LastDuration: 300,
					CutoverAt: cutAt,
				},
			}},
		}
		mhIngestReplLive(store, agent, nil, cutSnap)
		if m, ok := store.Get("job:ag-leg-rb|j-leg-rb"); !ok || m.State != "completed" {
			t.Fatalf("expected legacy completed migration, got ok=%v m=%+v", ok, m)
		}

		// Legacy rollback poll: no RecentRounds, same Rounds/LastEnd, State=paused + RescanNext + CutoverAt.
		rbSnap := &replAgentLive{
			Reachable: true,
			Version:   "3.5.60",
			Computer:  "LEG-RB",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg-rb", Name: "LEG-RB", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStatePaused, RescanNext: true, Message: "Rolled back: this server runs again and the job is paused.",
					Rounds: 2, LastStart: t0.Add(55 * time.Minute), LastEnd: cutAt, LastDuration: 300,
					CutoverAt: cutAt,
				},
			}},
		}
		mhIngestReplLive(store, agent, cutSnap, rbSnap)

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("job:ag-leg-rb|j-leg-rb")
		if !ok || m.State != "rolled-back" {
			t.Fatalf("expected legacy agent rollback to persist State=rolled-back, got ok=%v m=%+v", ok, m)
		}
	})
}

// 29. Iter 5 Fixes 1 & 4 regression: stale Backfill() and generic active backfill
// passes (volsync.json / Robocopy logs) never clobber live or backfilled
// "rolled-back" states, and cold-start plan backfill honors mbRolledBackHeld.
func TestMigrationHistoryBackfillNeverClobbersRolledBackState(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)

	writeJSON := func(t *testing.T, root, rel string, v any) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("live_rolled_back_agent_plus_stale_agents_live_backfill", func(t *testing.T) {
		for _, tc := range []struct {
			name           string
			staleCutOffset time.Duration
		}{
			{name: "same_cutover_dedupe", staleCutOffset: 0},
			{name: "older_cutover_dedupe", staleCutOffset: -15 * time.Minute},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				store := newMHStore(dir)
				store.now = func() time.Time { return t0.Add(2 * time.Hour) }

				agent := replAgentRecord{ID: "ag-bf1", Name: "APP-BF1", Address: "10.0.0.31:44380"}
				cutAt := t0.Add(time.Hour)
				rounds := []replRoundRecord{
					{
						Seq: 1, Round: 1, Kind: "initial", Status: "ok",
						StartedAt: t0, FinishedAt: t0.Add(10 * time.Minute), DurationSeconds: 600,
					},
					{
						Seq: 2, Round: 2, Kind: "cutover", Status: "ok", Final: true, CutoverAttempt: 1,
						StartedAt: cutAt.Add(-2 * time.Minute), FinishedAt: cutAt, DurationSeconds: 120,
					},
				}
				cutSnap := &replAgentLive{
					Reachable: true,
					Computer:  "APP-BF1",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-bf1", Name: "APP-BF1", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: replStateCutDone, Rounds: 2, CutoverAt: cutAt, RecentRounds: rounds,
						},
					}},
				}
				mhIngestReplLive(store, agent, nil, cutSnap)

				rbSnap := &replAgentLive{
					Reachable: true,
					Computer:  "APP-BF1",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-bf1", Name: "APP-BF1", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: replStatePaused, RescanNext: true, Message: "Rolled back: this server runs again and the job is paused.",
							Rounds: 2, CutoverAt: cutAt, RecentRounds: rounds,
						},
					}},
				}
				mhIngestReplLive(store, agent, cutSnap, rbSnap)

				// Write stale pre-rollback agents-live.json still showing replStateCutDone.
				staleCut := cutAt.Add(tc.staleCutOffset)
				staleLive := &replAgentLive{
					Reachable: true,
					Computer:  "APP-BF1",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-bf1", Name: "APP-BF1", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: replStateCutDone, Rounds: 2, CutoverAt: staleCut, RecentRounds: rounds,
						},
					}},
				}
				writeJSON(t, dir, "Replication/agents-live.json", map[string]*replAgentLive{
					agent.ID: staleLive,
				})

				if err := store.Backfill(); err != nil {
					t.Fatal(err)
				}

				reloaded := newMHStore(dir)
				m, ok := reloaded.Get("job:ag-bf1|j-bf1")
				if !ok {
					t.Fatal("expected job:ag-bf1|j-bf1 after backfill reload")
				}
				if m.State != "rolled-back" {
					t.Fatalf("stale agents-live.json Backfill() overwrote live rolled-back state to %q", m.State)
				}
				if sum := reloaded.Summary(); sum.Completed != 0 || sum.Active != 1 {
					t.Fatalf("expected Summary Completed=0 Active=1, got %+v", sum)
				}
			})
		}
	})

	t.Run("live_rolled_back_plan_plus_migration_plans_backfill", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(2 * time.Hour) }

		cutAt := t0.Add(time.Hour)
		meta := mhMigrationMeta{
			ID: "plan:p-rb|vm-rb", Kind: "plan", Name: "SQL-RB", Source: "vc01.lab.local",
			Target: "HV-NODE1", PlanID: "p-rb", PlanName: "Wave RB", VMID: "vm-rb", Method: "vddk",
		}
		if err := store.RecordCutover(meta, mhCutoverRun{
			DedupeKey: "plan:p-rb|vm-rb|cut|1", StartedAt: cutAt.Add(-5 * time.Minute), FinishedAt: cutAt,
			DurationSeconds: 300, Status: "done", Mode: "live",
		}); err != nil {
			t.Fatal(err)
		}
		rbMeta := meta
		rbMeta.State = "rolled-back"
		if err := store.UpsertMigration(rbMeta); err != nil {
			t.Fatal(err)
		}

		// Write stale migration-plans.json without RolledBack set yet.
		writeJSON(t, dir, "VMware/migration-plans.json", []*mbPlan{{
			ID: "p-rb", Name: "Wave RB", Server: "vc01.lab.local", Created: t0,
			Settings: mbSettings{Node: "HV-NODE1"},
			VMs: []*mbVM{{
				ID: "vm-rb", Name: "SQL-RB", State: mbDone, Seeded: true, Rounds: 2,
				CutOver: cutAt, LastSync: cutAt, LastSeconds: 180, LastVia: "vddk",
				Disks: []string{`D:\Copies\SQL-RB\disk0.vhdx`},
			}},
		}})

		if err := store.Backfill(); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("plan:p-rb|vm-rb")
		if !ok {
			t.Fatal("expected plan:p-rb|vm-rb after backfill reload")
		}
		if m.State != "rolled-back" {
			t.Fatalf("stale migration-plans.json Backfill() overwrote live rolled-back plan to %q", m.State)
		}
		if sum := reloaded.Summary(); sum.Completed != 0 || sum.Active != 1 {
			t.Fatalf("expected Summary Completed=0 Active=1, got %+v", sum)
		}
	})

	t.Run("live_rolled_back_livetarget_plus_volsync_backfill", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(2 * time.Hour) }

		cutAt := t0.Add(time.Hour)
		meta := mhMigrationMeta{
			ID: "job:ag-vsrb|j-vsrb", Kind: "livetarget", Name: "VSRB01", Source: "VSRB01",
			AgentID: "ag-vsrb", JobID: "j-vsrb", Method: "files", State: "completed",
			CreatedAt: t0, CompletedAt: cutAt,
		}
		if err := store.RecordCutover(meta, mhCutoverRun{
			DedupeKey: "livecut:ag-vsrb|j-vsrb|1", StartedAt: cutAt.Add(-4 * time.Minute), FinishedAt: cutAt,
			DurationSeconds: 240, Status: "done", Mode: "files",
		}); err != nil {
			t.Fatal(err)
		}
		rbMeta := meta
		rbMeta.State = "rolled-back"
		if err := store.UpsertMigration(rbMeta); err != nil {
			t.Fatal(err)
		}

		writeJSON(t, dir, "Replication/volsync.json", vsPlan{
			Source: "VSRB01", Agent: "ag-vsrb", Job: "j-vsrb", ReadAt: t0,
			Pairs: []vsPair{{
				Letter: "C", Label: "System", Dest: `C:\Moved\C`,
				StartedAt: t0, LastPass: t0.Add(20 * time.Minute), LastDurationSeconds: 1200,
				Files: 1000, Copied: 1000, Bytes: 10 << 20, State: "ok",
			}},
		})

		if err := store.Backfill(); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("job:ag-vsrb|j-vsrb")
		if !ok {
			t.Fatal("expected job:ag-vsrb|j-vsrb after volsync backfill reload")
		}
		if m.State != "rolled-back" {
			t.Fatalf("volsync.json Backfill() overwrote live rolled-back livetarget to %q", m.State)
		}
	})

	t.Run("cold_start_backfill_rolled_back_agents_live_plus_volsync_and_robocopy", func(t *testing.T) {
		dir := t.TempDir()
		cutAt := t0.Add(time.Hour)

		writeJSON(t, dir, "Replication/volsync.json", vsPlan{
			Source: "COLD-RB", Agent: "ag-cold", Job: "j-cold", ReadAt: t0,
			Pairs: []vsPair{
				{
					Letter: "C", Label: "System", Dest: `C:\Moved\C`,
					StartedAt: t0, LastPass: t0.Add(15 * time.Minute), LastDurationSeconds: 900,
					Files: 500, Copied: 500, Bytes: 5 << 20, State: "ok",
				},
				{
					Letter: "D", Label: "Data", Dest: `D:\Moved\D`,
					StartedAt: t0, LastPass: t0.Add(30 * time.Minute), LastDurationSeconds: 1800,
					Files: 200, Copied: 200, Bytes: 2 << 20, State: "ok",
				},
			},
		})
		writeJSON(t, dir, "Replication/agents-live.json", map[string]*replAgentLive{
			"ag-cold": {
				Reachable: true,
				Computer:  "COLD-RB",
				Jobs: []replJobView{{
					Spec: replJobSpec{ID: "j-cold", Name: "COLD-RB", FilesOnly: true},
					Status: replJobStatus{
						State: replStatePaused, RescanNext: true,
						Message:   "Rolled back: this server runs again and the job is paused.",
						Rounds:    2,
						CutoverAt: cutAt,
					},
				}},
			},
		})
		// Also place a Robocopy log so step 3 (mhBackfillRobocopyLogs) runs after agents-live.
		logDir := filepath.Join(dir, "Logs", "Data-Drives")
		if err := os.MkdirAll(logDir, 0700); err != nil {
			t.Fatal(err)
		}
		roboLog := strings.Join([]string{
			"-------------------------------------------------------------------------------",
			"   ROBOCOPY     ::     Robust File Copy for Windows",
			"-------------------------------------------------------------------------------",
			"  Started : Friday, December 11, 2026 8:10:00 AM",
			"   Source : \\\\COLD-RB\\D$\\",
			"     Dest : D:\\Moved\\D\\",
			"                Total    Copied   Skipped  Mismatch    FAILED    Extras",
			"     Dirs :        10         2         8         0         0         0",
			"    Files :       200        15       185         0         0         0",
			"    Bytes :  10485760   1048576   9437184         0         0         0",
			"    Times :   0:01:00   0:00:50                       0:00:00   0:00:10",
			"    Ended : Friday, December 11, 2026 8:11:00 AM",
		}, "\r\n")
		if err := os.WriteFile(filepath.Join(logDir, "D-20261211-081100.log"), []byte(roboLog), 0600); err != nil {
			t.Fatal(err)
		}

		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(2 * time.Hour) }
		if err := store.Backfill(); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("job:ag-cold|j-cold")
		if !ok {
			t.Fatal("expected job:ag-cold|j-cold after cold-start backfill")
		}
		if m.State != "rolled-back" {
			t.Fatalf("cold-start backfill clobbered agents-live rolled-back state to %q (volsync/robocopy pass regression)", m.State)
		}
		if len(m.Syncs) < 1 {
			t.Fatalf("expected at least 1 backfilled sync run (Robocopy log ingested), got %d", len(m.Syncs))
		}
		foundRobo := false
		for _, s := range m.Syncs {
			if strings.HasPrefix(s.DedupeKey, "robocopy:") {
				foundRobo = true
				break
			}
		}
		if !foundRobo {
			t.Fatalf("expected Robocopy log sync run (robocopy:*) to be parsed & ingested, got syncs=%+v", m.Syncs)
		}
		if sum := reloaded.Summary(); sum.Completed != 0 || sum.Active != 1 {
			t.Fatalf("expected Summary Completed=0 Active=1, got %+v", sum)
		}
	})

	t.Run("cold_start_backfill_rolled_back_plan_vm", func(t *testing.T) {
		dir := t.TempDir()
		cutAt := t0.Add(time.Hour)
		writeJSON(t, dir, "VMware/migration-plans.json", []*mbPlan{{
			ID: "p-cold-rb", Name: "Cold RB Plan", Server: "vc02.lab.local", Created: t0,
			Settings: mbSettings{Node: "HV-NODE2"},
			VMs: []*mbVM{{
				ID: "vm-cold-rb", Name: "ERP-COLD-RB", State: mbDone, Seeded: true, Rounds: 3,
				CutOver: cutAt, LastSync: cutAt, LastSeconds: 120, LastVia: "vddk",
				Disks: []string{`D:\Copies\ERP-COLD-RB\disk0.vhdx`},
				RolledBack: &mbRollback{
					At:      cutAt.Add(20 * time.Minute),
					NewID:   "vm-new-1",
					NewName: "ERP-COLD-RB",
					Host:    "HV-NODE2",
				},
			}},
		}})

		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(2 * time.Hour) }
		if err := store.Backfill(); err != nil {
			t.Fatal(err)
		}

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("plan:p-cold-rb|vm-cold-rb")
		if !ok {
			t.Fatal("expected plan:p-cold-rb|vm-cold-rb after cold-start backfill")
		}
		if m.State != "rolled-back" {
			t.Fatalf("cold-start backfill of rolled-back plan VM (mbRolledBackHeld=true) reported State=%q instead of rolled-back", m.State)
		}
		if len(m.Cutovers) != 1 || m.Cutovers[0].Status != "done" {
			t.Fatalf("expected historical done cutover retained on rolled-back plan VM, got %+v", m.Cutovers)
		}
		if sum := reloaded.Summary(); sum.Completed != 0 || sum.Active != 1 {
			t.Fatalf("expected Summary Completed=0 Active=1, got %+v", sum)
		}
	})
}

// 30. Iter 5 Fixes 2 & 3 regression: legacy <= 3.5.60 agent preserves cutover
// Kind/Trigger across console restart while rolled back (0 disk writes) and
// transitions immediately to active on Resume; FilesOnly live-target jobs also
// resume immediately; unknown rolled-back agent polls never match unrelated
// shares/plan/files migrations by source host name.
func TestMigrationHistoryLegacyAndFilesOnlyResumeAndCrossKindIsolation(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

	t.Run("legacy_3560_cutover_rollback_restart_resume_recutover", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		now := t0
		store.now = func() time.Time { return now }

		agent := replAgentRecord{ID: "ag-leg5", Name: "LEG5", Address: "10.0.0.50:44380"}
		disk0 := []replDiskStatus{{Source: "0", Target: "disk0.vhdx", Size: 80 << 30, Read: 20 << 30, Sent: 10 << 30, DurationSeconds: 600}}

		// 1. Initial sync (Round 1).
		r1End := t0.Add(10 * time.Minute)
		r1Snap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateIdle, Rounds: 1, LastStart: t0, LastEnd: r1End, LastDuration: 600,
					LastRead: 20 << 30, LastSent: 10 << 30, Disks: disk0,
				},
			}},
		}
		now = r1End
		mhIngestReplLive(store, agent, nil, r1Snap)

		// 2. Cutover 1 (Round 2).
		cutAt1 := t0.Add(time.Hour)
		cut1Snap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateCutDone, Rounds: 2, LastStart: cutAt1.Add(-2 * time.Minute), LastEnd: cutAt1,
					LastDuration: 120, LastRead: 1 << 30, LastSent: 200 << 20, CutoverAt: cutAt1, Disks: disk0,
				},
			}},
		}
		now = cutAt1
		mhIngestReplLive(store, agent, r1Snap, cut1Snap)

		m, ok := store.Get("job:ag-leg5|j-leg5")
		if !ok || m.State != "completed" || len(m.Syncs) != 2 || len(m.Cutovers) != 1 {
			t.Fatalf("unexpected state after legacy cutover 1: ok=%v m=%+v", ok, m)
		}
		if m.Syncs[1].Kind != "cutover" || m.Syncs[1].Trigger != "cutover" {
			t.Fatalf("expected sync-2 Kind=cutover Trigger=cutover, got Kind=%q Trigger=%q", m.Syncs[1].Kind, m.Syncs[1].Trigger)
		}

		// 3. Operator rollback on legacy 3.5.60 agent.
		rbSnap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStatePaused, RescanNext: true,
					Message: "Rolled back: this server runs again and the job is paused.",
					Rounds:  2, LastStart: cutAt1.Add(-2 * time.Minute), LastEnd: cutAt1,
					LastDuration: 120, LastRead: 1 << 30, LastSent: 200 << 20, CutoverAt: cutAt1, Disks: disk0,
				},
			}},
		}
		now = cutAt1.Add(10 * time.Minute)
		mhIngestReplLive(store, agent, cut1Snap, rbSnap)

		m, _ = store.Get("job:ag-leg5|j-leg5")
		if m.State != "rolled-back" {
			t.Fatalf("expected rolled-back after legacy rollback, got %q", m.State)
		}

		// 4. Console restart while rolled back (prev == nil): must preserve sync-2
		// Kind="cutover" & Trigger="cutover" and perform ZERO disk writes.
		histPath := filepath.Join(dir, "History", "migration-history.json")
		backdated := t0.Add(-time.Hour)
		if err := os.Chtimes(histPath, backdated, backdated); err != nil {
			t.Fatal(err)
		}
		beforeInfo, err := os.Stat(histPath)
		if err != nil {
			t.Fatal(err)
		}
		beforeBytes, err := os.ReadFile(histPath)
		if err != nil {
			t.Fatal(err)
		}

		restartedStore := newMHStore(dir)
		now = cutAt1.Add(15 * time.Minute)
		restartedStore.now = func() time.Time { return now }
		mhIngestReplLive(restartedStore, agent, nil, rbSnap)

		afterInfo, err := os.Stat(histPath)
		if err != nil {
			t.Fatal(err)
		}
		afterBytes, err := os.ReadFile(histPath)
		if err != nil {
			t.Fatal(err)
		}
		if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) || string(afterBytes) != string(beforeBytes) {
			t.Fatalf("console restart while legacy agent rolled back unexpectedly wrote disk (mtime %v -> %v)", beforeInfo.ModTime(), afterInfo.ModTime())
		}
		m, _ = restartedStore.Get("job:ag-leg5|j-leg5")
		if m.State != "rolled-back" {
			t.Fatalf("expected rolled-back after console restart, got %q", m.State)
		}
		if len(m.Syncs) != 2 || m.Syncs[1].Kind != "cutover" || m.Syncs[1].Trigger != "cutover" {
			t.Fatalf("console restart corrupted sync-2 Kind/Trigger: got %+v", m.Syncs)
		}

		// Also verify mhRecordSyncInFile directly preserves Kind="cutover" & Trigger="cutover"
		// even if a re-poll arrived with Kind="sync" & Trigger="scheduled" (e.g. >5s skew).
		skewRun := m.Syncs[1]
		skewRun.Kind = "sync"
		skewRun.Trigger = "scheduled"
		if err := restartedStore.RecordSync(mhMetaFromMigration(*m), skewRun); err != nil {
			t.Fatal(err)
		}
		m, _ = restartedStore.Get("job:ag-leg5|j-leg5")
		if m.Syncs[1].Kind != "cutover" || m.Syncs[1].Trigger != "cutover" {
			t.Fatalf("mhRecordSyncInFile downgraded cutover sync Kind/Trigger: got %+v", m.Syncs[1])
		}
		skewInfo, err := os.Stat(histPath)
		if err != nil {
			t.Fatal(err)
		}
		if !skewInfo.ModTime().Equal(beforeInfo.ModTime()) {
			t.Fatalf("skewed cutover re-poll unexpectedly wrote disk (%v -> %v)", beforeInfo.ModTime(), skewInfo.ModTime())
		}

		// 5. Immediate operator Resume: replStateIdle then replStateSyncing BEFORE Round 3 finishes.
		resumeIdleSnap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateIdle, RescanNext: true, Message: "Resumed.",
					Rounds: 2, LastStart: cutAt1.Add(-2 * time.Minute), LastEnd: cutAt1,
					LastDuration: 120, LastRead: 1 << 30, LastSent: 200 << 20, CutoverAt: cutAt1, Disks: disk0,
				},
			}},
		}
		now = cutAt1.Add(20 * time.Minute)
		mhIngestReplLive(restartedStore, agent, rbSnap, resumeIdleSnap)

		m, _ = newMHStore(dir).Get("job:ag-leg5|j-leg5")
		if m.State != "active" {
			t.Fatalf("legacy agent immediate Resume (replStateIdle) must transition rolled-back -> active, got %q", m.State)
		}

		// Also confirm direct rollback -> replStateSyncing transitions immediately too.
		mhIngestReplLive(restartedStore, agent, resumeIdleSnap, rbSnap)
		m, _ = restartedStore.Get("job:ag-leg5|j-leg5")
		if m.State != "rolled-back" {
			t.Fatalf("expected rolled-back before syncing resume test, got %q", m.State)
		}
		resumeSyncingSnap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateSyncing, RescanNext: true, Message: "Rescanning copies.",
					Rounds: 2, LastStart: cutAt1.Add(25 * time.Minute), LastEnd: cutAt1,
					LastDuration: 120, CutoverAt: cutAt1, Disks: disk0,
				},
			}},
		}
		now = cutAt1.Add(26 * time.Minute)
		mhIngestReplLive(restartedStore, agent, rbSnap, resumeSyncingSnap)
		m, _ = newMHStore(dir).Get("job:ag-leg5|j-leg5")
		if m.State != "active" {
			t.Fatalf("legacy agent immediate Resume (replStateSyncing) must transition rolled-back -> active, got %q", m.State)
		}

		// 6. Round 3 finishes (normal sync, old CutoverAt still populated) -> Kind="sync", stays active.
		r3End := cutAt1.Add(time.Hour)
		r3Snap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateIdle, Rounds: 3, LastStart: r3End.Add(-3 * time.Minute), LastEnd: r3End,
					LastDuration: 180, LastRead: 2 << 30, LastSent: 500 << 20, CutoverAt: cutAt1, Disks: disk0,
				},
			}},
		}
		now = r3End
		mhIngestReplLive(restartedStore, agent, resumeSyncingSnap, r3Snap)
		m, _ = restartedStore.Get("job:ag-leg5|j-leg5")
		if m.State != "active" || len(m.Syncs) != 3 {
			t.Fatalf("unexpected state after legacy round 3: state=%q syncs=%d", m.State, len(m.Syncs))
		}
		if m.Syncs[2].Kind != "sync" || m.Syncs[2].Trigger != "scheduled" {
			t.Fatalf("expected round 3 Kind=sync Trigger=scheduled, got Kind=%q Trigger=%q", m.Syncs[2].Kind, m.Syncs[2].Trigger)
		}

		// 7. Cutover 2 completes -> completed with unique cut-1 and cut-2.
		cutAt2 := cutAt1.Add(2 * time.Hour)
		cut2Snap := &replAgentLive{
			Reachable: true, Version: "3.5.60", Computer: "LEG5",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-leg5", Name: "LEG5", Receiver: replReceiverLink{Address: "HV01:44391"}},
				Status: replJobStatus{
					State: replStateCutDone, Rounds: 4, LastStart: cutAt2.Add(-2 * time.Minute), LastEnd: cutAt2,
					LastDuration: 120, LastRead: 500 << 20, LastSent: 100 << 20, CutoverAt: cutAt2, Disks: disk0,
				},
			}},
		}
		now = cutAt2
		mhIngestReplLive(restartedStore, agent, r3Snap, cut2Snap)

		m, _ = newMHStore(dir).Get("job:ag-leg5|j-leg5")
		if m.State != "completed" || len(m.Cutovers) != 2 {
			t.Fatalf("expected completed with 2 cutovers after legacy cutover 2, got state=%q cutovers=%+v", m.State, m.Cutovers)
		}
		if m.Cutovers[0].ID != "cut-1" || m.Cutovers[1].ID != "cut-2" {
			t.Fatalf("expected cut-1 and cut-2, got %q and %q", m.Cutovers[0].ID, m.Cutovers[1].ID)
		}
	})

	t.Run("files_only_livetarget_rollback_immediate_resume", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		now := t0.Add(time.Hour)
		store.now = func() time.Time { return now }

		agent := replAgentRecord{ID: "ag-fo5", Name: "FO-SRV", Address: "10.0.0.51:44380"}
		cutAt := t0.Add(45 * time.Minute)
		if err := store.RecordCutover(mhMigrationMeta{
			ID: "job:ag-fo5|j-fo5", Kind: "livetarget", Name: "FO-SRV", Source: "FO-SRV",
			AgentID: agent.ID, JobID: "j-fo5", Method: "files", State: "completed",
			CreatedAt: t0, CompletedAt: cutAt,
		}, mhCutoverRun{
			DedupeKey: "livecut:ag-fo5|j-fo5|1", StartedAt: cutAt.Add(-3 * time.Minute), FinishedAt: cutAt,
			DurationSeconds: 180, Status: "done", Mode: "files",
		}); err != nil {
			t.Fatal(err)
		}

		// FilesOnly job whose RecentRounds only has 0-byte skipped no-op ticks.
		noopRounds := []replRoundRecord{
			{Seq: 1, Round: 1, Kind: "sync", Status: "ok", StartedAt: t0, FinishedAt: t0.Add(5 * time.Second), DurationSeconds: 5},
		}
		rbSnap := &replAgentLive{
			Reachable: true, Computer: "FO-SRV",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-fo5", Name: "FO-SRV", FilesOnly: true},
				Status: replJobStatus{
					State: replStatePaused, RescanNext: true,
					Message: "Rolled back: this server runs again and the job is paused.",
					Rounds:  1, CutoverAt: cutAt, RecentRounds: noopRounds,
				},
			}},
		}
		mhIngestReplLive(store, agent, nil, rbSnap)
		m, _ := store.Get("job:ag-fo5|j-fo5")
		if m.State != "rolled-back" {
			t.Fatalf("expected FilesOnly livetarget to enter rolled-back, got %q", m.State)
		}

		// Operator clicks Resume (replStateIdle, still only 0-byte skipped ticks).
		resumeSnap := &replAgentLive{
			Reachable: true, Computer: "FO-SRV",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-fo5", Name: "FO-SRV", FilesOnly: true},
				Status: replJobStatus{
					State: replStateIdle, RescanNext: true, Message: "Resumed.",
					Rounds: 1, CutoverAt: cutAt, RecentRounds: noopRounds,
				},
			}},
		}
		now = now.Add(5 * time.Minute)
		mhIngestReplLive(store, agent, rbSnap, resumeSnap)

		reloaded := newMHStore(dir)
		m, ok := reloaded.Get("job:ag-fo5|j-fo5")
		if !ok || m.State != "active" {
			t.Fatalf("FilesOnly livetarget immediate Resume must transition rolled-back -> active, got ok=%v m=%+v", ok, m)
		}
	})

	t.Run("unknown_rolled_back_agent_does_not_match_unrelated_kinds_by_source", func(t *testing.T) {
		dir := t.TempDir()
		store := newMHStore(dir)
		store.now = func() time.Time { return t0.Add(time.Hour) }

		// Seed only shares:sharedsrv (plus plan: and files: migrations for extra isolation).
		if err := store.RecordSync(mhMigrationMeta{
			ID: "shares:sharedsrv", Kind: "shares", Name: "SHAREDSRV", Source: "SHAREDSRV", Target: "FS-NEW", Method: "shares", State: "active",
		}, mhSyncRun{
			DedupeKey: "shares:sharedsrv|1", Kind: "sync", Trigger: "manual",
			StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
		}); err != nil {
			t.Fatal(err)
		}

		// Poll an unknown rolled-back agent job sharing the same Source host name "SHAREDSRV".
		unkAgent := replAgentRecord{ID: "ag-unk", Name: "SHAREDSRV", Address: "10.0.0.99:44380"}
		unkSnap := &replAgentLive{
			Reachable: true, Computer: "SHAREDSRV",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-unk", Name: "SHAREDSRV", FilesOnly: true},
				Status: replJobStatus{
					State: replStatePaused, RescanNext: true,
					Message:   "Rolled back: this server runs again and the job is paused.",
					CutoverAt: t0.Add(30 * time.Minute),
				},
			}},
		}
		mhIngestReplLive(store, unkAgent, nil, unkSnap)

		migs := store.List()
		if len(migs) != 1 {
			t.Fatalf("unknown rolled-back agent falsely matched shares:sharedsrv by Source and created ghost migration: len=%d migs=%+v", len(migs), migs)
		}
		if migs[0].ID != "shares:sharedsrv" || migs[0].State != "active" {
			t.Fatalf("unexpected migration mutated: %+v", migs[0])
		}

		// Verify plan: and files: migrations are likewise isolated.
		if err := store.RecordSync(mhMigrationMeta{
			ID: "plan:p-iso|vm-iso", Kind: "plan", Name: "PLANSRV", Source: "PLANSRV", PlanID: "p-iso", VMID: "vm-iso", Method: "vddk", State: "completed",
		}, mhSyncRun{
			DedupeKey: "plan:p-iso|vm-iso|1", Kind: "sync", Trigger: "scheduled",
			StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.RecordSync(mhMigrationMeta{
			ID: "files:fj-iso", Kind: "files", Name: "FILESSRV", Source: "FILESSRV", Target: "FS-NEW", Method: "files", State: "active",
		}, mhSyncRun{
			DedupeKey: "files:fj-iso|1", Kind: "sync", Trigger: "manual",
			StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
		}); err != nil {
			t.Fatal(err)
		}
		for _, host := range []string{"PLANSRV", "FILESSRV"} {
			mhIngestReplLive(store, replAgentRecord{ID: "ag-u-" + host, Name: host}, nil, &replAgentLive{
				Reachable: true, Computer: host,
				Jobs: []replJobView{{
					Spec: replJobSpec{ID: "j-u-" + host, Name: host, FilesOnly: true},
					Status: replJobStatus{
						State: replStatePaused, RescanNext: true,
						Message:   "Rolled back: this server runs again and the job is paused.",
						CutoverAt: t0.Add(30 * time.Minute),
					},
				}},
			})
		}
		if got := len(store.List()); got != 3 {
			t.Fatalf("expected 3 migrations (no ghost entries from plan/files Source collision), got %d", got)
		}

		// Confirm an unbound volsync:<source> migration DOES still match and coalesce.
		if err := store.RecordSync(mhMigrationMeta{
			ID: "volsync:vsonly", Kind: "livetarget", Name: "VSONLY", Source: "VSONLY", Method: "files", State: "completed",
		}, mhSyncRun{
			DedupeKey: "volsync:vsonly|1", Kind: "sync", Trigger: "scheduled",
			StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
		}); err != nil {
			t.Fatal(err)
		}
		mhIngestReplLive(store, replAgentRecord{ID: "ag-vs", Name: "VSONLY"}, nil, &replAgentLive{
			Reachable: true, Computer: "VSONLY",
			Jobs: []replJobView{{
				Spec: replJobSpec{ID: "j-vs", Name: "VSONLY", FilesOnly: true},
				Status: replJobStatus{
					State: replStatePaused, RescanNext: true,
					Message:   "Rolled back: this server runs again and the job is paused.",
					CutoverAt: t0.Add(30 * time.Minute),
				},
			}},
		})
		if got := len(store.List()); got != 4 {
			t.Fatalf("expected volsync:vsonly to coalesce in place (total 4 migrations), got %d", got)
		}
		if vm, ok := store.Get("job:ag-vs|j-vs"); !ok || vm.State != "rolled-back" {
			t.Fatalf("expected coalesced volsync migration job:ag-vs|j-vs in rolled-back state, got ok=%v m=%+v", ok, vm)
		}
	})
}

// 31. Iter 6 Fixes 1, 2 & 3 regression:
//   - Fix 1: cold-start backfill of volsync.json + real /BYTES Robocopy log must
//     not clobber agents-live.json "failed" or "paused" back to "active", while
//     still upgrading "active" -> "completed" for replStateCutDone.
//   - Fix 2: mhRecordCutoverInFile must not let stale Backfill() "done" cutovers
//     revert a live resumed ("active") or post-rollback "failed" migration back
//     to "completed" (for both migration-plans.json and agents-live.json).
//   - Fix 3: mhMergeMigrations must preserve live / rolled-back dst.State when
//     coalescing an older completed volsync:<source> into job:<agent>|<job>, so
//     subsequent Resume (meta.State="active") cleanly reaches "active".
func TestMigrationHistoryIter6BackfillAndCoalesceStatePreservation(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	writeJSON := func(t *testing.T, root, rel string, v any) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("fix2_live_resumed_or_failed_after_rollback_immune_to_stale_plan_backfill", func(t *testing.T) {
		for _, targetState := range []string{"active", "failed"} {
			targetState := targetState
			t.Run("plan_state_"+targetState, func(t *testing.T) {
				dir := t.TempDir()
				store := newMHStore(dir)
				store.now = func() time.Time { return t0.Add(3 * time.Hour) }

				cutAt := t0.Add(time.Hour)
				meta := mhMigrationMeta{
					ID: "plan:p-iter6|vm-iter6", Kind: "plan", Name: "ERP-I6", Source: "vc01.lab.local",
					Target: "HV-NODE1", PlanID: "p-iter6", PlanName: "Wave 6", VMID: "vm-iter6", Method: "vddk",
				}
				// 1. Live Cutover 1 -> completed.
				if err := store.RecordCutover(meta, mhCutoverRun{
					DedupeKey: "plan:p-iter6|vm-iter6|cut|1", StartedAt: cutAt.Add(-5 * time.Minute), FinishedAt: cutAt,
					DurationSeconds: 300, Status: "done", Mode: "live",
				}); err != nil {
					t.Fatal(err)
				}
				// 2. Live Rollback -> rolled-back.
				rbMeta := meta
				rbMeta.State = "rolled-back"
				if err := store.UpsertMigration(rbMeta); err != nil {
					t.Fatal(err)
				}
				// 3. Live Resume ("active") or post-rollback Failure ("failed").
				nextMeta := meta
				nextMeta.State = targetState
				if err := store.UpsertMigration(nextMeta); err != nil {
					t.Fatal(err)
				}

				// 4. Stale pre-rollback migration-plans.json still reports mbDone + CutOver.
				writeJSON(t, dir, "VMware/migration-plans.json", []*mbPlan{{
					ID: "p-iter6", Name: "Wave 6", Server: "vc01.lab.local", Created: t0,
					Settings: mbSettings{Node: "HV-NODE1"},
					VMs: []*mbVM{{
						ID: "vm-iter6", Name: "ERP-I6", State: mbDone, Seeded: true, Rounds: 2,
						CutOver: cutAt, LastSync: cutAt, LastSeconds: 180, LastVia: "vddk",
						Disks: []string{`D:\Copies\ERP-I6\disk0.vhdx`},
					}},
				}})

				if err := store.Backfill(); err != nil {
					t.Fatal(err)
				}

				reloaded := newMHStore(dir)
				m, ok := reloaded.Get("plan:p-iter6|vm-iter6")
				if !ok {
					t.Fatal("expected plan:p-iter6|vm-iter6 after backfill reload")
				}
				if m.State != targetState {
					t.Fatalf("stale migration-plans.json Backfill() reverted live %q plan back to %q", targetState, m.State)
				}
				sum := reloaded.Summary()
				if sum.Completed != 0 {
					t.Fatalf("expected Summary Completed=0, got %+v", sum)
				}
				if targetState == "active" && sum.Active != 1 {
					t.Fatalf("expected Summary Active=1, got %+v", sum)
				}
				if targetState == "failed" && sum.Failed != 1 {
					t.Fatalf("expected Summary Failed=1, got %+v", sum)
				}
			})
		}
	})

	t.Run("fix2_live_resumed_or_failed_after_rollback_immune_to_stale_agents_live_backfill", func(t *testing.T) {
		cases := []struct {
			name        string
			targetState string
			agentState  string
			staleOffset time.Duration
		}{
			{name: "resumed_active_same_cutover_at", targetState: "active", agentState: replStateIdle, staleOffset: 0},
			{name: "resumed_active_older_cutover_at", targetState: "active", agentState: replStateSyncing, staleOffset: -20 * time.Minute},
			{name: "post_rollback_failed_older_cutover_at", targetState: "failed", agentState: replStateError, staleOffset: -20 * time.Minute},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				store := newMHStore(dir)
				now := t0.Add(time.Hour)
				store.now = func() time.Time { return now }

				agent := replAgentRecord{ID: "ag-i6", Name: "APP-I6", Address: "10.0.0.60:44380"}
				cutAt := t0.Add(time.Hour)
				rounds := []replRoundRecord{
					{Seq: 1, Round: 1, Kind: "initial", Status: "ok", StartedAt: t0, FinishedAt: t0.Add(5 * time.Minute), DurationSeconds: 300, Read: 1 << 30, Sent: 512 << 20},
					{Seq: 2, Round: 2, Kind: "cutover", Status: "ok", Final: true, CutoverAttempt: 1, StartedAt: cutAt.Add(-2 * time.Minute), FinishedAt: cutAt, DurationSeconds: 120, Read: 64 << 20, Sent: 32 << 20},
				}
				// 1. Cutover 1 -> completed.
				cutSnap := &replAgentLive{
					Reachable: true, Version: "3.5.61", Computer: "APP-I6",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-i6", Name: "APP-I6", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: replStateCutDone, Rounds: 2, CutoverAt: cutAt, RecentRounds: rounds,
						},
					}},
				}
				mhIngestReplLive(store, agent, nil, cutSnap)

				// 2. Rollback -> rolled-back.
				rbSnap := &replAgentLive{
					Reachable: true, Version: "3.5.61", Computer: "APP-I6",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-i6", Name: "APP-I6", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: replStatePaused, RescanNext: true,
							Message: "Rolled back: this server runs again and the job is paused.",
							Rounds:  2, CutoverAt: cutAt, RecentRounds: rounds,
						},
					}},
				}
				now = cutAt.Add(10 * time.Minute)
				mhIngestReplLive(store, agent, cutSnap, rbSnap)

				// 3. Resume ("active") or post-rollback error ("failed").
				nextSnap := &replAgentLive{
					Reachable: true, Version: "3.5.61", Computer: "APP-I6",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-i6", Name: "APP-I6", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: tc.agentState, RescanNext: true,
							Message: "Resumed after rollback.",
							Rounds:  2, CutoverAt: cutAt, RecentRounds: rounds,
						},
					}},
				}
				now = cutAt.Add(20 * time.Minute)
				mhIngestReplLive(store, agent, rbSnap, nextSnap)

				mBefore, ok := store.Get("job:ag-i6|j-i6")
				if !ok || mBefore.State != tc.targetState {
					t.Fatalf("expected live %q before backfill, got ok=%v m=%+v", tc.targetState, ok, mBefore)
				}

				// 4. Stale pre-rollback agents-live.json still showing replStateCutDone.
				staleLive := &replAgentLive{
					Reachable: true, Version: "3.5.61", Computer: "APP-I6",
					Jobs: []replJobView{{
						Spec: replJobSpec{ID: "j-i6", Name: "APP-I6", Receiver: replReceiverLink{Address: "HV01:44391"}},
						Status: replJobStatus{
							State: replStateCutDone, Rounds: 2, CutoverAt: cutAt.Add(tc.staleOffset), RecentRounds: rounds,
						},
					}},
				}
				writeJSON(t, dir, "Replication/agents-live.json", map[string]*replAgentLive{
					agent.ID: staleLive,
				})

				now = cutAt.Add(30 * time.Minute)
				if err := store.Backfill(); err != nil {
					t.Fatal(err)
				}

				reloaded := newMHStore(dir)
				m, ok := reloaded.Get("job:ag-i6|j-i6")
				if !ok {
					t.Fatal("expected job:ag-i6|j-i6 after backfill reload")
				}
				if m.State != tc.targetState {
					t.Fatalf("stale agents-live.json Backfill() reverted live %q agent back to %q", tc.targetState, m.State)
				}
				sum := reloaded.Summary()
				if sum.Completed != 0 {
					t.Fatalf("expected Summary Completed=0, got %+v", sum)
				}
				if tc.targetState == "active" && sum.Active != 1 {
					t.Fatalf("expected Summary Active=1, got %+v", sum)
				}
				if tc.targetState == "failed" && sum.Failed != 1 {
					t.Fatalf("expected Summary Failed=1, got %+v", sum)
				}
			})
		}
	})

	t.Run("fix1_cold_start_backfill_preserves_failed_paused_and_upgrades_completed", func(t *testing.T) {
		cases := []struct {
			name          string
			agentState    string
			wantState     string
			wantActive    int
			wantCompleted int
			wantFailed    int
			withCutover   bool
		}{
			{name: "agents_live_failed", agentState: replStateError, wantState: "failed", wantFailed: 1},
			{name: "agents_live_paused", agentState: replStatePaused, wantState: "paused", wantActive: 1},
			{name: "agents_live_completed", agentState: replStateCutDone, wantState: "completed", wantCompleted: 1, withCutover: true},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				cutAt := t0.Add(time.Hour)

				writeJSON(t, dir, "Replication/volsync.json", vsPlan{
					Source: "COLD-FP", Agent: "ag-fp", Job: "j-fp", ReadAt: t0,
					Pairs: []vsPair{
						{
							Letter: "C", Label: "System", Dest: `C:\Moved\C`,
							StartedAt: t0, LastPass: t0.Add(15 * time.Minute), LastDurationSeconds: 900,
							Files: 500, Copied: 500, Bytes: 5 << 20, State: "ok",
						},
						{
							Letter: "D", Label: "Data", Dest: `D:\Moved\D`,
							StartedAt: t0, LastPass: t0.Add(25 * time.Minute), LastDurationSeconds: 1500,
							Files: 200, Copied: 200, Bytes: 2 << 20, State: "ok",
						},
					},
				})
				st := replJobStatus{
					State:   tc.agentState,
					Rounds:  2,
					Message: "Status message for " + tc.name,
					RecentRounds: []replRoundRecord{
						{
							Seq: 1, Round: 1, Kind: "initial", Status: "ok",
							StartedAt: t0, FinishedAt: t0.Add(10 * time.Minute), DurationSeconds: 600,
							Read: 1 << 30, Sent: 512 << 20,
						},
						{
							Seq: 2, Round: 2, Kind: "sync", Status: "ok",
							StartedAt: t0.Add(30 * time.Minute), FinishedAt: t0.Add(35 * time.Minute), DurationSeconds: 300,
							Read: 128 << 20, Sent: 64 << 20,
						},
					},
				}
				if tc.agentState == replStateError {
					st.Failures = 1
					st.LastError = "destination receiver unreachable"
					st.RecentRounds[1].Status = "failed"
					st.RecentRounds[1].Error = st.LastError
				}
				if tc.withCutover {
					st.CutoverAt = cutAt
					st.RecentRounds[1].Kind = "cutover"
					st.RecentRounds[1].Final = true
					st.RecentRounds[1].CutoverAttempt = 1
					st.RecentRounds[1].StartedAt = cutAt.Add(-3 * time.Minute)
					st.RecentRounds[1].FinishedAt = cutAt
					st.RecentRounds[1].DurationSeconds = 180
				}
				writeJSON(t, dir, "Replication/agents-live.json", map[string]*replAgentLive{
					"ag-fp": {
						Reachable: true,
						Version:   "3.5.61",
						Computer:  "COLD-FP",
						Jobs: []replJobView{{
							Spec:   replJobSpec{ID: "j-fp", Name: "COLD-FP", Receiver: replReceiverLink{Address: "HV01:44391"}},
							Status: st,
						}},
					},
				})

				// Real /BYTES Robocopy log so step 3 (mhBackfillRobocopyLogs) genuinely parses & ingests it.
				logDir := filepath.Join(dir, "Logs", "Data-Drives")
				if err := os.MkdirAll(logDir, 0700); err != nil {
					t.Fatal(err)
				}
				roboLog := strings.Join([]string{
					"-------------------------------------------------------------------------------",
					"   ROBOCOPY     ::     Robust File Copy for Windows",
					"-------------------------------------------------------------------------------",
					"  Started : Friday, December 11, 2026 10:10:00 AM",
					"   Source : \\\\COLD-FP\\D$\\",
					"     Dest : D:\\Moved\\D\\",
					"                Total    Copied   Skipped  Mismatch    FAILED    Extras",
					"     Dirs :        10         2         8         0         0         0",
					"    Files :       200        15       185         0         0         0",
					"    Bytes :  10485760   1048576   9437184         0         0         0",
					"    Times :   0:01:00   0:00:50                       0:00:00   0:00:10",
					"    Ended : Friday, December 11, 2026 10:11:00 AM",
				}, "\r\n")
				if err := os.WriteFile(filepath.Join(logDir, "D-20261211-101100.log"), []byte(roboLog), 0600); err != nil {
					t.Fatal(err)
				}

				store := newMHStore(dir)
				store.now = func() time.Time { return t0.Add(2 * time.Hour) }
				if err := store.Backfill(); err != nil {
					t.Fatal(err)
				}

				reloaded := newMHStore(dir)
				m, ok := reloaded.Get("job:ag-fp|j-fp")
				if !ok {
					t.Fatal("expected job:ag-fp|j-fp after cold-start backfill")
				}
				if m.State != tc.wantState {
					t.Fatalf("cold-start backfill got State=%q, want %q", m.State, tc.wantState)
				}
				foundRobo := false
				for _, s := range m.Syncs {
					if strings.HasPrefix(s.DedupeKey, "robocopy:") {
						foundRobo = true
						break
					}
				}
				if !foundRobo {
					t.Fatalf("expected Robocopy log sync run (robocopy:*) to be ingested, got syncs=%+v", m.Syncs)
				}
				sum := reloaded.Summary()
				if sum.Active != tc.wantActive || sum.Completed != tc.wantCompleted || sum.Failed != tc.wantFailed {
					t.Fatalf("expected Summary Active=%d Completed=%d Failed=%d, got %+v", tc.wantActive, tc.wantCompleted, tc.wantFailed, sum)
				}
			})
		}
	})

	t.Run("fix3_coalesce_completed_volsync_into_live_rolled_back_job_allows_resume", func(t *testing.T) {
		for _, srcBackfilled := range []bool{false, true} {
			srcBackfilled := srcBackfilled
			subName := "live_volsync"
			if srcBackfilled {
				subName = "backfilled_volsync"
			}
			t.Run(subName, func(t *testing.T) {
				root := t.TempDir()
				completedAt := t0.Add(time.Hour)
				initial := mhFile{
					Version:   mhSchemaVersion,
					UpdatedAt: completedAt.Add(15 * time.Minute),
					Migrations: []mhMigration{
						{
							ID: "job:ag-coalrb|j-coalrb", Kind: "agent", Name: "COALRB", Source: "10.0.0.9",
							AgentID: "ag-coalrb", JobID: "j-coalrb", Method: "block", State: "rolled-back", Backfilled: false,
							NextSeq: 1,
							Syncs: []mhSyncRun{{
								ID: "sync-1", DedupeKey: "j-coalrb-sync-1", Seq: 1, Kind: "initial", Trigger: "scheduled",
								StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
							}},
						},
						{
							ID: "volsync:coalrb", Kind: "livetarget", Name: "COALRB", Source: "COALRB",
							Method: "files", State: "completed", CompletedAt: completedAt, Backfilled: srcBackfilled,
							NextSeq: 1,
							Syncs: []mhSyncRun{{
								ID: "sync-1", DedupeKey: "v-coalrb-sync-1", Seq: 1, Kind: "cutover", Trigger: "cutover",
								StartedAt: completedAt.Add(-5 * time.Minute), FinishedAt: completedAt, DurationSeconds: 300, Status: "ok", Backfilled: srcBackfilled,
							}},
							Cutovers: []mhCutoverRun{{
								ID: "cut-1", DedupeKey: "v-coalrb-cut-1",
								StartedAt: completedAt.Add(-10 * time.Minute), FinishedAt: completedAt, DurationSeconds: 600, Status: "done", Mode: "files", Backfilled: srcBackfilled,
							}},
						},
					},
				}
				writeJSON(t, root, "History/migration-history.json", initial)

				store := newMHStore(root)
				store.now = func() time.Time { return completedAt.Add(30 * time.Minute) }
				// Operator resumes job:ag-coalrb|j-coalrb with resolved Source="COALRB" (triggers coalesce + Resume).
				if err := store.UpsertMigration(mhMigrationMeta{
					ID: "job:ag-coalrb|j-coalrb", Kind: "agent", Name: "COALRB", Source: "COALRB",
					AgentID: "ag-coalrb", JobID: "j-coalrb", Method: "block", State: "active",
				}); err != nil {
					t.Fatal(err)
				}

				reloaded := newMHStore(root)
				if got := len(reloaded.List()); got != 1 {
					t.Fatalf("expected volsync:coalrb to coalesce into job:ag-coalrb|j-coalrb, got %d migrations", got)
				}
				m, ok := reloaded.Get("job:ag-coalrb|j-coalrb")
				if !ok {
					t.Fatal("missing coalesced job:ag-coalrb|j-coalrb")
				}
				if m.State != "active" {
					t.Fatalf("expected resumed coalesced migration State=active (not locked in completed), got %q", m.State)
				}
				if len(m.Cutovers) != 1 || len(m.Syncs) != 2 {
					t.Fatalf("expected coalesced syncs=2 and cutovers=1, got syncs=%d cutovers=%d", len(m.Syncs), len(m.Cutovers))
				}
				if sum := reloaded.Summary(); sum.Active != 1 || sum.Completed != 0 {
					t.Fatalf("expected Summary Active=1 Completed=0, got %+v", sum)
				}
			})
		}

		// Also verify a backfilled completed volsync:<src> never clobbers a live active job:<agent>|<job>.
		t.Run("backfilled_completed_volsync_does_not_clobber_live_active_job", func(t *testing.T) {
			root := t.TempDir()
			completedAt := t0.Add(time.Hour)
			initial := mhFile{
				Version:   mhSchemaVersion,
				UpdatedAt: completedAt.Add(15 * time.Minute),
				Migrations: []mhMigration{
					{
						ID: "job:ag-liveact|j-liveact", Kind: "agent", Name: "LIVEACT", Source: "10.0.0.10",
						AgentID: "ag-liveact", JobID: "j-liveact", Method: "block", State: "active", Backfilled: false,
						NextSeq: 1,
						Syncs: []mhSyncRun{{
							ID: "sync-1", DedupeKey: "j-liveact-sync-1", Seq: 1, Kind: "initial", Trigger: "scheduled",
							StartedAt: t0, FinishedAt: t0.Add(time.Minute), DurationSeconds: 60, Status: "ok",
						}},
					},
					{
						ID: "volsync:liveact", Kind: "livetarget", Name: "LIVEACT", Source: "LIVEACT",
						Method: "files", State: "completed", CompletedAt: completedAt, Backfilled: true,
						Cutovers: []mhCutoverRun{{
							ID: "cut-1", DedupeKey: "v-liveact-cut-1",
							StartedAt: completedAt.Add(-5 * time.Minute), FinishedAt: completedAt, DurationSeconds: 300, Status: "done", Mode: "files", Backfilled: true,
						}},
					},
				},
			}
			writeJSON(t, root, "History/migration-history.json", initial)

			store := newMHStore(root)
			store.now = func() time.Time { return completedAt.Add(30 * time.Minute) }
			if err := store.UpsertMigration(mhMigrationMeta{
				ID: "job:ag-liveact|j-liveact", Kind: "agent", Name: "LIVEACT", Source: "LIVEACT",
				AgentID: "ag-liveact", JobID: "j-liveact", Method: "block", State: "active",
			}); err != nil {
				t.Fatal(err)
			}

			reloaded := newMHStore(root)
			m, ok := reloaded.Get("job:ag-liveact|j-liveact")
			if !ok || m.State != "active" {
				t.Fatalf("backfilled completed volsync clobbered live active job during coalesce: ok=%v m=%+v", ok, m)
			}
		})
	})
}

func TestMigrationHistoryBackfillSharesMultipleFailedCodes(t *testing.T) {
	root := t.TempDir()
	syncMs := time.Date(2026, 12, 11, 15, 20, 0, 0, time.UTC).UnixMilli()
	payload, err := json.Marshal(map[string]any{
		"source": "FS-OLD-07",
		"target": "FS-NEW-01",
		"plan": []map[string]any{
			{
				"name":           "SharedDocs",
				"destName":       "SharedDocs",
				"destPath":       `F:\Shares\SharedDocs`,
				"status":         "warn",
				"message":        "2 files failed to copy",
				"lastSyncUnixMs": syncMs,
				"check": map[string]any{
					"result":        "warn",
					"expected":      100,
					"copied":        98,
					"same":          0,
					"failed":        2,
					"bytesExpected": 1024,
					"bytesCopied":   512,
					"failedTotal":   2,
					"failedFiles": []map[string]any{
						{"path": `\\FS-OLD-07\SharedDocs\locked.xlsx`, "code": 32, "error": "File is in use by another process"},
						{"path": `\\FS-OLD-07\SharedDocs\private\acl.docx`, "code": 5, "error": "Access denied"},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(root, "Migrations", "FS-OLD-07", "state.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	fjPayload, err := json.Marshal(map[string]any{
		"jobs": []map[string]any{
			{
				"id":       "aabbccddeeff",
				"name":     "Colliding Files Job",
				"source":   "FS-OLD-07",
				"target":   "FS-NEW-01",
				"lastSync": "2026-12-11T15:15:00Z",
				"items": []map[string]any{
					{"name": "Finance", "destPath": `E:\Shares\Finance`, "status": "done", "files": 10, "copied": 1, "bytes": 1024},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fjPath := filepath.Join(root, "FileJobs", "file-jobs.json")
	if err := os.MkdirAll(filepath.Dir(fjPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fjPath, fjPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	store := newMHStore(root)
	wantID := "shares:" + strings.ToLower(migrateWorkKey("FS-OLD-07", "FS-NEW-01"))
	m, ok := store.Get(wantID)
	if !ok {
		t.Fatalf("expected %s migration to backfill (got %+v)", wantID, store.List())
	}
	if m.ErrorCount < 2 || len(m.Syncs) == 0 || len(m.Syncs[0].Errors) < 2 {
		t.Fatalf("expected both code 32 and code 5 errors, got errorCount=%d syncs=%+v", m.ErrorCount, m.Syncs)
	}
	gotCodes := map[string]bool{}
	for _, er := range m.Syncs[0].Errors {
		gotCodes[er.Code] = true
	}
	if !gotCodes["32"] || !gotCodes["5"] {
		t.Fatalf("expected error codes 32 and 5, got %v", gotCodes)
	}
	looked, lok := mhLookupMigration(store, "shares:FS-OLD-07", "", "", "", "", "")
	if !lok || looked == nil || looked.Kind != "shares" || looked.ID != wantID {
		t.Fatalf("expected shares:FS-OLD-07 lookup to resolve %s (kind=shares), got ok=%v m=%+v", wantID, lok, looked)
	}
}

// The "With errors" tile counts the migrations that the page's errors filter lists.
func TestMigrationHistorySummaryCountsMigrationsWithErrors(t *testing.T) {
	sum := mhSummarizeMigrations([]mhMigration{
		{ID: "a", ErrorCount: 3}, {ID: "b", FailedSyncCount: 1}, {ID: "c", ErrorCount: 1, FailedSyncCount: 1}, {ID: "d", SyncCount: 4},
	})
	if sum.MigrationsWithErrors != 3 {
		t.Fatalf("migrationsWithErrors = %d, want 3", sum.MigrationsWithErrors)
	}
	raw, err := json.Marshal(sum)
	if err != nil || !strings.Contains(string(raw), `"migrationsWithErrors":3`) {
		t.Fatalf("the page doesn't get migrationsWithErrors: %s %v", raw, err)
	}
}

// Lab fault 320: History called a rolled back plan VM completed. A new
// cutover after Migrate again completes it as before.
func TestHistorySaysThatAPlanVMWasRolledBack(t *testing.T) {
	plan, vm := &mbPlan{ID: "p1", Name: "Wave 1"}, &mbVM{ID: "vm-1", Name: "APP01"}
	m := mhMigration{Kind: "plan", State: "completed"}
	if meta := mbHistoryMeta(plan, vm); meta.ID != "plan:p1|vm-1" || !mhApplyMigrationMeta(&m, meta) || m.State != "rolled-back" {
		t.Fatalf("%+v: still %q", meta, m.State)
	}
	if mhApplyMigrationMeta(&m, mhMigrationMeta{Kind: "plan", State: "active"}); m.State != "active" {
		t.Fatalf("a sync after Migrate again left it %q", m.State)
	}
}
