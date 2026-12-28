//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// handleReplFinishMove is Finish the move from any console (rule 310):
//
//	state   who answers at the server's address and the job's finish status;
//	finish  asks the moved server's agent to remove the way back (the dialog
//	        needs its tick box: it cannot be undone);
//	after   turns the timed finish on (days > 0) or off (0).
func (a *application) handleReplFinishMove(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Agent     string `json:"agent"`
		Job       string `json:"job"`
		Action    string `json:"action"`
		Confirmed bool   `json:"confirmed"`
		Days      int    `json:"days"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	record, ok := console.Record(input.Agent)
	if !ok {
		a.replFail(response, http.StatusBadRequest, "That server is not in this console's list.")
		return
	}
	client, err := console.Client(record.ID)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 60*time.Second)
	defer cancel()
	st := lmReadState(ctx, client, input.Job)
	if input.Action == "permanent" {
		// Rule 346: a moved server that runs from a copy.
		a.fmOpenPermanent(response, record, st)
		return
	}
	if input.Action != "state" {
		if why := fmConsoleRefusal(input.Action, input.Confirmed, input.Days, st); why != "" {
			a.replFail(response, http.StatusConflict, why)
			return
		}
		action := fmActFinish
		if input.Action == "after" {
			action = fmt.Sprintf("%s%d", fmActAfterPref, input.Days)
		}
		if err := client.Action(ctx, input.Job, action); err != nil {
			if strings.Contains(err.Error(), "unknown action") {
				err = errors.New("the moved server's agent is older than this console. Update its agent, then try again")
			}
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		a.replLog(fmt.Sprintf("Finish the move of %s on %s: %s.", input.Job, record.Name, action))
		console.RefreshOne(context.Background(), record.ID)
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "state": st, "finish": fmReadFinish(ctx, client, input.Job)})
}

// fmReadFinish is the job's finish status on the answering agent.
func fmReadFinish(ctx context.Context, client replAgentAPI, job string) *fmStatus {
	jctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	jobs, err := client.Jobs(jctx)
	if err != nil {
		return nil
	}
	for _, j := range jobs.Jobs {
		if j.Spec.ID == job {
			return j.Status.MoveFinish
		}
	}
	return nil
}
