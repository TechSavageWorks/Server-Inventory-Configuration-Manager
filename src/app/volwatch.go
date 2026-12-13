package main

import (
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
	// agent reported them (BytesKnown, rule 275); robocopy sends whole files,
	// so it is about what the next copy sends before compression.
	PendingBytes int64     `json:"pendingBytes,omitempty"`
	BytesKnown   bool      `json:"bytesKnown,omitempty"`
	CheckedAt    time.Time `json:"checkedAt"`
	Since        time.Time `json:"since"`
	SentAt       time.Time `json:"sentAt"`
	SentBytes    int64     `json:"sentBytes"` // file payload of last successful quick batch
	Files        int64     `json:"files"`
	Detail       string    `json:"detail,omitempty"`
}

// vsWatchOn says whether quick journal copies run for the plan. They are
// automatic (rule 270): on for every bound job with a regular schedule
// unless the person turned them off. They only ever add copies between the
// scheduled passes, which stay the fallback for anything they cannot copy.
func vsWatchOn(plan *vsPlan) bool {
	return plan != nil && plan.Every > 0 && plan.Agent != "" && plan.Job != "" && (plan.Watch || !plan.WatchOff)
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
	if watch != nil && *watch && (job == "" || agent == "" || plan.Every <= 0) {
		return "Choose a regular copy schedule for the paired job first."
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
	return &s
}

func vsWatchCandidate(plan *vsPlan, p vsPair, now time.Time) bool {
	if plan == nil || plan.Paused || plan.JobUnavailable || !vsWatchOn(plan) || plan.Agent == "" || plan.Job == "" ||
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
