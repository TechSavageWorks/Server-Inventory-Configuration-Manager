package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

// Agents this console paired are brought up to the console's own version by
// themselves (2026-12-09, DEPOTMAINNEW: a 3.5.30 agent never reopened a copy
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
	DirectUpdate  bool      `json:"-"`
	AgentComputer string    `json:"-"`
	At            time.Time `json:"at"`
	// Retry: the agent was busy although no job copied by its last answer.
	Retry time.Time `json:"-"`
}

// replBusyRetry is how long a refused update rests before the next gap.
const replBusyRetry = 45 * time.Second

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
		if job.Status.State == replStateSyncing || job.Status.State == replStateCutover || replShuttingDown(job.Status) {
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
		if row.Live.Reachable && !replAgentCopying(row) && !time.Now().Before(waiting[id].Retry) {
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
		if replShuttingDown(job.Status) {
			return "it shuts down after its cutover"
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
// reinstalled (rule 202). Agents 3.6.45 and 3.6.46 say "not enrolled ...
// provide a new key" for that. "An administrator removed it" is a console
// that was removed on purpose, which never pairs itself again (rule 372).
func replAgentKeyRefused(row replAgentRow) bool {
	message := strings.ToLower(row.Live.Error)
	return !row.Live.Reachable && (strings.Contains(message, "agent key") || (strings.Contains(message, "console is not enrolled") && strings.Contains(message, "provide a new key")))
}

// replAgentNotRunning reports a Windows agent whose server answers but
// refuses the agent's port: the agent service is not running there (rule
// 288). The console can start it remotely without reinstalling it.
func replAgentNotRunning(row replAgentRow) bool {
	if row.Live.Reachable || strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux") {
		return false
	}
	text := strings.ToLower(row.Live.Error)
	return strings.Contains(text, "actively refused") || strings.Contains(text, "connection refused")
}

// replAgentSilent says a Windows agent does not answer this console for any
// reason. Windows Firewall drops connections to a stopped service on some
// servers, so a stopped agent looks the same as one behind a firewall. Start
// agent suits both: it never stops a round that runs (rule 553).
func replAgentSilent(row replAgentRow) bool {
	return !row.Live.Reachable && !strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux")
}

// replStartNeedsAccountText is shown on a stopped agent's row when this
// console is signed in with a local account and holds no account for it.
const replStartNeedsAccountText = "The agent service on this server is not running. Press Start agent and type a domain administrator for it: this computer is signed in with a local account."

// replAgentStartAfter is how long an agent must refuse before the console
// starts it by itself: Windows starts the agent about two minutes after a
// restart (delayed automatic start) and its recovery restarts it within a
// minute, so a shorter wait would race them.
const replAgentStartAfter = 4 * time.Minute

// replAgentStartEvery is how often the console tries again by itself.
const replAgentStartEvery = 10 * time.Minute

// replAgentStartNext picks a Windows agent with known jobs whose service has
// refused connections for replAgentStartAfter, so the console starts it
// remotely (James, 2026-12-16: "we need a fix so that's not needed
// anymore", after reinstalling a stopped source agent by hand).
// silent names an agent that gives no answer although its server does.
func replAgentStartNext(rows []replAgentRow, state *replAgentUpdateState, now time.Time, silent string) (replAgentRow, bool) {
	for _, row := range rows {
		if !(replAgentNotRunning(row) || silent != "" && row.ID == silent) || (len(row.Live.Jobs) == 0 && !row.Pushed) {
			continue
		}
		since := row.Live.LastContact
		if since.IsZero() || now.Sub(since) < replAgentStartAfter {
			continue
		}
		if at, ok := state.Tried[row.ID+"|start"]; ok && now.Sub(at) < replAgentStartEvery {
			continue
		}
		return row, true
	}
	return replAgentRow{}, false
}

// replAgentRepairEvery is how often the console tries by itself to pair
// again an agent that refuses its key.
const replAgentRepairEvery = 30 * time.Minute

// replAgentRepairNext picks an agent that refuses this console's key and
// that this console may pair again by itself (James, 2026-12-09: pairing
// must heal itself): the agent whose server the drive copies read, or an
// agent this console has jobs with. A Linux agent needs its SSH account.
func replAgentRepairNext(rows []replAgentRow, held string, state *replAgentUpdateState, now time.Time) (replAgentRow, bool) {
	if strictSecurity.Load() {
		// Pairing would cut off the other consoles, so a person decides.
		return replAgentRow{}, false
	}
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

// replPushRememberPrefix identifies sealed replication-agent push credentials
// in vcRemember (DPAPI-sealed for the current Windows user, rule 25).
const replPushRememberPrefix = "repl:"

// replPushRememberKey returns the vcRemember key for a server's Windows agent
// push account.
func replPushRememberKey(host string) string {
	h := strings.ToLower(strings.TrimSpace(replAgentHost(host)))
	if h == "" {
		return ""
	}
	return replPushRememberPrefix + h
}

// replPushRememberHost returns the host portion of a repl: key, or "".
func replPushRememberHost(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	if !strings.HasPrefix(k, replPushRememberPrefix) {
		return ""
	}
	return strings.TrimSpace(k[len(replPushRememberPrefix):])
}

// replRememberPushAccount seals a verified domain account for agent pushes
// when Remember sign-ins is on. Any earlier repl: entry naming the same server
// (short name vs FQDN) is replaced so one Forget removes it.
func replRememberPushAccount(store *vcRemember, host, user, password, computer string, now time.Time) bool {
	if store == nil || !store.Enabled() {
		return false
	}
	key := replPushRememberKey(host)
	user = strings.TrimSpace(user)
	if key == "" || user == "" || password == "" || !vsDomainAccount(user, host, computer) {
		return false
	}
	for _, existing := range store.Servers() {
		eh := replPushRememberHost(existing)
		if eh != "" && !strings.EqualFold(existing, key) && ffSameServer(eh, host) {
			_ = store.Forget(existing, "")
		}
	}
	return store.Remember(key, user, password, "", now) == nil
}

// replFindRememberedPushAccount looks up a remembered domain account for
// pushing or updating a Windows agent on host (matching by host or reported
// computer name via ffSameServer). It checks repl: agent entries first, then
// falls back to volsync: drive-copy entries in the same store so one
// remembered domain account serves both.
func replFindRememberedPushAccount(store *vcRemember, host, agentComputer, computer string) (user, password, key string, ok bool) {
	if store == nil || !store.Enabled() {
		return "", "", "", false
	}
	match := func(entryHost string) bool {
		if entryHost == "" {
			return false
		}
		if host != "" && ffSameServer(entryHost, replAgentHost(host)) {
			return true
		}
		if agentComputer != "" && ffSameServer(entryHost, agentComputer) {
			return true
		}
		return false
	}
	servers := store.Servers()
	for _, extract := range []func(string) string{replPushRememberHost, vsRememberHost} {
		for _, server := range servers {
			eh := extract(server)
			if !match(eh) {
				continue
			}
			u, pw, _, found := store.Get(server)
			if !found || pw == "" || !vsDomainAccount(u, host, computer) {
				continue
			}
			return u, pw, server, true
		}
	}
	return "", "", "", false
}

// replRememberedPushAccounts returns the server and user name (never the
// password) of every remembered agent push account (and domain-account
// drive-copy fallback) for /api/repl/state.
func replRememberedPushAccounts(store *vcRemember) []map[string]string {
	return replRememberedPushAccountsForRows(store, nil, "", "")
}

// replRememberedPushAccountsForRows returns remembered push accounts enriched
// with matched agent IDs (covering IP/short-name/FQDN variations) plus paired
// direct-update capability for reachable older Windows agents so Update agent
// never prompts for a password when the agent can update over its paired TLS
// channel.
func replRememberedPushAccountsForRows(store *vcRemember, rows []replAgentRow, computer, consoleVersion string) []map[string]string {
	var out []map[string]string
	seenHosts := []string{}
	coveredAgents := map[string]bool{}
	matchAgent := func(h string) string {
		for _, row := range rows {
			if ffSameServer(h, replAgentHost(row.Address)) || ffSameServer(h, replAgentComputer(row)) || ffSameServer(h, row.Name) {
				return row.ID
			}
		}
		return ""
	}
	addEntry := func(h, user string) {
		if h == "" || strings.TrimSpace(user) == "" {
			return
		}
		for _, prev := range seenHosts {
			if ffSameServer(prev, h) {
				return
			}
		}
		seenHosts = append(seenHosts, h)
		item := map[string]string{"source": h, "user": user}
		if id := matchAgent(h); id != "" {
			item["agent"] = id
			coveredAgents[id] = true
		}
		out = append(out, item)
	}
	if store != nil {
		entries := store.View().Entries
		for _, entry := range entries {
			if entry.Kind != "agent" {
				continue
			}
			addEntry(replPushRememberHost(entry.Server), entry.User)
		}
		for _, entry := range entries {
			if entry.Kind != "volsync" {
				continue
			}
			h := vsRememberHost(entry.Server)
			if h == "" || !vsDomainAccount(entry.User, h, computer) {
				continue
			}
			addEntry(h, entry.User)
		}
	}
	for _, row := range rows {
		if coveredAgents[row.ID] || !row.Live.Reachable || !row.Live.DirectUpdate {
			continue
		}
		if consoleVersion != "" && !replAgentOlder(row.Live.Version, consoleVersion) {
			continue
		}
		if strings.Contains(strings.ToLower(row.Live.Platform+" "+row.OS), "linux") {
			continue
		}
		host := replAgentHost(row.Address)
		if host == "" {
			continue
		}
		out = append(out, map[string]string{"agent": row.ID, "source": host, "user": "its paired key"})
	}
	return out
}

// replPostConnectError wraps a push failure that happened after WinRM
// authentication already succeeded (e.g. a remote file or service ACL error),
// so a verified remembered password is never forgotten because of it.
type replPostConnectError struct {
	err error
}

func (e *replPostConnectError) Error() string { return e.err.Error() }
func (e *replPostConnectError) Unwrap() error { return e.err }

// replPushAuthRefused reports whether a Windows agent push error means the
// remote server rejected the account or password before the session opened.
func replPushAuthRefused(err error) bool {
	if err == nil {
		return false
	}
	var post *replPostConnectError
	if errors.As(err, &post) {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, token := range []string{"access is denied", "logon failure", "account or password was refused", "invalid credentials", "0x8009030e", "0x8009030c"} {
		if strings.Contains(text, token) {
			return true
		}
	}
	return false
}
