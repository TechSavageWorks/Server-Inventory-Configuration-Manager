//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// jobLogs is this application's per-job log store (rule 300).
func (a *application) jobLogs() *jobLogStore {
	return jobLogFor(a.update.appDataRoot)
}

// jlNotePlanLocked records which job this computer's drive copies belong
// to. Caller holds a.volsync.mu.
func (a *application) jlNotePlanLocked() {
	job := ""
	if a.volsync.plan != nil {
		job = a.volsync.plan.Job
	}
	a.jobLogs().SetPlanJob(job)
}

// jobLog writes a line to the shared log and to a job's own log.
func (a *application) jobLog(job, format string, values ...any) {
	msg := fmt.Sprintf(format, values...)
	a.vmwareLog("%s", msg)
	a.jobLogs().Append(job, uiLogStamp(time.Now())+" "+msg)
}

// vsLog is vmwareLog for the drive copies, the live cutover and the checks
// after the final copy: the line also goes to the log of the job the drive
// copies here belong to, so the job's Show log has it.
func (a *application) vsLog(format string, values ...any) {
	store := a.jobLogs()
	a.jobLog(store.PlanJob(), format, values...)
}

// jlTargetLines reads a paired Target Service's lines of the job: the
// target whose drive-copy plan or live cutover is the job's. found is
// false when no paired target holds the job; problem says why its lines
// could not be read.
func (a *application) jlTargetLines(ctx context.Context, job string) (lines []string, name string, found bool, problem string) {
	targets := a.replTargets()
	if targets == nil {
		return nil, "", false, ""
	}
	for _, row := range targets.List() {
		info := row.Live.Info
		if info == nil {
			continue
		}
		holds := (info.VolSyncPlan != nil && info.VolSyncPlan.Job == job) || (info.LiveCut != nil && info.LiveCut.Job == job)
		if !holds || strings.EqualFold(info.Computer, a.computerName) {
			continue
		}
		name = vmNonEmpty(row.Name, info.Computer)
		client, err := targets.Client(row.ID)
		if err != nil {
			return nil, name, true, err.Error()
		}
		tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		status, _, body, err := client.Proxy(tctx, http.MethodGet, "joblog", "job="+url.QueryEscape(job), nil)
		cancel()
		if err != nil {
			return nil, name, true, err.Error()
		}
		if status == http.StatusNotFound {
			return nil, name, true, "its version keeps no log per job; update it"
		}
		var answer struct {
			Lines []string `json:"lines"`
			Error string   `json:"error"`
		}
		if json.Unmarshal(body, &answer) != nil || status < 200 || status >= 300 {
			return nil, name, true, vmNonEmpty(answer.Error, fmt.Sprintf("HTTP %d", status))
		}
		return answer.Lines, name, true, ""
	}
	return nil, "", false, ""
}

// jlJobLog is the answer of the job's Show log: the old server's lines,
// the target side's and this computer's, merged in time order (rule 300).
func (a *application) jlJobLog(ctx context.Context, job string, agent []string, agentErr error) map[string]any {
	store := a.jobLogs()
	local := store.Tail(job, jlMaxLines)
	localLabel := jlThisComputer
	if store.PlanJob() == job {
		// The drive copies of this job run here: this computer is the
		// target server.
		localLabel = jlTargetServer
	}
	sources := []jlSource{{Label: jlOldServer, Lines: agent}}
	var notes []string
	if agentErr != nil {
		notes = append(notes, "The old server's lines could not be read: "+agentErr.Error()+". The lines below come from this side only.")
	}
	if localLabel == jlThisComputer {
		lines, name, found, problem := a.jlTargetLines(ctx, job)
		switch {
		case found && problem != "":
			notes = append(notes, "The target server's lines ("+name+") could not be read: "+problem+".")
		case found:
			sources = append(sources, jlSource{Label: jlTargetServer, Lines: lines})
		}
	}
	sources = append(sources, jlSource{Label: localLabel, Lines: local})
	answer := map[string]any{"ok": true, "lines": jlMerge(sources, jlMaxLines, nil, uiLogStamp), "merged": true}
	if localLabel == jlTargetServer {
		answer["targetHere"] = true
	}
	if len(notes) > 0 {
		answer["notes"] = notes
	}
	return answer
}
