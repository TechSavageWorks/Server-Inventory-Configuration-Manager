//go:build windows

package main

import (
	"context"
	"strings"
	"sync"
	"time"
)

// msFailed is the last failure logged per job (agent|job), so a job that
// keeps refusing is logged once, not at every poll.
var msFailed sync.Map

// msTick gives the live server jobs in a migration plan that plan's shared
// settings (rule 371). It runs after each poll, so a job that joins a plan,
// a plan whose settings change and an agent that was unreachable all catch
// up on their own; a job whose round is running gets a new bandwidth limit
// once that round ends, so no copy is stopped for it.
func (a *application) msTick(console *replConsole) {
	if console == nil || a.serviceMode {
		return
	}
	oldVMsSince := a.msOldVMSince() // kept from the first tick on
	runner, _ := a.mbRunner()
	if runner == nil {
		return
	}
	plans, _, _ := runner.View()
	a.mu.Lock()
	groups := a.planGroupsLocked().Snapshot()
	receiver := a.vmReceive.receiver
	a.mu.Unlock()
	if len(plans) == 0 || len(groups.Members) == 0 {
		if receiver != nil {
			receiver.SetCopyPoints(nil)
		}
		msOldVMHeld.Store(&map[string]msOldVMWaits{})
		return
	}
	rows, _ := console.Rows()
	jobs := []msJob{}
	for _, row := range rows {
		name := row.Name
		if name == "" {
			name = row.Address
		}
		for _, job := range row.Live.Jobs {
			jobs = append(jobs, msJob{Agent: row.ID, Name: name, Job: job, Reachable: row.Live.Reachable})
		}
	}
	if receiver != nil {
		// Copies this computer receives keep their plan's recovery points.
		receiver.SetCopyPoints(msCopyPoints(groups, plans, jobs))
	}
	go a.msOldVMs(msOldVMWork(groups, plans, jobs), oldVMsSince, console.path)
	store := a.lrStore()
	roles := func(agent, job string) []string { return lrRoles(store.Get(agent, job).Facts) }
	for _, push := range msPlan(groups, plans, jobs, roles, time.Now()) {
		client, err := console.Client(push.Agent)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err = client.SaveJob(ctx, push.Spec)
		cancel()
		what, key := msChangeText(push.Changed), push.Agent+"|"+push.Spec.ID
		if err != nil {
			if last, ok := msFailed.Load(key); ok && last == err.Error() {
				continue
			}
			msFailed.Store(key, err.Error())
			if push.Plan == "" {
				push.PlanName = "(left)"
			}
			a.vmwareLog("Plan %s: could not give the live server job %s the plan's %s: %s. It is tried again at the next check.", push.PlanName, push.Spec.Name, what, strings.TrimSuffix(err.Error(), "."))
			continue
		}
		msFailed.Delete(key)
		if push.Plan == "" {
			a.vmwareLog("The live server job %s left its migration plan before its first copy, so it no longer waits for the plan.", push.Spec.Name)
			continue
		}
		a.vmwareLog("Plan %s: the live server job %s now follows the plan's %s.", push.PlanName, push.Spec.Name, what)
	}
}

// msLiveJobs names, per migration plan, the live server jobs that follow
// its settings, for the plan form's "Also used by" line (rule 371).
func (a *application) msLiveJobs(plans []mbPlanView) map[string][]string {
	out := map[string][]string{}
	a.mu.Lock()
	console := a.repl.console // only when already open: a plan page never starts it
	a.mu.Unlock()
	if console == nil || len(plans) == 0 {
		return out
	}
	known := map[string]mbSettings{}
	for _, p := range plans {
		known[p.ID] = p.Settings
	}
	a.mu.Lock()
	groups := a.planGroupsLocked().Snapshot()
	a.mu.Unlock()
	rows, _ := console.Rows()
	for _, row := range rows {
		name := row.Name
		if name == "" {
			name = asHostOf(row.Address)
		}
		for _, job := range row.Live.Jobs {
			if id, ok := msPlanOfJob(groups, known, row.ID, job.Spec.ID); ok {
				out[id] = append(out[id], name)
			}
		}
	}
	return out
}
