package screens

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// findQuietEvery is how often an agent that needs pairing makes the console
// look for it on the network by itself.
const findQuietEvery = time.Minute

// findAgents asks installed agents to say where they are: one read-only
// request, to this network or to one typed computer. An open Add a server
// shows the answer; a quiet search says nothing when it fails.
func (r *Replicate) findAgents(host string, quiet bool) {
	if r.finding {
		return
	}
	r.finding, r.findAt = true, time.Now()
	api := r.api
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var out struct {
			Agents []NwFoundAgent `json:"agents"`
		}
		err := api.Post(ctx, "/api/repl/findagents", map[string]any{"host": host}, &out)
		r.onUI(func() {
			r.finding = false
			if err == nil {
				r.found = out.Agents
				r.refresh()
			}
			if r.add != nil {
				r.add.foundDone(host, quiet, err)
			}
			r.relayout()
		})
	}()
}

// foundFor is rpFoundFor: the agent as it answered on the network.
func (r *Replicate) foundFor(a RpAgentRow) (NwFoundAgent, bool) {
	h, _ := rpHostPort(a.Address)
	h = strings.ToLower(h)
	for _, f := range r.found {
		fh := strings.ToLower(f.Host)
		if a.Thumbprint != "" && strings.EqualFold(f.Thumbprint, a.Thumbprint) ||
			h != "" && (fh == h || strings.SplitN(fh, ".", 2)[0] == strings.SplitN(h, ".", 2)[0]) {
			return f, true
		}
	}
	return NwFoundAgent{}, false
}

// seenVer is rpSeenVer: the version the agent told this console, else the
// one it answered with on the network.
func (r *Replicate) seenVer(a RpAgentRow) string {
	if a.Live.Version != "" {
		return a.Live.Version
	}
	f, _ := r.foundFor(a)
	return f.Version
}

// findLost looks for an agent that needs pairing, at most once a minute.
func (r *Replicate) findLost() {
	if r.finding || time.Since(r.findAt) < findQuietEvery {
		return
	}
	for _, a := range r.agents() {
		if _, ok := r.foundFor(a); !ok && rpAgentState(a).Pair {
			r.findAgents("", true)
			return
		}
	}
}

// domainAccount is rpIsDomainAccount: a name that signs in to host as a
// domain account, not one of this computer or of host itself.
func (r *Replicate) domainAccount(u, host string) bool {
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "@"); i > 0 && i < len(u)-1 {
		return strings.Index(u[i+1:], ".") > 0
	}
	i := strings.Index(u, `\`)
	if i <= 0 || i == len(u)-1 {
		return false
	}
	first := func(s string) string { return strings.SplitN(strings.ToLower(s), ".", 2)[0] }
	dom := strings.ToLower(u[:i])
	return dom != "." && !strings.EqualFold(dom, r.sign.ComputerName) && dom != first(host) && !rpIsIPv4(dom) && !strings.Contains(dom, ":")
}

// pairAccount is the account Pair again offers when it must ask for a
// password: the one the drive copies use, the live move's, or the domain
// account typed last.
func (r *Replicate) pairAccount(a RpAgentRow) string {
	host, _ := rpHostPort(a.Address)
	if r.state != nil {
		if u := matchAccount(r.state.DriveAccount, a); u != "" {
			return u
		}
	}
	if r.vs != nil && r.vs.Plan != nil && r.vs.Plan.User != "" && sameServer(r.vs.Plan.Source, host) {
		return r.vs.Plan.User
	}
	for _, key := range []string{"rpPush", "vssource"} {
		if u := acctLast(key); r.domainAccount(u, host) {
			return u
		}
	}
	return ""
}

// matchAccount is rpMatchAccount: the account when it belongs to this agent.
func matchAccount(acct *RpAccount, a RpAgentRow) string {
	if acct == nil || acct.User == "" {
		return ""
	}
	if acct.Agent != "" && acct.Agent == a.ID {
		return acct.User
	}
	host, _ := rpHostPort(a.Address)
	if acct.Source != "" && (sameServer(acct.Source, host) || sameServer(acct.Source, a.Name) || sameServer(acct.Source, a.Live.Computer)) {
		return acct.User
	}
	return ""
}

var (
	rePairAsk   = regexp.MustCompile(`(?i)no longer held|not hold|password`)
	reDirectAsk = regexp.MustCompile(`(?i)no longer held|not hold|password|credentials|account|direct update`)
	pairVerbs   = map[string]string{"update": "Updating the agent on ", "start": "Starting the agent on ", "pair": "Pairing "}
)

// pushAnswer is /api/repl/push's answer: the servers copying now, whose
// agent update waits for the round to end.
type pushAnswer struct {
	Deferred []string `json:"deferred"`
}

// deferredText says which updates wait; empty when none does.
func deferredText(hosts []string) string {
	if len(hosts) == 0 {
		return ""
	}
	return strings.Join(hosts, ", ") + nwIt(len(hosts), " is", " are") + " copying now, so the agent update waits until the round ends and then runs by itself."
}

func pushBody(host, port, user, password string) map[string]any {
	body := map[string]any{"hosts": host, "user": user, "password": password, "remember": false}
	if port != "" {
		var n int
		fmt.Sscan(port, &n)
		body["port"] = n
	}
	return body
}

// startOnly is rpStartBody: Start agent only starts the service, and no
// program is sent (rule 553).
func startOnly(body map[string]any, mode string) {
	if mode == "start" {
		body["start"] = true
	}
}

// pushStarted is rpMarkPushStarted: says that the agent is being updated or
// paired, or that its update waits for the copy round.
func (r *Replicate) pushStarted(a RpAgentRow, mode, who string, out pushAnswer) {
	host, _ := rpHostPort(a.Address)
	if text := deferredText(out.Deferred); text != "" {
		r.pairing = rpPairing{}
		if r.state != nil {
			up := &r.state.AgentUpdates
			if up.Waiting == nil {
				up.Waiting = map[string]struct{ At string }{}
			}
			up.Waiting[a.ID] = struct{ At string }{time.Now().UTC().Format(time.RFC3339)}
		}
		r.setNote(text, false)
		return
	}
	if who != "" {
		who = " with " + who
	}
	if r.state != nil {
		r.state.Pushing, r.state.AgentUpdates.Running = true, a.ID
	}
	r.setNote(pairVerbs[mode]+host+who+"… This takes about a minute.", false)
}

// repair is the rows' Pair again, Start agent and Update agent: over the
// paired connection when the agent can (3.5.54+), with the account the
// console holds for it, in the Pair again window, or, when nothing better is
// known, through Add a server with the current sign-in.
func (r *Replicate) repair(a RpAgentRow, mode string) {
	host, port := rpHostPort(a.Address)
	r.pairing = rpPairing{host: host, mode: mode, serial: r.pushSerial()}
	linux := rpIsLinux(a)
	if f, ok := r.foundFor(a); ok && f.OS != "" {
		linux = f.OS == "linux"
	}
	if linux {
		r.repairByAdd(host, port, "linux", mode)
		return
	}
	body := pushBody(host, port, "", "")
	var out pushAnswer
	if mode == "update" && rpCanDirectUpdate(a) {
		r.setNote(pairVerbs[mode]+host+" over its paired connection…", false)
		r.postOut("/api/repl/push", body, &out, func(err error) {
			switch {
			case err == nil:
				r.pushStarted(a, mode, "", out)
			case reDirectAsk.MatchString(err.Error()):
				r.openPair(a, mode, r.pairAccount(a))
			default:
				r.note, r.isErr = err.Error(), true
			}
		})
		return
	}
	if held := r.heldFor(a); held != "" {
		why := "the remembered account"
		if r.state != nil && matchAccount(r.state.HeldAccount, a) != "" {
			why = "the account its drive copies use"
		}
		body["held"] = true
		startOnly(body, mode)
		r.setNote(pairVerbs[mode]+host+" with "+held+", "+why+"…", false)
		r.postOut("/api/repl/push", body, &out, func(err error) {
			switch {
			case err == nil:
				r.pushStarted(a, mode, held+", "+why, out)
			case rePairAsk.MatchString(err.Error()):
				r.openPair(a, mode, held)
			default:
				r.note, r.isErr = err.Error(), true
			}
		})
		return
	}
	u := r.pairAccount(a)
	if mode == "start" {
		// Starting tries the current sign-in first, also outside a domain, where
		// the same account on both computers is enough (rules 551, 575).
		r.pairing.agent, r.pairing.user = a, u
		startOnly(body, mode)
		r.setNote(pairVerbs[mode]+host+"…", false)
		r.postOut("/api/repl/push", body, &out, func(err error) {
			if err == nil {
				r.pushStarted(a, mode, "", out)
				return
			}
			r.note = ""
			r.openPairSaying(a, mode, u, err.Error())
		})
		return
	}
	if u != "" || r.sign.LocalNote() != "" {
		r.openPair(a, mode, u)
		return
	}
	r.repairByAdd(host, port, "windows", mode)
}

// repairByAdd opens Add a server filled in for this agent, and starts at
// once when the current sign-in can do it.
func (r *Replicate) repairByAdd(host, port, os, mode string) {
	a := r.openAdd("source", "")
	if a == nil {
		return
	}
	if a.platform.Value != os {
		a.platform.Value = os
		a.syncPlatform()
	}
	if port != "" {
		a.port.SetValue(port)
	}
	a.hosts.SetValue(host)
	a.sync()
	if os == "linux" || !a.sign.isCurrent() && a.pass.Value == "" {
		a.say("Type the account for "+host+", then press Install.", false)
		f := a.pass
		if strings.TrimSpace(a.user.Value) == "" {
			f = a.user
		}
		if r.ctx != nil {
			r.ctx.Focus(f)
		}
		return
	}
	a.startPushFor(host, false, mode)
}
