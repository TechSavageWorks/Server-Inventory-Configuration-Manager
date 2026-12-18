//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

func (a *application) trialReaderFor(q trialRequest) (trialReader, error) {
	var zero trialReader
	console := a.replConsole()
	if console == nil || a.serviceMode {
		return zero, errors.New("open a paired job in the signed-in Windows console")
	}
	record, ok := console.Record(q.Agent)
	if !ok {
		return zero, errors.New("the original source is no longer paired")
	}
	pin := vmNormalizeThumbprint(record.Thumbprint)
	source, err := console.Client(q.Agent)
	if err != nil {
		return zero, err
	}
	target, use, err := a.targetClientForRequest(q.Target)
	if err != nil || !use || target == nil {
		return zero, errors.New("connect the paired Windows Target Service")
	}
	control, err := a.nativeConsoleControl(nativeRequest{Agent: q.Agent, Job: q.Job, Target: q.Target})
	if err != nil {
		return zero, err
	}
	return trialReader{
		now:  trialClock,
		read: control.read,
		pair: func(ctx context.Context) (trialPair, error) {
			var pair trialPair
			h, err := source.Hello(ctx)
			if err != nil {
				return pair, errors.New("the source agent could not confirm its identity and version")
			}
			info, err := target.Info(ctx)
			if err != nil || !info.OK {
				return pair, errors.New("the Target Service could not confirm its identity and version")
			}
			current, ok := console.Record(q.Agent)
			if !ok || vmNormalizeThumbprint(current.Thumbprint) != pin {
				return pair, errors.New("the paired source changed during this check")
			}
			return trialPair{Source: h.Computer, Target: info.Computer, ConsoleVersion: appVersion, SourceVersion: h.Version,
				TargetVersion: info.Version, SourcePin: pin}, nil
		},
		status: func(ctx context.Context, p nativePlan, drives *vsPlan) (nativeObservation, error) {
			// Read the current saved identity only. Never accept a provider
			// command, database name, path or plan from the browser.
			return control.check(ctx, p, drives, false)
		},
	}, nil
}

func (a *application) handleRecoveryTrial(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuthorization(w, r) {
		return
	}
	if r.Method != http.MethodPost || a.serviceMode {
		writeUserError(w, http.StatusForbidden, &userMsg{Say: "Open recovery tests from a job in the Windows console."})
		return
	}
	var q trialRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || !trialText(q.Agent) || !trialText(q.Job) {
		writeUserError(w, http.StatusBadRequest, &userMsg{Say: "Check the job and recovery test fields. Use short report references and test IDs."})
		return
	}
	reader := trialReader{now: trialClock}
	if q.Action == "begin" || q.Action == "finish" {
		if !isAdministrator() {
			writeUserError(w, http.StatusForbidden, &userMsg{Say: "Open the console as an administrator to read both servers and the provider."})
			return
		}
		var err error
		if reader, err = a.trialReaderFor(q); err != nil {
			writeUserError(w, http.StatusConflict, &userMsg{Say: "The starting or ending state could not be checked.", Do: err.Error()})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	view, err := a.readiness().trialAction(ctx, q, reader)
	if err != nil {
		writeUserError(w, http.StatusConflict, &userMsg{Say: "The recovery test needs review.", Do: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, view)
}
