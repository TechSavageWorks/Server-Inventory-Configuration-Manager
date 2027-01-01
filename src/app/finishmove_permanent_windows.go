//go:build windows

package main

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"
)

// Finish the move of a moved server that runs from a virtual disk copy
// (rule 346, cutover rehearsal run 3, 2026-12-20). A VHD-boot moved server
// has no files swap to finish: Make it permanent (rule 235) copies its
// Windows onto the computer's own disk and removes the way back. That runs
// in a Target Service, because it uses Windows Recovery and scripts the
// replication agent must never start (rule 35). The moved server is a copy
// of the old server, so it has the old server's agent but no Target Service:
// the console starts one on it with the remembered push account (Set up
// receiver, rule 200), pairs it as a target, and the page opens Make it
// permanent there.

func (a *application) fmOpenPermanent(response http.ResponseWriter, record replAgentRecord, st lmState) {
	if why := fmPermanentRefusal(st); why != "" {
		a.replFail(response, http.StatusConflict, why)
		return
	}
	targets := a.replTargets()
	if targets == nil {
		a.replFail(response, http.StatusInternalServerError, "The target list could not be opened.")
		return
	}
	host := replAgentHost(record.Address)
	if id := fmPermanentTargetFor(targets.List(), host, st.Computer); id != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		targets.RefreshOne(ctx, id)
		cancel()
		for _, row := range targets.List() {
			if row.ID == id && row.Live.Reachable {
				writeJSON(response, http.StatusOK, map[string]any{"ok": true, "targetId": id})
				return
			}
		}
	}
	if !a.beginCriticalOperation() {
		a.replFail(response, http.StatusConflict, "An update is being installed.")
		return
	}
	defer a.endCriticalOperation()
	user, password := "", ""
	if ru, rp, _, ok := replFindRememberedPushAccount(a.vcRememberStore(), host, st.Computer, os.Getenv("COMPUTERNAME")); ok {
		user, password = ru, rp
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	_, _, id, m := a.replPushReceiver(ctx, host, "", user, password, vmReceiverDefaultPort, false)
	if m != nil {
		writeUserError(response, http.StatusBadGateway, m)
		return
	}
	if id == "" {
		a.replFail(response, http.StatusBadGateway, "The moved server's Target Service started, but it could not be added to the target list. Add it under Targets, then open Make it permanent there.")
		return
	}
	a.replLog(st.Computer + ": its Target Service is set up for Make it permanent.")
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "targetId": id})
}

// fmPermanentRefusal says why Make it permanent is not offered from Finish
// the move.
func fmPermanentRefusal(st lmState) string {
	switch {
	case !st.Answering:
		return "Nothing answers at the server's address. Check the moved server (the target) and try again."
	case !st.Moved:
		return "The computer answering is not the moved server, so there is nothing to finish there."
	case st.JobState != replStateCutDone:
		return "The moved server does not show this job as cut over, so the move cannot be finished yet."
	case !st.RunsFromCopy:
		return "The moved server does not run from a virtual disk copy, so Finish the move removes its way back instead."
	}
	return ""
}

// fmPermanentTargetFor finds the target that is the moved server itself: at
// its address, or answering with its computer name.
func fmPermanentTargetFor(rows []replTargetRow, host, computer string) string {
	for _, row := range rows {
		if host != "" && targetHostMatches(row.Address, host) {
			return row.ID
		}
	}
	for _, row := range rows {
		if computer != "" && row.Live.Info != nil && strings.EqualFold(row.Live.Info.Computer, computer) {
			return row.ID
		}
	}
	return ""
}
