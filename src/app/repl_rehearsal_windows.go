//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type replRehearsalClient interface {
	rehearseServices(context.Context, replRehearsal) error
}

// Recheck the target using only its read interface. The source handles
// service recovery even if this window or the target disconnects.
func (a *application) rehearseLive(ctx context.Context, client replAgentAPI, agent, target string, j replJobView, reviewed string) error {
	source, ok := client.(replRehearsalClient)
	if !ok {
		return errors.New("update the Windows source agent before rehearsing")
	}
	if len(j.Spec.StopServices) == 0 {
		return errors.New("select services in the job before rehearsing recovery")
	}
	if j.Status.State == replStateCutover || j.Status.State == replStateCutDone || j.Status.Rehearsing || j.Spec.CutoverAt != nil {
		return errors.New("a cutover or rehearsal is already planned or underway")
	}
	now := time.Now().UTC()
	input := a.rdyInputFor(agent, j, true, now, now)
	if reviewed == "" {
		return errors.New("review this job's readiness before a service rehearsal")
	}
	if err := rdyGate(rdyEvaluate(input), reviewed); err != nil {
		return err
	}
	var reader replTargetAPI
	if target != "" {
		targets := a.replTargets()
		if targets == nil {
			return errors.New("the selected target is unavailable")
		}
		row, found := targets.FindByReceiver(j.Spec.Receiver.Address, j.Spec.Receiver.Thumbprint)
		if !found || row.ID != target {
			return errors.New("the selected target no longer matches the job")
		}
		var err error
		reader, err = targets.Client(target)
		if err != nil {
			return err
		}
	} else if loc, found := a.localTargetServiceClient(); found {
		reader = loc
	}
	var plan *vsPlan
	var busy bool
	if reader != nil {
		info, err := reader.Info(ctx)
		if err != nil {
			return fmt.Errorf("could not confirm the drive plan: %w", err)
		}
		plan, busy = info.VolSyncPlan, info.VolSyncRunning || info.LiveCutRunning || info.BootHereRunning
	} else {
		plan = a.vsPlanCopy()
		a.volsync.mu.Lock()
		busy = a.volsync.running || a.volsync.verifying || a.volsync.expanding
		a.volsync.mu.Unlock()
		if v := a.livecut.View(); v != nil && v.Running {
			busy = true
		}
	}
	if err := replRehearsalPlan(plan, agent, j.Spec.ID, busy); err != nil {
		return err
	}
	if err := source.rehearseServices(ctx, replRehearsalRequest(j)); err != nil {
		return fmt.Errorf("could not confirm the rehearsal. Check the source job before retrying and update an older source agent: %w", err)
	}
	return nil
}

func replRehearsalPlan(plan *vsPlan, agent, job string, busy bool) error {
	if busy || plan == nil || plan.Native != nil || agent == "" || job == "" || plan.Agent != agent || plan.Job != job || plan.JobUnavailable || strings.TrimSpace(plan.Source) == "" {
		return errors.New("verify the paired drive plan and wait for any transfer to finish before rehearsing")
	}
	data := false
	for _, p := range plan.Pairs {
		if p.State == "running" {
			return errors.New("wait for the drive copy to finish")
		}
		if !p.System && p.Dest != "" {
			data = true
		}
	}
	if !data {
		return errors.New("a final drive rehearsal needs a mapped data drive")
	}
	return nil
}
