package main

import (
	"context"
	"net"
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
	// Waiting holds updates asked for by hand while a job of that agent
	// copied (James, 2026-12-09: a manual Update agent restarted C:'s
	// round). They run once the round ends, with the account given then.
	Waiting map[string]replDeferredUpdate `json:"waiting,omitempty"`
}

// replDeferredUpdate is one update that waits for a round to end. The
// password stays in memory only and never reaches the page.
type replDeferredUpdate struct {
	Host          string    `json:"host"`
	User          string    `json:"user,omitempty"`
	Password      string    `json:"-"`
	Port          int       `json:"port"`
	Remember      bool      `json:"-"`
	Typed         bool      `json:"-"`
	AgentComputer string    `json:"-"`
	At            time.Time `json:"at"`
}

// replAgentComputer returns the agent's reported computer name for matching
// drive-copy plans when the agent was added by IP address.
func replAgentComputer(row replAgentRow) string {
	if c := strings.TrimSpace(row.Live.Computer); c != "" {
		return c
	}
	name := strings.TrimSpace(row.Name)
	if name != "" && !strings.EqualFold(name, strings.TrimSpace(row.Address)) && !strings.EqualFold(name, replAgentHost(row.Address)) {
		return name
	}
	return ""
}

// replAgentCopying reports whether an agent that answers has a job copying
// or cutting over now, so restarting it would end that round.
func replAgentCopying(row replAgentRow) bool {
	if !row.Live.Reachable {
		return false
	}
	for _, job := range row.Live.Jobs {
		if job.Status.State == replStateSyncing || job.Status.State == replStateCutover {
			return true
		}
	}
	return false
}

// replAgentForHost finds the agent row a typed server name or address
// names (address, full name or short name, any case). Customers' servers
// share short names such as DC01, so a name match is taken only when the
// domains do not differ and, when more than one agent has that name, the
// typed name resolves to an address the agent's address resolves to too
// (as pairing does, replSameAgentHost).
func replAgentForHost(ctx context.Context, rows []replAgentRow, host string, lookup func(context.Context, string) ([]string, error)) (replAgentRow, bool) {
	want := strings.ToLower(strings.TrimSpace(host))
	if want == "" {
		return replAgentRow{}, false
	}
	split := func(name string) (string, string) {
		name = strings.ToLower(strings.TrimSpace(name))
		if net.ParseIP(name) != nil {
			return name, ""
		}
		if dot := strings.IndexByte(name, '.'); dot > 0 {
			return name[:dot], name[dot+1:]
		}
		return name, ""
	}
	for _, row := range rows {
		if strings.EqualFold(replAgentHost(row.Address), want) {
			return row, true
		}
	}
	if net.ParseIP(want) != nil {
		return replAgentRow{}, false
	}
	wantShort, wantDomain := split(want)
	var found []replAgentRow
	for _, row := range rows {
		matched := false
		for _, name := range []string{replAgentHost(row.Address), row.Name} {
			short, domain := split(name)
			if short != wantShort || net.ParseIP(short) != nil {
				continue
			}
			if domain != "" && wantDomain != "" && domain != wantDomain {
				continue
			}
			matched = true
		}
		if matched {
			found = append(found, row)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	if lookup == nil {
		return replAgentRow{}, false
	}
	var confirmed []replAgentRow
	for _, row := range found {
		if replSameAgentHost(ctx, row.Address, want, lookup) {
			confirmed = append(confirmed, row)
		}
	}
	if len(confirmed) == 1 {
		return confirmed[0], true
	}
	return replAgentRow{}, false
}

// replDeferredReady picks a waiting update whose agent no longer copies.
// Waiting updates of agents that are gone are dropped.
func replDeferredReady(rows []replAgentRow, waiting map[string]replDeferredUpdate) (string, bool) {
	byID := map[string]replAgentRow{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for id := range waiting {
		row, ok := byID[id]
		if !ok {
			delete(waiting, id)
			continue
		}
		if row.Live.Reachable && !replAgentCopying(row) {
			return id, true
		}
	}
	return "", false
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

// replAgentKeyRefused reports an agent that answers its port but no longer
// takes this console's key: it was paired from another console or
// reinstalled (rule 202).
func replAgentKeyRefused(row replAgentRow) bool {
	return !row.Live.Reachable && strings.Contains(strings.ToLower(row.Live.Error), "agent key")
}

// replAgentRepairEvery is how often the console tries by itself to pair
// again an agent that refuses its key.
const replAgentRepairEvery = 30 * time.Minute

// replAgentRepairNext picks an agent that refuses this console's key and
// that this console may pair again by itself (James, 2026-12-09: pairing
// must heal itself): the agent whose server the drive copies read, or an
// agent this console has jobs with. A Linux agent needs its SSH account.
func replAgentRepairNext(rows []replAgentRow, held string, state *replAgentUpdateState, now time.Time) (replAgentRow, bool) {
	for _, row := range rows {
		if !replAgentKeyRefused(row) || strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux") {
			continue
		}
		if row.ID != held && len(row.Live.Jobs) == 0 {
			continue
		}
		if at, ok := state.Tried[row.ID+"|repair"]; ok && now.Sub(at) < replAgentRepairEvery {
			continue
		}
		return row, true
	}
	return replAgentRow{}, false
}
