package main

import (
	"strings"
	"testing"
	"time"
)

// Rule 290: the final copy of a seeded file drive is the changes since its
// last complete pass at the measured copy speed plus a recheck term from
// that pass, never the whole drive over the live (idle) fill rate.

func ceI64(v int64) *int64 { return &v }

// ceIncidentFixture is the 2026-12-16 DEPOTMAINNEW job: C: (files method),
// D: and E: copied as files by the target, E: 3 TB with 42 million files,
// its last complete pass 49 minutes ago and the destination filling at a
// few KB/s while the next pass scans.
func ceIncidentFixture(now time.Time) (mhMigration, ceContext) {
	const tb = int64(1) << 40
	last := now.Add(-49 * time.Minute)
	pairs := []vsPair{
		{Letter: "C", System: true, UsedBytes: 120 << 30, SourceBytes: 110 << 30, Files: 600000, LastPass: last, LastDurationSeconds: 900, PassBytes: ceI64(2 << 30), PassCount: 40, State: "done", LastOK: last},
		{Letter: "D", UsedBytes: 400 << 30, SourceBytes: 400 << 30, Files: 3000000, LastPass: last, LastDurationSeconds: 1500, PassBytes: ceI64(1 << 30), PassCount: 40, State: "done", LastOK: last},
		// E: locked files on every pass, so it never had a clean pass
		// (LastOK zero); a pass is running now and only scanning.
		{Letter: "E", UsedBytes: 3 * tb, SourceBytes: 3 * tb, Files: 42000000, Failed: 12, LastPass: last, LastDurationSeconds: 2 * 3600, PassBytes: ceI64(6 << 30), PassCount: 38, State: "running", Rate: 3000},
	}
	ctx := ceContext{
		VolSync:  &vsPlan{Agent: "ag", Job: "j", Source: "DEPOTMAINNEW", SystemMethod: "files", Every: 60, Shutdown: true, Restart: true, Pairs: pairs},
		AgentJob: &replJobView{Spec: replJobSpec{ID: "j", FilesOnly: true, FullReadAtCutover: true}},
	}
	m := mhMigration{ID: "job:ag|j", Kind: "agent", Name: "DEPOTMAINNEW", AgentID: "ag", JobID: "j", Method: "files"}
	return m, ctx
}

func TestCutoverEstimateFileDriveFinalPassIncident(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		mutate func(*mhMigration, *ceContext)
	}{
		{"no history, files-only job", func(m *mhMigration, c *ceContext) {}},
		{"history with scan-diluted rates", func(m *mhMigration, c *ceContext) {
			m.SyncCount, m.LastSyncAt = 38, now.Add(-49*time.Minute)
			m.Drives = []mhDriveSummary{
				{Key: "C:", Kind: "volume", SyncCount: 38, DeltaCount: 37, MedianDeltaSeconds: 880, MedianRateBps: 2500000, LastSeconds: 900, LastSyncAt: now.Add(-49 * time.Minute)},
				{Key: "D:", Kind: "volume", SyncCount: 38, DeltaCount: 37, MedianDeltaSeconds: 1400, MedianRateBps: 700000, LastSeconds: 1500, LastSyncAt: now.Add(-49 * time.Minute)},
				{Key: "E:", Kind: "volume", SourceBytes: 3 << 40, SyncCount: 38, DeltaCount: 37, MedianDeltaSeconds: 7000, MedianRateBps: 4000, LastSeconds: 7200, LastSyncAt: now.Add(-49 * time.Minute)},
			}
		}},
		{"full read at cutover asked for", func(m *mhMigration, c *ceContext) {}},
	}
	for _, tc := range cases {
		m, ctx := ceIncidentFixture(now)
		tc.mutate(&m, &ctx)
		opts := ceOptions{}
		if strings.HasPrefix(tc.name, "full read") {
			opts.FullReadAtCut = ceBoolPtr(true)
		}
		est := ceEstimateMigration(m, ctx, opts, now)
		assertValidCutoverEstimate(t, est)
		p1 := est.Phases[0]
		if est.Insufficient || p1.Insufficient || p1.Capped {
			t.Fatalf("%s: measured drives reported as unknown: %+v", tc.name, p1)
		}
		// E: rechecks for about its last pass (2 h) and copies a few GB:
		// well under a day, never 168 days.
		if p1.Seconds < 2*3600 || p1.Seconds > 6*3600 {
			t.Fatalf("%s: final copy %d s (%s); want about the last full pass of E:", tc.name, p1.Seconds, ceShortDur(p1.Seconds))
		}
		if est.TotalSeconds > 12*3600 || est.MaxSeconds > 24*3600 {
			t.Fatalf("%s: total %d max %d", tc.name, est.TotalSeconds, est.MaxSeconds)
		}
		var e *ceDriveEstimate
		for i := range p1.Drives {
			if p1.Drives[i].Key == "E:" {
				e = &p1.Drives[i]
			}
		}
		if e == nil {
			t.Fatalf("%s: no E: drive in %+v", tc.name, p1.Drives)
		}
		if e.RateBps < ceMinRateBps {
			t.Fatalf("%s: E: divided by a near-idle rate %.0f B/s", tc.name, e.RateBps)
		}
		if e.ExpectedBytes <= 0 || e.ExpectedBytes > 64<<30 {
			t.Fatalf("%s: E: changed bytes %d, want the changes since the last pass", tc.name, e.ExpectedBytes)
		}
		if e.ScanOverheadSeconds <= 0 || !strings.Contains(e.Basis, "last full pass") {
			t.Fatalf("%s: E: no recheck term: %+v", tc.name, *e)
		}
	}
}

func TestCutoverEstimateFileDriveEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	const tb = int64(1) << 40
	base := func(p vsPair) (mhMigration, ceContext) {
		p.Letter = "E"
		ctx := ceContext{
			VolSync:  &vsPlan{Agent: "ag", Job: "j", SystemMethod: "files", Every: 60, Pairs: []vsPair{p}},
			AgentJob: &replJobView{Spec: replJobSpec{ID: "j", FilesOnly: true}},
		}
		return mhMigration{ID: "job:ag|j", Kind: "agent", AgentID: "ag", JobID: "j"}, ctx
	}
	cases := []struct {
		name         string
		pair         vsPair
		insufficient bool
		capped       bool
		maxSec       int64
		minSec       int64
	}{
		{name: "first copy never finished, no speed measured", pair: vsPair{UsedBytes: 3 * tb, State: "running", Rate: 2000}, insufficient: true},
		{name: "seeded but nothing measured", pair: vsPair{UsedBytes: 3 * tb, LastOK: now.Add(-time.Hour)}, insufficient: true},
		{name: "last pass stamped 2 h in the future (clock skew)", pair: vsPair{UsedBytes: 3 * tb, Files: 1000000, LastPass: now.Add(2 * time.Hour), LastDurationSeconds: 1800, PassBytes: ceI64(1 << 30), State: "done"}, minSec: 1800, maxSec: 2 * 3600},
		{name: "last pass 400 days ago", pair: vsPair{UsedBytes: 3 * tb, Files: 1000000, LastPass: now.Add(-400 * 24 * time.Hour), LastDurationSeconds: 1800, PassBytes: ceI64(1 << 30), State: "done"}, capped: true, minSec: ceMaxDriveFinalSec, maxSec: ceMaxDriveFinalSec},
		{name: "bytes but no believable speed", pair: vsPair{UsedBytes: 3 * tb, Files: 1000000, LastPass: now.Add(-10 * time.Minute), LastDurationSeconds: 1800, PassBytes: ceI64(10 << 20), State: "done", Rate: 1500}, minSec: 1800, maxSec: 3 * 3600},
		{name: "huge change at the floor speed is capped", pair: vsPair{UsedBytes: 3 * tb, Files: 1000000, LastPass: now.Add(-20 * 24 * time.Hour), LastDurationSeconds: 300000, PassBytes: ceI64(300 << 30), State: "done"}, capped: true, minSec: ceMaxDriveFinalSec, maxSec: ceMaxDriveFinalSec},
		{name: "file count only", pair: vsPair{UsedBytes: 3 * tb, Files: 42000000, LastPass: now.Add(-49 * time.Minute), State: "done", LastOK: now.Add(-49 * time.Minute)}, minSec: 42000000 / int64(ceFilesPerSecondScan), maxSec: 6 * 3600},
	}
	for _, tc := range cases {
		m, ctx := base(tc.pair)
		est := ceEstimateMigration(m, ctx, ceOptions{}, now)
		assertValidCutoverEstimate(t, est)
		p1 := est.Phases[0]
		if p1.Insufficient != tc.insufficient || est.Insufficient != tc.insufficient {
			t.Fatalf("%s: insufficient=%v/%v, want %v: %+v", tc.name, p1.Insufficient, est.Insufficient, tc.insufficient, p1)
		}
		if tc.insufficient {
			if p1.Seconds != 0 || !strings.Contains(p1.Basis, "Not enough data yet") || len(est.Warnings) == 0 {
				t.Fatalf("%s: unknown phase still has a time or no explanation: %+v %v", tc.name, p1, est.Warnings)
			}
			continue
		}
		if p1.Capped != tc.capped {
			t.Fatalf("%s: capped=%v want %v", tc.name, p1.Capped, tc.capped)
		}
		if p1.Seconds < tc.minSec || p1.Seconds > tc.maxSec {
			t.Fatalf("%s: final copy %d s (%s), want %d..%d", tc.name, p1.Seconds, ceShortDur(p1.Seconds), tc.minSec, tc.maxSec)
		}
		if tc.capped && est.Confidence == "high" {
			t.Fatalf("%s: capped estimate kept high confidence", tc.name)
		}
	}
}

func TestCutoverEstimateIgnoresImplausibleMeasuredPhases(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	m := mhMigration{
		ID: "job:a|m", Kind: "agent", Name: "W", SyncCount: 14, LastSyncAt: now.Add(-15 * time.Minute),
		Drives: []mhDriveSummary{{Key: "0", Kind: "disk", SyncCount: 14, DeltaCount: 13, MedianDeltaSeconds: 200, MedianRateBps: 80 << 20, LastOKAt: now}},
		Cutovers: []mhCutoverRun{{ID: "c1", Status: "done", Phases: []mhCutoverPhase{
			{ID: mhPhaseTurnOffSource, DurationSeconds: 30 * 3600, Status: "done"},
			{ID: mhPhaseFinalCopyDest, DurationSeconds: 95, Status: "done"},
			{ID: mhPhaseRebootDest, DurationSeconds: 9 * 86400, Status: "done"},
		}}},
	}
	est := ceEstimateMigration(m, ceContext{}, ceOptions{Shutdown: ceBoolPtr(true), Restart: ceBoolPtr(true)}, now)
	assertValidCutoverEstimate(t, est)
	if est.Phases[1].Source == "measured" || est.Phases[1].Seconds > 3600 {
		t.Fatalf("30 h shutdown taken as a measurement: %+v", est.Phases[1])
	}
	if est.Phases[2].Source != "measured" || est.Phases[2].Seconds != 95 {
		t.Fatalf("plausible measured phase dropped: %+v", est.Phases[2])
	}
	if est.Phases[3].Source == "measured" || est.Phases[3].Seconds > 3600 {
		t.Fatalf("9-day restart taken as a measurement: %+v", est.Phases[3])
	}
}

func TestCutoverEstimateReplDryRunFloorsIdleRate(t *testing.T) {
	in := rdInput{FilesOnly: true, Disks: []rdDisk{{ID: "0", Size: 4 << 40, Used: 3 << 40}}}
	r := drResult{VMs: []drVM{{ID: "0", UsedBytes: 3 << 40, SyncBytes: 2 << 30}}}
	est := ceEstimateFromReplDryRun(in, r, 3000, 2<<30, 3<<40, time.Time{})
	assertValidCutoverEstimate(t, est)
	if est.Phases[0].Seconds > drSeconds(2<<30, ceMinRateBps) {
		t.Fatalf("dry run divided by an idle rate: %d s", est.Phases[0].Seconds)
	}
	// A bandwidth limit the person set is honoured even when slow.
	r.LimitMbps = 1
	slow := ceEstimateFromReplDryRun(in, r, 125000, 2<<30, 3<<40, time.Time{})
	if slow.Phases[0].Seconds != drSeconds(2<<30, 125000) {
		t.Fatalf("limit not honoured: %d", slow.Phases[0].Seconds)
	}
}

func TestCEAgeSecondsClockSkew(t *testing.T) {
	now := time.Date(2026, 12, 16, 15, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		then time.Time
		want int64
	}{
		{time.Time{}, 0},
		{now.Add(3 * time.Hour), 0},
		{now.Add(-49 * time.Minute), 49 * 60},
		{now.Add(-5000 * 24 * time.Hour), ceMaxChangeAgeSec},
	} {
		if got := ceAgeSeconds(tc.then, now); got != tc.want {
			t.Fatalf("ceAgeSeconds(%v)=%d want %d", tc.then, got, tc.want)
		}
	}
}

// Rule 736: a Windows drive that goes as a whole disk is counted once.
func TestCutoverEstimateCountsAWindowsDiskOnce(t *testing.T) {
	pairs := map[string]vsPair{"C:": {Letter: "C", System: true}, "D:": {Letter: "D"}}
	drives := []mhDriveSummary{{Key: "C:", Kind: "volume"}, {Key: "D:", Kind: "volume"}, {Key: "Disk 0", Kind: "disk"}}
	keys := func(method string, in []mhDriveSummary) (s string) {
		for _, d := range ceWithoutDiskTwins(in, ceContext{VolSync: &vsPlan{SystemMethod: method}}, pairs) {
			s += d.Key + ";"
		}
		return s
	}
	for _, c := range []struct {
		method string
		in     []mhDriveSummary
		want   string
	}{{"vhdx", drives, "D:;Disk 0;"}, {"files", drives, "C:;D:;Disk 0;"}, {"vhdx", drives[:2], "C:;D:;"}} {
		if got := keys(c.method, c.in); got != c.want {
			t.Errorf("%s: %s, want %s", c.method, got, c.want)
		}
	}
}
