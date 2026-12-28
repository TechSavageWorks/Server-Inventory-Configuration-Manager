package main

import (
	"fmt"
	"strings"
	"time"
)

// How long the old server's services are down (rule 437). The cutover's own
// times leave out the wait between a stopped run and Continue, and in the lab
// that wait was most of the 28 minutes the services were down.

// lcDownFrom is when the old server's services stopped for this cutover, as
// far as j shows it, or zero while they run. prev is what was known before;
// seen is this computer's time now. A stop that this computer watched counts
// by its own clock, less the age the old server gives for it; one it only
// hears of later counts by the old server's, too.
func lcDownFrom(prev time.Time, j replJobView, seen time.Time) time.Time {
	if len(j.Spec.StopServices) == 0 {
		return time.Time{}
	}
	stop := j.Status.ServiceStop
	age := time.Duration(j.StopAgeMs) * time.Millisecond
	if stop == nil || age < 0 || age >= 24*time.Hour {
		age = 0
	}
	switch j.Status.State {
	case replStateCutover:
		if !prev.IsZero() {
			return prev
		}
		if j.Status.CutoverAttempt > 0 || stop != nil && stop.Done < stop.Total && (stop.Done > 0 || stop.Current != "") {
			return seen.Add(-age).UTC()
		}
	case replStateCutDone:
		if !prev.IsZero() {
			return prev
		}
		if age > 0 {
			return seen.Add(-age).UTC()
		}
		at := j.Status.CutoverAt
		if stop != nil && !stop.StartedAt.IsZero() && stop.StartedAt.Before(at) && at.Sub(stop.StartedAt) < 24*time.Hour {
			at = stop.StartedAt
		}
		if at.IsZero() || at.After(seen) {
			at = seen
		}
		return at.UTC()
	}
	return time.Time{}
}

// sawJob keeps the cutover's record of when the services stopped in step with
// what the old server's agent says about the job.
func (r *lcRunner) sawJob(agent, job string, j replJobView, seen time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil || !r.view.Running || r.view.Agent != agent || r.view.Job != job {
		return
	}
	if at := lcDownFrom(r.view.DownSince, j, seen); !at.Equal(r.view.DownSince) {
		r.view.DownSince = at
		r.saveLocked()
	}
}

// lcDownCarried is when the services stopped in the cutover that v stopped at
// and that is being continued, or zero.
func lcDownCarried(v *lcView, agent, job string) time.Time {
	if v == nil || v.Agent != agent || v.Job != job || v.Done || !v.RolledBack.IsZero() {
		return time.Time{}
	}
	return v.DownSince
}

// lcDownText says that the services are still stopped, or "".
func lcDownText(since time.Time) string {
	if since.IsZero() {
		return ""
	}
	return "The old server's services have been stopped since " + uiWhen(since) + "."
}

// lcPasswordWaits is lcPasswordNeeded's answer for a cutover whose services
// are already stopped: it must never say that nothing was stopped.
func lcPasswordWaits(why string, since time.Time) string {
	if why == "" || since.IsZero() {
		return why
	}
	return strings.Replace(why, "Nothing was stopped; once it is typed, choose the cutover again.", lcDownText(since)+" The cutover waits for this password; once it is typed, choose Continue the cutover.", 1)
}

// acDowntimeRows is the after-cutover checks' row with the whole downtime:
// from the stop on the old server until this application saw every one of
// those services running on the moved server (ready; zero: not measured).
func acDowntimeRows(v *lcView, agent, job string, running bool, ready time.Time) []acCheck {
	since := lcDownSeen(v, agent, job)
	if since.IsZero() || !running {
		return nil
	}
	text := "The old server's services stopped " + uiWhen(since) + ". "
	if ready.After(since) {
		text += fmt.Sprintf("The application saw all of them running on the moved server %s, so they were down for %s at most.", uiWhen(ready), lcDurationText(int(ready.Sub(since).Seconds())))
	} else {
		text += "They run on the moved server now. The time they came back was not recorded."
	}
	return []acCheck{{ID: "downtime", Area: "services", Name: "Downtime", Result: "pass", Evidence: text}}
}

// lcDownSeen is when the services stopped for the job's cutover v.
func lcDownSeen(v *lcView, agent, job string) time.Time {
	if v == nil || v.Job != job || (agent != "" && v.Agent != "" && v.Agent != agent) || !v.RolledBack.IsZero() {
		return time.Time{}
	}
	return v.DownSince
}

// AppReadyAt is when the after-cutover checks first saw every application of
// the job's cutover running, for a cutover whose services stopped at since.
func (s *mhStore) AppReadyAt(agent, job string, since time.Time) time.Time {
	if s == nil || since.IsZero() {
		return time.Time{}
	}
	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := mhFindMigrationIndex(s.file.Migrations, "", agent, job, "", "", ""); idx >= 0 {
		for _, r := range s.file.Migrations[idx].AppReady {
			if r.At.After(since) {
				return r.At
			}
		}
	}
	return time.Time{}
}

// lcSpaced puts a space before a sentence that is there.
func lcSpaced(text string) string {
	if text == "" {
		return ""
	}
	return " " + text
}
