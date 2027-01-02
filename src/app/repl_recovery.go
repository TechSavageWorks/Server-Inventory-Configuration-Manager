package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// This pass covers one mapped drive, not a consistency boundary between
// drives. Count from the start of the pass. Reporting the end as the source
// time could hide hours spent enumerating and copying a large drive.
type vsPassReceipt struct {
	Scope          string    `json:"scope"`
	Generation     int       `json:"generation"`
	Started        time.Time `json:"started"`
	Completed      time.Time `json:"completed"`
	Kind           string    `json:"kind"`
	JournalID      string    `json:"journalId,omitempty"`
	AppliedThrough int64     `json:"appliedThrough,omitempty"`
}

func vsPassScope(plan *vsPlan, p vsPair) string {
	if plan == nil || plan.Agent == "" || plan.Job == "" || p.Dest == "" {
		return ""
	}
	members := make([]string, 0, len(plan.Pairs))
	for _, d := range plan.Pairs {
		if strings.TrimSpace(d.Dest) == "" && (d.State == "" || d.System && plan.SystemMethod == "vhdx") {
			continue
		}
		members = append(members, strings.ToUpper(d.Letter)+"|"+strings.ToLower(d.Dest))
	}
	sort.Strings(members)
	data, _ := json.Marshal([]any{plan.Agent, plan.Job, strings.ToLower(plan.Source), plan.SystemMethod, members, strings.ToUpper(p.Letter), strings.ToLower(p.Dest), p.System})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// A change of how Windows comes over leaves every other drive's copy as it
// was, so a receipt that was good before the change stays good after it
// (rule 700). Receipts that did not match stay as they are.
type vsGoodReceipts map[string]bool

func vsReceiptsNow(plan *vsPlan) vsGoodReceipts {
	good := vsGoodReceipts{}
	if plan != nil {
		for _, p := range plan.Pairs {
			if !p.System && p.Receipt != nil && p.Receipt.Scope != "" && p.Receipt.Scope == vsPassScope(plan, p) {
				good[strings.ToUpper(p.Letter)] = true
			}
		}
	}
	return good
}

func (good vsGoodReceipts) keep(plan *vsPlan) {
	for i, p := range plan.Pairs {
		if !p.System && p.Receipt != nil && good[strings.ToUpper(p.Letter)] {
			r := *p.Receipt
			r.Scope = vsPassScope(plan, p)
			plan.Pairs[i].Receipt = &r
		}
	}
}

// vsChooseDest gives a data drive another volume, or none. What was proven of
// the other drives' copies stays true (rule 743).
func vsChooseDest(plan *vsPlan, pair *vsPair, dest string) {
	good := map[string]bool{}
	for _, p := range plan.Pairs {
		if p.Receipt != nil && p.Receipt.Scope != "" && p.Receipt.Scope == vsPassScope(plan, p) {
			good[strings.ToUpper(p.Letter)] = true
		}
	}
	vsResetPairProgress(pair, dest)
	pair.LeftOut = dest == ""
	for i, p := range plan.Pairs {
		if p.Receipt != nil && good[strings.ToUpper(p.Letter)] {
			r := *p.Receipt
			r.Scope = vsPassScope(plan, p)
			plan.Pairs[i].Receipt = &r
		}
	}
}

// vsPassScopeAfter is the scope of a pass that began under started, read
// when it ends: only Windows may have changed its method meanwhile, and a
// drive may have been left out.
func vsPassScopeAfter(started, now *vsPlan, p vsPair) string {
	if started == nil || now == nil {
		return ""
	}
	plan := *started
	plan.Pairs = append([]vsPair(nil), started.Pairs...)
	vsApplySystemChoiceToPlan(&plan, now)
	for i := range plan.Pairs {
		for _, q := range now.Pairs {
			if q.LeftOut && strings.EqualFold(q.Letter, plan.Pairs[i].Letter) {
				plan.Pairs[i].Dest, plan.Pairs[i].State = "", ""
			}
		}
	}
	return vsPassScope(&plan, p)
}

func vsNewPassReceipt(scope string, p vsPair, start, end time.Time, journal bool, mark vsCursor) *vsPassReceipt {
	r := &vsPassReceipt{Scope: scope, Generation: p.PassCount, Started: start.UTC(), Completed: end.UTC(), Kind: "comparison"}
	if journal {
		r.Kind, r.JournalID, r.AppliedThrough = "journal", mark.ID, mark.Next
	}
	return r
}

func (r vsPassReceipt) matches(plan *vsPlan, p vsPair) bool {
	return r.Scope != "" && r.Scope == vsPassScope(plan, p) && r.Generation > 0 && r.Generation <= p.PassCount &&
		!r.Started.IsZero() && !r.Completed.Before(r.Started) && r.Completed.Equal(p.LastOK) &&
		(r.Kind == "comparison" || r.Kind == "journal" && r.JournalID != "" && r.AppliedThrough > 0)
}

// Written with jobs.json under the agent lock. A value describes the primary
// destination only. The job's source, target and disk set are bound to the
// receipt. No pairing data or file names are stored in it.
type replDiskCheckpoint struct {
	Source   string `json:"source"`
	Job      string `json:"job"`
	Identity string `json:"identity"`
	// The receiver confirms the completed set only after Finish flushes
	// every member. These conservative lower bounds therefore advance
	// together. An in-flight byte count is never a durable position.
	Received         int       `json:"received"`
	Durable          int       `json:"durable"`
	Applied          int       `json:"applied"`
	Sequence         int       `json:"sequence"`
	Members          int       `json:"members"`
	Point            time.Time `json:"point"`
	Finished         time.Time `json:"finished"`
	Verified         time.Time `json:"verified,omitempty"`
	VerifiedSequence int       `json:"verifiedSequence,omitempty"`
}

func replCopyIdentity(spec replJobSpec) string {
	ids := make([]string, 0, len(spec.Disks))
	for _, d := range spec.Disks {
		ids = append(ids, replResumeIdentity(spec, d))
	}
	sort.Strings(ids)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%t|%t|%s", spec.FilesOnly, spec.AllowLive, strings.Join(ids, "")))))
}

// Called only after the entire round succeeded and was accepted under the
// generation lock. A save during a round, a partial disk set or a transfer
// offset cannot manufacture a receipt. Replace, never mutate, shared pointers.
func replRecordCheckpoint(j *replJob, source string) {
	s := &j.status
	if j.spec.FilesOnly || !s.Consistent || len(j.spec.Disks) == 0 || len(s.Disks) != len(j.spec.Disks) ||
		s.RecoveryPoint.IsZero() || s.LastEnd.Before(s.RecoveryPoint) || s.RoundSeq <= 0 {
		return
	}
	p := replDiskCheckpoint{Identity: replCopyIdentity(j.spec), Source: source, Job: j.spec.ID, Sequence: s.RoundSeq, Members: len(s.Disks), Point: s.RecoveryPoint, Finished: s.LastEnd,
		Received: s.RoundSeq, Durable: s.RoundSeq, Applied: s.RoundSeq}
	verified := !j.spec.AllowLive
	for i, d := range s.Disks {
		m := j.spec.Disks[i]
		if d.Source != m.Source || d.Target != m.Target || d.Error != "" || d.FinishedAt.IsZero() || d.StartedAt.IsZero() ||
			d.StartedAt.Before(s.LastStart) || d.FinishedAt.Before(d.StartedAt) || d.FinishedAt.After(s.LastEnd) {
			return
		}
		verified = verified && d.Verified
	}
	if verified {
		p.Verified, p.VerifiedSequence = p.Point, p.Sequence
	} else if prev := s.Checkpoint; prev != nil && prev.Identity == p.Identity && prev.Source == p.Source && !prev.Verified.After(p.Point) {
		p.Verified, p.VerifiedSequence = prev.Verified, prev.VerifiedSequence
	}
	s.Checkpoint = &p
}

// replForgetVerified drops what an earlier check of the copy proved once a
// later one found it different: "Last verified" would vouch for a copy that
// was changed since (rule 684). The receipt itself stays.
func replForgetVerified(s *replJobStatus, roundErr error) {
	if s.Checkpoint == nil || roundErr == nil || !strings.Contains(roundErr.Error(), "verification failed at ") {
		return
	}
	p := *s.Checkpoint
	p.Verified, p.VerifiedSequence = time.Time{}, 0
	s.Checkpoint = &p
}

func recoveryAge(now, point time.Time) int64 {
	if point.IsZero() || now.IsZero() || point.After(now) {
		return -1
	}
	return int64(now.Sub(point) / time.Second)
}

// Older agents lack a receipt. Keep their reported copy time as an estimate,
// never a verified point. A new agent waits for a complete, matching round.
func replDiskCopyAt(v replJobView) time.Time {
	if v.Spec.FilesOnly {
		return time.Time{}
	}
	s := v.Status
	if p := s.Checkpoint; p != nil {
		if p.Members > 0 && p.Members == len(v.Spec.Disks) && p.Identity == replCopyIdentity(v.Spec) && p.Sequence > 0 && p.Sequence <= s.RoundSeq &&
			p.Job == v.Spec.ID && p.Received == p.Sequence && p.Durable == p.Sequence && p.Applied == p.Sequence && !p.Finished.Before(p.Point) {
			return p.Point
		}
		return time.Time{}
	}
	if !v.RecoveryTracking {
		return s.RecoveryPoint
	}
	return time.Time{}
}

// The age of the last complete copy is useful even while paused or offline.
// A disk verification is historical once another round starts. File passes
// have independent clocks and cannot establish a common database snapshot.
type replRecovery struct {
	PendingPaths *int      `json:"pendingPaths,omitempty"`
	PendingBytes *int64    `json:"pendingBytes,omitempty"`
	Evidence     string    `json:"evidence"`
	QueueBytes   *int64    `json:"queueBytes,omitempty"`
	Rate         *int64    `json:"rate,omitempty"`
	CopyAt       time.Time `json:"copyAt"`
	CompletedAt  time.Time `json:"completedAt"`
	// Oldest is the letter of the file drive whose pass that is; empty when
	// it is the disks' copy.
	Oldest             string    `json:"oldest,omitempty"`
	AgeSeconds         int64     `json:"ageSeconds"`
	VerifiedAt         time.Time `json:"verifiedAt"`
	VerifiedAgeSeconds int64     `json:"verifiedAgeSeconds"`
	VerifiedCurrent    bool      `json:"verifiedCurrent"`
	ObservedAt         time.Time `json:"observedAt"`
	LimitMinutes       int       `json:"limitMinutes"`
	Overdue            bool      `json:"overdue"`
	// Current says that quick copies left nothing to copy on any drive.
	Current    bool   `json:"current,omitempty"`
	Stale      bool   `json:"stale"`
	ClockError bool   `json:"clockError"`
	Files      bool   `json:"files"`
	Hold       string `json:"hold,omitempty"`
	// Half says that a later copy stopped half way, so the drives are no
	// longer the copy of CopyAt (rule 669).
	Half    string `json:"half,omitempty"`
	Summary string `json:"summary"`
}

func recoveryHasDrives(p *vsPlan) bool {
	if p != nil {
		for _, pair := range p.Pairs {
			if strings.TrimSpace(pair.Dest) != "" || pair.Receipt != nil {
				return true
			}
		}
	}
	return false
}

// The target cache keeps the last good plan even after a poll fails. It
// can still describe history, never the current state of a different host.
func recoveryAtTarget(row replAgentRow, v replJobView, plan *vsPlan, t replTargetRow, paired bool, now time.Time) replRecovery {
	mismatch := paired && (vmNormalizeThumbprint(t.Thumbprint) == "" || vmNormalizeThumbprint(t.Thumbprint) != vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint))
	stale := !t.Live.Reachable || t.Live.Info == nil || t.Live.Checked.IsZero() || now.Sub(t.Live.Checked) > rdyFreshFor
	// A boot disk remains a valid disk receipt when a drive plan goes
	// missing. It cannot become proof of the entire mixed job.
	missingPlan := false
	if paired && !mismatch && t.Live.Info != nil {
		p := t.Live.Info.VolSyncPlan
		sameJob := p != nil && p.Job != "" && p.Job == v.Spec.ID
		switch {
		case sameJob && (p.Agent == "" || p.Agent != row.ID):
			missingPlan = true
		case !stale && recoveryHasDrives(plan) && (!sameJob || !recoveryHasDrives(p)):
			missingPlan = true
		case sameJob:
			plan = p
		}
	}
	r := recoveryForJob(row, v, plan, now)
	if !paired {
		return r
	}
	if mismatch || t.Live.Checked.After(now) {
		r.Hold = "The paired target identity changed. Refresh the pairing."
		if !mismatch {
			r.ClockError = true
			r.Hold = "The target observation is in the future. Check the server clocks."
		} else {
			r.CopyAt, r.VerifiedAt, r.CompletedAt = time.Time{}, time.Time{}, time.Time{}
		}
		r.AgeSeconds, r.VerifiedAgeSeconds, r.Overdue = -1, -1, false
	} else if missingPlan {
		r.Files, r.Stale = true, r.Stale || stale
		r.CopyAt, r.VerifiedAt, r.CompletedAt = time.Time{}, time.Time{}, time.Time{}
		r.AgeSeconds, r.VerifiedAgeSeconds, r.Overdue = -1, -1, false
		r.Evidence, r.Hold = "Complete copy", "The destination could not confirm the drive plan for this job. Check the source and all selected drives."
	} else if stale {
		r.Stale = true
		r.Hold = "Last known copy only. Refresh the paired target."
	} else {
		return r
	}
	r.VerifiedCurrent, r.QueueBytes, r.Rate = false, nil, nil
	r.PendingPaths, r.PendingBytes = nil, nil
	r.Summary = r.describe()
	return r
}

func recoveryForJob(row replAgentRow, v replJobView, plan *vsPlan, now time.Time) replRecovery {
	s := v.Status
	r := replRecovery{ObservedAt: row.Live.Observed, AgeSeconds: -1, VerifiedAgeSeconds: -1, LimitMinutes: v.Spec.RPOMinutes, Evidence: "Primary disk copy"}
	if r.ObservedAt.IsZero() && row.Live.Reachable {
		r.ObservedAt = row.Live.Checked
	}
	if r.LimitMinutes <= 0 {
		r.LimitMinutes = 15
	}
	r.Stale = !row.Live.Reachable || r.ObservedAt.IsZero() || now.Sub(r.ObservedAt) > rdyFreshFor
	r.ClockError = r.ObservedAt.After(now) || s.LastEnd.After(now) ||
		(!row.Live.AgentTime.IsZero() && !r.ObservedAt.IsZero() && (row.Live.AgentTime.After(r.ObservedAt.Add(time.Minute)) || row.Live.AgentTime.Before(r.ObservedAt.Add(-time.Minute))))
	disk := !v.Spec.FilesOnly
	missing := false
	changedIdentity := false
	if disk {
		r.CopyAt = replDiskCopyAt(v)
		missing = r.CopyAt.IsZero()
		r.ClockError = r.ClockError || r.CopyAt.After(now) || s.RecoveryPoint.After(now)
		if p := s.Checkpoint; p != nil && !missing {
			r.CompletedAt = p.Finished
			if !rmValidPin(p.Source) || p.Source != vmNormalizeThumbprint(row.Thumbprint) || vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint) == "" {
				missing = true
				changedIdentity = true
			}
			r.ClockError = r.ClockError || p.Finished.After(now)
			if !missing && p.VerifiedSequence > 0 && p.VerifiedSequence <= p.Sequence && !p.Verified.After(p.Point) && !p.Verified.IsZero() && !v.Spec.AllowLive {
				r.VerifiedAt = p.Verified
				r.VerifiedCurrent = p.VerifiedSequence == p.Sequence && p.Sequence == s.RoundSeq && p.Verified.Equal(p.Point) &&
					s.Consistent && s.RecoveryPoint.Equal(p.Point) && !v.Spec.AllowLive && !s.RescanNext
			}
		}
		if !v.RecoveryTracking {
			r.Evidence = "Legacy agent estimate"
		}
		if !r.Stale && (s.State == replStateSyncing || s.State == replStateCutover) {
			var left, rate int64
			known := len(s.Disks) > 0 && len(s.Disks) == len(v.Spec.Disks)
			measured := false
			for _, d := range s.Disks {
				m := d.Transfer
				if m == nil || m.SampledAt.Before(s.LastStart) || m.SampledAt.After(now) || m.Remaining < 0 {
					known = false
					continue
				}
				left += m.Remaining
				if m.RateKnown && now.Sub(m.SampledAt) <= time.Minute {
					rate += m.ReadRate
					measured = true
				}
			}
			if known {
				r.QueueBytes = &left
			}
			if measured {
				r.Rate = &rate
			}
		}
	}
	fileIssue := ""
	changedPlan := false
	estimated := false
	members := 0
	paths, pendingBytes, openFiles := 0, int64(0), false
	pathsKnown, bytesKnown := plan != nil && vsWatchOn(plan), true
	if plan != nil {
		for _, p := range plan.Pairs {
			if strings.TrimSpace(p.Dest) == "" {
				// Windows goes as a disk of this job: what is left of an
				// earlier copy as files is no drive that waits (rule 700).
				asDisk := disk && p.System && plan.SystemMethod == "vhdx"
				if !asDisk && (p.State != "" || p.Receipt != nil) {
					missing = true
				}
				continue
			}
			members++
			at := p.LastOK
			if at.IsZero() && p.FinalOK {
				at = p.FinalAt
			}
			if at.IsZero() && p.State == "done" && p.Failed == 0 && !p.Full && !p.SnapMissed && p.Error == "" && !p.Resume && !p.StagePending && len(p.FailedFiles) == 0 && len(p.FailedDetails) == 0 {
				at = p.LastPass
			}
			if at.IsZero() || p.StagePending {
				missing = true
			}
			if at.After(now) || p.LastPass.After(now) {
				r.ClockError = true
			}
			sourceTime := at
			if pass := p.Receipt; pass != nil {
				if !pass.matches(plan, p) {
					changedPlan, missing = true, true
				}
				if pass.Started.After(now) || pass.Completed.After(now) {
					r.ClockError = true
				}
				sourceTime = pass.Started
			} else if !at.IsZero() {
				estimated = true
			}
			if !sourceTime.IsZero() && (r.CopyAt.IsZero() || sourceTime.Before(r.CopyAt)) {
				r.CopyAt, r.CompletedAt, r.Oldest = sourceTime, at, strings.ToUpper(p.Letter)
			}
			if p.State != "done" || p.Resume || p.Failed > 0 || len(p.FailedFiles) > 0 || len(p.FailedDetails) > 0 || p.Full || p.SnapMissed || p.Error != "" || !at.Equal(p.LastPass) {
				fileIssue = "A drive is incomplete or has a newer unfinished pass."
			}
			openFiles = openFiles || len(p.SnapFiles) > 0
			w := p.WatchStatus
			if w == nil || w.Pending < 0 || w.CheckedAt.IsZero() || w.CheckedAt.After(now) || now.Sub(w.CheckedAt) > 2*time.Minute ||
				!strings.EqualFold(p.FileSystem, "NTFS") || w.Mode != "idle" && w.Pending == 0 || w.Observed != 0 && w.Pending == 0 {
				pathsKnown = false
			} else {
				paths += w.Pending
				if w.Pending > 0 && (!w.BytesKnown || w.PendingBytes < 0) {
					bytesKnown = false
				} else if w.Pending > 0 {
					pendingBytes += w.PendingBytes
				}
			}
			if w != nil && vsWatchOn(plan) && (w.Mode != "idle" || w.Pending != 0 || w.Observed != 0) {
				fileIssue = "The file changes need another successful comparison."
				if p.NoJournal != "" || w.Mode == "deferred" && w.Observed == 0 && w.Pending == 0 {
					// Without a readable change journal this stays (rule 705).
					fileIssue = "Changes on " + strings.ToUpper(strings.TrimSuffix(p.Letter, ":")) + ": since its last copy are not known, because its change journal can't be read. Each regular copy compares the drive, and Sync now does it at once."
				}
			}
		}
		r.Stale = r.Stale || plan.JobUnavailable
	}
	r.Files = members > 0 || v.Spec.FilesOnly
	if r.Files {
		r.Evidence = "Oldest completed drive pass"
		if disk {
			r.Evidence = "Oldest disk or drive copy"
		}
		if estimated {
			r.Evidence += " (estimated)"
		}
		r.QueueBytes, r.Rate = nil, nil
		if plan != nil && !r.Stale {
			v := asVolSyncSummary(plan, now)
			if v.runningCount > 0 && v.rate > 0 {
				r.Rate = &v.rate
			}
		}
		// Even a verified boot disk does not verify independently copied drives.
		r.VerifiedAt, r.VerifiedCurrent = time.Time{}, false
		if members == 0 || plan.Job != v.Spec.ID || plan.Agent != row.ID || plan.Job == "" || plan.Agent == "" {
			missing = true
		} else if pathsKnown && !r.Stale && !r.ClockError && !changedPlan {
			r.PendingPaths = &paths
			if bytesKnown {
				r.PendingBytes = &pendingBytes
			}
		}
	}
	if missing {
		r.CopyAt, r.CompletedAt, r.Oldest = time.Time{}, time.Time{}, ""
		// A future source timestamp is useful for diagnosis. It has no
		// usable age even when the agent discarded the invalid receipt.
		if disk && !r.Files && s.RecoveryPoint.After(now) && s.Checkpoint == nil {
			r.CopyAt = s.RecoveryPoint
		}
	}
	stopped := s.State == replStateCutDone || !v.FailedOverAt.IsZero() || strings.HasPrefix(s.Message, "Rolled back")
	if !r.ClockError {
		r.AgeSeconds = recoveryAge(now, r.CopyAt)
		r.VerifiedAgeSeconds = recoveryAge(now, r.VerifiedAt)
	}
	limit := int64(r.LimitMinutes) * 60
	r.Overdue = !stopped && r.AgeSeconds > limit
	// Rule 387: quick copies never move a drive's last pass. When a check of
	// the last two minutes found nothing left to copy on any drive, only the
	// disks' own copy can be late. Files held open are not in that check.
	r.Current = members > 0 && !missing && !openFiles && r.PendingPaths != nil && *r.PendingPaths == 0
	if r.Overdue && r.Current {
		r.Overdue = disk && recoveryAge(now, replDiskCopyAt(v)) > limit
	}
	switch {
	case stopped:
		r.Hold = "Protection has stopped for this job."
	case r.ClockError:
		r.Hold = "The server clocks disagree or a timestamp is in the future. Check the clocks."
	case s.Native != nil || plan != nil && plan.Native != nil:
		r.Hold = "A native copy owns this job. Check its status on both servers."
	case changedIdentity:
		r.Hold = "The disk receipt belongs to a different or unknown pairing. Check both identities."
	case changedPlan:
		r.Hold = "The drive plan changed or a pass record is incomplete. Run a full comparison."
		if text := rdyLeftOutText(plan, v.Spec); text != "" {
			r.Hold += " " + text + " If they should move, choose where they go under Change."
		}
	case missing:
		r.Hold = "Waiting for a complete copy of every required disk and drive."
	case r.Stale:
		r.Hold = "Last known copy only. Refresh the source and target."
	case s.Rehearsing || s.RestoringServices || s.State == replStateHeld || s.State == replStateCutover:
		r.Hold = "The job is held or changing roles."
	case s.State == replStateError || s.Failures > 0:
		r.Hold = "The latest copy failed. Check the last successful copy."
	case fileIssue != "":
		r.Hold = fileIssue
	case r.Files:
		r.Hold = "File passes show copy age only. They do not verify a shared recovery point."
	case s.State == replStateSyncing || !s.Consistent && s.Checkpoint != nil:
		r.Hold = "Changes may be partially applied. Wait for a complete round."
	case !v.RecoveryTracking:
		r.Hold = "The source agent does not report disk verification."
	case v.Spec.AllowLive:
		r.Hold = "Live reads can mix different points in time."
	case !r.VerifiedCurrent:
		r.Hold = "The latest disk copy has not been verified."
	}
	if r.Half = vsPlanHalf(plan, false); r.Half != "" {
		r.Current = false
	}
	if r.Hold != "" {
		r.VerifiedCurrent = false
	}
	if r.ClockError || r.Stale {
		r.QueueBytes, r.Rate = nil, nil
	}
	r.Summary = r.describe()
	return r
}

func (r replRecovery) describe() string {
	copyAge := "Unknown"
	if r.AgeSeconds >= 0 {
		copyAge = replAge(time.Duration(r.AgeSeconds) * time.Second)
	}
	detail := r.Evidence + " age: " + copyAge + "."
	if r.Overdue {
		detail += fmt.Sprintf(" Over the %d-minute limit.", r.LimitMinutes)
	} else if r.Current {
		detail += " Quick copies have kept the drives current since."
	}
	if r.VerifiedAgeSeconds >= 0 {
		label := " Last verified primary disks"
		if r.VerifiedCurrent {
			label = " Verified primary disks"
		}
		detail += label + ": " + replAge(time.Duration(r.VerifiedAgeSeconds)*time.Second) + " old."
	} else {
		detail += " Verified recovery age: unknown."
	}
	if r.Half != "" {
		detail += " " + r.Half
	}
	if r.Hold != "" {
		detail += " " + r.Hold
	}
	if r.Stale && !strings.Contains(detail, "Last known") {
		detail += " Last known values only."
	}
	return detail
}

func (r replRecovery) Detail() string {
	s := r.Summary
	for _, item := range []struct {
		name string
		at   time.Time
	}{{"Source point", r.CopyAt}, {"Completed", r.CompletedAt}, {"Verified disks", r.VerifiedAt}, {"Observed", r.ObservedAt}} {
		if !item.at.IsZero() {
			s += " " + item.name + " " + uiWhenSec(item.at) + " " + uiZone(item.at) + "."
		}
	}
	if r.QueueBytes != nil {
		s += " Remaining read: " + vmFormatBytes(*r.QueueBytes) + "."
	}
	if r.PendingPaths != nil {
		s += fmt.Sprintf(" Pending file paths: %d.", *r.PendingPaths)
		if r.PendingBytes != nil {
			s += " Pending file bytes: " + vmFormatBytes(*r.PendingBytes) + "."
		}
	}
	if r.Rate != nil {
		s += " Rate: " + vmFormatBytes(*r.Rate) + "/s."
	}
	return s
}
