package main

import "time"

// A console that is cut off while its target finishes a cutover never hears
// that it is done: the target restarts as the moved server, and nothing
// answers as that target again (lab, 2026-12-24). The console then showed the
// last step it knew as running for good. The moved server itself settles it:
// its agent answers at the old server's address and names the job it was
// moved for (rule 446).

// lcMovedDNSFor is how long after its start a cutover that this console only
// hears of afterwards still changes the job's DNS records by itself.
const lcMovedDNSFor = 6 * time.Hour

// lcClosedByMove is the finished record of v, whose target last answered at
// heard, once agent said at that it runs as the moved server of the jobs in
// movedFor, whose Windows started at booted (zero: unknown). It is nil when that settles nothing. v itself stays as it is.
func lcClosedByMove(v *lcView, heard time.Time, agent string, movedFor []string, at, booted time.Time) *lcView {
	if v == nil || v.Done || !v.RolledBack.IsZero() || v.Agent != agent || v.Job == "" || !at.After(heard) || !at.After(v.Started) {
		return nil
	}
	ours := false
	for _, job := range movedFor {
		ours = ours || job == v.Job
	}
	if !ours {
		return nil
	}
	out := *v
	out.Running, out.Done, out.Error, out.Paused = false, true, "", nil
	out.Finished, out.HeardAt = at, at
	if booted.After(heard) && booted.Before(at) {
		out.Finished = booted
	}
	out.Steps = append([]lcStep(nil), v.Steps...)
	for i := range out.Steps {
		if s := &out.Steps[i]; s.State != "done" && s.State != "skipped" {
			s.State, s.Stage, s.StartedAt, s.FinishedAt, s.DurationSeconds = "done", nil, time.Time{}, time.Time{}, 0
			s.Detail = "This computer did not see this step. The moved server answers, so it is done."
			if s.ID == "dns" {
				s.State, s.Detail = "skipped", "The target's report about it did not arrive. The job's DNS settings show what was changed."
			}
		}
	}
	return &out
}

// CloseMoved ends every cutover of agent that is still shown as unfinished
// although its moved server answers, and returns them.
func (c *replTargetConsole) CloseMoved(agent string, movedFor []string, at, booted time.Time) []lcView {
	if len(movedFor) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var closed []lcView
	for id, live := range c.live {
		if live == nil || live.Info == nil {
			continue
		}
		v := lcClosedByMove(live.Info.LiveCut, live.LastContact, agent, movedFor, at, booted)
		if v == nil {
			continue
		}
		// Rows handed out before still point at the old reading.
		info, next := *live.Info, *live
		info.LiveCut, info.LiveCutRunning = v, false
		next.Info = &info
		c.live[id] = &next
		closed = append(closed, *v)
	}
	if len(closed) > 0 {
		c.saveLiveCacheLocked(true)
	}
	return closed
}

// lcMovedDNS says what to do about the DNS records of a cutover that this
// console closed afterwards: change them now, or say why they wait. Neither
// when DNS changes are off or something was already done for this cutover.
func lcMovedDNS(v lcView, enabled bool, st jdStatus, now time.Time) (apply bool, wait string) {
	if !enabled || st.State != "" && st.At.After(v.Started) {
		return false, ""
	}
	if now.Sub(v.Started) > lcMovedDNSFor {
		return false, "This computer heard of the finished cutover only much later, so the DNS records were not changed. Check them and make the changes now if they are still needed."
	}
	return true, ""
}
