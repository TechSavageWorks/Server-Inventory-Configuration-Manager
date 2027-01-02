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
	// Insufficient: nothing usable was measured for this drive, so it has
	// no time ("Not enough data yet"); Capped: the time is a lower bound.
	Insufficient bool `json:"insufficient,omitempty"`
	Capped       bool `json:"capped,omitempty"`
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
	// Insufficient: the phase cannot be estimated yet and Seconds leaves
	// out what is unknown; Capped: Seconds is a "more than" figure.
	Insufficient bool `json:"insufficient,omitempty"`
	Capped       bool `json:"capped,omitempty"`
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
	// Insufficient: a phase has no usable measurement yet, so the total
	// is not a real estimate and the page says "Not enough data yet".
	Insufficient bool `json:"insufficient,omitempty"`
	Capped       bool `json:"capped,omitempty"`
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
	p1, hop1NewBytes, hop1RateBps, p1Note, p1Warn, p1Low := ceEstimatePhase1(m, ctx, opts, topology, limitMbps, minFactor, maxFactor, now)
	if p1Low && (confidence == "high" || confidence == "medium") {
		// The final copy rests on an assumed or capped figure: say so.
		confidence = "low"
		lowMin, lowMax := ceBandFactors(confidence)
		p1.MinSeconds, p1.MaxSeconds = ceBounds(p1.Seconds, lowMin, lowMax)
	}
	if p1Note != "" {
		assumptions = append(assumptions, p1Note)
	}
	if p1Warn != "" {
		warnings = append(warnings, p1Warn)
	}

	if ctx.AgentJob != nil {
		_, took, _ := ahRoundTimes(ctx.AgentJob.Status)
		for _, d := range replWholeDrives(ctx.AgentJob.Status, took) {
			warnings = append(warnings, d.Text)
		}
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
		Insufficient:   p1.Insufficient,
		Capped:         p1.Capped,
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
		if p.ID == phaseID && p.Status == "done" && p.DurationSeconds > 0 && !math.IsInf(p.DurationSeconds, 0) {
			sec := int64(math.Round(p.DurationSeconds))
			// A phase that stood open far longer than the work takes (a
			// cutover left waiting for a person, a clock change on the
			// machine) measured the wait, not the step: use the default.
			if limit, ok := ceMeasuredPhaseLimit[phaseID]; ok && sec > limit {
				return 0, false
			}
			if sec > 0 {
				return sec, true
			}
		}
	}
	return 0, false
}

// ceMeasuredPhaseLimit is the longest a previous cutover's step may have
// taken and still count as a measurement of that step (rule 290).
var ceMeasuredPhaseLimit = map[string]int64{
	mhPhaseTurnOffSource: 2 * 3600,
	mhPhaseFinalCopyDest: 6 * 3600,
	mhPhaseRebootDest:    4 * 3600,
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

// ceCurrentDisks leaves out the checkpoint disks (.avhdx) the last good sync
// no longer had: the history keeps every disk it ever saw, and that file is
// gone once its checkpoint is removed. Any other disk stays, also when a sync
// doesn't list it.
func ceCurrentDisks(drives []mhDriveSummary, syncs []mhSyncRun) []mhDriveSummary {
	for i := len(syncs) - 1; i >= 0; i-- {
		if s := syncs[i].Status; (s != "ok" && s != "done") || len(syncs[i].Drives) == 0 {
			continue
		}
		has := map[string]bool{}
		for _, d := range syncs[i].Drives {
			has[strings.ToLower(mhNormDriveKey(d.Key))] = true
		}
		now := []mhDriveSummary{}
		for _, d := range drives {
			key := strings.ToLower(mhNormDriveKey(d.Key))
			if has[key] || !strings.HasSuffix(key, ".avhdx") {
				now = append(now, d)
			}
		}
		if len(now) > 0 {
			return now
		}
		break
	}
	return drives
}

func ceEstimatePhase1(m mhMigration, ctx ceContext, opts ceOptions, topology string, limitMbps int, minFactor, maxFactor float64, now time.Time) (cePhase, int64, float64, string, string, bool) {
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
		if ctx.PlanVM.readsWhole() {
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
	if strings.HasPrefix(topology, "vmplan-") {
		drives = ceCurrentDisks(drives, m.Syncs)
	}
	drives = ceWithoutDiskTwins(drives, ctx, vsPairByKey)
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
	var anyFullRead, anyInsufficient, anyCapped, lowConf bool
	var insufficientKeys, cappedKeys []string
	everyMin := 0
	if ctx.VolSync != nil {
		everyMin = ctx.VolSync.Every
	}

	for _, d := range drives {
		dk := mhNormDriveKey(d.Key)
		if dk == "" {
			dk = d.Key
		}
		vsP, hasVS := vsPairByKey[dk]
		agD, hasAgD := agentDiskByKey[strings.ToLower(dk)]
		lastSD, hasSD := latestSyncDrives[strings.ToLower(dk)]
		// A file drive (robocopy-style copy) always finishes with an
		// incremental pass; reading every block at cutover is for disks.
		fileDrive := (fileMode || hasVS) && !strings.EqualFold(d.Kind, "disk")
		driveFullRead := isFullRead && !fileDrive
		if driveFullRead {
			anyFullRead = true
		}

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
		// The live fill rate of the destination volume is never used here:
		// while a pass scans it is a few KB/s (rule 290).
		rateBps := ceDefaultRateBps
		rateMeasured := false
		if fileDrive {
			if r, ok := ceMeasuredCopyRate(d, vsP, hasVS, lastSD, hasSD); ok {
				rateBps, rateMeasured = r, true
			}
		} else if m.SyncCount >= 2 && d.MedianRateBps > 0 {
			rateBps, rateMeasured = d.MedianRateBps, true
		} else if d.MedianRateBps > 0 && (d.MedianDeltaSeconds > 0 || d.SyncCount >= 2) {
			rateBps, rateMeasured = d.MedianRateBps, true
		}
		if rateBps < ceMinRateBps || math.IsNaN(rateBps) || math.IsInf(rateBps, 0) {
			rateBps = ceMinRateBps
			lowConf = true
		}
		if capBps > 0 && capBps < rateBps {
			rateBps = capBps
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

		driveUnseeded := !driveFullRead && m.SyncCount == 0 && d.SyncCount == 0 && d.LastOKAt.IsZero() && (!hasVS || !ceVSPairSeeded(vsP))
		if driveUnseeded && copyable > 0 {
			anyUnseeded = true
		}

		if fileDrive && !driveUnseeded {
			fp := ceFileDriveFinalPass(d, vsP, hasVS, lastSD, hasSD, everyMin, copyable, openFileBytes, filesCount, capBps, now)
			src := "derived"
			if fp.Measured && !fp.Capped && (fp.RateMeasured || fp.ChangedBytes == 0) {
				src = "measured"
				measuredCount++
			}
			if fp.Insufficient {
				src = "default"
				anyInsufficient = true
				insufficientKeys = append(insufficientKeys, dk)
			}
			if fp.Capped {
				anyCapped = true
				cappedKeys = append(cappedKeys, dk)
			}
			if fp.LowConf {
				lowConf = true
			}
			if fp.RateBps > maxRateBps {
				maxRateBps = fp.RateBps
			}
			totalNewBytes += fp.ChangedBytes
			driveEsts = append(driveEsts, ceDriveEstimate{
				Key:                 dk,
				Label:               d.Label,
				Method:              mhFirstNonEmpty(d.Method, m.Method),
				Parallel:            parallel,
				ExpectedBytes:       fp.ChangedBytes,
				OpenFileBytes:       openFileBytes,
				RateBps:             fp.RateBps,
				ScanOverheadSeconds: fp.ScanSec,
				CopySeconds:         fp.CopySec,
				TotalSeconds:        fp.TotalSec,
				Source:              src,
				Basis:               fp.Basis,
				Insufficient:        fp.Insufficient,
				Capped:              fp.Capped,
			})
			continue
		}
		if rateBps > maxRateBps {
			maxRateBps = rateBps
		}
		if driveUnseeded && !rateMeasured && copyable > 0 && fileDrive {
			// The first full copy has not finished and its speed was never
			// measured: any time would be a guess.
			anyInsufficient = true
			insufficientKeys = append(insufficientKeys, dk)
			driveEsts = append(driveEsts, ceDriveEstimate{
				Key: dk, Label: d.Label, Method: mhFirstNonEmpty(d.Method, m.Method), Parallel: parallel,
				ExpectedBytes: copyable, RateBps: 0, Source: "default", Insufficient: true,
				Basis: "Not enough data yet: the first full copy of this drive has not finished, so its copy speed is not measured.",
			})
			totalNewBytes += copyable
			continue
		}

		var deltaBytes int64
		switch {
		case driveFullRead:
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
		if driveFullRead || driveUnseeded {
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

		if !driveFullRead && !driveUnseeded && capBps == 0 {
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
		} else if driveFullRead {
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

		if openFileBytes > 0 && !driveFullRead && !driveUnseeded {
			driveBasis += " (includes open files held during earlier passes)"
		}

		capped := false
		if totalDriveSec > ceMaxDriveFinalSec {
			totalDriveSec, capped, lowConf = ceMaxDriveFinalSec, true, true
			anyCapped = true
			cappedKeys = append(cappedKeys, dk)
		}
		if !rateMeasured && totalBytesForDrive > 0 && m.SyncCount > 0 && driveSource != "measured" {
			lowConf = true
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
			Capped:              capped,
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
	if measuredCount > 0 && measuredCount == len(driveEsts) && !anyFullRead && !anyUnseeded && capBps == 0 && !anyCapped {
		phaseSource = "measured"
	} else if len(driveEsts) > 0 && (m.SyncCount > 0 || anyFullRead || anyUnseeded || capBps > 0 || measuredCount > 0) {
		phaseSource = "derived"
	}

	var basis string
	switch {
	case len(driveEsts) == 0:
		basis = "No drives or recent sync runs are recorded yet; uses a baseline final pass."
	case anyInsufficient:
		basis = fmt.Sprintf("Not enough data yet for %s: the time appears once a complete pass of it has been measured.", strings.Join(insufficientKeys, ", "))
	case anyFullRead && strings.HasPrefix(topology, "vmplan-"):
		basis = "Copies the full virtual machine disks from the source host during cutover."
	case anyFullRead:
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
		basis = fmt.Sprintf("Runs in parallel across %s (%s takes longest at %s).", strings.Join(names, ", "), longestKey, ceShortDur(longestSec))
	case !parallel && len(driveEsts) > 1:
		basis = fmt.Sprintf("Copies %d disks one after another from the source server.", len(driveEsts))
	default:
		basis = fmt.Sprintf("Final source copy for %s.", driveEsts[0].Key)
	}

	var note, warn string
	if anyCapped {
		basis += fmt.Sprintf(" The final copy of %s works out longer than %s even at the slowest believable speed, so the time shown is a lower bound.", strings.Join(cappedKeys, ", "), ceShortDur(ceMaxDriveFinalSec))
	}
	if anyInsufficient {
		warn = fmt.Sprintf("Not enough data yet to estimate the final copy of %s. Let a complete pass finish, then open the estimate again.", strings.Join(insufficientKeys, ", "))
	} else if anyUnseeded {
		warn = "Initial copy has not finished yet, so Phase 1 includes copying the full source data."
	} else if anyCapped {
		warn = fmt.Sprintf("The final copy of %s looks longer than %s. Check that drive's copy speed in History before the cutover.", strings.Join(cappedKeys, ", "), ceShortDur(ceMaxDriveFinalSec))
	} else if len(driveEsts) == 0 {
		note = "No drives or prior sync speeds are recorded yet; baseline defaults are shown until the first sync finishes."
	}

	if maxRateBps <= 0 {
		maxRateBps = ceDefaultRateBps
	}
	minS, maxS := ceBounds(phase1Sec, minFactor, maxFactor)
	return cePhase{
		ID:           mhPhaseFinalCopySource,
		Title:        mhTitleFinalCopySource,
		Seconds:      phase1Sec,
		MinSeconds:   minS,
		MaxSeconds:   maxS,
		Applicable:   true,
		Source:       phaseSource,
		Basis:        basis,
		Drives:       driveEsts,
		Insufficient: anyInsufficient,
		Capped:       anyCapped,
	}, totalNewBytes, maxRateBps, note, warn, lowConf || anyInsufficient || anyCapped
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
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		rate = ceDefaultRateBps
	}
	if rate < ceMinRateBps && r.LimitMbps <= 0 {
		rate = ceMinRateBps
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
		p1Sec = drSeconds(vm.finalBytes(syncMinutes), rate)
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
			Basis:         map[bool]string{true: "Offline full disk copy at cutover", false: map[bool]string{true: "Final copy reads the whole disks", false: "Final delta copy from source VM"}[vm.WholeReads]}[isOffline],
		})
	}

	p1Basis := "Final delta copy from the source VM before shutdown."
	if isOffline {
		p1Basis = "Offline copy reads the full VM from the source host while shut down."
	} else if vm != nil && vm.WholeReads {
		p1Basis = "Hyper-V keeps no change tracking for this VM, so the final copy reads its whole disks while it is off."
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
	if lane <= 0 || math.IsNaN(lane) || math.IsInf(lane, 0) {
		lane = ceDefaultRateBps
	}
	if lane < ceMinRateBps && r.LimitMbps <= 0 {
		// Only a bandwidth limit the person set may be slower than this.
		lane = ceMinRateBps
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

// Final-pass model for file drives (rule 290). A robocopy-style drive copy
// at cutover walks the whole drive again and copies what changed since its
// last complete pass. The old model divided the drive's whole used size by
// the destination volume's live fill rate, which is a few KB/s while a pass
// only scans, and showed 168 days for a 3 TB drive copied 49 minutes before.
const (
	// ceMinRateBps is the slowest copy speed the estimate believes. A lower
	// figure is a pass that mostly scanned (bytes over the whole pass time)
	// or an idle sample, never what the final copy moves data at.
	ceMinRateBps = float64(1 << 20)
	// ceMinRateSampleBytes is the least data a pass must have copied before
	// its bytes over its time count as a copy speed.
	ceMinRateSampleBytes = int64(64 << 20)
	// ceMaxDriveFinalSec caps one drive's final copy; a longer figure is
	// shown as "more than" this, with low confidence.
	ceMaxDriveFinalSec = int64(3 * 86400)
	// ceMaxChangeAgeSec bounds how much change the age of the last pass can
	// add, so a far-off or skewed timestamp never runs away.
	ceMaxChangeAgeSec   = int64(30 * 86400)
	ceMinPassSpacingSec = 60.0
)

// ceFilePass is one file drive's final pass.
type ceFilePass struct {
	ChangedBytes int64
	RateBps      float64
	RateMeasured bool
	ScanSec      int64
	CopySec      int64
	TotalSec     int64
	Insufficient bool
	Capped       bool
	LowConf      bool
	Measured     bool
	Basis        string
}

// ceVSPairSeeded is true when the drive copy finished a whole pass at
// least once: robocopy's closing summary was recorded (Files), a pass
// receipt exists, or a clean or final pass is on record. A drive with
// locked files never has a clean pass, yet it is long seeded.
func ceVSPairSeeded(p vsPair) bool {
	if !p.LastOK.IsZero() || p.FinalOK || p.Receipt != nil {
		return true
	}
	return !p.LastPass.IsZero() && (p.Files > 0 || p.SyncedBytes > 0)
}

// ceAgeSeconds is the time from then to now, never negative (a clock
// ahead on another machine) and never more than ceMaxChangeAgeSec.
func ceAgeSeconds(then, now time.Time) int64 {
	if then.IsZero() || now.IsZero() || !now.After(then) {
		return 0
	}
	sec := int64(now.Sub(then).Seconds())
	if sec > ceMaxChangeAgeSec {
		sec = ceMaxChangeAgeSec
	}
	return sec
}

// ceMeasuredCopyRate is the copy speed recent passes measured. Every
// figure here is a lower bound of the real copy speed (a pass's time
// includes its scan), so the largest believable one is used. Rates under
// ceMinRateBps are idle samples or scan-diluted and are ignored.
func ceMeasuredCopyRate(d mhDriveSummary, vsP vsPair, hasVS bool, lastSD mhDriveSync, hasSD bool) (float64, bool) {
	best := 0.0
	add := func(v float64) {
		if !math.IsNaN(v) && !math.IsInf(v, 0) && v >= ceMinRateBps && v > best {
			best = v
		}
	}
	if hasSD && lastSD.BytesTransferred >= ceMinRateSampleBytes && lastSD.CopySeconds > 0 {
		add(float64(lastSD.BytesTransferred) / lastSD.CopySeconds)
	}
	if hasSD && lastSD.BytesTransferred >= ceMinRateSampleBytes {
		add(lastSD.RateBps)
	}
	add(d.MedianRateBps)
	if hasVS {
		if vsP.PassBytes != nil && *vsP.PassBytes >= ceMinRateSampleBytes && vsP.LastDurationSeconds > 0 {
			add(float64(*vsP.PassBytes) / vsP.LastDurationSeconds)
		}
		// The live fill rate is a copy speed only while a pass is writing.
		if vsP.State == "running" {
			add(float64(vsP.Rate))
		}
	}
	return best, best > 0
}

// ceFileDriveFinalPass works out a seeded file drive's final pass: the
// recheck (scan) time of its last complete pass plus the changes since
// that pass at the measured copy speed.
// ceJournalOverheadSec is a journal final copy's fixed time: the shadow
// copy, reading the journal and the second read (rule 294).
const ceJournalOverheadSec = 90

func ceFileDriveFinalPass(d mhDriveSummary, vsP vsPair, hasVS bool, lastSD mhDriveSync, hasSD bool, everyMin int, copyable, openFileBytes, filesCount int64, capBps float64, now time.Time) ceFilePass {
	var fp ceFilePass

	// Recheck time: the longest of the last pass and the median pass, so a
	// short watch batch never stands in for a full walk of the drive.
	lastDur := 0.0
	switch {
	case hasVS && vsP.LastDurationSeconds > 0:
		lastDur = vsP.LastDurationSeconds
	case hasSD && lastSD.DurationSeconds > 0:
		lastDur = lastSD.DurationSeconds
	case d.LastSeconds > 0:
		lastDur = d.LastSeconds
	}
	passDur := lastDur
	if d.MedianDeltaSeconds > passDur {
		passDur = d.MedianDeltaSeconds
	}
	if math.IsNaN(passDur) || passDur < 0 {
		passDur = 0
	}

	// What one pass copied.
	perPass := int64(0)
	includesOpen := false
	switch {
	case hasVS && vsP.PassBytes != nil && *vsP.PassBytes >= 0:
		perPass, includesOpen = *vsP.PassBytes, true
	case hasVS && vsP.Files > 0 && vsP.Bytes > 0:
		perPass = vsP.Bytes
	case hasSD && lastSD.BytesTransferred > 0:
		perPass = lastSD.BytesTransferred
	}

	rate, measured := ceMeasuredCopyRate(d, vsP, hasVS, lastSD, hasSD)
	fp.RateMeasured = measured
	if !measured {
		rate = ceDefaultRateBps
		if perPass > 0 || passDur > 0 {
			// Something was measured but no believable speed: assume the
			// slowest believable one rather than a fast default.
			rate = ceMinRateBps
			// A small pass measures no speed, but its bytes did arrive in
			// its time, so the copy is at least that fast.
			if passDur > 0 {
				rate = math.Max(rate, float64(perPass)/passDur)
			}
			if b, secs, ok := vsFinalChangeVolume(vsP); hasVS && ok && b > 0 {
				rate = math.Max(rate, float64(b)/secs)
			}
		}
	}
	if capBps > 0 && capBps < rate {
		rate = capBps
	}
	fp.RateBps = rate

	if passDur <= 0 && perPass <= 0 && filesCount <= 0 && !measured {
		fp.Insufficient = true
		fp.Basis = "Not enough data yet: no complete pass of this drive has been measured."
		return fp
	}

	// Changes since the last complete pass: one pass's worth, growing with
	// the time since that pass when passes are not running.
	spacing := passDur
	if everyMin > 0 && float64(everyMin)*60 > spacing {
		spacing = float64(everyMin) * 60
	}
	if spacing < ceMinPassSpacingSec {
		spacing = ceMinPassSpacingSec
	}
	lastEnd := d.LastSyncAt
	if hasSD && lastSD.FinishedAt.After(lastEnd) {
		lastEnd = lastSD.FinishedAt
	}
	if hasVS && !vsP.LastPass.IsZero() {
		lastEnd = vsP.LastPass // this computer's own clock
	}
	age := float64(ceAgeSeconds(lastEnd, now))
	factor := 1.0
	if age > spacing {
		factor = age / spacing
	}
	changed := float64(perPass) * factor
	if !includesOpen {
		changed += float64(openFileBytes)
	}
	if copyable > 0 && changed > float64(copyable) {
		changed = float64(copyable)
	}
	if changed < 0 || math.IsNaN(changed) {
		changed = 0
	}
	fp.ChangedBytes = int64(changed)
	fp.CopySec = drSeconds(fp.ChangedBytes, rate)
	if fp.ChangedBytes > 0 && fp.CopySec == 0 {
		fp.CopySec = 1
	}

	// A drive whose final copy comes from the change journal (rule 294)
	// reads no tree: a shadow copy, the journal read and the check of the
	// changed files (re-read on both sides, up to the hash budget).
	if hasVS && vsFinalJournalLikely(vsP) {
		verify := fp.ChangedBytes
		if verify > vsFinalHashBudget {
			verify = vsFinalHashBudget
		}
		fp.ScanSec = ceJournalOverheadSec + drSeconds(verify, rate)
		if b, secs, ok := vsFinalChangeVolume(vsP); ok && b >= 0 && secs > 0 {
			// The last journal final copy of this drive was measured.
			// What it took beyond the copying is this drive's own time, also
			// when that is less than the usual one.
			m := int64(math.Ceil(secs))
			if measured {
				m -= drSeconds(b, rate)
			}
			if m < 5 {
				m = 5
			}
			fp.ScanSec = m
		}
		fp.Measured = true
		fp.TotalSec = fp.ScanSec + fp.CopySec
		if fp.TotalSec > ceMaxDriveFinalSec {
			fp.TotalSec = ceMaxDriveFinalSec
			fp.Capped, fp.LowConf = true, true
		}
		if !measured && fp.ChangedBytes > 0 {
			fp.LowConf = true
		}
		ageText := "since the last complete pass"
		if age > 0 {
			ageText = "since the last complete pass " + ceShortDur(int64(age)) + " ago"
		}
		speed := "measured copy speed"
		if !measured {
			speed = "assumed copy speed"
		}
		fp.Basis = fmt.Sprintf("Copies only what the change journal lists: about %s changed %s at the %s of %s/s, then checks those files (no walk of the drive; it compares every file instead only if the journal cannot be trusted).", vmFormatBytes(fp.ChangedBytes), ageText, speed, vmFormatBytes(int64(rate)))
		return fp
	}

	// Scan term: the last pass less the time its own data took to copy; a
	// file count stands in when no pass time is known.
	if passDur > 0 {
		scan := int64(math.Ceil(passDur)) - drSeconds(perPass, rate)
		if scan < 0 {
			scan = 0
		}
		fp.ScanSec = scan
		fp.Measured = true
	} else if filesCount > 0 {
		fp.ScanSec = int64(math.Ceil(float64(filesCount) / ceFilesPerSecondScan))
		if fp.ScanSec < 5 {
			fp.ScanSec = 5
		}
	}
	fp.TotalSec = fp.ScanSec + fp.CopySec
	if fp.TotalSec > ceMaxDriveFinalSec {
		fp.TotalSec = ceMaxDriveFinalSec
		fp.Capped, fp.LowConf = true, true
	}
	if !measured && fp.ChangedBytes > 0 {
		fp.LowConf = true
	}

	parts := []string{}
	if passDur > 0 {
		parts = append(parts, fmt.Sprintf("rechecks the drive as its last full pass did (%s)", ceShortDur(int64(math.Ceil(passDur)))))
	} else if filesCount > 0 {
		parts = append(parts, fmt.Sprintf("rechecks %d files", filesCount))
	}
	ageText := "since the last pass"
	if age > 0 {
		ageText = "since the last pass " + ceShortDur(int64(age)) + " ago"
	}
	speed := "measured copy speed"
	if !measured {
		speed = "assumed copy speed"
	}
	parts = append(parts, fmt.Sprintf("copies about %s changed %s at the %s of %s/s", vmFormatBytes(fp.ChangedBytes), ageText, speed, vmFormatBytes(int64(rate))))
	fp.Basis = strings.ToUpper(parts[0][:1]) + parts[0][1:]
	if len(parts) > 1 {
		fp.Basis += ", then " + parts[1]
	}
	fp.Basis += "."
	return fp
}

// ceShortDur is a compact duration for basis text.
func ceShortDur(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	switch {
	case sec < 90:
		return fmt.Sprintf("%d s", sec)
	case sec < 5400:
		return fmt.Sprintf("%d min", (sec+30)/60)
	case sec < 2*86400:
		return fmt.Sprintf("%.1f h", float64(sec)/3600)
	default:
		return fmt.Sprintf("%.1f days", float64(sec)/86400)
	}
}

// ceWithoutDiskTwins leaves out the Windows drive of a job that sends Windows
// as a whole disk (rule 736): the disk is in the list, so the drive would be
// counted and timed a second time.
func ceWithoutDiskTwins(drives []mhDriveSummary, ctx ceContext, pairs map[string]vsPair) []mhDriveSummary {
	if ctx.VolSync == nil || !strings.EqualFold(ctx.VolSync.SystemMethod, "vhdx") {
		return drives
	}
	disks := false
	for _, d := range drives {
		disks = disks || strings.EqualFold(d.Kind, "disk")
	}
	var kept []mhDriveSummary
	for _, d := range drives {
		if disks && !strings.EqualFold(d.Kind, "disk") && pairs[mhNormDriveKey(d.Key)].System {
			continue
		}
		kept = append(kept, d)
	}
	return kept
}
