//go:build windows

package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// waitForProcessExit waits up to limit for the copy that asked for
// Restart as administrator to close (elevate.go).
func waitForProcessExit(pid uint32, limit time.Duration) {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)
	_, _ = windows.WaitForSingleObject(handle, uint32(limit/time.Millisecond))
}

// handleRestartAdmin starts this program again as administrator and closes
// this copy once Windows started it. It refuses while anything that keeps
// the application from closing runs, and changes nothing when the person
// answers No at Windows' prompt.
func (a *application) handleRestartAdmin(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "POST is required."})
		return
	}
	if a.admin {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "already": true})
		return
	}
	if reason := a.closeRefusal(); reason != "" {
		writeJSON(response, http.StatusConflict, map[string]any{"ok": false, "error": strings.Replace(reason, "cannot close", "cannot restart as administrator", 1)})
		return
	}
	args := []string{elevateWaitArg, fmt.Sprint(os.Getpid())}
	a.mu.Lock()
	a.elevationPending = true
	a.mu.Unlock()
	code, err := relaunchElevatedWith(strings.Join(args, " "))
	a.mu.Lock()
	a.elevationPending = false
	a.lastClientActivity = time.Now()
	a.mu.Unlock()
	if err != nil {
		writeJSON(response, http.StatusConflict, map[string]any{"ok": false, "error": elevateRefusedText(code, err)})
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	go func() {
		time.Sleep(300 * time.Millisecond)
		a.stopServer()
	}()
}
