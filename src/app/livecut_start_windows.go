//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// startJobTakeover starts the whole cutover of a live server move where the
// job's drive plan is: on a paired target, in this computer's Target Service
// or in this window (rules 382 and 384). started is false, without an error,
// when nobody holds one: then the old server's agent cuts the job over. The
// Cut over window and the bulk Cut over both use it. status is the HTTP
// status for an error, target the paired target that runs it. With a time
// (at) the holder keeps it and starts the cutover then (rule 386).
func (a *application) startJobTakeover(ctx context.Context, client replAgentAPI, agent string, spec replJobSpec, targetID, verify string, offStayed bool, at ...time.Time) (started bool, target string, status int, err error) {
	targetID = strings.TrimSpace(targetID)
	start := func(on replTargetAPI, silent, refused string) (int, error) {
		req := targetLiveCutRequest{Agent: agent, Job: spec.ID, FinalVerify: verify, OffStayed: offStayed}
		if len(at) > 0 {
			req.Action, req.At = lcActSchedule, &at[0]
		}
		if link, ok := a.sourceLinkForAgent(agent); ok {
			req.SourceLink = &link
			defer func() { req.SourceLink.Key = "" }()
		}
		code, body, err := on.StartLiveCutover(ctx, req)
		if err != nil {
			return http.StatusBadGateway, errors.New(silent + err.Error())
		}
		if code < 200 || code >= 300 {
			var problem struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(body, &problem)
			if len(at) > 0 && problem.Error == "Unknown action." {
				problem.Error = "The target runs an older version, which cannot cut over at a set time. Update the target first, or cut over now."
			}
			return code, errors.New(firstNonEmpty(problem.Error, refused))
		}
		return http.StatusOK, nil
	}
	dns := a.jobDNS().Get(agent, spec.ID)
	// A timed cutover is watched from lcTimeTick, also after a restart.
	watchDNS := dns != nil && dns.Settings.Enabled && len(at) == 0

	if targets := a.replTargets(); targets != nil {
		owns := func(row replTargetRow) bool {
			return row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, agent, spec.ID)
		}
		var row replTargetRow
		found := false
		if targetID != "" {
			for _, r := range targets.List() {
				if r.ID == targetID {
					row, found = r, true
				}
			}
			if !found {
				return false, "", http.StatusBadRequest, errors.New("That target service is not listed.")
			}
		} else if r, ok := targets.FindByReceiver(spec.Receiver.Address, spec.Receiver.Thumbprint); ok && owns(r) {
			row, found = r, true
		} else {
			for _, r := range targets.List() {
				if !found && owns(r) {
					row, found = r, true
				}
			}
		}
		if found {
			on, err := targets.Client(row.ID)
			if err != nil {
				return false, "", http.StatusConflict, err
			}
			holds := owns(row)
			if !holds && targetID != "" {
				if info, err := on.Info(ctx); err == nil {
					holds = volSyncPlanMatchesJob(info.VolSyncPlan, agent, spec.ID)
				}
			}
			if holds || spec.FilesOnly {
				if status, err := start(on, "The target service did not start the cutover: ", "The target service refused the cutover."); err != nil {
					return false, "", status, err
				}
				go targets.RefreshOne(context.Background(), row.ID)
				if watchDNS {
					go a.watchRemoteLiveCutDNS(row.ID, agent, spec.ID)
				}
				return true, row.ID, http.StatusOK, nil
			}
		}
	}
	if targetID == "" {
		if on, ok := a.localTargetServiceClient(); ok {
			if info, err := on.Info(ctx); err == nil && volSyncPlanMatchesJob(info.VolSyncPlan, agent, spec.ID) {
				if status, err := start(on, "The local receiver service did not start the cutover: ", "The local receiver service refused the cutover."); err != nil {
					return false, "", status, err
				}
				if watchDNS {
					go a.watchTargetClientLiveCutDNS(on, agent, spec.ID)
				}
				return true, "", http.StatusOK, nil
			}
		}
	}
	// The cutover runs in this window (livecut_windows.go), the job's final
	// round first.
	if plan := a.lcBoundPlan(agent, spec.ID); plan != nil {
		if len(at) > 0 {
			if err := a.lcTimeSet(agent, spec.ID, plan, at[0], verify); err != nil {
				return false, "", http.StatusConflict, err
			}
			return true, "", http.StatusOK, nil
		}
		if err := a.startLiveCutover(client, agent, spec.ID, plan, false, offStayed, verify); err != nil {
			return false, "", http.StatusConflict, err
		}
		return true, "", http.StatusOK, nil
	}
	return false, "", http.StatusOK, nil
}
