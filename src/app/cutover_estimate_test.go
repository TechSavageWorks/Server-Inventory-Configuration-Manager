package main

import (
	"testing"
	"time"
)

func ceBoolPtr(b bool) *bool { return &b }

func assertValidCutoverEstimate(t *testing.T, est ceResult) {
	t.Helper()
	if len(est.Phases) != 4 {
		t.Fatalf("expected 4 canonical phases, got %d", len(est.Phases))
	}
	want := []struct{ id, title string }{
		{mhPhaseFinalCopySource, mhTitleFinalCopySource},
		{mhPhaseTurnOffSource, mhTitleTurnOffSource},
		{mhPhaseFinalCopyDest, mhTitleFinalCopyDest},
		{mhPhaseRebootDest, mhTitleRebootDest},
	}
	var sum int64
	for i, p := range est.Phases {
		if p.ID != want[i].id || p.Title != want[i].title {
			t.Fatalf("phase %d mismatch: got (%q,%q), want (%q,%q)", i, p.ID, p.Title, want[i].id, want[i].title)
		}
		if p.MinSeconds < 0 || p.MinSeconds > p.Seconds || p.Seconds > p.MaxSeconds {
			t.Fatalf("phase %s bounds invalid: min=%d sec=%d max=%d", p.ID, p.MinSeconds, p.Seconds, p.MaxSeconds)
		}
		if p.Basis == "" {
			t.Fatalf("phase %s missing basis", p.ID)
		}
		if !p.Applicable && (p.Seconds != 0 || p.MinSeconds != 0 || p.MaxSeconds != 0 || p.Source != "not_applicable") {
			t.Fatalf("non-applicable phase %s invalid: %+v", p.ID, p)
		}
		if p.Applicable && p.Source == "not_applicable" {
			t.Fatalf("applicable phase %s must not use not_applicable source", p.ID)
		}
		sum += p.Seconds
	}
	if est.TotalSeconds != sum {
		t.Fatalf("totalSeconds=%d != sum(phases)=%d", est.TotalSeconds, sum)
	}
	if est.MinSeconds > est.TotalSeconds || est.TotalSeconds > est.MaxSeconds {
		t.Fatalf("total bounds invalid: min=%d total=%d max=%d", est.MinSeconds, est.TotalSeconds, est.MaxSeconds)
	}
}

func TestCutoverEstimateAllTopologiesAndInvariants(t *testing.T) {
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	cases := []struct {
		id, kind, method, wantTopo string
	}{
		{"job:t|f", "livetarget", "files", "live-files"},
		{"job:t|v", "livetarget", "vhdx", "live-vhdx"},
		{"job:t|c", "livetarget", "chained", "live-chained"},
		{"job:t|ah", "agent", "hyperv", "agent-hyperv"},
		{"job:t|ar", "agent", "raw", "agent-raw"},
		{"job:t|ac", "agent", "chained", "agent-chained"},
		{"plan:p|1", "vmplan", "vddk", "vmplan-direct"},
		{"plan:p|2", "vmplan", "export", "vmplan-export"},
		{"files:fj", "filejob", "files", "filejobs"},
		{"shares:s1", "shares", "shares", "shares"},
	}
	for _, tc := range cases {
		m := mhMigration{
			ID:         tc.id,
			Kind:       tc.kind,
			Name:       "SRV-" + tc.wantTopo,
			Method:     tc.method,
			SyncCount:  6,
			LastSyncAt: now.Add(-15 * time.Minute),
			Drives: []mhDriveSummary{{
				Key:                "C:",
				SourceBytes:        60 << 30,
				UsedBytes:          64 << 30,
				ShadowStorageBytes: 4 << 30,
				SyncCount:          6,
				DeltaCount:         5,
				MedianDeltaSeconds: 180,
				MedianRateBps:      100 << 20,
				LastSyncAt:         now.Add(-15 * time.Minute),
				LastOKAt:           now.Add(-15 * time.Minute),
			}},
		}
		est := ceEstimateMigration(m, ceContext{}, ceOptions{}, now)
		if est.Topology != tc.wantTopo {
			t.Fatalf("%s: got topology %q, want %q", tc.id, est.Topology, tc.wantTopo)
		}
		assertValidCutoverEstimate(t, est)
	}
}

func TestCutoverEstimateVSSAndParallelAndChainedZeroDoubleCount(t *testing.T) {
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)

	// 1. VSS exclusion: 296 GiB shadowStorageBytes must not inflate Phase 1.
	low := mhMigration{
		ID: "job:a|low", Kind: "livetarget", Method: "files", Name: "LOW",
		Drives: []mhDriveSummary{{Key: "D:", SourceBytes: 72 << 30, UsedBytes: 72 << 30, MedianRateBps: 100 << 20}},
	}
	high := mhMigration{
		ID: "job:a|high", Kind: "livetarget", Method: "files", Name: "HIGH",
		Drives: []mhDriveSummary{{Key: "D:", SourceBytes: 72 << 30, UsedBytes: 368 << 30, ShadowStorageBytes: 296 << 30, MedianRateBps: 100 << 20}},
	}
	eLow := ceEstimateMigration(low, ceContext{}, ceOptions{FullReadAtCut: ceBoolPtr(true)}, now)
	eHigh := ceEstimateMigration(high, ceContext{}, ceOptions{FullReadAtCut: ceBoolPtr(true)}, now)
	assertValidCutoverEstimate(t, eLow)
	assertValidCutoverEstimate(t, eHigh)
	if eLow.Phases[0].Seconds != eHigh.Phases[0].Seconds {
		t.Fatalf("VSS inflated Phase 1: low=%d high=%d", eLow.Phases[0].Seconds, eHigh.Phases[0].Seconds)
	}

	// 2. Parallel live-files tracks longest drive (< sum), while direct Phase 3 stays invariant.
	par := mhMigration{
		ID: "job:a|par", Kind: "livetarget", Method: "files", Name: "PAR", SyncCount: 8, LastSyncAt: now.Add(-10 * time.Minute),
		Drives: []mhDriveSummary{
			{Key: "C:", SyncCount: 8, DeltaCount: 7, MedianDeltaSeconds: 105, LastOKAt: now},
			{Key: "D:", SyncCount: 8, DeltaCount: 7, MedianDeltaSeconds: 190, LastOKAt: now},
			{Key: "E:", SyncCount: 8, DeltaCount: 7, MedianDeltaSeconds: 390, LastOKAt: now},
		},
	}
	ePar := ceEstimateMigration(par, ceContext{}, ceOptions{}, now)
	assertValidCutoverEstimate(t, ePar)
	if ePar.Phases[0].Seconds != 390 {
		t.Fatalf("parallel Phase 1 got %d, want 390", ePar.Phases[0].Seconds)
	}

	// 3. Chained Hop-2 backlog increases Phase 3 without inflating Phase 1.
	chainMig := mhMigration{
		ID: "job:ag|ch", Kind: "agent", Name: "CHAIN", SyncCount: 1, LastSyncAt: now.Add(-10 * time.Minute),
		Drives: []mhDriveSummary{{Key: "0", SourceBytes: 120 << 30, UsedBytes: 120 << 30, SyncCount: 1, LastOKAt: now}},
	}
	ctxLow := ceContext{AgentJob: &replJobView{
		Spec:   replJobSpec{ID: "ch", Receiver: replReceiverLink{Address: "R:44380", Then: &replReceiverLink{Address: "D:44380"}}},
		Status: replJobStatus{Rounds: 5, LastRead: 4 << 30, LastEnd: now, Disks: []replDiskStatus{{Source: "0", Read: 4 << 30, Forward: &vmForwardStatus{State: "running", Pending: 0}}}},
	}}
	ctxHigh := ceContext{AgentJob: &replJobView{
		Spec:   replJobSpec{ID: "ch", Receiver: replReceiverLink{Address: "R:44380", Then: &replReceiverLink{Address: "D:44380"}}},
		Status: replJobStatus{Rounds: 5, LastRead: 4 << 30, LastEnd: now, Disks: []replDiskStatus{{Source: "0", Read: 4 << 30, Forward: &vmForwardStatus{State: "running", Pending: 2048}}}},
	}}
	ec1 := ceEstimateMigration(chainMig, ctxLow, ceOptions{}, now)
	ec2 := ceEstimateMigration(chainMig, ctxHigh, ceOptions{}, now)
	assertValidCutoverEstimate(t, ec1)
	assertValidCutoverEstimate(t, ec2)
	if ec1.Phases[0].Seconds != ec2.Phases[0].Seconds {
		t.Fatalf("Hop-2 pending chunks changed Phase 1: %d vs %d", ec1.Phases[0].Seconds, ec2.Phases[0].Seconds)
	}
	if ec2.Phases[2].Seconds <= ec1.Phases[2].Seconds {
		t.Fatalf("Hop-2 pending chunks must increase Phase 3: %d vs %d", ec2.Phases[2].Seconds, ec1.Phases[2].Seconds)
	}
}

func TestCutoverEstimateMeasuredPhasesAndTogglesAndStale(t *testing.T) {
	now := time.Date(2026, 12, 11, 16, 0, 0, 0, time.UTC)
	m := mhMigration{
		ID: "job:a|m", Kind: "livetarget", Method: "files", Name: "MEAS", SyncCount: 14, LastSyncAt: now.Add(-15 * time.Minute),
		Drives: []mhDriveSummary{{Key: "C:", SyncCount: 14, DeltaCount: 13, MedianDeltaSeconds: 200, LastOKAt: now}},
		Cutovers: []mhCutoverRun{{
			ID: "cut-1", Status: "done", DurationSeconds: 700,
			Phases: []mhCutoverPhase{
				{ID: mhPhaseFinalCopySource, Title: mhTitleFinalCopySource, DurationSeconds: 200, Status: "done"},
				{ID: mhPhaseTurnOffSource, Title: mhTitleTurnOffSource, DurationSeconds: 145, Status: "done"},
				{ID: mhPhaseFinalCopyDest, Title: mhTitleFinalCopyDest, DurationSeconds: 95, Status: "done"},
				{ID: mhPhaseRebootDest, Title: mhTitleRebootDest, DurationSeconds: 210, Status: "done"},
			},
		}},
	}
	est := ceEstimateMigration(m, ceContext{}, ceOptions{Shutdown: ceBoolPtr(true), Restart: ceBoolPtr(true)}, now)
	assertValidCutoverEstimate(t, est)
	if est.Confidence != "high" {
		t.Fatalf("expected high confidence, got %q", est.Confidence)
	}
	if est.Phases[1].Seconds != 145 || est.Phases[1].Source != "measured" {
		t.Fatalf("Phase 2 measured mismatch: %+v", est.Phases[1])
	}
	if est.Phases[2].Seconds != 95 || est.Phases[2].Source != "measured" {
		t.Fatalf("Phase 3 measured mismatch: %+v", est.Phases[2])
	}
	if est.Phases[3].Seconds != 210 || est.Phases[3].Source != "measured" {
		t.Fatalf("Phase 4 measured mismatch: %+v", est.Phases[3])
	}

	off := ceEstimateMigration(m, ceContext{}, ceOptions{Shutdown: boolPtr(false), Restart: boolPtr(false)}, now)
	assertValidCutoverEstimate(t, off)
	if est.TotalSeconds-off.TotalSeconds != 145+210 {
		t.Fatalf("toggle delta mismatch: est=%d off=%d", est.TotalSeconds, off.TotalSeconds)
	}

	// 7-day stale data must never report high confidence.
	m.LastSyncAt = now.Add(-7 * 24 * time.Hour)
	m.Drives[0].LastSyncAt = m.LastSyncAt
	staleEst := ceEstimateMigration(m, ceContext{}, ceOptions{}, now)
	if staleEst.Confidence == "high" || staleEst.DataAgeSeconds < 6*86400 || len(staleEst.Warnings) == 0 {
		t.Fatalf("stale downgrade failed: %+v", staleEst)
	}
}

// The .avhdx of a removed checkpoint is not a disk of the final copy.
func TestCutoverEstimateLeavesOutDisksThatAreGone(t *testing.T) {
	all := []mhDriveSummary{{Key: "APP01.vhdx"}, {Key: "APP01_0F1E.avhdx"}}
	drive := func(keys ...string) []mhDriveSync {
		out := []mhDriveSync{}
		for _, k := range keys {
			out = append(out, mhDriveSync{Key: k})
		}
		return out
	}
	syncs := []mhSyncRun{{Status: "ok", Drives: drive("APP01_0F1E.avhdx")}, {Status: "ok", Drives: drive("APP01.vhdx")}, {Status: "failed", Drives: drive("APP01_0F1E.avhdx")}}
	if got := ceCurrentDisks(all, syncs); len(got) != 1 || got[0].Key != "APP01.vhdx" {
		t.Fatalf("disks of the final copy: %+v", got)
	}
	if got := ceCurrentDisks(all, nil); len(got) != 2 {
		t.Fatalf("without a good sync every disk stays: %+v", got)
	}
}
