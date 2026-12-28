package main

import (
	"context"
	"net/http"
	"time"
)

// handleReplFindAgents sends one agent find request to each adapter's
// broadcast address, or to the one computer typed, and lists the agents
// that answer (rule 202). It changes nothing anywhere.
func (a *application) handleReplFindAgents(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Host string `json:"host"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	targets, err := agentFindTargets(input.Host)
	if err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	found, err := findAgents(ctx, targets, 1500*time.Millisecond)
	if err != nil && len(found) == 0 {
		writeJSON(response, http.StatusBadGateway, map[string]any{"ok": false, "error": "The search could not be sent: " + err.Error()})
		return
	}
	known := map[string]string{}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console != nil {
		known = console.KnownThumbprints()
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "agents": agentFoundList(found, known)})
}
