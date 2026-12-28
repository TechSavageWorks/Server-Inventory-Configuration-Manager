//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Replicate servers, All jobs and the REST API share this path. A successful
// source action remains in effect even when the target cannot be contacted.
func (a *application) replCopyAction(ctx context.Context, client replAgentAPI, agent, job, action string) error {
	if action == asActResume || action == "sync" {
		for _, r := range a.rvStoreGet().List() {
			if r.Agent == agent && r.ReverseJob == job && r.Return != nil && r.Return.Hold != "" && r.State == rvStateProtecting {
				return fmt.Errorf("resolve the recorded hold in Protect in reverse before resuming this job")
			}
		}
	}
	// Rule 289: a plain Pause or Resume never reaches a running cutover.
	if action == asActPause || action == asActResume || action == "pause-anyway" {
		var state string
		if console := a.replConsole(); console != nil {
			if view, ok := a.asJobView(console, agent, job); ok {
				state = view.Status.State
			}
		}
		live := a.livecut.View()
		liveHere := live != nil && live.Running && live.Agent == agent && live.Job == job
		if msg := replPauseGuard(action, state, liveHere); msg != nil {
			return msg
		}
	}
	if action == "cancel-cutover" {
		// Rule 386: a time kept by the target. A cutover that runs already
		// has none, and the agent stops it.
		if held, err := a.lcTimeDrop(ctx, agent, job); held {
			return err
		}
	}
	if err := client.Action(ctx, job, action); err != nil {
		return err
	}
	if action != asActPause && action != asActResume && action != "pause-anyway" {
		return nil
	}
	paused := action != asActResume
	if err := a.notifyFileTarget(ctx, agent, job, paused); err != nil {
		if paused {
			return fmt.Errorf("the source is paused, but the target has not confirmed the pause. File copies may still run. %w", err)
		}
		return fmt.Errorf("the source resumed, but the target has not confirmed the change. %w", err)
	}
	return nil
}

func (a *application) notifyFileTarget(ctx context.Context, agent, job string, paused bool) error {
	var view replJobView
	if console := a.replConsole(); console != nil {
		view, _ = a.asJobView(console, agent, job)
	}
	// Locate a paired target by its bound plan. A newly paired target may
	// have no cached info, so also consider the job's receiver. Never send
	// an unscoped Stop, even to older receivers.
	if targets := a.replTargets(); targets != nil {
		row, found := targets.FindByReceiver(view.Spec.Receiver.Address, view.Spec.Receiver.Thumbprint)
		for _, candidate := range targets.List() {
			if candidate.Live.Info != nil && volSyncPlanMatchesJob(candidate.Live.Info.VolSyncPlan, agent, job) {
				row, found = candidate, true
				break
			}
		}
		if found {
			known := row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, agent, job)
			if known || view.Spec.FilesOnly || row.Live.Info == nil {
				target, err := targets.Client(row.ID)
				if err != nil {
					return err
				}
				matched, err := notifyBoundTarget(ctx, target, agent, job, paused)
				if matched {
					go targets.RefreshOne(context.Background(), row.ID)
					return err
				}
				if known || view.Spec.FilesOnly {
					if err != nil {
						return err
					}
					return errVSJobChanged
				}
			}
		}
	}
	// When the local receiver service is installed it owns the plan,
	// including any copies still running after the GUI closes.
	local := volSyncPlanMatchesJob(a.vsPlanCopy(), agent, job)
	if target, running := a.localTargetServiceClient(); running {
		matched, err := notifyBoundTarget(ctx, target, agent, job, paused)
		if matched || err != nil && (local || view.Spec.FilesOnly) {
			return err
		}
	} else if local {
		return a.vsNotifyPause(agent, job, paused)
	}
	if view.Spec.FilesOnly {
		return errVSJobChanged
	}
	return nil
}

func notifyBoundTarget(ctx context.Context, client replTargetAPI, agent, job string, paused bool) (bool, error) {
	info, err := client.Info(ctx)
	if err != nil {
		return false, errors.New("Check that the target service is reachable.")
	}
	if !volSyncPlanMatchesJob(info.VolSyncPlan, agent, job) {
		return false, nil
	}
	action := "resume-job"
	if paused {
		action = "pause-job"
	}
	body, err := json.Marshal(map[string]string{"action": action, "job": job, "agent": agent})
	if err != nil {
		return true, err
	}
	status, _, reply, err := client.Proxy(ctx, http.MethodPost, "volsync", "", body)
	var result struct {
		OK  bool
		Job string
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(reply, &result) != nil || !result.OK || result.Job != job {
		return true, errors.New("Check the target service version and connection, then refresh the job.")
	}
	return true, nil
}

// vsWantsCopy says whether a Sync now has a drive to copy, as the job's page
// decides it.
func vsWantsCopy(plan *vsPlan) bool {
	if plan == nil {
		return false
	}
	for _, p := range plan.Pairs {
		if p.Dest != "" && !p.FinalOK && p.State != "running" {
			return true
		}
	}
	return false
}

// replDriveSync starts the drive copies of a job, where its plan is, and says
// whether it has any to start. A round of the agent sends none of the drives
// that are copied as files (rule 482).
func (a *application) replDriveSync(ctx context.Context, agent, job string) (bool, error) {
	if targets := a.replTargets(); targets != nil {
		for _, row := range targets.List() {
			if row.Live.Info == nil || !volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, agent, job) {
				continue
			}
			client, err := targets.Client(row.ID)
			if err != nil {
				return false, err
			}
			started, err := syncBoundTarget(ctx, client, agent, job)
			go targets.RefreshOne(context.Background(), row.ID)
			return started, err
		}
	}
	// An installed local receiver service owns the plan (as in
	// notifyFileTarget).
	if client, running := a.localTargetServiceClient(); running {
		if info, err := client.Info(ctx); err == nil && volSyncPlanMatchesJob(info.VolSyncPlan, agent, job) {
			return syncBoundTarget(ctx, client, agent, job)
		}
	}
	plan := a.vsPlanCopy()
	if !volSyncPlanMatchesJob(plan, agent, job) || !vsWantsCopy(plan) {
		return false, nil
	}
	if _, m := a.vsStartSync(ctx, vsSyncRequest{Agent: agent, Job: job}); m != nil {
		return false, m
	}
	return true, nil
}

func syncBoundTarget(ctx context.Context, client replTargetAPI, agent, job string) (bool, error) {
	info, err := client.Info(ctx)
	if err != nil {
		return false, errors.New("the target server did not answer, so its drive copies were not started. Check that its Target Service is running")
	}
	if !volSyncPlanMatchesJob(info.VolSyncPlan, agent, job) || !vsWantsCopy(info.VolSyncPlan) {
		return false, nil
	}
	body, err := json.Marshal(map[string]string{"action": "sync", "job": job, "agent": agent})
	if err != nil {
		return false, err
	}
	status, _, reply, err := client.Proxy(ctx, http.MethodPost, "volsync", "", body)
	if err != nil {
		return false, err
	}
	var result struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(reply, &result) != nil || status != http.StatusOK || !result.OK {
		if result.Error != "" {
			return false, errors.New(result.Error)
		}
		return false, errors.New("the target server did not start the drive copies. Open the job and choose Sync now there")
	}
	return true, nil
}
