//go:build windows

package main

import (
	"io"
	"net/http"
	"time"
)

func (a *application) handleRecoveryBenchmark(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuthorization(w, r) {
		return
	}
	if a.serviceMode || r.Method != http.MethodPost {
		writeUserError(w, http.StatusForbidden, &userMsg{Say: "Open recovery comparisons from a saved job in the Windows console."})
		return
	}
	var q benchRequest
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
	if err != nil || recoveryDecode(raw, &q) != nil || !benchStrings(q.Agent, q.Job) {
		writeUserError(w, http.StatusBadRequest, &userMsg{Say: "Use a valid comparison request for a saved job and a run sheet under 24 MB."})
		return
	}
	v, err := a.readiness().benchAction(q, time.Now().UTC())
	if err != nil {
		writeUserError(w, http.StatusConflict, &userMsg{Say: "The comparison needs review.", Do: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, v)
}
