package main

import (
	"bytes"
	"context"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (a *application) trustedServers() *trustKeeper {
	a.trustOnce.Do(func() {
		a.trust = &trustKeeper{path: filepath.Join(a.update.appDataRoot, "Settings", "trusted-servers.json"), run: a.runTrustScript}
	})
	return a.trust
}

func (a *application) runTrustScript(name string, add bool) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-Command", trustScript(name, add))
	var out bytes.Buffer
	runErr := a.runEngineProcess(command, func(line string) { out.WriteString(line + "\n") }, func(*exec.Cmd) {})
	changed, err := trustReply(out.String())
	if err != nil && runErr != nil && !strings.Contains(out.String(), "TRUST ") {
		err = runErr
	}
	return changed, err
}

// restoreTrustedServers runs at the start and when the application closes.
func (a *application) restoreTrustedServers() {
	k := a.trustedServers()
	k.mu.Lock()
	any := len(k.readLocked()) > 0
	k.mu.Unlock()
	if !any || !isAdministrator() {
		return
	}
	removed, err := k.Restore()
	if len(removed) > 0 {
		a.replLog("Took " + strings.Join(removed, ", ") + " off this computer's WinRM trusted computers again.")
	}
	if err != nil {
		a.replLog("A server could not be taken off this computer's WinRM trusted computers: " + err.Error() + " It is tried again at the next start.")
	}
}

func (a *application) handleTrustServer(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Server string `json:"server"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	name, err := trustName(input.Server)
	if err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]any{"error": err.Error() + "."})
		return
	}
	if !isAdministrator() {
		writeJSON(response, http.StatusForbidden, map[string]any{"error": "This needs administrator rights on this computer. Run the application as administrator, then try again."})
		return
	}
	if err := nameNotFound(name); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := a.trustedServers().Add(name); err != nil {
		writeJSON(response, http.StatusConflict, map[string]any{"error": "Windows did not take the change: " + err.Error()})
		return
	}
	a.replLog("Allowed a sign-in to " + name + ", which is outside a domain: added it to this computer's WinRM trusted computers until the application closes.")
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "message": "This computer may sign in to " + name + " until the application closes. Try again now."})
}
