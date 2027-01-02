package main

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"
)

// A poll is read-only until a bounded, exact-name batch has been selected.
// The normal scheduler remains responsible for VSS, reconciliation, system
// links, failures and final copies. It always wins over a late poll.
func (a *application) vsWatchSweep(parent context.Context) {
	plan := a.vsPlanCopy()
	if !vsWatchOn(plan) {
		return
	}
	var pairs []vsPair
	for _, p := range plan.Pairs {
		if vsWatchCandidate(plan, p, time.Now()) {
			pairs = append(pairs, p)
		}
	}
	if len(pairs) == 0 || a.vsCuttingOver(plan) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	raw, _ := a.vsSnapReader()
	reader, ok := raw.(interface {
		vsJournalReader
		Jobs(context.Context) (replAgentJobs, error)
	})
	ready := false
	if ok {
		jobs, err := reader.Jobs(ctx)
		ready = err == nil && vsWatchJobRunning(jobs, plan.Job)
	}
	var wg sync.WaitGroup
	for _, pair := range pairs {
		wg.Add(1)
		go func(p vsPair) {
			defer wg.Done()
			status := vsWatchStatus{Pending: -1}
			if p.WatchStatus != nil {
				status = *p.WatchStatus
			}
			status.CheckedAt = time.Now().UTC()
			status.Mode, status.Detail = "waiting", "Waiting for an active source job."
			if ready {
				if !p.Journal.usable(p.Journal.Scope, status.CheckedAt) {
					status.Mode, status.Detail = "deferred", "The next regular copy must establish a fresh NTFS journal position."
				} else {
					reply, err := reader.fileJournal(ctx, vsJournalRequest{Drive: p.Letter, Since: vsWatchPosition(p)})
					status.CheckedAt = time.Now().UTC()
					if err != nil {
						status.Mode, status.Detail = "unavailable", "The source journal could not be read. The regular schedule still applies."
					} else {
						full, named, wait := vsWatchNamed(ctx, reader, p, reply, &status)
						if wait {
							status.Mode, status.Detail = "waiting", "Some changes need the complete list, which is read once a minute."
							if prev := p.WatchStatus; prev != nil && prev.Mode == "deferred" {
								status.Mode, status.Detail = prev.Mode, prev.Detail
							}
							a.vsWatchKeepStatus(plan, p, status)
							return
						}
						reply = full
						reply.Changes = vsDropAliasChanges(reply.Changes, vsAliasOn(`\\`+plan.Source+`\`+p.Letter+`$`, p))
						selection := vsWatchSelect(p, reply, &status)
						if named {
							vsWatchHold(&status)
						}
						if status.Mode == "pending" || status.Mode == "idle" {
							selection.files, selection.over = vsWatchBatch(status.Again, append(selection.files, selection.over...))
							if len(selection.files) > 0 {
								status.Mode = "pending"
							}
						}
						if status.Mode == "pending" || status.Mode == "idle" {
							a.vsWatchApply(ctx, plan, p, selection, reply.Cursor.Next, status, a.vsWatchTransfer)
							return
						}
					}
				}
			}
			a.vsWatchKeepStatus(plan, p, status)
		}(pair)
	}
	wg.Wait()
}

func (a *application) vsWatchKeepStatus(plan *vsPlan, p vsPair, status vsWatchStatus) {
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	if q := a.vsWatchMatchLocked(plan, p); q != nil && !a.vsActiveLocked(p.Letter) {
		q.WatchStatus = &status
		a.vsSaveLocked()
	}
}

// vsWatchNamed asks for the complete list of changes when the short answer
// gave up on one it could not name: a file in a folder deleted since, or a
// new hard link, which Windows makes at every restart. Without it the quick
// copies stood still until the next regular copy (rule 756). wait says that
// the last such list is too recent.
func vsWatchNamed(ctx context.Context, reader any, p vsPair, reply vsJournalReply, status *vsWatchStatus) (full vsJournalReply, named, wait bool) {
	from := vsWatchPosition(p)
	if reply.Incremental || reply.Short || reply.Cursor.ID != from.ID || reply.Cursor.Next < from.Next {
		return reply, false, false
	}
	final, ok := reader.(vsFinalJournalReader)
	if !ok {
		return reply, false, false
	}
	if status.CheckedAt.Sub(status.NamedAt) < vsWatchNamedEvery {
		return reply, false, true
	}
	status.NamedAt = status.CheckedAt
	from.Scope = ""
	all, err := final.fileJournalFinal(ctx, vsJournalRequest{Drive: p.Letter, Since: from})
	if err != nil || all.Error != "" || !all.Final || !all.Incremental {
		return reply, false, false
	}
	return all, true, false
}

// vsWatchHold leaves the confirmed position where it is: the next regular
// copy still settles everything the complete list named.
func vsWatchHold(status *vsWatchStatus) {
	status.Pending, status.PendingBytes, status.BytesKnown = -1, 0, false
	if status.Since.IsZero() {
		status.Since = status.CheckedAt
	}
}

func (a *application) vsCuttingOver(plan *vsPlan) bool {
	v := a.livecut.View()
	return v != nil && v.Job == plan.Job && (v.Running || v.tookOver())
}

// A failed range check leaves the old cursor untouched. The agent already
// coalesces writes by path, preserving reasons within this journal window.
func vsWatchSelect(p vsPair, reply vsJournalReply, status *vsWatchStatus) vsSelection {
	from := vsWatchPosition(p)
	if !reply.Incremental || reply.Cursor.ID != from.ID || reply.Cursor.Next < from.Next ||
		reply.Cursor.Next == from.Next && len(reply.Changes) != 0 || len(reply.Changes) > vsChangeLimit {
		status.Observed = 0
		status.Mode, status.Detail, status.Pending = "deferred", "Journal history is incomplete. The next regular copy will reconcile this drive.", -1
		return vsSelection{}
	}
	s := vsSelection{quick: true}
	newPaths := 0
	var newBytes int64
	for _, change := range reply.Changes {
		probe := change
		if vsQuickNameChange(change) {
			// Settled by name (rule 273): check the same skip rules as a write.
			probe.Reason &^= vsQuickNameReasons
		}
		one, err := vsSelectChanges([]vsChange{probe}, p.System)
		if err != nil || len(one.folders) != 0 {
			// Folder operations need the scheduled mirror (a catch-up pass).
			newPaths++
			newBytes += reply.Sizes[change.Path]
		} else if len(one.files) != 0 {
			newPaths++
			newBytes += reply.Sizes[change.Path]
			if len(s.files) < vsWatchPaths {
				s.files = append(s.files, change)
			} else if len(s.over) < vsWatchAgainMax {
				s.over = append(s.over, change)
			}
		}
	}
	if status.Observed == 0 {
		status.Pending = newPaths
		status.PendingBytes, status.BytesKnown = newBytes, reply.Sized || newPaths == 0
	} else if newPaths > 0 {
		// Two windows can refer to the same file. Never invent a total.
		status.Pending = -1
		status.PendingBytes, status.BytesKnown = 0, false
	}
	if !status.BytesKnown {
		status.PendingBytes = 0
	}
	if status.Pending != 0 && status.Since.IsZero() {
		status.Since = status.CheckedAt
	}
	status.Mode, status.Detail = "idle", ""
	if len(s.files) > 0 {
		status.Mode = "pending"
	}
	return s
}

// The quick cursor can move past deferred files. The authoritative cursor
// never does. Only a fully confirmed batch can advance it, and only if
// there were no older changes still waiting for the scheduled pass.
func vsWatchRecord(p *vsPair, status vsWatchStatus, next int64, copied vsDeltaCounts, ok bool, now time.Time) {
	if ok && copied.files > 0 {
		status.Files, status.SentBytes, status.SentAt = copied.files, copied.wire, now
		if status.Pending >= 0 {
			status.Pending -= int(copied.files)
			if status.Pending < 0 {
				status.Pending = 0
			}
		}
		if status.BytesKnown {
			status.PendingBytes -= copied.bytes
			if status.PendingBytes < 0 || status.Pending == 0 {
				status.PendingBytes = 0
			}
		}
	}
	if ok && status.Pending == 0 && status.Observed == 0 {
		p.Journal.Next = next
		status.Mode, status.Since, status.Detail = "idle", time.Time{}, ""
	} else {
		status.Mode, status.Detail, status.Observed = "deferred", "The next regular copy will retry outstanding changes. Quick checks continue for new files.", next
	}
	p.WatchStatus = &status
}

func (a *application) vsWatchMatchLocked(plan *vsPlan, p vsPair) *vsPair {
	live := a.vsLoadLocked()
	if a.volsync.expanding || a.volsync.verifying || live == nil || live.Native != nil || live.Job != plan.Job || live.Agent != plan.Agent || live.Source != plan.Source {
		return nil
	}
	for i := range live.Pairs {
		q := &live.Pairs[i]
		if q.Letter == p.Letter && q.Dest == p.Dest && q.Journal == p.Journal &&
			q.LastPass == p.LastPass && vsWatchCandidate(live, *q, time.Now()) {
			return q
		}
	}
	return nil
}

type vsQuickCopy func(context.Context, *vsPlan, vsPair, vsSelection, string, string) (vsDeltaCounts, error)

func (a *application) vsWatchApply(parent context.Context, plan *vsPlan, p vsPair, s vsSelection, next int64, status vsWatchStatus, transfer vsQuickCopy) {
	if parent.Err() != nil || a.vsCuttingOver(plan) {
		return
	}
	a.volsync.mu.Lock()
	q := a.vsWatchMatchLocked(plan, p)
	if q == nil || a.vsActiveLocked(p.Letter) {
		a.volsync.mu.Unlock()
		return
	}
	if len(s.files) == 0 {
		vsWatchRecord(q, status, next, vsDeltaCounts{}, true, time.Now().UTC())
		if a.vsSavePlanLocked() != nil {
			q.Journal, q.WatchStatus = p.Journal, p.WatchStatus
		}
		a.volsync.mu.Unlock()
		return
	}
	user, password := a.volsync.plan.User, a.volsync.password
	if !vsServiceCanRunPlan(a.serviceMode, a.volsync.plan, password) {
		status.Mode, status.Detail = "waiting", "Waiting for a saved source account."
		q.WatchStatus = &status
		a.vsSaveLocked()
		a.volsync.mu.Unlock()
		return
	}
	// Commit the pending marker first. A restart uses the last confirmed USN
	// to reconstruct the selected names, never a speculative high-water mark.
	status.Mode = "copying"
	pending := status
	q.WatchStatus = &pending
	if err := a.vsSavePlanLocked(); err != nil {
		status.Mode, status.Detail = "unavailable", "Could not save pending changes. Check the target's storage."
		q.WatchStatus = &status
		a.volsync.mu.Unlock()
		return
	}
	key := strings.ToUpper(p.Letter)
	ctx, cancel := a.vsRegisterCopyLocked(parent, key, false)
	a.volsync.mu.Unlock()
	defer cancel()

	names := make([]string, 0, len(s.files))
	for _, f := range s.files {
		names = append(names, f.Path)
	}
	had := vsHalfThere(p.Dest, names)
	var left []string
	s.left = &left
	undone := map[string]bool{}
	s.undone = undone
	counts, err := transfer(ctx, plan, p, s, user, password)
	had = vsWithout(had, left)
	stopped := a.vsCuttingOver(plan) || err == context.Canceled
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	defer func() { go a.vsHalfLook() }()
	a.vsUnregisterCopyLocked(key)
	q = a.vsWatchMatchLocked(plan, p)
	if q == nil {
		// A regular pass can become due during a quick copy. Release the
		// pending marker without advancing either cursor or touching a remap.
		if live := a.vsLoadLocked(); live != nil {
			for i := range live.Pairs {
				if live.Pairs[i].WatchStatus == &pending {
					status.Mode, status.Detail = "pending", "The next scheduled copy will reconcile these changes."
					if live.Paused {
						status.Mode, status.Detail = "waiting", "Paused. The last confirmed journal position was retained."
					}
					live.Pairs[i].WatchStatus = &status
					vsHalfForget(&live.Pairs[i], left)
					vsHalfQuick(&live.Pairs[i], names, had, err == nil, pending.CheckedAt)
					a.vsSaveLocked()
				}
			}
		}
		return
	}
	if stopped || ctx.Err() != nil {
		status.Mode, status.Detail = "waiting", "Quick copy stopped. The last confirmed journal position was retained."
		q.WatchStatus = &status
		vsHalfForget(q, left)
		vsHalfQuick(q, names, had, false, pending.CheckedAt)
	} else {
		ok := err == nil && counts.files+counts.deferred+int64(len(undone)) == int64(len(s.files))
		status.Again = vsWatchKeep(pending.Again, s.files, s.over, undone, !ok)
		vsWatchRecord(q, status, next, counts, ok, time.Now().UTC())
		vsHalfForget(q, left)
		if ok && len(undone) > 0 {
			// Only a file whose copy was tried can be half written.
			var tried []string
			for _, n := range names {
				if undone[strings.ToLower(n)] {
					tried = append(tried, n)
				}
			}
			names, had = tried, vsWithout(had, vsWithout(had, tried))
			ok = len(tried) == 0
		}
		vsHalfQuick(q, names, had, ok, pending.CheckedAt)
	}
	if err := a.vsSavePlanLocked(); err != nil {
		q.Journal = p.Journal
		retry := pending
		retry.Mode, retry.Detail = "unavailable", "Could not save the result. The previous journal position was retained."
		q.WatchStatus = &retry
	}
}

func (a *application) vsWatchTransfer(ctx context.Context, plan *vsPlan, p vsPair, s vsSelection, user, password string) (vsDeltaCounts, error) {
	var none vsDeltaCounts
	closer, err := a.volsync.signIns.Connect(plan.Source, user, password, time.Now(), replConnectIPCShared)
	if err != nil {
		return none, err
	}
	defer closer()
	source := `\\` + plan.Source + `\` + p.Letter + `$\`
	links := a.vsRobocopyLinks()
	dest, err := vsFileIdentity(p.Dest)
	if err != nil || p.System && !links || !p.canUseJournal(vsJournalScope(plan, source, p, dest, links), time.Now()) {
		return none, errVSJournal
	}
	sourceID, err := vsFileIdentity(source)
	if err != nil || len(p.Journal.ID) != 25 || !strings.HasPrefix(p.Journal.ID, sourceID[:9]) {
		return none, errVSJournal
	}
	used, total, ok := vsSpace(p.Dest)
	if !ok || total-used < vsWatchBytes || spaceLow(uint64(total-used-vsWatchBytes), uint64(total)) || a.vsCuttingOver(plan) {
		return none, errVSJournal
	}
	// A pause, cutover or reassignment may have happened while we read
	// the journal or opened the share. Recheck before writing and before
	// acknowledging. The source is queried outside the drive-plan lock.
	copyFiles := func(ctx context.Context, args []string) (vsRobocopySummary, error) {
		if !a.vsWatchWriteReady(ctx, plan, p) {
			return vsRobocopySummary{}, context.Canceled
		}
		return vsScopedCopy(ctx, args)
	}
	s.remove = func(ctx context.Context, dst string) error {
		if !a.vsWatchWriteReady(ctx, plan, p) {
			return context.Canceled
		}
		return os.Remove(dst)
	}
	counts, err := vsApplySelection(ctx, nil, source, p, s, links, copyFiles)
	if s.left != nil && ctx.Err() == nil {
		// Only what was there before can be missing; the rest costs a look each.
		var names []string
		if err != nil || counts.files+counts.deferred != int64(len(s.files)) {
			for _, f := range s.files {
				names = append(names, f.Path)
			}
		}
		if p.Half != nil {
			names = append(append(names, p.Half.Gone...), p.Half.Try...)
		}
		*s.left = vsHalfLeft(source, p.Dest, names)
	}
	if err == nil && counts.files > 0 && !a.vsWatchWriteReady(ctx, plan, p) {
		return counts, context.Canceled
	}
	return counts, err
}

func (a *application) vsWatchWriteReady(ctx context.Context, plan *vsPlan, p vsPair) bool {
	if ctx.Err() != nil || a.vsCuttingOver(plan) {
		return false
	}
	raw, _ := a.vsSnapReader()
	reader, ok := raw.(interface {
		Jobs(context.Context) (replAgentJobs, error)
	})
	if !ok {
		return false
	}
	jobs, err := reader.Jobs(ctx)
	if err != nil || !vsWatchJobRunning(jobs, plan.Job) || a.vsCuttingOver(plan) {
		return false
	}
	a.volsync.mu.Lock()
	defer a.volsync.mu.Unlock()
	q := a.vsWatchMatchLocked(plan, p)
	return ctx.Err() == nil && q != nil && q.WatchStatus != nil && q.WatchStatus.Mode == "copying" && a.vsActiveLocked(p.Letter)
}
