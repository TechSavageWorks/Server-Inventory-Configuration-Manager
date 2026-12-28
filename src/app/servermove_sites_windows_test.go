//go:build windows

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Copy again keeps the list of sites this move stopped on the old server, so
// they can be started again (rule 555).
func TestCopyAgainKeepsTheStoppedSites(t *testing.T) {
	root := t.TempDir()
	// A file where the engine's folder goes ends the read before any session.
	if err := os.WriteFile(filepath.Join(root, "Runtime"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	found := &smDiscovery{Computer: "OLD01"}
	found.Features = append(found.Features, struct {
		Name        string `json:"name"`
		DisplayName string `json:"displayName"`
	}{"Web-Server", "Web Server"})
	a := &application{token: "sites-test", computerName: "SAMPLE", admin: true, update: updateRuntime{appDataRoot: root}}
	a.serverMove = smRuntime{status: "ready", old: "OLD01", new: "NEW01", discovery: found, stoppedSites: []string{"Default Web Site", "Shop"}}
	request := httptest.NewRequest(http.MethodPost, "/api/servermove/read", strings.NewReader(`{"old":"OLD01","new":"NEW01","selection":{"features":["Web-Server"]}}`))
	request.Header.Set("X-App-Token", "sites-test")
	response := httptest.NewRecorder()
	a.handleServerMoveRead(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
	for i := 0; i < 100; i++ {
		a.mu.Lock()
		view, busy := a.serverMoveSnapshotLocked(), a.criticalOperations > 0
		a.mu.Unlock()
		if len(view.StoppedSites) != 2 {
			t.Fatalf("the stopped sites are gone: %+v", view)
		}
		if !busy {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the read did not end")
}

// A move whose old sites stay off can be finished once that is confirmed, and
// its plan keeps how it ended (rule 555).
func TestFinishAMoveWithStoppedSites(t *testing.T) {
	for restored, want := range map[string]string{"now": asFinished, "before": asFinished, "": asPaused} {
		a := &application{token: "sites-test", computerName: "SAMPLE", update: updateRuntime{appDataRoot: t.TempDir()}}
		a.serverMove = smRuntime{status: "ready", old: "OLD01", new: "NEW01", newIsHere: true, stoppedSites: []string{"Shop"}, readAt: time.Now().Add(-time.Minute)}
		switch done := (asMoveRestore{Status: "succeeded", Message: "Done.", Ended: time.Now()}); restored {
		case "now":
			a.serverMove.restored = done
		case "before":
			a.serverMove.restoredBefore = done
		}
		// A file where the engine's folder goes: nothing is cleaned over the network.
		if err := os.WriteFile(filepath.Join(a.update.appDataRoot, "Runtime"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		groups := a.planGroupsLocked()
		g, err := groups.Create("Plan", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := groups.Assign([]string{"task:servermove"}, g.ID); err != nil {
			t.Fatal(err)
		}
		groups.mu.Lock()
		groups.data.Since = map[string]time.Time{"task:servermove": time.Now().Add(-time.Hour)}
		groups.mu.Unlock()
		finish := func(body string) int {
			request := httptest.NewRequest(http.MethodPost, "/api/servermove/forget", strings.NewReader(body))
			request.Header.Set("X-App-Token", "sites-test")
			response := httptest.NewRecorder()
			a.handleServerMoveForget(response, request)
			return response.Code
		}
		if code := finish(""); code != http.StatusConflict || len(a.serverMove.stoppedSites) != 1 {
			t.Fatal(code)
		}
		if code := finish(`{"sitesStayOff":true}`); code != http.StatusOK || a.serverMove.status != "" {
			t.Fatal(code)
		}
		past := groups.Snapshot().Past
		if len(past) != 1 || past[0].Name != "OLD01" || past[0].State != want {
			t.Fatalf("%q: %+v", restored, past)
		}
	}
}
