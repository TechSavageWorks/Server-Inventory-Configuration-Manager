package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// The source journal is the durable work list. Never advance its cursor
// for a partially applied batch. If history wraps, the existing scheduled
// comparison recovers. Quick updates never move LastOK or LastPass.
const (
	vsWatchPaths = 128
	vsWatchBytes = 64 << 20
)

type vsWatchStatus struct {
	// After a deferred change this hint allows subsequent small files to
	// proceed. It is never used as the scheduled copy's acknowledged USN.
	Observed int64  `json:"observed,omitempty"`
	Mode     string `json:"mode"`
	Pending  int    `json:"pending"` // selected paths at CheckedAt, -1 if unknown
	// PendingBytes adds up the current sizes of the pending files when the
	// agent reported them (BytesKnown, rule 278); robocopy sends whole files,
	// so it is about what the next copy sends before compression.
	PendingBytes int64     `json:"pendingBytes,omitempty"`
	BytesKnown   bool      `json:"bytesKnown,omitempty"`
	CheckedAt    time.Time `json:"checkedAt"`
	Since        time.Time `json:"since"`
	SentAt       time.Time `json:"sentAt"`
	SentBytes    int64     `json:"sentBytes"` // file payload of last successful quick batch
	Files        int64     `json:"files"`
	Detail       string    `json:"detail,omitempty"`
	// Again are the files of earlier batches that were not confirmed. The
	// next quick copies take them by name (rule 751), so they don't wait for
	// the next regular copy.
	Again []vsWatchAgain `json:"again,omitempty"`
	// NamedAt is when a check last asked for the complete list of changes,
	// because the short answer could not name one of them (rule 756).
	NamedAt time.Time `json:"namedAt"`
}

type vsWatchAgain struct {
	vsChange
	Tries int `json:",omitempty"`
}

const (
	vsWatchAgainMax   = 2 * vsWatchPaths
	vsWatchAgainTries = 6
)

// vsWatchBatch is the next quick batch: first what an earlier one did not
// confirm, then the new changes. What doesn't fit comes back in over.
func vsWatchBatch(again []vsWatchAgain, files []vsChange) (batch, over []vsChange) {
	at := map[string]int{}
	all := make([]vsChange, 0, len(again)+len(files))
	for _, a := range again {
		at[strings.ToLower(a.Path)] = len(all)
		all = append(all, a.vsChange)
	}
	for _, f := range files {
		if i, ok := at[strings.ToLower(f.Path)]; ok {
			// Written again: every reason counts, and the file is read now.
			f.Reason |= all[i].Reason
			all[i] = f
			continue
		}
		all = append(all, f)
	}
	if len(all) > vsWatchPaths {
		return all[:vsWatchPaths], all[vsWatchPaths:]
	}
	return all, nil
}

// vsWatchKeep is what the next quick copies still have to take: the files
// this batch did not confirm, a few times each, and those that did not fit.
func vsWatchKeep(before []vsWatchAgain, batch, over []vsChange, undone map[string]bool, all bool) []vsWatchAgain {
	tries := map[string]int{}
	for _, a := range before {
		tries[strings.ToLower(a.Path)] = a.Tries
	}
	var out []vsWatchAgain
	add := func(c vsChange, n int) {
		if n < vsWatchAgainTries && len(out) < vsWatchAgainMax {
			out = append(out, vsWatchAgain{c, n})
		}
	}
	for _, c := range batch {
		key := strings.ToLower(c.Path)
		if _, left := undone[key]; all || left {
			add(c, tries[key]+1)
		}
	}
	for _, c := range over {
		add(c, tries[strings.ToLower(c.Path)])
	}
	return out
}

// vsWatchOn says whether quick journal copies run for the plan. They are
// automatic (rule 270): on for every bound job with a regular schedule
// unless the person turned them off. They only ever add copies between the
// scheduled passes, which stay the fallback for anything they cannot copy.
//
// Since rule 272 they no longer need a regular schedule: Full check every
// can be Off, because anything a quick copy cannot take starts a catch-up
// pass by itself (vsCatchUpDue).
func vsWatchOn(plan *vsPlan) bool {
	return plan != nil && plan.Agent != "" && plan.Job != "" && (plan.Watch || !plan.WatchOff)
}

const (
	// vsCatchUpGap is the least time between two passes a quick check
	// starts for one drive, so a busy drive is never copied back to back.
	vsCatchUpGap = 2 * time.Minute
	// vsRetryEvery is how often a drive with a problem copies again when
	// Full check every is longer or Off.
	vsRetryEvery = 15 * time.Minute
	// vsStandstillGap replaces it while no quick copies run beside the
	// passes, because a check could not follow the journal (rule 756).
	vsStandstillGap = 5 * time.Minute
	// vsWatchNamedEvery is the least time between two complete lists of
	// changes for one drive: the old server reads its whole journal for one.
	vsWatchNamedEvery = time.Minute
)

// vsCatchUpDue says a drive needs an ordinary journal pass now, ahead of
// Full check every (rule 272): its quick checks found changes they cannot
// copy (deletions, renames, folders, large or open files), the journal
// position must be set again (after a restart, a wrap or 24 hours), or its
// last pass left files behind. The pass itself copies deletions and renames
// with a scoped mirror and open files from a shadow copy, and compares
// everything when the journal cannot be trusted.
func vsCatchUpDue(plan *vsPlan, p vsPair, now time.Time) (bool, string) {
	if !vsWatchOn(plan) || plan.Native != nil || plan.Paused || plan.JobUnavailable || p.Dest == "" || p.FinalOK || p.LastFinal ||
		vsStillFilling(p, now) || p.Full {
		return false, ""
	}
	// A reattached Windows drive is waiting, not done. In live mode its
	// comparison cannot wait for a daily full check (or one that is off).
	// The active-drive lock and the source pause check still govern dispatch.
	if p.System && p.StagePending && p.StageID != "" && plan.SystemMethod == "files" && p.State == "waiting" {
		return true, "comparing the reconnected Windows files"
	}
	if p.State != "done" || p.LastPass.IsZero() {
		return false, ""
	}
	since := now.Sub(p.LastPass)
	if p.Failed != 0 || p.SnapMissed || p.Resume || p.LastOK.IsZero() || !p.LastPass.Equal(p.LastOK) {
		wait := vsRetryEvery
		if p.Silenced {
			wait = vsReconnectWaits[0]
		}
		if since >= wait {
			return true, "copying again: the last pass left files behind"
		}
		return false, ""
	}
	if !strings.EqualFold(p.FileSystem, "NTFS") {
		// No journal to follow: keep the regular cadence for this drive.
		if since >= vsRetryEvery && (plan.Every == 0 || time.Duration(plan.Every)*time.Minute > vsRetryEvery) {
			return true, "copying again: this drive has no change journal"
		}
		return false, ""
	}
	gap := vsCatchUpGap
	if len(p.SnapFiles) > 0 {
		// Files held open (a database) change all the time and each pass
		// takes a shadow copy for them: never more often than before.
		gap = vsRetryEvery
		if w := p.WatchStatus; w != nil && w.Mode == "deferred" && w.Observed == 0 {
			gap = vsStandstillGap
		}
	}
	if since < gap {
		return false, ""
	}
	if p.NoJournal != "" {
		// Its last pass could not read the journal, so each pass compares
		// every file and sets no position to follow. Without this it did so
		// every few minutes without end (rule 683; lab, 2026-12-31).
		if since >= vsRetryEvery && (plan.Every == 0 || time.Duration(plan.Every)*time.Minute > vsRetryEvery) {
			return true, "copying again: the change journal of this drive can't be used, so every file is compared"
		}
		return false, ""
	}
	if p.Recompare {
		return true, "every file is compared once, because the moved server used this drive"
	}
	if !p.Journal.usable(p.Journal.Scope, now) {
		return true, "catching up: the journal position must be set again"
	}
	if w := p.WatchStatus; w != nil && w.Mode == "deferred" {
		return true, "catching up: changes the quick copies cannot take"
	}
	return false, ""
}

func vsDisableWatch(plan *vsPlan) {
	plan.Watch, plan.WatchOff = false, false
	for i := range plan.Pairs {
		plan.Pairs[i].WatchStatus = nil
	}
}

func vsSetWatch(plan *vsPlan, action, agent, job string, watch *bool) string {
	same := plan.Job == job && plan.Agent == agent
	if action == "watch" && (!same || watch == nil) {
		return "Reopen the current job before changing its quick copy setting."
	}
	if watch != nil && *watch && (job == "" || agent == "") {
		return "Save the job with its drives first."
	}
	if !same || (watch != nil && !*watch) {
		vsDisableWatch(plan)
	}
	if action == "bind" {
		if plan.Job != job {
			plan.Paused, plan.JobUnavailable = false, false
		}
		plan.Agent, plan.Job = agent, job
	}
	if watch != nil {
		plan.Watch, plan.WatchOff = *watch, !*watch
	}
	return ""
}

func vsWatchAfterPass(prev *vsWatchStatus, now time.Time, final bool) *vsWatchStatus {
	if prev == nil || final {
		return nil
	}
	s := *prev
	s.Observed = 0
	s.Mode, s.Pending, s.CheckedAt, s.Since, s.Detail = "waiting", -1, now, time.Time{}, "The scheduled copy finished. Waiting for the next journal check."
	s.PendingBytes, s.BytesKnown = 0, false
	s.Again = nil
	return &s
}

func vsWatchCandidate(plan *vsPlan, p vsPair, now time.Time) bool {
	if plan == nil || plan.Native != nil || plan.Paused || plan.JobUnavailable || !vsWatchOn(plan) ||
		p.Dest == "" || p.FinalOK || p.LastFinal || p.State != "done" || p.Resume ||
		p.Full || p.SnapMissed || p.Failed != 0 || !strings.EqualFold(p.FileSystem, "NTFS") ||
		!p.LastPass.Equal(p.LastOK) || p.LastOK.IsZero() || vsDue(p, plan.Every, now) {
		return false
	}
	// Do not repeatedly perform an expensive probe on a busy volume.
	return p.WatchStatus == nil || p.WatchStatus.Mode != "deferred" || p.WatchStatus.Observed > p.Journal.Next
}

func vsWatchPosition(p vsPair) vsCursor {
	c := p.Journal
	if s := p.WatchStatus; s != nil && s.Observed > c.Next {
		c.Next = s.Observed
	}
	return c
}

func vsWatchJobRunning(jobs replAgentJobs, job string) bool {
	for _, j := range jobs.Jobs {
		if j.Spec.ID == job {
			return (j.Status.State == replStateIdle || j.Status.State == replStateSyncing) && !j.Status.PauseAfterRound
		}
	}
	return false
}

// vsQuickSplit copies names in one run. When that fails, halves are tried,
// so one file held open doesn't keep the others back. What is left after
// the given number of runs, or that time, goes to skip.
func vsQuickSplit(ctx context.Context, names []string, runs *int, until time.Time, run func([]string) error, skip func(string) bool) error {
	err := run(names)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return err
	}
	*runs -= 2
	if len(names) > 1 && *runs >= 0 && time.Now().Before(until) {
		half := len(names) / 2
		if err := vsQuickSplit(ctx, names[:half], runs, until, run, skip); err != nil {
			return err
		}
		return vsQuickSplit(ctx, names[half:], runs, until, run, skip)
	}
	for _, n := range names {
		if !skip(n) {
			return err
		}
	}
	return nil
}
