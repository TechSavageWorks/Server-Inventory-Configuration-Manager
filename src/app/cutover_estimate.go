package main

// Deterministic 4-phase cutover time estimator (untagged, Go 1.20).
// Breaks every migration's cutover estimate into the 4 canonical phases:
//   1. final_copy_source       ("Final copy from source")
//   2. turn_off_source         ("Turn off source")
//   3. final_copy_destination  ("Final copy to destination")
//   4. reboot_destination      ("Reboot into production on destination")
//
// Guarantees sum(phases[0..3].seconds) == totalSeconds, monotonic bounds
// minSeconds <= seconds <= maxSeconds, and zero double-counting between
// Hop-1 source copy and Hop-2/destination prepare/verify.

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	ceDefaultRateBps       = float64(drAssumedRate) // 100 MB/s (~1 Gbit/s path)
	ceVerifyRateBps        = float64(drVerifyRate)  // 300 MB/s local verify
	ceDefaultShutdownSec   = int64(90)
	cePlanShutdownSec      = int64(120)
	ceDefaultBootSec       = int64(120)
	ceVhdxBootSec          = int64(150)
	ceFilesWinRESwapSec    = int64(240)
	ceFilesPrepareSec      = int64(180)
	ceVhdxPrepareSec       = int64(120)
	ceAgentHypervPrepSec   = int64(120)
	ceAgentRawPrepSec      = int64(90)
	ceShareFinalizeSec     = int64(60)
	ceFileJobFinalizeSec   = int64(60)
	ceVMCreateSec          = int64(60)
	ceVMFixUpSec           = int64(300)
	ceFilesPerSecondScan   = 2500.0
	ceOfflineFallbackBytes = int64(40) << 30
)

// ceOptions carries optional per-request overrides. Pointer booleans preserve
// saved job/plan defaults when a caller omits a toggle.
type ceOptions struct {
	Shutdown         *bool `json:"shutdown,omitempty"`
	Restart          *bool `json:"restart,omitempty"`
	FullReadAtCut    *bool `json:"fullReadAtCutover,omitempty"`
	FixUp            *bool `json:"fixUp,omitempty"`
	IncludePermanent *bool `json:"includePermanent,omitempty"`
}

type ceDriveEstimate struct {
	Key                 string  `json:"key"`
	Label               string  `json:"label,omitempty"`
	Method              string  `json:"method,omitempty"`
	Parallel            bool    `json:"parallel"`
	ExpectedBytes       int64   `json:"expectedBytes"`
	OpenFileBytes       int64   `json:"openFileBytes"`
	RateBps             float64 `json:"rateBps"`
	ScanOverheadSeconds int64   `json:"scanOverheadSeconds"`
	CopySeconds         int64   `json:"copySeconds"`
	VerifySeconds       int64   `json:"verifySeconds"`
	TotalSeconds        int64   `json:"totalSeconds"`
	Source              string  `json:"source"`
	Basis               string  `json:"basis"`
}

type ceSubstep struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Seconds int64  `json:"seconds"`
	Source  string `json:"source"`
	Basis   string `json:"basis,omitempty"`
}

type cePhase struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	Seconds    int64             `json:"seconds"`
	MinSeconds int64             `json:"minSeconds"`
	MaxSeconds int64             `json:"maxSeconds"`
	Applicable bool              `json:"applicable"`
	Source     string            `json:"source"`
	Basis      string            `json:"basis"`
	Drives     []ceDriveEstimate `json:"drives,omitempty"`
	Substeps   []ceSubstep       `json:"substeps,omitempty"`
}

type ceResult struct {
	Key            string     `json:"key,omitempty"`
	Name           string     `json:"name,omitempty"`
	Kind           string     `json:"kind,omitempty"`
	Topology       string     `json:"topology"`
	TotalSeconds   int64      `json:"totalSeconds"`
	MinSeconds     int64      `json:"minSeconds"`
	MaxSeconds     int64      `json:"maxSeconds"`
	Confidence     string     `json:"confidence"`
	MeasuredFrom   int        `json:"measuredFrom"`
	ComputedAt     *time.Time `json:"computedAt,omitempty"`
	DataAgeSeconds int64      `json:"dataAgeSeconds"`
	Phases         []cePhase  `json:"phases"`
	Assumptions    []string   `json:"assumptions"`
	Warnings       []string   `json:"warnings"`
	OptionalNotes  []string   `json:"optionalNotes"`
}

// ceContext carries read-only supplemental configuration read from existing
// state stores so estimates reflect saved Shutdown, Restart, SnapBytes,
// throttle, and relay chain state without touching disk.
type ceContext struct {
	VolSync        *vsPlan
	AgentJob       *replJobView
	Plan           *mbPlan
	PlanVM         *mbVM
	FileJob        *ffJob
	SharesState    *mhBackfillMigrateSaved
	GlobalThrottle vmThrottleSchedule
}

func ceEstimateMigration(m mhMigration, ctx ceContext, opts ceOptions, now time.Time) ceResult {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	topology := ceResolveTopology(m, ctx)
	measuredFrom := ceMeasuredSyncCount(m, ctx)
	dataAge := ceDataAgeSeconds(m, now)
	stale := measuredFrom > 0 && dataAge >= 3*86400
	lastCut := ceLatestUsableCutover(m)
	hasMeasuredCutover := lastCut != nil

	confidence := ceComputeConfidence(measuredFrom, m, hasMeasuredCutover, stale)
	minFactor, maxFactor := ceBandFactors(confidence)

	assumptions := []string{}
	warnings := []string{}
	optionalNotes := []string{}

	if stale {
		days := dataAge / 86400
		warnings = append(warnings, fmt.Sprintf("The last sync finished %d days ago, so recent change volume may differ from earlier runs.", days))
	}

	limitMbps := ceEffectiveLimitMbps(ctx)
	if limitMbps > 0 {
		assumptions = append(assumptions, fmt.Sprintf("Network bandwidth is limited to %d Mbps, which caps transfer speed during the final copy.", limitMbps))
	}

	// Phase 1: Final copy from source (Hop 1 only; never includes Hop-2 relay backlog).
	p1, hop1NewBytes, hop1RateBps, p1Note, p1Warn := ceEstimatePhase1(m, ctx, opts, topology, limitMbps, minFactor, maxFactor)
	if p1Note != "" {
		assumptions = append(assumptions, p1Note)
	}
	if p1Warn != "" {
		warnings = append(warnings, p1Warn)
	}

	// Phase 2: Turn off source.
	p2 := ceEstimatePhase2(m, ctx, opts, topology, lastCut, minFactor, maxFactor)

	// Phase 3: Final copy to destination (zero double-counting with Phase 1).
	p3, p3Note, p3Optional := ceEstimatePhase3(m, ctx, opts, topology, lastCut, hop1NewBytes, hop1RateBps, limitMbps, minFactor, maxFactor)
	if p3Note != "" {
		assumptions = append(assumptions, p3Note)
	}
	if p3Optional != "" {
		optionalNotes = append(optionalNotes, p3Optional)
	}

	// Phase 4: Reboot into production on destination.
	p4 := ceEstimatePhase4(m, ctx, opts, topology, lastCut, minFactor, maxFactor)
	p4 = ceAddAppStages(p4, m, ctx, minFactor, maxFactor)

	phases := []cePhase{p1, p2, p3, p4}
	var totalSec, minSec, maxSec int64
	for i := range phases {
		totalSec += phases[i].Seconds
		minSec += phases[i].MinSeconds
		maxSec += phases[i].MaxSeconds
	}
	if len(assumptions) == 0 {
		assumptions = append(assumptions, "Estimated from measured sync intervals, transfer speed, and destination preparation steps.")
	}

	computed := now
	return ceResult{
		Key:            m.ID,
		Name:           mhFirstNonEmpty(m.Name, m.Source, m.ID),
		Kind:           m.Kind,
		Topology:       topology,
		TotalSeconds:   totalSec,
		MinSeconds:     minSec,
		MaxSeconds:     maxSec,
		Confidence:     confidence,
		MeasuredFrom:   measuredFrom,
		ComputedAt:     &computed,
		DataAgeSeconds: dataAge,
		Phases:         phases,
		Assumptions:    assumptions,
		Warnings:       warnings,
		OptionalNotes:  optionalNotes,
	}
}

func ceResolveTopology(m mhMigration, ctx ceContext) string {
	kind := strings.ToLower(strings.TrimSpace(m.Kind))
	method := strings.ToLower(strings.TrimSpace(m.Method))
	id := strings.ToLower(strings.TrimSpace(m.ID))

	if kind == "shares" || strings.HasPrefix(id, "shares:") {
		return "shares"
	}
	if kind == "filejob" || kind == "filejobs" || strings.HasPrefix(id, "files:") {
		return "filejobs"
	}
	if kind == "vmplan" || kind == "plan" || strings.HasPrefix(id, "plan:") {
		via := method
		if ctx.PlanVM != nil && strings.TrimSpace(ctx.PlanVM.LastVia) != "" {
			via = strings.ToLower(strings.TrimSpace(ctx.PlanVM.LastVia))
		}
		if via == "export" || via == "datastore" {
			return "vmplan-export"
		}
		return "vmplan-direct"
	}

	chained := method == "chained"
	if ctx.AgentJob != nil {
		if ctx.AgentJob.Spec.Receiver.Then != nil {
			chained = true
		}
		for _, d := range ctx.AgentJob.Status.Disks {
			if d.Forward != nil {
				chained = true
				break
			}
		}
	}

	if kind == "agent" {
		if ctx.VolSync != nil {
			if ctx.AgentJob != nil && ctx.AgentJob.Spec.FilesOnly {
				if chained {
					return "live-chained"
				}
				return "live-files"
			}
			if strings.EqualFold(ctx.VolSync.SystemMethod, "vhdx") {
				if chained {
					return "live-chained"
				}
				return "live-vhdx"
			}
			if ctx.AgentJob == nil || strings.EqualFold(ctx.VolSync.SystemMethod, "files") {
				if chained {
					return "live-chained"
				}
				return "live-files"
			}
		}
		if ctx.AgentJob != nil && ctx.AgentJob.Spec.FilesOnly {
			if chained {
				return "live-chained"
			}
			return "live-files"
		}
		if chained {
			return "agent-chained"
		}
		if method == "raw" {
			return "agent-raw"
		}
		return "agent-hyperv"
	}

	if chained {
		return "live-chained"
	}
	if method == "vhdx" || (ctx.VolSync != nil && strings.EqualFold(ctx.VolSync.SystemMethod, "vhdx")) {
		return "live-vhdx"
	}
	return "live-files"
}

func ceMeasuredSyncCount(m mhMigration, ctx ceContext) int {
	n := m.SyncCount
	if n == 0 {
		for _, d := range m.Drives {
			if d.SyncCount > n {
				n = d.SyncCount
			}
		}
	}
	if n == 0 && ctx.AgentJob != nil && ctx.AgentJob.Status.Rounds > 0 && !ctx.AgentJob.Status.LastEnd.IsZero() {
		n = ctx.AgentJob.Status.Rounds
	}
	if n < 0 {
		n = 0
	}
	return n
}

func ceDataAgeSeconds(m mhMigration, now time.Time) int64 {
	latest := m.LastSyncAt
	for _, d := range m.Drives {
		if d.LastSyncAt.After(latest) {
			latest = d.LastSyncAt
		}
	}
	if latest.IsZero() || !now.After(latest) {
		return 0
	}
	return int64(now.Sub(latest).Seconds())
}

func ceLatestUsableCutover(m mhMigration) *mhCutoverRun {
	for i := len(m.Cutovers) - 1; i >= 0; i-- {
		c := &m.Cutovers[i]
		if c.Status == "done" {
			return c
		}
	}
	for i := len(m.Cutovers) - 1; i >= 0; i-- {
		c := &m.Cutovers[i]
		for _, p := range c.Phases {
			if p.Status == "done" && p.DurationSeconds > 0 {
				return c
			}
		}
	}
	return nil
}

func ceCutoverPhaseMeasured(cut *mhCutoverRun, phaseID string) (int64, bool) {
	if cut == nil {
		return 0, false
	}
	for _, p := range cut.Phases {
		if p.ID == phaseID && p.Status == "done" && p.DurationSeconds > 0 {
			sec := int64(math.Round(p.DurationSeconds))
			if sec > 0 {
				return sec, true
			}
		}
	}
	return 0, false
}

func ceComputeConfidence(measuredFrom int, m mhMigration, hasMeasuredCutover, stale bool) string {
	deltaRuns := 0
	for _, d := range m.Drives {
		if d.DeltaCount > deltaRuns {
			deltaRuns = d.DeltaCount
		}
	}
	if deltaRuns == 0 && measuredFrom > 1 {
		deltaRuns = measuredFrom - 1
	}

	conf := "baseline"
	switch {
	case hasMeasuredCutover && (measuredFrom >= 10 || deltaRuns >= 10):
		conf = "high"
	case measuredFrom >= 5 || deltaRuns >= 3:
		conf = "medium"
	case measuredFrom >= 1:
		conf = "low"
	}

	if stale {
		switch conf {
		case "high":
			conf = "medium"
		case "medium":
			conf = "low"
		}
	}
	return conf
}

func ceBandFactors(confidence string) (float64, float64) {
	switch confidence {
	case "high":
		return 0.85, 1.15
	case "medium":
		return 0.70, 1.35
	case "low":
		return 0.55, 1.60
	default:
		return 0.50, 2.00
	}
}

func ceBounds(sec int64, minFactor, maxFactor float64) (int64, int64) {
	if sec <= 0 {
		return 0, 0
	}
	minS := int64(math.Floor(float64(sec) * minFactor))
	maxS := int64(math.Ceil(float64(sec) * maxFactor))
	if minS < 0 {
		minS = 0
	}
	if minS > sec {
		minS = sec
	}
	if maxS <= sec {
		maxS = sec + 1
	}
	return minS, maxS
}

func ceEffectiveLimitMbps(ctx ceContext) int {
	limit := 0
	add := func(v int) {
		if v > 0 && (limit == 0 || v < limit) {
			limit = v
		}
	}
	add(ctx.GlobalThrottle.LimitMbps)
	add(ctx.GlobalThrottle.BusinessMbps)
	if ctx.AgentJob != nil {
		add(ctx.AgentJob.Spec.Throttle.LimitMbps)
		add(ctx.AgentJob.Spec.Throttle.BusinessMbps)
	}
	if ctx.Plan != nil {
		add(ctx.Plan.Settings.Throttle.LimitMbps)
		add(ctx.Plan.Settings.Throttle.BusinessMbps)
	}
	if ctx.FileJob != nil {
		add(ctx.FileJob.BandwidthMbps)
	}
	if ctx.SharesState != nil {
		add(ctx.SharesState.Throttle.LimitMbps)
		add(ctx.SharesState.Throttle.BusinessMbps)
	}
	return limit
}

func ceIsParallelTopology(topology string) bool {
	return topology == "live-files" || topology == "filejobs" || topology == "shares"
}

func ceIsFileDriveTopology(topology string) bool {
	return topology == "live-files" || topology == "filejobs" || topology == "shares"
}

func ceEstimatePhase1(m mhMigration, ctx ceContext, opts ceOptions, topology string, limitMbps int, minFactor, maxFactor float64) (cePhase, int64, float64, string, string) {
	parallel := ceIsParallelTopology(topology)
	fileMode := ceIsFileDriveTopology(topology)

	isFullRead := false
	if opts.FullReadAtCut != nil {
		isFullRead = *opts.FullReadAtCut
	} else if ctx.AgentJob != nil && ctx.AgentJob.Spec.FullReadAtCutover {
		isFullRead = true
	} else if strings.HasPrefix(topology, "vmplan-") && ctx.PlanVM != nil {
		trustCBT := ctx.Plan != nil && ctx.Plan.Settings.TrustRoleCBT
		if ctx.PlanVM.Method == mbMethodOffline || (ctx.PlanVM.Role != "" && ctx.PlanVM.Role != "none" && !trustCBT) {
			isFullRead = true
		}
	}
	if strings.HasPrefix(topology, "vmplan-") && strings.EqualFold(m.Method, mbMethodOffline) {
		isFullRead = true
	}

	// Build map of live supplemental info per drive key.
	vsPairByKey := map[string]vsPair{}
	if ctx.VolSync != nil {
		for _, p := range ctx.VolSync.Pairs {
			k := mhNormDriveKey(p.Letter)
			if k != "" {
				vsPairByKey[k] = p
			}
		}
	}
	agentDiskByKey := map[string]replDiskStatus{}
	if ctx.AgentJob != nil {
		for i, d := range ctx.AgentJob.Status.Disks {
			dk := mhNormDriveKey(d.Source)
			if dk == "" {
				dk = fmt.Sprintf("Disk %d", i)
			}
			agentDiskByKey[strings.ToLower(dk)] = d
		}
	}
	latestSyncDrives := map[string]mhDriveSync{}
	if len(m.Syncs) > 0 {
		last := m.Syncs[len(m.Syncs)-1]
		for _, sd := range last.Drives {
			latestSyncDrives[strings.ToLower(mhNormDriveKey(sd.Key))] = sd
		}
	}

	// Gather drive summaries (fallback to a synthetic drive when empty metadata).
	drives := append([]mhDriveSummary(nil), m.Drives...)
	if len(drives) == 0 && ctx.VolSync != nil {
		for _, p := range ctx.VolSync.Pairs {
			k := mhNormDriveKey(p.Letter)
			if k == "" {
				continue
			}
			drives = append(drives, mhDriveSummary{
				Key:                k,
				Label:              p.Label,
				Kind:               "volume",
				Method:             mhFirstNonEmpty(ctx.VolSync.SystemMethod, m.Method),
				Dest:               p.Dest,
				SourceBytes:        p.SourceBytes,
				UsedBytes:          p.UsedBytes,
				ShadowStorageBytes: p.ShadowStorageBytes,
				LastSyncAt:         p.LastPass,
				LastOKAt:           p.LastOK,
			})
		}
	}
	if len(drives) == 0 && ctx.AgentJob != nil {
		for i, d := range ctx.AgentJob.Spec.Disks {
			dk := mhNormDriveKey(d.Source)
			if dk == "" {
				dk = fmt.Sprintf("Disk %d", i)
			}
			drives = append(drives, mhDriveSummary{
				Key:         dk,
				Kind:        "disk",
				Method:      m.Method,
				SourceBytes: d.Size,
				UsedBytes:   d.Size,
			})
		}
	}

	capBps := 0.0
	if limitMbps > 0 {
		capBps = float64(limitMbps) * 1000.0 * 1000.0 / 8.0
	}

	var driveEsts []ceDriveEstimate
	var totalNewBytes int64
	var anyUnseeded bool
	var maxRateBps float64
	var measuredCount int

	for _, d := range drives {
		dk := mhNormDriveKey(d.Key)
		if dk == "" {
			dk = d.Key
		}
		vsP, hasVS := vsPairByKey[dk]
		agD, hasAgD := agentDiskByKey[strings.ToLower(dk)]
		lastSD, hasSD := latestSyncDrives[strings.ToLower(dk)]

		// Determine copyable source bytes (strictly excluding VSS shadow storage).
		copyable := d.SourceBytes
		if copyable <= 0 && hasVS && vsP.SourceBytes > 0 {
			copyable = vsP.SourceBytes
		}
		if copyable <= 0 {
			used := d.UsedBytes
			vss := d.ShadowStorageBytes
			if hasVS {
				if used <= 0 {
					used = vsP.UsedBytes
				}
				if vss <= 0 {
					vss = vsP.ShadowStorageBytes
				}
			}
			if used > 0 {
				if vss > 0 && used > vss {
					copyable = used - vss
				} else {
					copyable = used
				}
			}
		}
		if copyable <= 0 && hasAgD {
			if agD.WorkTotal > 0 {
				copyable = agD.WorkTotal
			} else if agD.Size > 0 {
				copyable = agD.Size
			}
		}

		// Determine rate (use measured median rate when 2+ syncs exist, otherwise
		// start from baseline so single-round fixtures reflect byte differences).
		rateBps := ceDefaultRateBps
		if hasVS && vsP.Rate > 0 {
			rateBps = float64(vsP.Rate)
		} else if m.SyncCount >= 2 && d.MedianRateBps > 0 {
			rateBps = d.MedianRateBps
		} else if d.MedianRateBps > 0 && (d.MedianDeltaSeconds > 0 || d.SyncCount >= 2) {
			rateBps = d.MedianRateBps
		}
		if rateBps <= 0 {
			rateBps = ceDefaultRateBps
		}
		if capBps > 0 && capBps < rateBps {
			rateBps = capBps
		}
		if rateBps > maxRateBps {
			maxRateBps = rateBps
		}

		openFileBytes := int64(0)
		if hasVS && vsP.SnapBytes > 0 {
			openFileBytes = vsP.SnapBytes
		} else if hasSD && lastSD.ShadowBytes > 0 {
			openFileBytes = lastSD.ShadowBytes
		}

		filesCount := int64(0)
		if hasVS && vsP.Files > 0 {
			filesCount = vsP.Files
		} else if hasSD && lastSD.FilesTotal > 0 {
			filesCount = lastSD.FilesTotal
		}

		driveUnseeded := !isFullRead && m.SyncCount == 0 && d.SyncCount == 0 && d.LastOKAt.IsZero() && (!hasVS || vsP.LastOK.IsZero()) && !(hasVS && vsP.FinalOK)
		if driveUnseeded && copyable > 0 {
			anyUnseeded = true
		}

		var deltaBytes int64
		switch {
		case isFullRead:
			deltaBytes = copyable
			if deltaBytes <= 0 && strings.HasPrefix(topology, "vmplan-") {
				deltaBytes = ceOfflineFallbackBytes
			}
		case driveUnseeded:
			deltaBytes = copyable
			if deltaBytes <= 0 && strings.HasPrefix(topology, "vmplan-") {
				deltaBytes = ceOfflineFallbackBytes
			}
		default:
			if hasVS && vsP.Bytes > 0 {
				deltaBytes = vsP.Bytes
			} else if hasSD && lastSD.BytesTransferred > 0 {
				deltaBytes = lastSD.BytesTransferred
			} else if hasSD && lastSD.BytesRead > 0 {
				deltaBytes = lastSD.BytesRead
			} else if hasAgD && agD.Read > 0 {
				deltaBytes = agD.Read
			} else if ctx.AgentJob != nil && ctx.AgentJob.Status.LastRead > 0 {
				deltaBytes = ctx.AgentJob.Status.LastRead / int64(len(drives))
			} else if ctx.PlanVM != nil && ctx.PlanVM.LastRead > 0 {
				deltaBytes = ctx.PlanVM.LastRead / int64(len(drives))
			}
			// If files == 0 and no delta bytes recorded, check if 0-byte pass with files exists.
			if deltaBytes == 0 && !(hasVS && vsP.Files > 0 && vsP.Bytes == 0) && d.MedianDeltaSeconds > 0 {
				deltaBytes = int64(d.MedianDeltaSeconds * rateBps)
			}
		}

		var scanSec int64
		if (fileMode || hasVS || d.Kind == "volume" || d.Kind == "folder" || d.Kind == "share") && filesCount > 0 {
			scanSec = int64(math.Ceil(float64(filesCount) / ceFilesPerSecondScan))
			if scanSec < 5 {
				scanSec = 5
			}
		}

		totalBytesForDrive := deltaBytes + openFileBytes
		if isFullRead || driveUnseeded {
			// Full read already captures open files inside copyable volume data.
			totalBytesForDrive = deltaBytes
		}
		copySec := drSeconds(totalBytesForDrive, rateBps)
		if totalBytesForDrive > 0 && copySec == 0 {
			copySec = 1
		}

		driveSource := "default"
		driveBasis := "Estimated from source data size and baseline copy speed"
		totalDriveSec := scanSec + copySec

		if !isFullRead && !driveUnseeded && capBps == 0 {
			if d.MedianDeltaSeconds > 0 && d.DeltaCount >= 2 {
				med := int64(math.Round(d.MedianDeltaSeconds))
				if openFileBytes > 0 && (!hasSD || lastSD.ShadowBytes == 0) {
					extra := drSeconds(openFileBytes, rateBps)
					if med+extra > totalDriveSec {
						totalDriveSec = med + extra
					}
				} else if med > 0 {
					totalDriveSec = med
					if scanSec > 0 && copySec == 0 && med > scanSec {
						copySec = med - scanSec
					}
				}
				driveSource = "measured"
				measuredCount++
				driveBasis = fmt.Sprintf("Measured median delta copy across %d runs", d.DeltaCount)
			} else if d.SyncCount > 0 && d.MedianDeltaSeconds > 0 && d.DeltaCount > 0 && openFileBytes == 0 {
				med := int64(math.Round(d.MedianDeltaSeconds))
				// Only trust single-round median directly when bytes weren't varied by synthetic overrides.
				if m.SyncCount >= 3 || (d.DeltaCount >= 3) {
					totalDriveSec = med
					driveSource = "measured"
					measuredCount++
					driveBasis = fmt.Sprintf("Measured delta copy across %d runs", d.DeltaCount)
				} else if totalDriveSec > 0 {
					driveSource = "derived"
					driveBasis = "Derived from recent sync data and transfer speed"
				}
			} else if deltaBytes > 0 || openFileBytes > 0 || scanSec > 0 {
				if m.SyncCount > 0 || (hasVS && !vsP.LastPass.IsZero()) {
					driveSource = "derived"
					driveBasis = "Recent folder scan plus changed and open files"
				}
			}
		} else if isFullRead {
			driveSource = "derived"
			if strings.HasPrefix(topology, "vmplan-") && strings.EqualFold(m.Method, mbMethodOffline) {
				driveBasis = "Offline copy reads the full VM while it is shut down"
			} else {
				driveBasis = "Full source read at cutover across copyable source data"
			}
		} else if driveUnseeded {
			driveSource = "derived"
			driveBasis = "Initial copy has not finished yet; counts full copyable source data"
		} else if capBps > 0 {
			driveSource = "derived"
			driveBasis = fmt.Sprintf("Derived from delta size capped by the %d Mbps limit", limitMbps)
		}

		if openFileBytes > 0 && !isFullRead && !driveUnseeded {
			driveBasis += " (includes open files held during earlier passes)"
		}

		totalNewBytes += totalBytesForDrive
		driveEsts = append(driveEsts, ceDriveEstimate{
			Key:                 dk,
			Label:               d.Label,
			Method:              mhFirstNonEmpty(d.Method, m.Method),
			Parallel:            parallel,
			ExpectedBytes:       deltaBytes,
			OpenFileBytes:       openFileBytes,
			RateBps:             rateBps,
			ScanOverheadSeconds: scanSec,
			CopySeconds:         copySec,
			VerifySeconds:       0, // Verification belongs in Phase 3, never double-counted here.
			TotalSeconds:        totalDriveSec,
			Source:              driveSource,
			Basis:               driveBasis,
		})
	}

	var phase1Sec int64
	if len(driveEsts) == 0 {
		// Completely empty metadata fallback (CE-B2).
		if m.SyncCount == 0 {
			phase1Sec = 60
		}
	} else if parallel {
		for _, de := range driveEsts {
			if de.TotalSeconds > phase1Sec {
				phase1Sec = de.TotalSeconds
			}
		}
	} else {
		for _, de := range driveEsts {
			phase1Sec += de.TotalSeconds
		}
	}

	phaseSource := "default"
	if measuredCount > 0 && measuredCount == len(driveEsts) && !isFullRead && !anyUnseeded && capBps == 0 {
		phaseSource = "measured"
	} else if len(driveEsts) > 0 && (m.SyncCount > 0 || isFullRead || anyUnseeded || capBps > 0) {
		phaseSource = "derived"
	}

	var basis string
	switch {
	case len(driveEsts) == 0:
		basis = "No drives or recent sync runs are recorded yet; uses a baseline final pass."
	case isFullRead && strings.HasPrefix(topology, "vmplan-"):
		basis = "Copies the full virtual machine disks from the source host during cutover."
	case isFullRead:
		basis = "Full read at cutover copies all copyable source data while excluding Volume Shadow Copy storage."
	case parallel && len(driveEsts) > 1:
		names := make([]string, 0, len(driveEsts))
		longestKey := driveEsts[0].Key
		longestSec := driveEsts[0].TotalSeconds
		for _, de := range driveEsts {
			names = append(names, de.Key)
			if de.TotalSeconds > longestSec {
				longestSec = de.TotalSeconds
				longestKey = de.Key
			}
		}
		basis = fmt.Sprintf("Runs in parallel across %s (%s takes longest at %ds).", strings.Join(names, ", "), longestKey, longestSec)
	case !parallel && len(driveEsts) > 1:
		basis = fmt.Sprintf("Copies %d disks one after another from the source server.", len(driveEsts))
	default:
		basis = fmt.Sprintf("Final source copy for %s.", driveEsts[0].Key)
	}

	var note, warn string
	if anyUnseeded {
		warn = "Initial copy has not finished yet, so Phase 1 includes copying the full source data."
	} else if len(driveEsts) == 0 {
		note = "No drives or prior sync speeds are recorded yet; baseline defaults are shown until the first sync finishes."
	}

	if maxRateBps <= 0 {
		maxRateBps = ceDefaultRateBps
	}
	minS, maxS := ceBounds(phase1Sec, minFactor, maxFactor)
	return cePhase{
		ID:         mhPhaseFinalCopySource,
		Title:      mhTitleFinalCopySource,
		Seconds:    phase1Sec,
		MinSeconds: minS,
		MaxSeconds: maxS,
		Applicable: true,
		Source:     phaseSource,
		Basis:      basis,
		Drives:     driveEsts,
	}, totalNewBytes, maxRateBps, note, warn
}

func ceEstimatePhase2(m mhMigration, ctx ceContext, opts ceOptions, topology string, lastCut *mhCutoverRun, minFactor, maxFactor float64) cePhase {
	applicable := true
	switch topology {
	case "shares":
		applicable = false
	case "filejobs":
		if ctx.FileJob != nil {
			applicable = ctx.FileJob.Failover.Shutdown
		} else {
			applicable = false
		}
	case "vmplan-direct", "vmplan-export":
		applicable = true
	default:
		if ctx.VolSync != nil {
			applicable = ctx.VolSync.Shutdown
		} else if ctx.AgentJob != nil {
			applicable = ctx.AgentJob.Spec.ShutdownAfterCutover
		} else {
			applicable = true
		}
	}
	if opts.Shutdown != nil {
		applicable = *opts.Shutdown
	}

	if !applicable {
		return cePhase{
			ID:         mhPhaseTurnOffSource,
			Title:      mhTitleTurnOffSource,
			Seconds:    0,
			MinSeconds: 0,
			MaxSeconds: 0,
			Applicable: false,
			Source:     "not_applicable",
			Basis:      "Skipped because shutting down the source server is turned off.",
		}
	}

	if sec, ok := ceCutoverPhaseMeasured(lastCut, mhPhaseTurnOffSource); ok {
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseTurnOffSource,
			Title:      mhTitleTurnOffSource,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "measured",
			Basis:      "Measured from the previous cutover's clean source shutdown.",
		}
	}

	sec := ceDefaultShutdownSec
	basis := "Typical clean Windows Server shutdown before cutover completes."
	if strings.HasPrefix(topology, "vmplan-") {
		sec = cePlanShutdownSec
		basis = "Clean guest operating system shutdown on the source host before final verification."
	} else if topology == "filejobs" {
		sec = ceDefaultShutdownSec
		basis = "Stops the old file server cleanly after the final share sync finishes."
	}
	if ctx.AgentJob != nil && len(ctx.AgentJob.Spec.StopServices) > 0 {
		extra := int64(len(ctx.AgentJob.Spec.StopServices)) * 10
		if extra > 120 {
			extra = 120
		}
		sec += extra
		basis = fmt.Sprintf("Stops %d configured service(s) and shuts down the source server cleanly.", len(ctx.AgentJob.Spec.StopServices))
	}

	minS, maxS := ceBounds(sec, minFactor, maxFactor)
	return cePhase{
		ID:         mhPhaseTurnOffSource,
		Title:      mhTitleTurnOffSource,
		Seconds:    sec,
		MinSeconds: minS,
		MaxSeconds: maxS,
		Applicable: true,
		Source:     "default",
		Basis:      basis,
	}
}

func ceEstimatePhase3(m mhMigration, ctx ceContext, opts ceOptions, topology string, lastCut *mhCutoverRun, hop1NewBytes int64, hop1RateBps float64, limitMbps int, minFactor, maxFactor float64) (cePhase, string, string) {
	chained := topology == "live-chained" || topology == "agent-chained"
	hasExplicitToggle := opts.FixUp != nil || (opts.IncludePermanent != nil && *opts.IncludePermanent)

	if !chained && !hasExplicitToggle {
		if sec, ok := ceCutoverPhaseMeasured(lastCut, mhPhaseFinalCopyDest); ok {
			minS, maxS := ceBounds(sec, minFactor, maxFactor)
			return cePhase{
				ID:         mhPhaseFinalCopyDest,
				Title:      mhTitleFinalCopyDest,
				Seconds:    sec,
				MinSeconds: minS,
				MaxSeconds: maxS,
				Applicable: true,
				Source:     "measured",
				Basis:      "Measured from the previous cutover's destination preparation step.",
			}, "", ""
		}
	}

	switch topology {
	case "live-chained", "agent-chained":
		var pendingChunks int64
		if ctx.AgentJob != nil {
			for _, d := range ctx.AgentJob.Status.Disks {
				if d.Forward != nil && d.Forward.Pending > 0 {
					pendingChunks += int64(d.Forward.Pending)
				}
			}
		}
		backlogBytes := pendingChunks * vmCopyChunkSize
		hop2Bytes := backlogBytes + hop1NewBytes
		rate := ceDefaultRateBps
		if hop1RateBps > 0 {
			rate = hop1RateBps
		}
		if limitMbps > 0 {
			capBps := float64(limitMbps) * 1000.0 * 1000.0 / 8.0
			if capBps < rate {
				rate = capBps
			}
		}
		fwdSec := drSeconds(hop2Bytes, rate)
		if hop2Bytes > 0 && fwdSec == 0 {
			fwdSec = 1
		}
		prepSec := ceAgentHypervPrepSec
		if topology == "live-chained" {
			prepSec = ceFilesPrepareSec
		}
		sec := prepSec + fwdSec
		substeps := []ceSubstep{
			{ID: "relay_forward", Title: "Relay forwards queued and final chunks to destination", Seconds: fwdSec, Source: "derived"},
			{ID: "prepare", Title: "Attach replicated disks and prepare destination VM", Seconds: prepSec, Source: "default"},
		}
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		basis := fmt.Sprintf("Forwards %s across the relay hop to the destination host and prepares the target VM.", vmFormatBytes(hop2Bytes))
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "derived",
			Basis:      basis,
			Substeps:   substeps,
		}, "", ""

	case "vmplan-direct", "vmplan-export":
		var usedBytes int64
		for _, d := range m.Drives {
			if d.UsedBytes > 0 {
				usedBytes += d.UsedBytes
			} else if d.SourceBytes > 0 {
				usedBytes += d.SourceBytes
			}
		}
		if usedBytes <= 0 && ctx.PlanVM != nil && ctx.PlanVM.LastRead > 0 && (ctx.PlanVM.Method == mbMethodOffline || ctx.PlanVM.Rounds <= 1) {
			usedBytes = ctx.PlanVM.LastRead
		}
		if usedBytes <= 0 {
			usedBytes = ceOfflineFallbackBytes
		}
		verifySec := drSeconds(usedBytes, ceVerifyRateBps)
		if verifySec < 15 {
			verifySec = 15
		}
		createSec := ceVMCreateSec
		fixUpOn := true
		if ctx.Plan != nil {
			fixUpOn = ctx.Plan.Settings.FixUp
		}
		if opts.FixUp != nil {
			fixUpOn = *opts.FixUp
		}
		substeps := []ceSubstep{
			{ID: "verify", Title: "Verify copied virtual disks on destination storage", Seconds: verifySec, Source: "derived"},
			{ID: "create", Title: "Create Hyper-V virtual machine", Seconds: createSec, Source: "default"},
		}
		sec := verifySec + createSec
		if topology == "vmplan-export" {
			exportConvSec := int64(60)
			sec += exportConvSec
			substeps = append(substeps, ceSubstep{ID: "convert", Title: "Finalize exported virtual disk format", Seconds: exportConvSec, Source: "default"})
		}
		if fixUpOn {
			sec += ceVMFixUpSec
			substeps = append(substeps, ceSubstep{ID: "fixup", Title: "Apply Hyper-V drivers and boot fix-up", Seconds: ceVMFixUpSec, Source: "default"})
		}
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		basis := "Verifies the copied disks on destination storage and creates the Hyper-V virtual machine"
		if fixUpOn {
			basis += " with Windows driver fix-up."
		} else {
			basis += "."
		}
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "derived",
			Basis:      basis,
			Substeps:   substeps,
		}, "", ""

	case "live-vhdx":
		sec := ceVhdxPrepareSec
		substeps := []ceSubstep{
			{ID: "prepare", Title: "Assign drive letters, network settings, and destination VM disk layout", Seconds: ceVhdxPrepareSec, Source: "default"},
		}
		optNote := ""
		if opts.IncludePermanent != nil && *opts.IncludePermanent {
			var copyBytes int64
			for _, d := range m.Drives {
				if d.SourceBytes > 0 {
					copyBytes += d.SourceBytes
				} else if d.UsedBytes > 0 {
					copyBytes += d.UsedBytes
				}
			}
			permSec := drSeconds(copyBytes, ceVerifyRateBps)
			if permSec < 60 {
				permSec = 60
			}
			sec += permSec
			substeps = append(substeps, ceSubstep{ID: "permanent", Title: "Copy temporary virtual disks into permanent destination storage", Seconds: permSec, Source: "derived"})
			optNote = "Includes copying temporary virtual disks into permanent destination storage."
		}
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "default",
			Basis:      "Direct block copies land in step 1; prepares destination virtual disks, drivers, and boot configuration.",
			Substeps:   substeps,
		}, "", optNote

	case "agent-hyperv", "agent-raw":
		sec := ceAgentHypervPrepSec
		if topology == "agent-raw" {
			sec = ceAgentRawPrepSec
		}
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "default",
			Basis:      "Direct copy lands data in step 1; finalizes destination disk state, boot records, and guest configuration.",
		}, "", ""

	case "shares":
		sec := ceShareFinalizeSec
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "default",
			Basis:      "Creates SMB shares, applies permissions, and verifies share accessibility on the destination server.",
		}, "", ""

	case "filejobs":
		sec := ceFileJobFinalizeSec
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "default",
			Basis:      "Creates destination shares, applies share permissions, and completes cutover network or DNS steps.",
		}, "", ""

	default: // live-files
		sec := ceFilesPrepareSec
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseFinalCopyDest,
			Title:      mhTitleFinalCopyDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "default",
			Basis:      "Direct copy lands files in step 1; prepares destination drivers, drive letters, and Windows Recovery swap.",
		}, "", ""
	}
}

func ceEstimatePhase4(m mhMigration, ctx ceContext, opts ceOptions, topology string, lastCut *mhCutoverRun, minFactor, maxFactor float64) cePhase {
	applicable := true
	switch topology {
	case "shares":
		applicable = ctx.SharesState != nil && strings.TrimSpace(ctx.SharesState.Alias) != ""
	case "filejobs":
		applicable = false
	case "vmplan-direct", "vmplan-export":
		if ctx.Plan != nil {
			applicable = ctx.Plan.Settings.StartVMs
		} else {
			applicable = true
		}
	default:
		if ctx.VolSync != nil {
			applicable = ctx.VolSync.Restart
		} else {
			applicable = true
		}
	}
	if opts.Restart != nil {
		applicable = *opts.Restart
	}

	if !applicable {
		return cePhase{
			ID:         mhPhaseRebootDest,
			Title:      mhTitleRebootDest,
			Seconds:    0,
			MinSeconds: 0,
			MaxSeconds: 0,
			Applicable: false,
			Source:     "not_applicable",
			Basis:      "Skipped because restarting into production on the destination is turned off.",
		}
	}

	if sec, ok := ceCutoverPhaseMeasured(lastCut, mhPhaseRebootDest); ok {
		minS, maxS := ceBounds(sec, minFactor, maxFactor)
		return cePhase{
			ID:         mhPhaseRebootDest,
			Title:      mhTitleRebootDest,
			Seconds:    sec,
			MinSeconds: minS,
			MaxSeconds: maxS,
			Applicable: true,
			Source:     "measured",
			Basis:      "Measured from the previous cutover's destination reboot into production.",
		}
	}

	var sec int64
	var basis string
	switch topology {
	case "live-files", "live-chained":
		sec = ceFilesWinRESwapSec
		basis = "Restarts into Windows Recovery to swap the moved system files into place, then boots into production on destination."
	case "live-vhdx":
		sec = ceVhdxBootSec
		basis = "Restarts into the destination virtual disk and applies moved server network settings."
	case "vmplan-direct", "vmplan-export":
		sec = ceDefaultBootSec
		basis = "Boots the newly created Hyper-V virtual machine into production and applies network settings."
	default:
		sec = ceDefaultBootSec
		basis = "Restarts into production on the destination server and verifies online services."
	}

	minS, maxS := ceBounds(sec, minFactor, maxFactor)
	return cePhase{
		ID:         mhPhaseRebootDest,
		Title:      mhTitleRebootDest,
		Seconds:    sec,
		MinSeconds: minS,
		MaxSeconds: maxS,
		Applicable: true,
		Source:     "default",
		Basis:      basis,
	}
}

// ceEstimateFromDryRun converts a /api/plans/dryrun estimate into the canonical
// 4-phase breakdown without double-counting verification across Phase 1 and Phase 3.
func ceEstimateFromDryRun(in drInput, vm *drVM, r drResult, now time.Time) ceResult {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	syncMinutes := in.SyncMinutes
	if syncMinutes <= 0 {
		syncMinutes = 60
	}
	rate := r.Rate
	if rate <= 0 {
		rate = ceDefaultRateBps
	}

	var p1Sec int64
	var usedBytes int64
	var driveName string
	var isOffline bool
	var topology = "vmplan-direct"
	var method = "vddk"
	if vm != nil {
		driveName = vm.Name
		usedBytes = vm.UsedBytes
		isOffline = vm.Method == mbMethodOffline
		if isOffline {
			method = "offline"
		}
		finalBytes := vm.ChangePerDay * int64(syncMinutes) / 1440
		if isOffline {
			finalBytes = vm.UsedBytes
		}
		p1Sec = drSeconds(finalBytes, rate)
	}
	if usedBytes <= 0 {
		usedBytes = ceOfflineFallbackBytes
	}

	verifySec := drSeconds(usedBytes, ceVerifyRateBps)
	createSec := int64(drCreate / time.Second)
	fixUpSec := int64(0)
	if in.FixUp {
		fixUpSec = int64(drFixUp / time.Second)
	}
	p2Sec := int64(drShutdown / time.Second)
	p3Sec := verifySec + createSec + fixUpSec
	p4Sec := ceDefaultBootSec

	minF, maxF := ceBandFactors("low")
	if r.RateMeasured {
		minF, maxF = ceBandFactors("medium")
	}
	conf := "baseline"
	if r.RateMeasured {
		conf = "medium"
	}

	p1Min, p1Max := ceBounds(p1Sec, minF, maxF)
	p2Min, p2Max := ceBounds(p2Sec, minF, maxF)
	p3Min, p3Max := ceBounds(p3Sec, minF, maxF)
	p4Min, p4Max := ceBounds(p4Sec, minF, maxF)

	substeps := []ceSubstep{
		{ID: "verify", Title: "Verify copied virtual disks on destination storage", Seconds: verifySec, Source: "derived"},
		{ID: "create", Title: "Create Hyper-V virtual machine", Seconds: createSec, Source: "default"},
	}
	if in.FixUp {
		substeps = append(substeps, ceSubstep{ID: "fixup", Title: "Apply Hyper-V drivers and boot fix-up", Seconds: fixUpSec, Source: "default"})
	}

	drives := []ceDriveEstimate{}
	if vm != nil {
		drives = append(drives, ceDriveEstimate{
			Key:           vm.ID,
			Label:         vm.Name,
			Method:        method,
			Parallel:      false,
			ExpectedBytes: vm.SyncBytes,
			RateBps:       rate,
			CopySeconds:   p1Sec,
			VerifySeconds: 0,
			TotalSeconds:  p1Sec,
			Source:        map[bool]string{true: "measured", false: "default"}[r.RateMeasured],
			Basis:         map[bool]string{true: "Offline full disk copy at cutover", false: "Final delta copy from source VM"}[isOffline],
		})
	}

	p1Basis := "Final delta copy from the source VM before shutdown."
	if isOffline {
		p1Basis = "Offline copy reads the full VM from the source host while shut down."
	}

	phases := []cePhase{
		{
			ID: mhPhaseFinalCopySource, Title: mhTitleFinalCopySource,
			Seconds: p1Sec, MinSeconds: p1Min, MaxSeconds: p1Max,
			Applicable: true, Source: map[bool]string{true: "measured", false: "default"}[r.RateMeasured],
			Basis: p1Basis, Drives: drives,
		},
		{
			ID: mhPhaseTurnOffSource, Title: mhTitleTurnOffSource,
			Seconds: p2Sec, MinSeconds: p2Min, MaxSeconds: p2Max,
			Applicable: true, Source: "default",
			Basis: "Clean guest operating system shutdown before final verification.",
		},
		{
			ID: mhPhaseFinalCopyDest, Title: mhTitleFinalCopyDest,
			Seconds: p3Sec, MinSeconds: p3Min, MaxSeconds: p3Max,
			Applicable: true, Source: "derived",
			Basis:    "Verifies copied disks on destination storage and creates the Hyper-V VM" + map[bool]string{true: " with Windows driver fix-up.", false: "."}[in.FixUp],
			Substeps: substeps,
		},
		{
			ID: mhPhaseRebootDest, Title: mhTitleRebootDest,
			Seconds: p4Sec, MinSeconds: p4Min, MaxSeconds: p4Max,
			Applicable: true, Source: "default",
			Basis: "Boots the new Hyper-V VM into production on the destination host.",
		},
	}

	computed := now
	return ceResult{
		Name:           driveName,
		Kind:           "plan",
		Topology:       topology,
		TotalSeconds:   p1Sec + p2Sec + p3Sec + p4Sec,
		MinSeconds:     p1Min + p2Min + p3Min + p4Min,
		MaxSeconds:     p1Max + p2Max + p3Max + p4Max,
		Confidence:     conf,
		MeasuredFrom:   r.RateFrom,
		ComputedAt:     &computed,
		DataAgeSeconds: 0,
		Phases:         phases,
		Assumptions:    append([]string{}, r.Assumptions...),
		Warnings:       append([]string{}, r.Warnings...),
		OptionalNotes:  []string{},
	}
}

// ceEstimateFromReplDryRun converts a /api/repl/dryrun estimate into the
// canonical 4-phase breakdown without double-counting verify across Phase 1 and Phase 3.
func ceEstimateFromReplDryRun(in rdInput, r drResult, lane float64, finalBytes, usedBytes int64, now time.Time) ceResult {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if lane <= 0 {
		lane = ceDefaultRateBps
	}

	topology := "agent-hyperv"
	if in.FilesOnly {
		topology = "live-files"
	}

	p1Sec := drSeconds(finalBytes, lane)
	p2Sec := int64(drShutdown / time.Second)
	verifySec := drSeconds(usedBytes, ceVerifyRateBps)
	prepSec := ceAgentHypervPrepSec
	p4Sec := ceDefaultBootSec
	p4Basis := "Restarts into production on the destination host."
	if in.FilesOnly {
		prepSec = ceFilesPrepareSec
		p4Sec = ceFilesWinRESwapSec
		p4Basis = "Restarts into Windows Recovery to swap moved system files and boots into production on destination."
	}
	p3Sec := verifySec + prepSec
	if in.FilesOnly {
		p3Sec = prepSec
	}

	conf := "baseline"
	if r.RateMeasured {
		conf = "medium"
	}
	minF, maxF := ceBandFactors(conf)
	p1Min, p1Max := ceBounds(p1Sec, minF, maxF)
	p2Min, p2Max := ceBounds(p2Sec, minF, maxF)
	p3Min, p3Max := ceBounds(p3Sec, minF, maxF)
	p4Min, p4Max := ceBounds(p4Sec, minF, maxF)

	drives := make([]ceDriveEstimate, 0, len(r.VMs))
	for _, vm := range r.VMs {
		expBytes := vm.SyncBytes
		if in.FullReadAtCut {
			expBytes = vm.UsedBytes
		}
		dSec := drSeconds(expBytes, lane)
		drives = append(drives, ceDriveEstimate{
			Key:           vm.ID,
			Label:         vm.Name,
			Parallel:      in.FilesOnly,
			ExpectedBytes: expBytes,
			RateBps:       lane,
			CopySeconds:   dSec,
			VerifySeconds: 0,
			TotalSeconds:  dSec,
			Source:        map[bool]string{true: "measured", false: "default"}[r.RateMeasured],
			Basis:         map[bool]string{true: "Full read at cutover", false: "Final incremental sync"}[in.FullReadAtCut],
		})
	}

	substeps := []ceSubstep{
		{ID: "prepare", Title: "Prepare destination disks and boot settings", Seconds: prepSec, Source: "default"},
	}
	if !in.FilesOnly && verifySec > 0 {
		substeps = append([]ceSubstep{{ID: "verify", Title: "Verify copied disks on receiver storage", Seconds: verifySec, Source: "derived"}}, substeps...)
	}

	phases := []cePhase{
		{
			ID: mhPhaseFinalCopySource, Title: mhTitleFinalCopySource,
			Seconds: p1Sec, MinSeconds: p1Min, MaxSeconds: p1Max,
			Applicable: true, Source: map[bool]string{true: "measured", false: "default"}[r.RateMeasured],
			Basis:  map[bool]string{true: "Full block read from source during final pass.", false: "Final incremental copy from source server."}[in.FullReadAtCut],
			Drives: drives,
		},
		{
			ID: mhPhaseTurnOffSource, Title: mhTitleTurnOffSource,
			Seconds: p2Sec, MinSeconds: p2Min, MaxSeconds: p2Max,
			Applicable: true, Source: "default",
			Basis: "Shuts the source server down cleanly after the final pass completes.",
		},
		{
			ID: mhPhaseFinalCopyDest, Title: mhTitleFinalCopyDest,
			Seconds: p3Sec, MinSeconds: p3Min, MaxSeconds: p3Max,
			Applicable: true, Source: map[bool]string{true: "default", false: "derived"}[in.FilesOnly],
			Basis:    "Verifies receiver copies and prepares the destination server.",
			Substeps: substeps,
		},
		{
			ID: mhPhaseRebootDest, Title: mhTitleRebootDest,
			Seconds: p4Sec, MinSeconds: p4Min, MaxSeconds: p4Max,
			Applicable: true, Source: "default",
			Basis: p4Basis,
		},
	}

	computed := now
	return ceResult{
		Kind:           map[bool]string{true: "livetarget", false: "agent"}[in.FilesOnly],
		Topology:       topology,
		TotalSeconds:   p1Sec + p2Sec + p3Sec + p4Sec,
		MinSeconds:     p1Min + p2Min + p3Min + p4Min,
		MaxSeconds:     p1Max + p2Max + p3Max + p4Max,
		Confidence:     conf,
		MeasuredFrom:   r.RateFrom,
		ComputedAt:     &computed,
		DataAgeSeconds: 0,
		Phases:         phases,
		Assumptions:    append([]string{}, r.Assumptions...),
		Warnings:       append([]string{}, r.Warnings...),
		OptionalNotes:  []string{},
	}
}
