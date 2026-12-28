package main

import (
	"net"
	"strings"
	"time"
)

// replAgentIsHere reports whether an agent's address is this computer itself.
// Its service is then started directly: a sign-in over the network would need
// an account the console may not have, and a computer in no domain refuses it
// (rule 519).
func replAgentIsHere(host, computer string, addresses []string) bool {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() {
			return true
		}
		for _, address := range addresses {
			if own := net.ParseIP(address); own != nil && own.Equal(ip) {
				return true
			}
		}
		return false
	}
	return strings.EqualFold(host, "localhost") || ffSameServer(host, computer)
}

// replAgentSilentEvery is how often the console checks whether the server of
// an agent that gives no answer at all is up.
const replAgentSilentEvery = 30 * time.Minute

// replAgentSilentNext picks a Windows agent that stopped answering without a
// refusal. Windows Firewall drops connections to a port that nobody listens
// on, so a stopped agent usually looks like a server that is off. The console
// then checks whether the server itself answers.
func replAgentSilentNext(rows []replAgentRow, state *replAgentUpdateState, now time.Time) (replAgentRow, bool) {
	for _, row := range rows {
		// It answered after the last try, so this is a new stop: no long wait.
		if at, ok := state.Tried[row.ID+"|silent"]; ok && row.Live.LastContact.After(at) {
			delete(state.Tried, row.ID+"|silent")
		}
		if at, ok := state.Tried[row.ID+"|start"]; ok && row.Live.LastContact.After(at) {
			// The last start worked, so its wait is over too (rule 535).
			delete(state.Tried, row.ID+"|start")
		}
		if row.Live.Reachable || strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux") || (len(row.Live.Jobs) == 0 && !row.Pushed) {
			continue
		}
		text := strings.ToLower(row.Live.Error)
		if !strings.Contains(text, "timeout") && !strings.Contains(text, "deadline exceeded") && !strings.Contains(text, "did not properly respond") {
			continue
		}
		if row.Live.LastContact.IsZero() || now.Sub(row.Live.LastContact) < replAgentStartAfter {
			continue
		}
		if at, ok := state.Tried[row.ID+"|silent"]; ok && now.Sub(at) < replAgentSilentEvery {
			continue
		}
		if at, ok := state.Tried[row.ID+"|start"]; ok && now.Sub(at) < replAgentStartEvery {
			// It cannot be started yet. Asked now, the next look would only
			// come after replAgentSilentEvery.
			continue
		}
		return row, true
	}
	return replAgentRow{}, false
}

// replServerAnswers reports whether a server takes connections for PowerShell
// remoting, which the start of its agent uses.
func replServerAnswers(host string) bool {
	for _, port := range []string{"5985", "5986"} {
		if conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second); err == nil {
			conn.Close()
			return true
		}
	}
	return false
}

// replNamedLine puts the server's name in place of its address at the start
// of a log line: an agent on the application's own computer is at 127.0.0.1.
func replNamedLine(line, host, name string) string {
	if name == "" || !strings.HasPrefix(line, host+": ") {
		return line
	}
	return name + strings.TrimPrefix(line, host)
}
