//go:build windows

package main

import (
	"context"
	"time"
)

// The Windows service can be the destination even when this console has
// no remote pairing for it. Keep the local service observation with the
// other poll results. Rendering a job must never block on a network read.
func (a *application) refreshLocalTarget(ctx context.Context) {
	client, ok := a.localTargetServiceClient()
	if !ok {
		a.mu.Lock()
		a.repl.localTarget = replTargetRow{}
		a.mu.Unlock()
		return
	}
	call, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := client.Info(call)
	a.mu.Lock()
	defer a.mu.Unlock()
	t := replTargetRow{Thumbprint: client.thumbprint, Address: client.address}
	if err == nil {
		t.Live = replTargetLive{Checked: time.Now().UTC(), LastContact: time.Now().UTC(), Reachable: true, Info: &info}
	} else if old := a.repl.localTarget; old.Thumbprint == t.Thumbprint {
		t.Live = old.Live
		t.Live.Reachable = false
	}
	a.repl.localTarget = t
	if t.Live.Reachable && t.Live.cutting() && !a.repl.localFollowed {
		a.repl.localFollowed = true
		go func() { // read by itself until the cutover ended (rule 441)
			lcFollow(func() replTargetLive {
				a.refreshLocalTarget(context.Background())
				a.mu.Lock()
				defer a.mu.Unlock()
				return a.repl.localTarget.Live
			}, time.Sleep, time.Now)
			a.mu.Lock()
			a.repl.localFollowed = false
			a.mu.Unlock()
		}()
	}
}

func (a *application) recoveryTarget(view replJobView) (replTargetRow, bool) {
	rc := view.Spec.Receiver
	a.mu.Lock()
	local := a.repl.localTarget
	a.mu.Unlock()
	if local.Thumbprint != "" && local.Thumbprint == vmNormalizeThumbprint(rc.Thumbprint) {
		return local, true
	}
	if targets := a.replTargets(); targets != nil {
		return targets.FindByReceiver(rc.Address, rc.Thumbprint)
	}
	return replTargetRow{}, false
}

func (a *application) recoveryInput(agent string, view replJobView, reachable bool, checked, now time.Time) rdyInput {
	in := rdyInput{Agent: agent, View: view, Reachable: reachable, Checked: checked, Now: now}
	if plan := a.vsPlanCopy(); volSyncPlanMatchesJob(plan, agent, view.Spec.ID) {
		in.Plan = plan
		vsNoteDestProblems(plan, vsCheckDest)
	}
	if target, found := a.recoveryTarget(view); found {
		info := target.Live.Info
		if view.Spec.FilesOnly || in.Plan != nil || info != nil && info.VolSyncPlan != nil && info.VolSyncPlan.Job == view.Spec.ID {
			in.useTarget(target)
		}
	}
	return in
}

// Rows returns a private slice of views. Do not write console-derived
// evidence into the agent cache, where it would survive a change of target.
func (a *application) decorateRecovery(rows []replAgentRow, summary *replSummary, now time.Time) {
	if summary != nil {
		summary.Healthy, summary.Behind = 0, 0
	}
	local := a.vsPlanCopy()
	for n, row := range rows {
		for i, j := range row.Live.Jobs {
			var plan *vsPlan
			if volSyncPlanMatchesJob(local, row.ID, j.Spec.ID) {
				plan = local
			}
			target, paired := a.recoveryTarget(j)
			r := recoveryAtTarget(row, j, plan, target, paired, now)
			row.Live.Jobs[i].Recovery = &r
			timed, _ := a.lcTimeHeld(row.ID, j.Spec.ID)
			shown := timed.Shown(j.Status.State, now)
			row.Live.Jobs[i].TimedCutover = shown
			if alert, ok := lcMissedAlert(shown, j); ok {
				// A new list: the console keeps the agent's own.
				rows[n].Live.Alerts = append([]replAlert{alert}, rows[n].Live.Alerts...)
				if summary != nil {
					summary.Alerts++
				}
			}
			row.Live.Jobs[i].RPOSecond = r.AgeSeconds
			if summary == nil || (!row.Live.Reachable && row.Live.Pending) {
				continue
			}
			switch j.Status.State {
			case replStateCutDone, replStatePaused, replStateHeld, replStateError:
			default:
				if !row.Live.Reachable || r.AgeSeconds < 0 || r.Overdue || r.Stale {
					summary.Behind++
				} else {
					summary.Healthy++
				}
			}
		}
	}
}
