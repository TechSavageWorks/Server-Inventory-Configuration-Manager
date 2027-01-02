//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

func (a *application) replTargetsLocked() *replTargetConsole {
	if a.repl.targets == nil && a.repl.targetsLoadErr == "" {
		seal := replSeal
		if a.serviceMode {
			seal = vmSealMachine
		}
		tc, err := newReplTargetConsole(filepath.Join(a.update.appDataRoot, "Replication", "targets.json"), seal, replUnseal)
		if err != nil {
			a.repl.targetsLoadErr = err.Error()
			return nil
		}
		a.repl.targets = tc
	}
	return a.repl.targets
}

func (a *application) replTargets() *replTargetConsole {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.replTargetsLocked()
}

func (a *application) sourceLinkForAgent(agentID string) (targetSourceLink, bool) {
	console := a.replConsole()
	if console == nil || strings.TrimSpace(agentID) == "" {
		return targetSourceLink{}, false
	}
	rec, ok := console.Record(strings.TrimSpace(agentID))
	if !ok || rec.key == "" {
		return targetSourceLink{}, false
	}
	return targetSourceLink{
		ID:         rec.ID,
		Name:       rec.Name,
		Address:    rec.Address,
		Thumbprint: rec.Thumbprint,
		Key:        rec.key,
	}, true
}

func (a *application) sourceLinkForSourceHost(host string) (targetSourceLink, bool) {
	console := a.replConsole()
	host = strings.TrimSpace(host)
	if console == nil || host == "" {
		return targetSourceLink{}, false
	}
	rows, _ := console.Rows()
	for _, row := range rows {
		if targetHostMatches(row.Name, host) || targetHostMatches(row.Address, host) || targetHostMatches(row.Live.Computer, host) {
			return a.sourceLinkForAgent(row.ID)
		}
	}
	return targetSourceLink{}, false
}

func (a *application) handleReplTargets(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	a.mu.Lock()
	targets, loadErr := a.replTargetsLocked(), a.repl.targetsLoadErr
	a.mu.Unlock()
	if targets == nil {
		if loadErr == "" {
			loadErr = "The target list could not be opened."
		}
		writeJSON(response, http.StatusInternalServerError, map[string]any{"ok": false, "error": loadErr})
		return
	}
	switch request.Method {
	case http.MethodGet:
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "targets": targets.List()})
	case http.MethodPost:
		var input struct {
			Action     string `json:"action"`
			ID         string `json:"id"`
			Address    string `json:"address"`
			Thumbprint string `json:"thumbprint"`
			Code       string `json:"code"`
			TargetKey  string `json:"targetKey"`
			Name       string `json:"name"`
		}
		if !decodeVMwareRequest(response, request, &input) {
			return
		}
		defer func() { input.Code, input.TargetKey = "", "" }()
		switch input.Action {
		case "add":
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			rec, err := targets.Add(ctx, input.Address, input.Thumbprint, input.Code, strings.TrimSpace(input.TargetKey), input.Name, false)
			if err != nil {
				writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "id": rec.ID, "targets": targets.List()})
		case "remove":
			if err := targets.Remove(strings.TrimSpace(input.ID)); err != nil {
				writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "targets": targets.List()})
		case "refresh":
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if id := strings.TrimSpace(input.ID); id != "" {
				targets.RefreshOne(ctx, id)
			} else {
				targets.Refresh(ctx)
			}
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "targets": targets.List()})
		default:
			writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "Unknown target action."})
		}
	default:
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "GET or POST is required."})
	}
}

func (a *application) targetClientForRequest(targetID string) (replTargetAPI, bool, error) {
	if a == nil || a.serviceMode {
		return nil, false, nil
	}
	targetID = strings.TrimSpace(targetID)
	if targetID != "" {
		targets := a.replTargets()
		if targets == nil {
			return nil, true, errors.New("the paired target list could not be opened")
		}
		client, err := targets.Client(targetID)
		return client, true, err
	}
	if loc, ok := a.localTargetServiceClient(); ok {
		return loc, true, nil
	}
	return nil, false, nil
}

func (a *application) proxyToTarget(response http.ResponseWriter, request *http.Request, subPath string) bool {
	targetID := strings.TrimSpace(request.URL.Query().Get("target"))
	client, useRemote, err := a.targetClientForRequest(targetID)
	if !useRemote {
		return false
	}
	if err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return true
	}
	var body []byte
	stopJob := "" // the cutover that a person stops with this request
	timeout := 30 * time.Second
	if subPath == "volsync" && request.Method == http.MethodGet && request.URL.Query().Get("dests") == "1" {
		timeout = replLayoutTimeout
	}
	if request.Method == http.MethodPost {
		timeout = 10 * time.Minute
		var rErr error
		body, rErr = io.ReadAll(io.LimitReader(request.Body, 2<<20+1))
		if rErr != nil || len(body) > 2<<20 {
			writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "The request could not be read or was too large."})
			return true
		}
		if subPath == "volsync" && len(bytes.TrimSpace(body)) > 0 {
			var fields map[string]any
			if json.Unmarshal(body, &fields) == nil && fields != nil && !strings.HasPrefix(fmt.Sprint(fields["action"]), "review") {
				modified := false
				if lcActionKnown(fmt.Sprint(fields["action"])) {
					// Rule 299: the Target Service records who answered a
					// paused cutover, from this console.
					fields["by"], fields["console"] = signedInAccountName(), a.computerName
					modified = true
					if fields["action"] == lcActStop {
						timeout = 20 * time.Second // the target answers at once or restarts
						stopJob = strings.TrimSpace(fmt.Sprint(fields["job"]))
					}
				}
				if agentVal, ok := fields["agent"].(string); ok && strings.TrimSpace(agentVal) != "" {
					if link, ok := a.sourceLinkForAgent(agentVal); ok {
						fields["sourceLink"] = link
						modified = true
					}
				} else if sourceVal, ok := fields["source"].(string); ok && strings.TrimSpace(sourceVal) != "" {
					if link, ok := a.sourceLinkForSourceHost(sourceVal); ok {
						fields["sourceLink"] = link
						modified = true
					}
				}
				var remotePlan *vsPlan
				pwField, _ := fields["password"].(string)
				needPlan := fields["sourceLink"] == nil || (targetID == "" && pwField == "")
				if needPlan {
					infoCtx, infoCancel := context.WithTimeout(context.Background(), 3*time.Second)
					info, infoErr := client.Info(infoCtx)
					infoCancel()
					if infoErr == nil {
						remotePlan = info.VolSyncPlan
					}
					if remotePlan == nil && targetID == "" {
						remotePlan = a.vsPlanCopy()
					}
				}
				if fields["sourceLink"] == nil && remotePlan != nil {
					if remotePlan.Agent != "" {
						if link, ok := a.sourceLinkForAgent(remotePlan.Agent); ok {
							fields["sourceLink"] = link
							modified = true
						}
					}
					if fields["sourceLink"] == nil && remotePlan.Source != "" {
						if link, ok := a.sourceLinkForSourceHost(remotePlan.Source); ok {
							fields["sourceLink"] = link
							modified = true
						}
					}
				}
				if pwField != "" {
					if store := a.vcRememberStore(); store != nil && store.Enabled() {
						fields["remember"] = true
						modified = true
					}
				} else if targetID == "" && remotePlan != nil && strings.TrimSpace(remotePlan.Source) != "" {
					var healUser, healPW string
					a.volsync.mu.Lock()
					guiPlan := a.vsLoadLocked()
					if strings.TrimSpace(remotePlan.User) != "" && guiPlan != nil && ffSameServer(guiPlan.Source, remotePlan.Source) && strings.EqualFold(strings.TrimSpace(guiPlan.User), strings.TrimSpace(remotePlan.User)) && a.volsync.password != "" {
						healUser, healPW = strings.TrimSpace(remotePlan.User), a.volsync.password
					}
					a.volsync.mu.Unlock()
					if healPW == "" {
						store := a.vcRememberStore()
						if strings.TrimSpace(remotePlan.User) != "" {
							if foundPW, ok := vsFindRememberedPassword(store, remotePlan.Source, remotePlan.User); ok {
								healUser, healPW = strings.TrimSpace(remotePlan.User), foundPW
							}
						} else if foundUser, foundPW, ok := vsFindRememberedAccountForSource(store, remotePlan.Source); ok {
							healUser, healPW = foundUser, foundPW
						}
					}
					if healUser != "" && healPW != "" {
						if curUser, _ := fields["user"].(string); strings.TrimSpace(curUser) == "" {
							fields["user"] = healUser
						}
						fields["password"] = healPW
						fields["remember"] = true
						modified = true
					}
					healPW = ""
				}
				if modified {
					if patched, mErr := json.Marshal(fields); mErr == nil {
						body = patched
					}
				}
			}
		}
	}
	q := request.URL.Query()
	q.Del("target")
	targets := a.replTargets()
	if request.Method == http.MethodGet && targetID != "" && targets != nil {
		if why := targets.awayText(targetID); why != "" {
			writeJSON(response, http.StatusBadGateway, map[string]any{"ok": false, "error": why})
			return true
		}
	}
	parent := context.Background()
	if request.Method == http.MethodGet {
		parent = request.Context()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	status, ct, respBody, pErr := client.Proxy(ctx, request.Method, subPath, q.Encode(), body)
	if targetID != "" && targets != nil && timeout != replLayoutTimeout {
		targets.noteAnswer(targetID, pErr)
	}
	if stopJob != "" {
		a.jobLog(stopJob, "Live cutover: Stop the cutover was chosen here. %s", lcStopHeard(status, respBody, pErr))
	}
	if pErr != nil {
		writeJSON(response, http.StatusBadGateway, map[string]any{"ok": false, "error": "The target service did not answer: " + pErr.Error()})
		return true
	}
	if request.Method == http.MethodPost && status >= 200 && status < 300 && targetID != "" {
		if targets != nil {
			go targets.RefreshOne(context.Background(), targetID)
		}
	}
	if subPath == "failover" && request.Method == http.MethodPost && status >= 200 && status < 300 {
		a.tellJobsOfRemoteTest(body, respBody)
	}
	if subPath == "failover" && status >= 200 && status < 300 && targetID != "" && targets != nil {
		for _, row := range targets.List() {
			if row.ID == targetID {
				a.vrRemoteFailovers(targetID, row.Thumbprint, respBody)
			}
		}
	}
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	response.Header().Set("Content-Type", ct)
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	_, _ = response.Write(respBody)
	return true
}

// lcTargetHoldsPlan says whether the paired Target Service targetID holds
// the job's bound drive plan (rule 337): asked just now, or as last read.
func (a *application) lcTargetHoldsPlan(ctx context.Context, targetID, agentID, jobID string) bool {
	targets := a.replTargets()
	targetID = strings.TrimSpace(targetID)
	if targets == nil || targetID == "" || jobID == "" {
		return false
	}
	for _, row := range targets.List() {
		if row.ID != targetID {
			continue
		}
		if client, err := targets.Client(row.ID); err == nil {
			if info, err := client.Info(ctx); err == nil {
				return volSyncPlanMatchesJob(info.VolSyncPlan, agentID, jobID)
			}
		}
		return row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, agentID, jobID)
	}
	return false
}

// lcAgentAloneWhyNot says why the old server's agent must not cut a job over
// by itself, or "" (rule 382). It stops the server's services and marks the
// job cut over, but only the computer that holds the job's drive plan makes
// the last copy of the drives and takes over.
func (a *application) lcAgentAloneWhyNot(ctx context.Context, targetID, agentID string, spec replJobSpec) string {
	if a.lcBoundPlan(agentID, spec.ID) != nil {
		return lcHoldsDrives("this computer")
	}
	link := spec.Receiver
	if targets := a.replTargets(); targets != nil {
		why := targets.agentAloneWhyNot(ctx, strings.TrimSpace(targetID), agentID, spec.ID, link.Address, link.Thumbprint, func(ctx context.Context, id string) (replTargetInfo, error) {
			client, err := targets.Client(id)
			if err != nil {
				return replTargetInfo{}, err
			}
			return client.Info(ctx)
		})
		if why != "" {
			return why
		}
	}
	if loc, ok := a.localTargetServiceClient(); ok && loc.thumbprint == vmNormalizeThumbprint(link.Thumbprint) {
		ctx, cancel := context.WithTimeout(ctx, lcPlanAsk)
		defer cancel()
		info, err := loc.Info(ctx)
		return lcPlanWhyNot("the Target Service on this computer", info, err, agentID, spec.ID)
	}
	return ""
}

func (a *application) watchRemoteLiveCutDNS(targetID, agentID, jobID string) {
	targets := a.replTargets()
	if targets == nil || targetID == "" {
		return
	}
	deadline := time.Now().Add(30 * time.Minute)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		closing := a.closing
		a.mu.Unlock()
		if closing {
			return
		}
		client, err := targets.Client(targetID)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		info, err := client.Info(ctx)
		cancel()
		if err == nil && !info.LiveCutRunning {
			if info.LiveCut != nil && info.LiveCut.Done && info.LiveCut.Error == "" && info.LiveCut.Job == jobID {
				summary, dnsErr := a.jdAtCutover(agentID, jobID, "")
				if dnsErr != "" {
					a.vmwareLog("Remote live cutover DNS step for job %s: %s", jobID, dnsErr)
				} else if summary != "" {
					a.vmwareLog("Remote live cutover DNS step for job %s: %s", jobID, summary)
				}
			}
			return
		}
		time.Sleep(3 * time.Second)
	}
}

// lcMovedAnswers closes the cutovers that this console still shows as running
// once their moved server answers, and does the DNS step it would have done
// on the target's last report (rule 446).
func (a *application) lcMovedAnswers(agentID string, movedFor []string, at, booted time.Time) {
	targets := a.replTargets()
	if targets == nil {
		return
	}
	for _, v := range targets.CloseMoved(agentID, movedFor, at, booted) {
		a.vmwareLog("Live cutover of job %s: the target's last report did not arrive, but the moved server answers. The cutover is finished.", v.Job)
		store := a.jobDNS()
		if store == nil {
			continue
		}
		entry := store.Get(agentID, v.Job)
		if entry == nil {
			continue
		}
		apply, wait := lcMovedDNS(v, entry.Settings.Enabled, entry.Status, time.Now())
		if wait != "" {
			store.Change(agentID, v.Job, func(s *jdStatus) { s.State, s.Message, s.At = cxWaiting, wait, time.Now().UTC() })
			a.vmwareLog("Live cutover DNS step for job %s: %s", v.Job, wait)
		}
		if apply {
			go func(job string) {
				state, detail := a.jdAtCutover(agentID, job, "")
				a.vmwareLog("Live cutover DNS step for job %s: %s %s", job, state, detail)
			}(v.Job)
		}
	}
}

func (a *application) watchTargetClientLiveCutDNS(client replTargetAPI, agentID, jobID string) {
	if client == nil {
		return
	}
	deadline := time.Now().Add(30 * time.Minute)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		closing := a.closing
		a.mu.Unlock()
		if closing {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		info, err := client.Info(ctx)
		cancel()
		if err == nil && !info.LiveCutRunning {
			if info.LiveCut != nil && info.LiveCut.Done && info.LiveCut.Error == "" && info.LiveCut.Job == jobID {
				summary, dnsErr := a.jdAtCutover(agentID, jobID, "")
				if dnsErr != "" {
					a.vmwareLog("Live cutover DNS step for job %s: %s", jobID, dnsErr)
				} else if summary != "" {
					a.vmwareLog("Live cutover DNS step for job %s: %s", jobID, summary)
				}
			}
			return
		}
		time.Sleep(3 * time.Second)
	}
}
