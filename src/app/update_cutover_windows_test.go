//go:build windows

package main

import (
	"testing"
	"time"
)

// Rule 686, lab finding 388: pressing Install and restart is refused, and the
// window says why before anyone presses, while a server is cut over.
func TestInstallAndRestartWaitsForAServersCutover(t *testing.T) {
	live := &replAgentLive{Reachable: true, Jobs: []replJobView{{Status: replJobStatus{State: replStateSyncing}}}}
	a := &application{}
	a.repl.console = &replConsole{live: map[string]*replAgentLive{"a": live}}
	if why := a.installServerReason(); why != "" {
		t.Fatalf("a copy round holds the update back: %s", why)
	}
	live.Jobs[0].Status.CutoverAsked = time.Now() // "Preparing the cutover"
	if why := a.installServerReason(); why != installCutoverText {
		t.Fatalf("a cutover that is prepared: %q", why)
	}
	live.Jobs[0].Status.CutoverAsked = time.Time{}
	live.Jobs[0].Status.State = replStateCutover
	if why := a.installServerReason(); why != installCutoverText {
		t.Fatalf("the agent's cutover: %q", why)
	}
	if err := a.installReadyUpdate(); err == nil || err.Error() != installCutoverText {
		t.Fatalf("the update was installed during a cutover: %v", err)
	}
	a.mu.Lock()
	state := a.updateSnapshotLocked(installCutoverText)
	a.mu.Unlock()
	if state.InstallBlocked != installCutoverText {
		t.Fatalf("the window does not say it: %q", state.InstallBlocked)
	}
	live.Jobs[0].Status.State = replStateCutDone
	a.livecut.view = &lcView{Running: true}
	if why := a.installServerReason(); why != installCutoverText {
		t.Fatalf("this application's own live cutover: %q", why)
	}
}
