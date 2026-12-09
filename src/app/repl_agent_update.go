package main

import (
	"strings"
	"time"
)

// Agents this console paired are brought up to the console's own version by
// themselves (2026-12-09, PCRODBROCNEW: a 3.5.30 agent never reopened a copy
// the 3.5.35 receiver had dropped, so C: failed every round until its agent
// was updated). The update is the ordinary PowerShell remoting push (rule
// 123) with this computer's own Windows sign-in; it keeps the agent's port,
// jobs and copies and pairs it with this console again. A push that fails is
// tried again after replAgentUpdateRetry, and the agent's row says why with
// an Update agent button that takes another account.

const replAgentUpdateRetry = 30 * time.Minute

// replAgentUpdateState is what the console remembers about automatic
// updates while it runs (nothing is saved).
type replAgentUpdateState struct {
	Tried map[string]time.Time `json:"-"`
	// Errors and Running are shown on the agent's row.
	Errors  map[string]string `json:"errors,omitempty"`
	Running string            `json:"running,omitempty"`
}

// replAgentOlder reports whether an agent of version has an update in this
// console's version.
func replAgentOlder(version, console string) bool {
	version = strings.TrimSpace(version)
	if version == "" || strings.TrimSpace(console) == "" {
		return false
	}
	order, err := compareVersions(version, console)
	return err == nil && order < 0
}

// replAgentUpdateWhy says why an agent is not updated by itself now ("" when
// it may be).
func replAgentUpdateWhy(row replAgentRow, console string) string {
	if !row.Live.Reachable {
		return "the agent does not answer"
	}
	if !replAgentOlder(row.Live.Version, console) {
		return "the agent is current"
	}
	if strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux") {
		return "Linux agents are updated over SSH with their account"
	}
	for _, job := range row.Live.Jobs {
		if job.Status.State == replStateCutover {
			return "a job is cutting over"
		}
		// Restarting the agent ends its running round and any shadow copy
		// a drive copy reads through it, so the round starts again and the
		// drive copy waits (James, 2026-12-09): update between rounds.
		if job.Status.State == replStateSyncing {
			return "a job is copying; it updates once the round ends"
		}
	}
	return ""
}

// replAgentUpdateNext picks the next agent to update, or "".
func replAgentUpdateNext(rows []replAgentRow, console string, state *replAgentUpdateState, now time.Time) (replAgentRow, bool) {
	for _, row := range rows {
		if replAgentUpdateWhy(row, console) != "" {
			continue
		}
		if at, ok := state.Tried[row.ID+"|"+row.Live.Version]; ok && now.Sub(at) < replAgentUpdateRetry {
			continue
		}
		return row, true
	}
	return replAgentRow{}, false
}

// replAgentHost is the computer name of an agent's address, without its port.
func replAgentHost(address string) string {
	address = strings.TrimSpace(address)
	if strings.HasPrefix(address, "[") {
		if end := strings.Index(address, "]"); end > 0 {
			return address[1:end]
		}
	}
	if i := strings.LastIndex(address, ":"); i > 0 && strings.Count(address, ":") == 1 {
		return address[:i]
	}
	return address
}

// replRegisterPortFrom is the port of an agent's address, or the default.
func replRegisterPortFrom(address string) int {
	address = strings.TrimSpace(address)
	if i := strings.LastIndex(address, ":"); i > 0 && !strings.HasSuffix(address, "]") {
		port := 0
		for _, c := range address[i+1:] {
			if c < '0' || c > '9' {
				return replAgentPort
			}
			port = port*10 + int(c-'0')
		}
		if port >= 1024 && port <= 65535 {
			return port
		}
	}
	return replAgentPort
}

// replLocalSignInText explains why the automatic update did not run when the
// application is signed in with a local account of this computer: another
// computer does not know that account, so a push with it always fails.
const replLocalSignInText = "this computer is signed in with a local account, which the server does not know. Press Update agent and choose A different account with a domain administrator"

// replSignInIsLocal is true when the Windows account running the application
// belongs to this computer itself (USERDOMAIN is the computer's own name).
func replSignInIsLocal(domain, computer string) bool {
	domain, computer = strings.TrimSpace(domain), strings.TrimSpace(computer)
	return domain != "" && strings.EqualFold(domain, computer)
}
