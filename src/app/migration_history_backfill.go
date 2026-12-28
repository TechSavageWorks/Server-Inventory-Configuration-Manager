package main

// One-time read-only backfill of migration history from existing on-disk state
// files and bounded, locale-safe Robocopy Data-Drives logs. All reads use
// vmReadRecordFile (or bounded read-only file opens) and silently skip missing
// or damaged inputs without affecting other sources.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	mhBackfillMaxRobocopyLogs = 200
	mhBackfillLogMaxFullBytes = 1 << 20   // 1 MB full read cap
	mhBackfillLogHeadBytes    = 16 << 10  // 16 KB head for UNC header
	mhBackfillLogTailBytes    = 256 << 10 // 256 KB tail for summary & errors
	mhRobocopyRetrySeparator  = "--- Copied again with fewer files at once and unbuffered (/J) ---"
)

var (
	mhRobocopyLogNameRe   = regexp.MustCompile(`(?i)^([A-Za-z])-(\d{8})-(\d{6})\.log$`)
	mhRobocopyUNCRe       = regexp.MustCompile(`\\\\([A-Za-z0-9][A-Za-z0-9.\-]{0,252})\\([A-Za-z])\$`)
	mhRobocopyTimesRe     = regexp.MustCompile(`^\s*[^:\d][^:]*:\s+(\d+):(\d{2}):(\d{2})\s+\d+:\d{2}:\d{2}\s+\d+:\d{2}:\d{2}\s+\d+:\d{2}:\d{2}\s*$`)
	mhRobocopyLocaleErrRe = regexp.MustCompile(`^\s*\d{4}/\d{2}/\d{2}\s+\d{2}:\d{2}:\d{2}\s+\S+\s+(\d+)\s+\(0x[0-9A-Fa-f]{8}\)\s+(.*)$`)
)

// Untagged mirror structs for Migrations\*\state.json (migrate.go is Windows-only).
type mhBackfillMigrateFailedFile struct {
	Path  string `json:"path"`
	Code  int    `json:"code"`
	Error string `json:"error"`
}

type mhBackfillMigrateCheck struct {
	Kind          string                        `json:"kind,omitempty"`
	Result        string                        `json:"result"`
	Expected      uint64                        `json:"expected"`
	InNew         uint64                        `json:"inNew"`
	Copied        uint64                        `json:"copied"`
	Same          uint64                        `json:"same"`
	Mismatch      uint64                        `json:"mismatch"`
	Failed        uint64                        `json:"failed"`
	Different     uint64                        `json:"different"`
	Removed       uint64                        `json:"removed"`
	BytesExpected uint64                        `json:"bytesExpected"`
	BytesCopied   uint64                        `json:"bytesCopied"`
	CheckedAt     string                        `json:"checkedAt"`
	ExitCode      int                           `json:"exitCode"`
	FailedTotal   int                           `json:"failedTotal"`
	FailedFiles   []mhBackfillMigrateFailedFile `json:"failedFiles,omitempty"`
}

type mhBackfillMigrateShare struct {
	Name             string                  `json:"name"`
	DestName         string                  `json:"destName"`
	DestPath         string                  `json:"destPath"`
	Status           string                  `json:"status"`
	Message          string                  `json:"message"`
	PreviouslySynced bool                    `json:"previouslySynced"`
	LastSyncUnixMs   int64                   `json:"lastSyncUnixMs"`
	CreatedShare     bool                    `json:"createdShare"`
	Verified         bool                    `json:"verified"`
	Check            *mhBackfillMigrateCheck `json:"check,omitempty"`
}

type mhBackfillMigrateSaved struct {
	Source         string                   `json:"source"`
	Target         string                   `json:"target,omitempty"`
	Plan           []mhBackfillMigrateShare `json:"plan"`
	SourceReadOnly bool                     `json:"sourceReadOnly"`
	Alias          string                   `json:"alias"`
	Throttle       vmThrottleSchedule       `json:"throttle"`
}

// mhBackfillFromDir builds a populated mhFile by reading all supported legacy
// sources under baseDir. Used directly by unit tests and lazy store bootstrap.
func mhBackfillFromDir(baseDir string) mhFile {
	now := time.Now().UTC()
	f := mhFile{Version: mhSchemaVersion, UpdatedAt: now, Backfilled: true, Migrations: []mhMigration{}}
	mhBackfillDirIntoFile(baseDir, &f, now)
	return f
}

func mhBackfillDirIntoFile(baseDir string, f *mhFile, now time.Time) bool {
	if strings.TrimSpace(baseDir) == "" || f == nil {
		return false
	}
	changed := false

	// 1. Load volsync.json first to seed live-target identity and drive metadata.
	vsPlanLoaded := mhReadVolSyncForBackfill(baseDir)
	if vsPlanLoaded != nil {
		if mhBackfillVolSyncMeta(f, vsPlanLoaded, now) {
			changed = true
		}
	}

	// 2. Load Replication\agents-live.json (matching live replConsole dedupe keys).
	if mhBackfillAgentsLive(baseDir, f, now) {
		changed = true
	}

	// 3. Parse bounded Robocopy logs under Logs\Data-Drives\.
	coveredLogs, logChanged := mhBackfillRobocopyLogs(baseDir, f, vsPlanLoaded, now)
	if logChanged {
		changed = true
	}

	// 4. Emit volsync.json LastPass fallback for any drive not covered by logs.
	if vsPlanLoaded != nil {
		if mhBackfillVolSyncPasses(f, vsPlanLoaded, coveredLogs, now) {
			changed = true
		}
	}

	// 5. VMware / Hyper-V / KVM migration plans (VMware\migration-plans.json).
	if mhBackfillMigrationPlans(baseDir, f, now) {
		changed = true
	}

	// 6. Replicate folders (FileJobs\file-jobs.json).
	if mhBackfillFileJobs(baseDir, f, now) {
		changed = true
	}

	// 7. Move file shares (Migrations\*\state.json).
	if mhBackfillShareMigrations(baseDir, f, now) {
		changed = true
	}

	// 8. Receiver history (receiver-history.json candidates).
	if mhBackfillReceiverHistory(baseDir, f, now) {
		changed = true
	}

	return changed
}

func mhReadVolSyncForBackfill(baseDir string) *vsPlan {
	raw, err := vmReadRecordFile(filepath.Join(baseDir, "Replication", "volsync.json"))
	if err != nil {
		return nil
	}
	var plan vsPlan
	if json.Unmarshal(raw, &plan) != nil {
		return nil
	}
	if strings.TrimSpace(plan.Source) == "" && len(plan.Pairs) == 0 {
		return nil
	}
	return &plan
}

func mhVolSyncBackfillMeta(plan *vsPlan) mhMigrationMeta {
	id := ""
	if plan.Agent != "" && plan.Job != "" {
		id = "job:" + plan.Agent + "|" + plan.Job
	} else if strings.TrimSpace(plan.Source) != "" {
		id = "volsync:" + strings.ToLower(strings.TrimSpace(plan.Source))
	}
	method := "vhdx"
	if vsFilesSystem(plan) {
		method = "files"
	}
	return mhMigrationMeta{
		ID:         id,
		Kind:       "livetarget",
		Name:       vmNonEmpty(plan.Source, id),
		Source:     plan.Source,
		AgentID:    plan.Agent,
		JobID:      plan.Job,
		Method:     method,
		State:      "active",
		Backfilled: true,
		CreatedAt:  plan.ReadAt,
	}
}

func mhBackfillVolSyncMeta(f *mhFile, plan *vsPlan, now time.Time) bool {
	meta := mhVolSyncBackfillMeta(plan)
	if meta.ID == "" {
		return false
	}
	changed := false
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		srcBytes := p.SourceBytes
		if p.UsedBytes > srcBytes {
			srcBytes = p.UsedBytes
		}
		d := mhDriveSummary{
			Key:                mhNormDriveKey(p.Letter),
			Label:              p.Label,
			Kind:               "volume",
			Method:             "files",
			Dest:               p.Dest,
			SourceBytes:        srcBytes,
			UsedBytes:          p.UsedBytes,
			ShadowStorageBytes: p.ShadowStorageBytes,
			LastError:          vmNonEmpty(p.Error, p.SnapError),
		}
		if mhUpsertDriveMeta(f, meta, d, now) {
			changed = true
		}
	}
	return changed
}

func mhBackfillVolSyncPasses(f *mhFile, plan *vsPlan, covered map[string][]time.Time, now time.Time) bool {
	meta := mhVolSyncBackfillMeta(plan)
	if meta.ID == "" {
		return false
	}
	changed := false
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		fin := p.LastPass
		if fin.IsZero() {
			fin = p.FinalAt
		}
		if fin.IsZero() {
			fin = p.LastOK
		}
		if fin.IsZero() {
			continue
		}
		fin = fin.UTC()
		letter := strings.ToUpper(strings.TrimSpace(p.Letter))
		if mhTimeCovered(covered[letter], fin, 5*time.Minute) {
			continue
		}
		start := p.StartedAt.UTC()
		dur := p.LastDurationSeconds
		if dur <= 0 && !start.IsZero() && fin.After(start) {
			dur = fin.Sub(start).Seconds()
		}
		if start.IsZero() || start.After(fin) {
			if dur > 0 {
				start = fin.Add(-time.Duration(dur * float64(time.Second))).UTC()
			} else {
				start = fin
			}
		}
		kind := "sync"
		if p.LastFinal {
			kind = "cutover"
		}
		status := "ok"
		switch p.State {
		case "failed":
			status = "failed"
		case "waiting":
			status = "warning"
		default:
			if p.Failed > 0 || p.SnapMissed || p.Error != "" || p.SnapError != "" {
				status = "warning"
			}
		}
		driveKey := mhNormDriveKey(letter)
		bytesTotal := p.SourceBytes
		if bytesTotal <= 0 {
			bytesTotal = p.UsedBytes
		}
		ds := mhDriveSync{
			Key:              driveKey,
			Label:            p.Label,
			Kind:             "volume",
			Method:           "files",
			Dest:             p.Dest,
			StartedAt:        start,
			FinishedAt:       fin,
			DurationSeconds:  dur,
			BytesTotal:       bytesTotal,
			BytesRead:        p.Bytes + p.SnapBytes,
			BytesTransferred: p.Bytes + p.SnapBytes,
			ShadowBytes:      p.SnapBytes,
			UsedBytes:        p.UsedBytes,
			ShadowStorage:    p.ShadowStorageBytes,
			FilesTotal:       p.Files,
			FilesCopied:      p.Copied,
			FilesSkipped:     p.SkippedFiles,
			FilesFailed:      p.Failed,
			Status:           status,
			Error:            vmNonEmpty(p.Error, p.SnapError),
			Note:             p.Note,
		}
		errs := mhVolSyncErrors(fin, driveKey, p.Error, p.SnapError, "", p.FailedDetails)
		dedupe := fmt.Sprintf("backfill:volsync:%s|%s|%s", strings.ToLower(strings.TrimSpace(plan.Source)), letter, fin.Format(time.RFC3339))
		run := mhSyncRun{
			DedupeKey:        dedupe,
			Kind:             kind,
			Trigger:          "backfill",
			StartedAt:        start,
			FinishedAt:       fin,
			DurationSeconds:  dur,
			Status:           status,
			BytesRead:        ds.BytesRead,
			BytesTransferred: ds.BytesTransferred,
			FilesTotal:       ds.FilesTotal,
			FilesCopied:      ds.FilesCopied,
			FilesFailed:      ds.FilesFailed,
			Backfilled:       true,
			Drives:           []mhDriveSync{ds},
			Errors:           errs,
		}
		if mhRecordSyncInFile(f, meta, run, now) {
			changed = true
		}
	}
	return changed
}

func mhTimeCovered(times []time.Time, target time.Time, window time.Duration) bool {
	for _, t := range times {
		diff := target.Sub(t)
		if diff < 0 {
			diff = -diff
		}
		if diff <= window {
			return true
		}
	}
	return false
}

// mhVolSyncErrors builds structured, redacted mhError entries from VolSync pass errors.
func mhVolSyncErrors(at time.Time, driveKey, mainErr, snapErr, linksErr string, details []vsFailedFile) []mhError {
	var out []mhError
	if strings.TrimSpace(mainErr) != "" {
		out = append(out, mhError{At: at, Scope: "copy", Drive: driveKey, Message: mainErr})
	}
	if strings.TrimSpace(snapErr) != "" && snapErr != mainErr {
		out = append(out, mhError{At: at, Scope: "shadow", Drive: driveKey, Message: snapErr})
	}
	if strings.TrimSpace(linksErr) != "" && linksErr != snapErr && linksErr != mainErr {
		out = append(out, mhError{At: at, Scope: "links", Drive: driveKey, Message: linksErr})
	}
	if len(details) > 0 {
		type group struct {
			code    string
			reason  string
			count   int64
			samples []string
		}
		var order []string
		groups := map[string]*group{}
		for _, d := range details {
			code := strings.TrimSpace(d.Code)
			if code == "" {
				code = "other"
			}
			g, ok := groups[code]
			if !ok {
				reason := strings.TrimSpace(d.Reason)
				if reason == "" {
					reason = "File could not be copied"
				}
				g = &group{code: d.Code, reason: reason}
				groups[code] = g
				order = append(order, code)
			}
			g.count++
			if len(g.samples) < mhMaxFailedSamples && strings.TrimSpace(d.Path) != "" {
				g.samples = append(g.samples, d.Path)
			}
		}
		for _, code := range order {
			g := groups[code]
			out = append(out, mhError{
				At:          at,
				Scope:       "file",
				Drive:       driveKey,
				Code:        g.code,
				Message:     g.reason,
				FilesCount:  g.count,
				SampleFiles: g.samples,
			})
		}
	}
	return out
}

func mhBackfillAgentsLive(baseDir string, f *mhFile, now time.Time) bool {
	raw, err := vmReadRecordFile(filepath.Join(baseDir, "Replication", "agents-live.json"))
	if err != nil {
		return false
	}
	var saved map[string]*replAgentLive
	if json.Unmarshal(raw, &saved) != nil || len(saved) == 0 {
		return false
	}

	// Read only non-secret identity fields (ID, Name, Address) from agents.json
	// if present; never decode or copy SealedKey.
	agentNames := map[string]replAgentRecord{}
	if agentsRaw, aErr := vmReadRecordFile(filepath.Join(baseDir, "Replication", "agents.json")); aErr == nil {
		var list struct {
			Agents []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Address string `json:"address"`
			} `json:"agents"`
		}
		if json.Unmarshal(agentsRaw, &list) == nil {
			for _, rec := range list.Agents {
				agentNames[rec.ID] = replAgentRecord{ID: rec.ID, Name: rec.Name, Address: rec.Address}
			}
		}
	}

	ids := make([]string, 0, len(saved))
	for id := range saved {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	changed := false
	for _, id := range ids {
		live := saved[id]
		if live == nil || len(live.Jobs) == 0 {
			continue
		}
		rec := agentNames[id]
		if rec.ID == "" {
			rec.ID = id
		}
		if mhIngestReplLiveIntoFile(f, rec, nil, live, true, now) {
			changed = true
		}
	}
	return changed
}

type mhRobocopyLogEntry struct {
	name       string
	path       string
	letter     string
	finishedAt time.Time
}

func mhBackfillRobocopyLogs(baseDir string, f *mhFile, plan *vsPlan, now time.Time) (map[string][]time.Time, bool) {
	covered := map[string][]time.Time{}
	logDir := filepath.Join(baseDir, "Logs", "Data-Drives")
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return covered, false
	}
	var candidates []mhRobocopyLogEntry
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		m := mhRobocopyLogNameRe.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		letter := strings.ToUpper(m[1])
		fin, pErr := time.ParseInLocation("20060102-150405", m[2]+"-"+m[3], time.Local)
		if pErr != nil {
			if info, iErr := entry.Info(); iErr == nil {
				fin = info.ModTime()
			} else {
				continue
			}
		}
		candidates = append(candidates, mhRobocopyLogEntry{
			name:       entry.Name(),
			path:       filepath.Join(logDir, entry.Name()),
			letter:     letter,
			finishedAt: fin.UTC(),
		})
	}
	if len(candidates) == 0 {
		return covered, false
	}
	// Sort newest-first and bound scan count.
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].finishedAt.Equal(candidates[j].finishedAt) {
			return candidates[i].finishedAt.After(candidates[j].finishedAt)
		}
		return candidates[i].name > candidates[j].name
	})
	if len(candidates) > mhBackfillMaxRobocopyLogs {
		candidates = candidates[:mhBackfillMaxRobocopyLogs]
	}

	// Process oldest-to-newest among the kept newest 200 so sequence numbers
	// and initial/delta classification stay chronological.
	changed := false
	for i := len(candidates) - 1; i >= 0; i-- {
		cand := candidates[i]
		text, ok := mhReadBoundedLogText(cand.path)
		if !ok {
			continue
		}
		parsed, ok := mhParseRobocopyLog(text, cand.letter, cand.finishedAt)
		if !ok {
			continue
		}
		host := parsed.host
		if host == "" && plan != nil {
			host = plan.Source
		}
		if host == "" {
			// Fall back to any single existing livetarget migration.
			for _, m := range f.Migrations {
				if m.Kind == "livetarget" && m.Source != "" {
					host = m.Source
					break
				}
			}
		}
		if host == "" {
			continue
		}
		meta := mhMigrationMeta{
			ID:         "volsync:" + strings.ToLower(strings.TrimSpace(host)),
			Kind:       "livetarget",
			Name:       host,
			Source:     host,
			Method:     "files",
			State:      "active",
			Backfilled: true,
		}
		if plan != nil && plan.Source != "" && ffSameServer(plan.Source, host) {
			meta = mhVolSyncBackfillMeta(plan)
		}
		driveKey := mhNormDriveKey(cand.letter)
		dest, label := "", ""
		if plan != nil {
			for _, p := range plan.Pairs {
				if strings.EqualFold(p.Letter, cand.letter) {
					dest, label = p.Dest, p.Label
					break
				}
			}
		}
		ds := mhDriveSync{
			Key:              driveKey,
			Label:            label,
			Kind:             "volume",
			Method:           "files",
			Dest:             dest,
			StartedAt:        parsed.startedAt,
			FinishedAt:       parsed.finishedAt,
			DurationSeconds:  parsed.durationSeconds,
			CopySeconds:      parsed.durationSeconds,
			BytesTotal:       parsed.bytesTotal,
			BytesRead:        parsed.bytesCopied,
			BytesTransferred: parsed.bytesCopied,
			FilesTotal:       parsed.filesTotal,
			FilesCopied:      parsed.filesCopied,
			FilesSkipped:     parsed.filesSkipped,
			FilesFailed:      parsed.filesFailed,
			Status:           parsed.status,
			Error:            parsed.errorSummary,
		}
		dedupe := fmt.Sprintf("robocopy:%s|%s|%s", strings.ToLower(strings.TrimSpace(host)), cand.letter, strings.ToLower(cand.name))
		run := mhSyncRun{
			DedupeKey:        dedupe,
			Kind:             "sync",
			Trigger:          "backfill",
			StartedAt:        parsed.startedAt,
			FinishedAt:       parsed.finishedAt,
			DurationSeconds:  parsed.durationSeconds,
			Status:           parsed.status,
			BytesRead:        parsed.bytesCopied,
			BytesTransferred: parsed.bytesCopied,
			FilesTotal:       parsed.filesTotal,
			FilesCopied:      parsed.filesCopied,
			FilesFailed:      parsed.filesFailed,
			Backfilled:       true,
			Drives:           []mhDriveSync{ds},
			Errors:           parsed.errors,
		}
		if mhRecordSyncInFile(f, meta, run, now) {
			changed = true
		}
		covered[cand.letter] = append(covered[cand.letter], cand.finishedAt)
	}
	return covered, changed
}

func mhReadBoundedLogText(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", false
	}
	if info.Size() <= mhBackfillLogMaxFullBytes {
		data, rErr := io.ReadAll(io.LimitReader(f, mhBackfillLogMaxFullBytes))
		if rErr != nil || len(data) == 0 {
			return "", false
		}
		return string(data), true
	}
	head := make([]byte, mhBackfillLogHeadBytes)
	hn, _ := io.ReadFull(f, head)
	tailOffset := info.Size() - mhBackfillLogTailBytes
	if tailOffset < int64(hn) {
		tailOffset = int64(hn)
	}
	if _, sErr := f.Seek(tailOffset, io.SeekStart); sErr != nil {
		return string(head[:hn]), hn > 0
	}
	tail, _ := io.ReadAll(io.LimitReader(f, mhBackfillLogTailBytes))
	return string(head[:hn]) + "\n" + string(tail), true
}

type mhParsedRobocopyLog struct {
	host            string
	startedAt       time.Time
	finishedAt      time.Time
	durationSeconds float64
	bytesTotal      int64
	bytesCopied     int64
	filesTotal      int64
	filesCopied     int64
	filesSkipped    int64
	filesFailed     int64
	status          string
	errorSummary    string
	errors          []mhError
}

func mhParseRobocopyLog(text, letter string, finishedAt time.Time) (mhParsedRobocopyLog, bool) {
	var out mhParsedRobocopyLog
	out.finishedAt = finishedAt.UTC()
	if m := mhRobocopyUNCRe.FindStringSubmatch(text); m != nil {
		out.host = m[1]
	}
	sections := strings.Split(text, mhRobocopyRetrySeparator)
	var (
		foundAny       bool
		lastSummary    vsRobocopySummary
		lastSection    string
		totalDur       float64
		totalBytesCopy int64
		totalFilesCopy int64
	)
	for _, sec := range sections {
		sum := vsParseSummary(sec)
		if !sum.Found {
			continue
		}
		foundAny = true
		lastSummary = sum
		lastSection = sec
		totalBytesCopy += sum.Bytes[1]
		totalFilesCopy += sum.Files[1]
		if secs, ok := mhParseRobocopyTimes(sec); ok {
			totalDur += secs
		}
	}
	if !foundAny {
		return out, false
	}
	out.durationSeconds = totalDur
	out.startedAt = finishedAt.UTC().Add(-time.Duration(totalDur * float64(time.Second)))
	out.bytesTotal = lastSummary.Bytes[0]
	out.bytesCopied = totalBytesCopy
	out.filesTotal = lastSummary.Files[0]
	out.filesCopied = totalFilesCopy
	out.filesSkipped = lastSummary.Files[2]
	out.filesFailed = lastSummary.Files[4]

	driveKey := mhNormDriveKey(letter)
	dirsFailed := lastSummary.Dirs[4]
	totalFailed := out.filesFailed + dirsFailed
	if totalFailed > 0 {
		errs, allInUse := mhParseRobocopyLocaleErrors(lastSection, finishedAt.UTC(), driveKey)
		out.errors = errs
		if (len(errs) > 0 && allInUse) || out.filesCopied > 0 {
			out.status = "warning"
		} else {
			out.status = "failed"
		}
		if len(errs) > 0 {
			out.errorSummary = errs[0].Message
		} else if out.filesFailed > 0 {
			out.errorSummary = fmt.Sprintf("%d file(s) failed to copy", out.filesFailed)
			out.errors = []mhError{{At: finishedAt.UTC(), Scope: "file", Drive: driveKey, Message: out.errorSummary, FilesCount: out.filesFailed}}
		} else {
			out.errorSummary = fmt.Sprintf("%d folder(s) failed to copy", dirsFailed)
			out.errors = []mhError{{At: finishedAt.UTC(), Scope: "file", Drive: driveKey, Message: out.errorSummary, FilesCount: dirsFailed}}
		}
	} else {
		out.status = "ok"
	}
	return out, true
}

func mhParseRobocopyTimes(text string) (float64, bool) {
	var found bool
	var secs float64
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		m := mhRobocopyTimesRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		h, _ := strconv.ParseInt(m[1], 10, 64)
		mi, _ := strconv.ParseInt(m[2], 10, 64)
		s, _ := strconv.ParseInt(m[3], 10, 64)
		secs = float64(h*3600 + mi*60 + s)
		found = true
	}
	return secs, found
}

func mhParseRobocopyLocaleErrors(text string, at time.Time, driveKey string) ([]mhError, bool) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	type group struct {
		code    string
		reason  string
		count   int64
		samples []string
	}
	seen := map[string]bool{}
	var order []string
	groups := map[string]*group{}
	for i, line := range lines {
		var code, rest string
		if m := mhRobocopyLocaleErrRe.FindStringSubmatch(line); m != nil {
			code, rest = m[1], m[2]
		} else if m := vsErrorLine.FindStringSubmatch(line); m != nil {
			code, rest = m[1], m[2]
		} else {
			continue
		}
		path := mhTrimRobocopyVerb(strings.TrimSpace(rest))
		dedupeKey := strings.ToLower(path) + "|" + code
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true
		g, ok := groups[code]
		if !ok {
			why := vsErrorMeanings[code]
			if why == "" && i+1 < len(lines) {
				next := strings.TrimSuffix(strings.TrimSpace(lines[i+1]), ".")
				if next != "" && !mhRobocopyLocaleErrRe.MatchString(next) && !vsErrorLine.MatchString(next) {
					why = next
				}
			}
			if why == "" {
				why = "error " + code
			}
			g = &group{code: code, reason: why}
			groups[code] = g
			order = append(order, code)
		}
		g.count++
		if len(g.samples) < mhMaxFailedSamples && path != "" {
			g.samples = append(g.samples, supportRedactString(path))
		}
	}
	if len(order) == 0 {
		return nil, false
	}
	allInUse := true
	out := make([]mhError, 0, len(order))
	for _, code := range order {
		if code != "32" && code != "33" {
			allInUse = false
		}
		g := groups[code]
		out = append(out, mhError{
			At:          at,
			Scope:       "file",
			Drive:       driveKey,
			Code:        g.code,
			Message:     supportRedactString(g.reason),
			FilesCount:  g.count,
			SampleFiles: g.samples,
		})
	}
	return out, allInUse
}

func mhTrimRobocopyVerb(what string) string {
	for _, verb := range []string{
		"Copying File ",
		"Copying NTFS Security to Destination File ",
		"Copying NTFS Security to Destination Directory ",
		"Scanning Source Directory ",
		"Scanning Destination Directory ",
		"Creating Destination Directory ",
		"Changing File Attributes ",
		"Deleting Extra File ",
		"Deleting Extra Directory ",
	} {
		if strings.HasPrefix(what, verb) {
			return strings.TrimSpace(strings.TrimPrefix(what, verb))
		}
	}
	// Localized Robocopy lines still contain the path starting at \\server\ or X:\.
	if idx := strings.Index(what, `\\`); idx > 0 {
		return strings.TrimSpace(what[idx:])
	}
	if idx := strings.Index(what, `:\`); idx > 0 {
		return strings.TrimSpace(what[idx-1:])
	}
	return what
}

func mhBackfillMigrationPlans(baseDir string, f *mhFile, now time.Time) bool {
	raw, err := vmReadRecordFile(filepath.Join(baseDir, "VMware", "migration-plans.json"))
	if err != nil {
		return false
	}
	var plans []*mbPlan
	if json.Unmarshal(raw, &plans) != nil || len(plans) == 0 {
		return false
	}
	changed := false
	for _, plan := range plans {
		if plan == nil {
			continue
		}
		for _, vm := range plan.VMs {
			if vm == nil || strings.TrimSpace(vm.ID) == "" {
				continue
			}
			state := "active"
			switch {
			case mbRolledBackHeld(vm):
				state = "rolled-back"
			case !vm.CutOver.IsZero() || vm.State == mbDone:
				state = "completed"
			case vm.State == mbFailed:
				state = "failed"
			case vm.Paused || plan.Paused:
				state = "paused"
			case vm.Rounds == 0 && strings.EqualFold(string(vm.State), "waiting"):
				state = "waiting"
			}
			meta := mhMigrationMeta{
				ID:          "plan:" + plan.ID + "|" + vm.ID,
				Kind:        "plan",
				Name:        vmNonEmpty(vm.Name, vm.ID),
				Source:      plan.Server,
				Target:      mhFirstNonEmpty(vm.StartedOn, vm.Node, plan.Settings.Node, plan.Settings.RemoteHost),
				PlanID:      plan.ID,
				PlanName:    plan.Name,
				VMID:        vm.ID,
				Method:      mhFirstNonEmpty(vm.LastVia, vm.Method, "block"),
				State:       state,
				Backfilled:  true,
				CreatedAt:   plan.Created,
				CompletedAt: vm.CutOver,
			}
			fin := vm.LastSync
			if fin.IsZero() {
				fin = vm.LastEnded
			}
			if fin.IsZero() {
				fin = vm.LastAttempt
			}
			if !fin.IsZero() {
				fin = fin.UTC()
				dur := float64(vm.LastSeconds)
				if dur < 0 {
					dur = 0
				}
				start := fin.Add(-time.Duration(dur * float64(time.Second))).UTC()
				kind := "sync"
				if strings.HasPrefix(strings.ToLower(vm.LastMode), "cutover") {
					kind = "cutover"
				} else if vm.Rounds == 1 {
					kind = "initial"
				}
				status := "ok"
				var errs []mhError
				if vm.Error != "" && (vm.State == mbFailed || vm.Failures > 0) {
					status = "failed"
					errs = append(errs, mhError{At: fin, Scope: "vm", Message: vm.Error})
				}
				drives := make([]mhDriveSync, 0, len(vm.Disks))
				for i, dPath := range vm.Disks {
					ds := mhDriveSync{
						Key:    fmt.Sprintf("Disk %d", i+1),
						Label:  filepath.Base(strings.ReplaceAll(dPath, `\`, "/")),
						Kind:   "disk",
						Method: vmNonEmpty(vm.LastVia, vmNonEmpty(vm.Method, "block")),
						Dest:   dPath,
						Status: status,
					}
					if len(vm.Disks) == 1 {
						ds.StartedAt = start
						ds.FinishedAt = fin
						ds.DurationSeconds = dur
						ds.BytesRead = vm.LastRead
						ds.BytesTransferred = vm.LastWritten
					}
					drives = append(drives, ds)
				}
				run := mhSyncRun{
					DedupeKey:        fmt.Sprintf("backfill:plan:%s|%s|r%d|%s", plan.ID, vm.ID, vm.Rounds, fin.Format(time.RFC3339)),
					Round:            vm.Rounds,
					Kind:             kind,
					Trigger:          "backfill",
					StartedAt:        start,
					FinishedAt:       fin,
					DurationSeconds:  dur,
					Status:           status,
					BytesRead:        vm.LastRead,
					BytesTransferred: vm.LastWritten,
					Backfilled:       true,
					Drives:           drives,
					Errors:           errs,
				}
				if mhRecordSyncInFile(f, meta, run, now) {
					changed = true
				}
			} else {
				if mhUpsertMigrationMeta(f, meta, now) {
					changed = true
				}
				if len(vm.Disks) > 0 {
					for i, dPath := range vm.Disks {
						ds := mhDriveSummary{
							Key:    fmt.Sprintf("Disk %d", i+1),
							Label:  filepath.Base(strings.ReplaceAll(dPath, `\`, "/")),
							Kind:   "disk",
							Method: vmNonEmpty(vm.Method, vmNonEmpty(vm.LastVia, "block")),
							Dest:   dPath,
						}
						if len(vm.Disks) == 1 && vm.LastRead > 0 {
							ds.SourceBytes = vm.LastRead
							ds.UsedBytes = vm.LastRead
						}
						if mhUpsertDriveMeta(f, meta, ds, now) {
							changed = true
						}
					}
				} else if vm.LastRead > 0 {
					if mhUpsertDriveMeta(f, meta, mhDriveSummary{
						Key:         "Disk 1",
						Kind:        "disk",
						Method:      vmNonEmpty(vm.Method, vmNonEmpty(vm.LastVia, "block")),
						SourceBytes: vm.LastRead,
						UsedBytes:   vm.LastRead,
					}, now) {
						changed = true
					}
				}
			}
			if !vm.CutOver.IsZero() {
				cut := mhCutoverRun{
					DedupeKey:  fmt.Sprintf("backfill:plan-cut:%s|%s|%s", plan.ID, vm.ID, vm.CutOver.UTC().Format(time.RFC3339)),
					StartedAt:  vm.CutOver.UTC(),
					FinishedAt: vm.CutOver.UTC(),
					Status:     "done",
					Mode:       vmNonEmpty(vm.Method, "live"),
					Backfilled: true,
					Phases: mhEnsureCanonicalPhases([]mhCutoverPhase{
						{ID: mhPhaseFinalCopySource, Status: "done"},
						{ID: mhPhaseTurnOffSource, Status: "done"},
						{ID: mhPhaseFinalCopyDest, Status: "done"},
						{ID: mhPhaseRebootDest, Status: "skipped"},
					}),
				}
				if mhRecordCutoverInFile(f, meta, cut, now) {
					changed = true
				}
			} else if !vm.CutoverFailed.IsZero() {
				var errs []mhError
				if vm.Error != "" {
					errs = append(errs, mhError{At: vm.CutoverFailed.UTC(), Scope: "cutover", Message: vm.Error})
				}
				cut := mhCutoverRun{
					DedupeKey:  fmt.Sprintf("backfill:plan-cutfail:%s|%s|%s", plan.ID, vm.ID, vm.CutoverFailed.UTC().Format(time.RFC3339)),
					StartedAt:  vm.CutoverFailed.UTC(),
					FinishedAt: vm.CutoverFailed.UTC(),
					Status:     "failed",
					Mode:       vmNonEmpty(vm.Method, "live"),
					Backfilled: true,
					Errors:     errs,
				}
				if mhRecordCutoverInFile(f, meta, cut, now) {
					changed = true
				}
			}
		}
	}
	return changed
}

func mhBackfillFileJobs(baseDir string, f *mhFile, now time.Time) bool {
	raw, err := vmReadRecordFile(filepath.Join(baseDir, "FileJobs", "file-jobs.json"))
	if err != nil {
		return false
	}
	var saved struct {
		Jobs []ffJob `json:"jobs"`
	}
	if json.Unmarshal(raw, &saved) != nil || len(saved.Jobs) == 0 {
		return false
	}
	changed := false
	for _, job := range saved.Jobs {
		if job.ID == "" {
			continue
		}
		state := "active"
		switch {
		case !job.FailedOverAt.IsZero():
			state = "completed"
		case job.LastError != "" || job.FailoverError != "":
			state = "failed"
		case job.Paused:
			state = "paused"
		}
		meta := mhMigrationMeta{
			ID:          "files:" + job.ID,
			Kind:        "files",
			Name:        mhFirstNonEmpty(job.Name, job.Source, job.ID),
			Source:      job.Source,
			Target:      job.Target,
			Method:      "files",
			State:       state,
			Backfilled:  true,
			CreatedAt:   job.CreatedAt,
			CompletedAt: job.FailedOverAt,
		}
		fin := job.LastSync
		if fin.IsZero() {
			fin = job.LastTry
		}
		if fin.IsZero() {
			if mhUpsertMigrationMeta(f, meta, now) {
				changed = true
			}
			for _, it := range job.Items {
				k := mhNormDriveKey(it.Name)
				if k == "" {
					continue
				}
				if mhUpsertDriveMeta(f, meta, mhDriveSummary{
					Key:         k,
					Label:       vmNonEmpty(it.Share, it.Name),
					Kind:        "folder",
					Method:      "files",
					Dest:        it.DestPath,
					SourceBytes: int64(it.Bytes),
					UsedBytes:   int64(it.Bytes),
				}, now) {
					changed = true
				}
			}
		} else {
			fin = fin.UTC()
			var drives []mhDriveSync
			var errs []mhError
			var totalFiles, totalCopied, totalFailed int64
			status := "ok"
			for _, it := range job.Items {
				itStatus := mhNormStatus(it.Status)
				if itStatus == "failed" {
					status = "failed"
				} else if (itStatus == "warning" || it.FailedFiles > 0) && status == "ok" {
					status = "warning"
				}
				d := mhDriveSync{
					Key:         it.Name,
					Label:       vmNonEmpty(it.Share, it.Name),
					Kind:        "folder",
					Method:      "files",
					Dest:        it.DestPath,
					FinishedAt:  it.LastSync.UTC(),
					BytesTotal:  int64(it.Bytes),
					FilesTotal:  int64(it.Files),
					FilesCopied: int64(it.Copied),
					FilesFailed: int64(it.FailedFiles),
					Status:      itStatus,
				}
				if itStatus == "failed" && it.Message != "" {
					d.Error = it.Message
					errs = append(errs, mhError{At: fin, Scope: "folder", Drive: it.Name, Message: it.Message, FilesCount: int64(it.FailedFiles)})
				}
				totalFiles += int64(it.Files)
				totalCopied += int64(it.Copied)
				totalFailed += int64(it.FailedFiles)
				drives = append(drives, d)
			}
			if job.LastError != "" {
				status = "failed"
				errs = append(errs, mhError{At: fin, Scope: "job", Message: job.LastError})
			}
			run := mhSyncRun{
				DedupeKey:   fmt.Sprintf("backfill:files:%s|%s", job.ID, fin.Format(time.RFC3339)),
				Kind:        "sync",
				Trigger:     "backfill",
				StartedAt:   fin,
				FinishedAt:  fin,
				Status:      status,
				FilesTotal:  totalFiles,
				FilesCopied: totalCopied,
				FilesFailed: totalFailed,
				Backfilled:  true,
				Drives:      drives,
				Errors:      errs,
			}
			if mhRecordSyncInFile(f, meta, run, now) {
				changed = true
			}
		}
		if !job.FailedOverAt.IsZero() || job.FailoverError != "" {
			cutAt := job.FailedOverAt.UTC()
			if cutAt.IsZero() {
				for _, st := range job.Steps {
					if st.At.After(cutAt) {
						cutAt = st.At.UTC()
					}
				}
			}
			cutStatus := "done"
			var errs []mhError
			if job.FailoverError != "" {
				cutStatus = "failed"
				errs = append(errs, mhError{At: cutAt, Scope: "failover", Message: job.FailoverError})
			}
			dedupeStamp := "legacy"
			if !cutAt.IsZero() {
				dedupeStamp = cutAt.Format(time.RFC3339)
			}
			cut := mhCutoverRun{
				DedupeKey:  fmt.Sprintf("backfill:files-cut:%s|%s", job.ID, dedupeStamp),
				StartedAt:  cutAt,
				FinishedAt: cutAt,
				Status:     cutStatus,
				Mode:       "files",
				Backfilled: true,
				Phases:     mhFileJobStepsToPhases(job.Steps),
				Errors:     errs,
			}
			if mhRecordCutoverInFile(f, meta, cut, now) {
				changed = true
			}
		}
	}
	return changed
}

func mhFileJobStepsToPhases(steps []ffStep) []mhCutoverPhase {
	byID := map[string]ffStep{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	mapState := func(s ffStep, ok bool) string {
		if !ok || s.State == "" || s.State == "todo" {
			return "skipped"
		}
		return s.State
	}
	copyStep, hasCopy := byID["copy"]
	shutStep, hasShut := byID["shutdown"]
	addrStep, hasAddr := byID["address"]
	nameStep, hasName := byID["name"]

	destDur := addrStep.DurationSeconds + nameStep.DurationSeconds
	destStatus := "skipped"
	if hasAddr || hasName || hasCopy {
		switch {
		case addrStep.State == "failed" || nameStep.State == "failed":
			destStatus = "failed"
		case addrStep.State == "done" || nameStep.State == "done" || copyStep.State == "done":
			destStatus = "done"
		}
	}
	return mhEnsureCanonicalPhases([]mhCutoverPhase{
		{ID: mhPhaseFinalCopySource, EngineStep: "copy", StartedAt: copyStep.StartedAt, FinishedAt: copyStep.At, DurationSeconds: copyStep.DurationSeconds, Status: mapState(copyStep, hasCopy), Detail: copyStep.Message},
		{ID: mhPhaseTurnOffSource, EngineStep: "shutdown", StartedAt: shutStep.StartedAt, FinishedAt: shutStep.At, DurationSeconds: shutStep.DurationSeconds, Status: mapState(shutStep, hasShut), Detail: shutStep.Message},
		{ID: mhPhaseFinalCopyDest, EngineStep: "shares+address+name", DurationSeconds: destDur, Status: destStatus},
		{ID: mhPhaseRebootDest, Status: "skipped"},
	})
}

func mhBackfillShareMigrations(baseDir string, f *mhFile, now time.Time) bool {
	root := filepath.Join(baseDir, "Migrations")
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	changed := false
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, rErr := vmReadRecordFile(filepath.Join(root, entry.Name(), "state.json"))
		if rErr != nil {
			continue
		}
		var saved mhBackfillMigrateSaved
		if json.Unmarshal(raw, &saved) != nil || strings.TrimSpace(saved.Source) == "" || len(saved.Plan) == 0 {
			continue
		}
		hasActivity := false
		allCreated := true
		var latest time.Time
		for _, sh := range saved.Plan {
			if sh.PreviouslySynced || sh.LastSyncUnixMs > 0 || sh.CreatedShare || sh.Check != nil {
				hasActivity = true
			}
			if !sh.CreatedShare {
				allCreated = false
			}
			if sh.LastSyncUnixMs > 0 {
				t := time.UnixMilli(sh.LastSyncUnixMs).UTC()
				if t.After(latest) {
					latest = t
				}
			}
			if sh.Check != nil && sh.Check.CheckedAt != "" {
				if t, ok := mhParseTimestamp(sh.Check.CheckedAt); ok && t.After(latest) {
					latest = t
				}
			}
		}
		if !hasActivity {
			continue
		}
		dedupeStamp := "legacy"
		if !latest.IsZero() {
			dedupeStamp = latest.Format(time.RFC3339)
		}
		workKey := migrateWorkKey(saved.Source, saved.Target)
		if workKey == "" {
			continue
		}
		state := "active"
		if allCreated {
			state = "completed"
		}
		meta := mhMigrationMeta{
			ID:         "shares:" + strings.ToLower(workKey),
			Kind:       "shares",
			Name:       saved.Source,
			Source:     saved.Source,
			Target:     saved.Target,
			Method:     "shares",
			State:      state,
			Backfilled: true,
		}
		if state == "completed" && !latest.IsZero() {
			meta.CompletedAt = latest
		}
		var drives []mhDriveSync
		var errs []mhError
		var bytesTx, filesTotal, filesCopied, filesFailed int64
		runStatus := "ok"
		for _, sh := range saved.Plan {
			shStatus := mhNormStatus(sh.Status)
			if sh.Check != nil {
				switch sh.Check.Result {
				case "fail":
					shStatus = "failed"
				case "warn":
					if shStatus == "ok" {
						shStatus = "warning"
					}
				}
			}
			if shStatus == "failed" {
				runStatus = "failed"
			} else if shStatus == "warning" && runStatus == "ok" {
				runStatus = "warning"
			}
			var shAt time.Time
			if sh.LastSyncUnixMs > 0 {
				shAt = time.UnixMilli(sh.LastSyncUnixMs).UTC()
			}
			d := mhDriveSync{
				Key:        sh.Name,
				Label:      vmNonEmpty(sh.DestName, sh.Name),
				Kind:       "share",
				Method:     "shares",
				Dest:       sh.DestPath,
				FinishedAt: shAt,
				Status:     shStatus,
			}
			if sh.Check != nil {
				d.BytesTotal = int64(sh.Check.BytesExpected)
				d.BytesRead = int64(sh.Check.BytesCopied)
				d.BytesTransferred = int64(sh.Check.BytesCopied)
				d.FilesTotal = int64(sh.Check.Expected)
				d.FilesCopied = int64(sh.Check.Copied)
				d.FilesSkipped = int64(sh.Check.Same)
				d.FilesFailed = int64(sh.Check.Failed)
				bytesTx += d.BytesTransferred
				filesTotal += d.FilesTotal
				filesCopied += d.FilesCopied
				filesFailed += d.FilesFailed
				if len(sh.Check.FailedFiles) > 0 {
					type errGroupKey struct {
						code int
						msg  string
					}
					type errGroup struct {
						key     errGroupKey
						count   int64
						samples []string
					}
					var order []errGroupKey
					groups := make(map[errGroupKey]*errGroup)
					for _, ff := range sh.Check.FailedFiles {
						errMsg := strings.TrimSpace(ff.Error)
						gk := errGroupKey{code: ff.Code, msg: errMsg}
						grp, ok := groups[gk]
						if !ok {
							grp = &errGroup{key: gk}
							groups[gk] = grp
							order = append(order, gk)
						}
						grp.count++
						if len(grp.samples) < mhMaxFailedSamples && strings.TrimSpace(ff.Path) != "" {
							grp.samples = append(grp.samples, ff.Path)
						}
					}
					for i, gk := range order {
						grp := groups[gk]
						msg := mhFirstNonEmpty(gk.msg, sh.Message, fmt.Sprintf("%d file(s) failed to copy", grp.count))
						if i == 0 {
							d.Error = msg
						}
						filesCnt := grp.count
						if len(order) == 1 && int64(sh.Check.FailedTotal) > filesCnt {
							filesCnt = int64(sh.Check.FailedTotal)
						}
						codeStr := ""
						if gk.code > 0 {
							codeStr = strconv.Itoa(gk.code)
						}
						errs = append(errs, mhError{
							At:          latest,
							Scope:       "share",
							Drive:       sh.Name,
							Code:        codeStr,
							Message:     msg,
							FilesCount:  filesCnt,
							SampleFiles: grp.samples,
						})
					}
				} else if shStatus == "failed" && sh.Message != "" {
					d.Error = sh.Message
					errs = append(errs, mhError{At: latest, Scope: "share", Drive: sh.Name, Message: sh.Message})
				}
			} else if shStatus == "failed" && sh.Message != "" {
				d.Error = sh.Message
				errs = append(errs, mhError{At: latest, Scope: "share", Drive: sh.Name, Message: sh.Message})
			}
			drives = append(drives, d)
		}
		run := mhSyncRun{
			DedupeKey:        fmt.Sprintf("backfill:shares:%s|%s", strings.ToLower(workKey), dedupeStamp),
			Kind:             "sync",
			Trigger:          "backfill",
			StartedAt:        latest,
			FinishedAt:       latest,
			Status:           runStatus,
			BytesRead:        bytesTx,
			BytesTransferred: bytesTx,
			FilesTotal:       filesTotal,
			FilesCopied:      filesCopied,
			FilesFailed:      filesFailed,
			Backfilled:       true,
			Drives:           drives,
			Errors:           errs,
		}
		if mhRecordSyncInFile(f, meta, run, now) {
			changed = true
		}
		if allCreated {
			cut := mhCutoverRun{
				DedupeKey:  fmt.Sprintf("backfill:shares-cut:%s|%s", strings.ToLower(workKey), dedupeStamp),
				StartedAt:  latest,
				FinishedAt: latest,
				Status:     "done",
				Mode:       "shares",
				Backfilled: true,
				Phases: mhEnsureCanonicalPhases([]mhCutoverPhase{
					{ID: mhPhaseFinalCopySource, EngineStep: "copy", Status: "done"},
					{ID: mhPhaseTurnOffSource, Status: "skipped"},
					{ID: mhPhaseFinalCopyDest, EngineStep: "sharing+verifying", Status: "done"},
					{ID: mhPhaseRebootDest, Status: "skipped"},
				}),
			}
			if mhRecordCutoverInFile(f, meta, cut, now) {
				changed = true
			}
		}
	}
	return changed
}

func mhBackfillReceiverHistory(baseDir string, f *mhFile, now time.Time) bool {
	candidates := mhReceiverHistoryPaths(baseDir)
	changed := false
	for _, path := range candidates {
		raw, err := vmReadRecordFile(path)
		if err != nil {
			continue
		}
		var list []vmTransfer
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			continue
		}
		for _, tr := range list {
			if tr.State == "running" || tr.Finished.IsZero() {
				continue
			}
			fin := tr.Finished.UTC()
			start := tr.Started.UTC()
			if start.IsZero() || start.After(fin) {
				start = fin
			}
			dur := fin.Sub(start).Seconds()
			if dur < 0 {
				dur = 0
			}
			meta := mhReceiverBackfillMeta(f, tr)
			status := mhNormStatus(tr.State)
			var errs []mhError
			if tr.Error != "" {
				status = "failed"
				errs = append(errs, mhError{At: fin, Scope: "transfer", Drive: vmNonEmpty(tr.Label, tr.Target), Message: tr.Error})
			}
			bytesTx := tr.BytesSent
			if bytesTx == 0 {
				bytesTx = tr.BytesWritten
			}
			ds := mhDriveSync{
				Key:              mhFirstNonEmpty(tr.Label, mhBaseName(tr.Target), tr.Source, "Disk 1"),
				Label:            tr.Label,
				Kind:             "disk",
				Method:           "block",
				Dest:             tr.Target,
				StartedAt:        start,
				FinishedAt:       fin,
				DurationSeconds:  dur,
				CopySeconds:      dur,
				BytesTotal:       tr.Size,
				BytesRead:        tr.BytesRead,
				BytesTransferred: bytesTx,
				Status:           status,
				Error:            tr.Error,
			}
			kind := "sync"
			if tr.Pass == 1 {
				kind = "initial"
			}
			run := mhSyncRun{
				DedupeKey:        fmt.Sprintf("backfill:receiver:%s|%s", tr.ID, fin.Format(time.RFC3339Nano)),
				Round:            tr.Pass,
				Kind:             kind,
				Trigger:          "backfill",
				StartedAt:        start,
				FinishedAt:       fin,
				DurationSeconds:  dur,
				Status:           status,
				BytesRead:        tr.BytesRead,
				BytesTransferred: bytesTx,
				Backfilled:       true,
				Drives:           []mhDriveSync{ds},
				Errors:           errs,
			}
			if mhRecordSyncInFile(f, meta, run, now) {
				changed = true
			}
		}
	}
	return changed
}

func mhReceiverHistoryPaths(baseDir string) []string {
	var rawPaths []string
	// Check Receiver\autostart.json and legacy VMware\Receiver\autostart.json for configured folder.
	for _, auto := range []string{
		filepath.Join(baseDir, "Receiver", "autostart.json"),
		filepath.Join(baseDir, "VMware", "Receiver", "autostart.json"),
	} {
		if data, err := vmReadRecordFile(auto); err == nil {
			var cfg struct {
				Folder string `json:"folder"`
			}
			if json.Unmarshal(data, &cfg) == nil && strings.TrimSpace(cfg.Folder) != "" {
				rawPaths = append(rawPaths, filepath.Join(strings.TrimSpace(cfg.Folder), "receiver-history.json"))
			}
		}
	}
	rawPaths = append(rawPaths,
		filepath.Join(baseDir, "Receiver", "Records", "receiver-history.json"),
		filepath.Join(baseDir, "Receiver", "receiver-history.json"),
		filepath.Join(baseDir, "receiver-history.json"),
	)
	seen := map[string]bool{}
	var out []string
	for _, p := range rawPaths {
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, clean)
	}
	return out
}

func mhReceiverBackfillMeta(f *mhFile, tr vmTransfer) mhMigrationMeta {
	// Correlate with an existing migration by plan name or peer/source host.
	if tr.Plan != "" {
		for _, m := range f.Migrations {
			if strings.EqualFold(m.PlanName, tr.Plan) && (tr.Label == "" || strings.Contains(strings.ToLower(tr.Label), strings.ToLower(m.Name))) {
				return mhMetaFromMigration(m)
			}
		}
	}
	host := vmNonEmpty(tr.Peer, tr.Source)
	if host != "" {
		for _, m := range f.Migrations {
			if m.Source != "" && ffSameServer(m.Source, host) {
				return mhMetaFromMigration(m)
			}
		}
	}
	keyPart := strings.ToLower(strings.TrimSpace(mhFirstNonEmpty(tr.Peer, tr.Source, tr.ID)))
	return mhMigrationMeta{
		ID:         "receiver:" + keyPart,
		Kind:       "receiver",
		Name:       mhFirstNonEmpty(tr.Peer, tr.Label, tr.Source, tr.ID),
		Source:     vmNonEmpty(tr.Peer, tr.Source),
		Method:     "block",
		State:      "active",
		Backfilled: true,
	}
}

func mhParseTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
