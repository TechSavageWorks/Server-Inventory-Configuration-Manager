package main

import (
	"context"
	"fmt"
	"os"
	"time"
)

// replAutoUpdateAgents starts the update of one agent older than this
// console, in the background (see repl_agent_update.go).
func (a *application) replAutoUpdateAgents(console *replConsole) {
	rows, _ := console.Rows()
	// Read before a.mu: the drive copies keep their own lock.
	heldAgent, heldUser, heldPassword, heldSource := a.vsHeldInfo()
	vsBusy := map[string]bool{}
	for _, r := range rows {
		if a.vsRunningForAgent(r.ID, replAgentHost(r.Address), replAgentComputer(r)) {
			vsBusy[r.ID] = true
		}
	}
	// Never update the agent of a server in a live cutover (rule 293).
	for id := range a.lcCuttingAgents() {
		vsBusy[id] = true
	}
	a.replKeepHolds(console, rows)
	silent := a.replAgentSilentStopped(rows)
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		return
	}
	a.replUpdateMapsLocked()
	for _, r := range rows {
		if !replAgentNotRunning(r) && a.repl.update.Errors[r.ID] == replStartNeedsAccountText {
			delete(a.repl.update.Errors, r.ID)
			a.repl.serial++
		}
	}
	// An update asked for by hand while a round copied runs first, with
	// the account given then (or directly over TLS when supported), once
	// the agent no longer copies.
	// A drive copy that reads through the agent, or a live cutover, keeps it
	// busy too.
	free := []replAgentRow{}
	for _, r := range rows {
		if vsBusy[r.ID] {
			r.Live.Reachable = false
		}
		free = append(free, r)
	}
	if id, ok := replDeferredReady(free, a.repl.update.Waiting); ok {
		wait := a.repl.update.Waiting[id]
		delete(a.repl.update.Waiting, id)
		a.repl.serial++
		a.mu.Unlock()
		started := false
		if wait.DirectUpdate {
			started = a.replRunDirectUpdateAsked(console, id, wait.Host, "the round ended, so the update you asked for runs now directly over its paired TLS connection", wait.At)
		} else {
			started = a.replRunPushOpt("Install", id, wait.Host, wait.User, wait.Password, wait.Port, wait.Remember, wait.Typed, wait.AgentComputer, "", "the round ended, so the update you asked for runs now")
		}
		if !started {
			// Another push or an update of this application came first: the
			// request waits for the next turn instead of being lost.
			a.mu.Lock()
			a.replQueueUpdateLocked(id, wait)
			a.mu.Unlock()
		}
		return
	}
	// An agent that refuses this console's key is paired again by itself
	// (James, 2026-12-09: pairing must heal itself), with the account its
	// drive copies hold on a local sign-in, else with this sign-in.
	repairAgent := heldAgent
	if repairAgent == "" && heldUser != "" {
		for _, r := range rows {
			if vsHeldMatch(heldAgent, heldUser, heldSource, replAgentHost(r.Address), r.ID, replAgentComputer(r)) {
				repairAgent = r.ID
				break
			}
		}
	}
	computer := os.Getenv("COMPUTERNAME")
	store := a.vcRememberStore()
	// An agent whose service stopped (its port refuses this console) is
	// started remotely by itself, with the same accounts as the key repair
	// (rule 288, James 2026-12-16: a stopped source agent must never need a
	// reinstall by hand). Only the service is started; nothing is installed.
	if row, ok := replAgentStartNext(rows, &a.repl.update, time.Now(), silent); ok {
		here := replAgentStartsHere(replAgentHost(row.Address))
		local := !here && replSignInIsLocal(os.Getenv("USERDOMAIN"), computer)
		user, password, remKey := "", "", ""
		if vsHeldMatch(heldAgent, heldUser, heldSource, replAgentHost(row.Address), row.ID, replAgentComputer(row)) {
			user, password = heldUser, heldPassword
		} else if ru, rp, rk, found := replFindRememberedPushAccount(store, replAgentHost(row.Address), replAgentComputer(row), computer); found {
			user, password, remKey = ru, rp, rk
		}
		a.repl.update.Tried[row.ID+"|start"] = time.Now()
		if !(local && user == "") {
			a.repl.serial++
			a.mu.Unlock()
			who := " with your sign-in"
			if here {
				who = " on this computer"
			} else if remKey != "" {
				who = " with " + user + ", the remembered account"
			} else if user != "" {
				who = " with " + user + ", the account its drive copies use"
			}
			why := "has refused connections since " + uiClock(row.Live.LastContact) + ", so its service is not running"
			if !replAgentNotRunning(row) {
				why = "has not answered since " + uiClock(row.Live.LastContact) + " although the server does, so its service may not be running"
			}
			a.replRunPushOpt("Start", row.ID, replAgentHost(row.Address), user, password, replRegisterPortFrom(row.Address), false, false, replAgentComputer(row), remKey, "its agent "+why+"; starting it"+who+", without reinstalling it", a.replStartLog(row))
			return
		}
		if replAgentNotRunning(row) && a.repl.update.Errors[row.ID] != replStartNeedsAccountText {
			a.repl.update.Errors[row.ID] = replStartNeedsAccountText
			a.repl.serial++
		}
	}
	if row, ok := replAgentRepairNext(rows, repairAgent, &a.repl.update, time.Now()); ok {
		local := replSignInIsLocal(os.Getenv("USERDOMAIN"), computer)
		user, password, remKey := "", "", ""
		if local {
			if vsHeldMatch(heldAgent, heldUser, heldSource, replAgentHost(row.Address), row.ID, replAgentComputer(row)) {
				user, password = heldUser, heldPassword
			} else if ru, rp, rk, ok := replFindRememberedPushAccount(store, replAgentHost(row.Address), replAgentComputer(row), computer); ok {
				user, password, remKey = ru, rp, rk
			}
		}
		a.repl.update.Tried[row.ID+"|repair"] = time.Now()
		if local && user == "" {
			a.mu.Unlock()
		} else {
			a.repl.serial++
			a.mu.Unlock()
			who := "your sign-in"
			if remKey != "" {
				who = user + ", the remembered account"
			} else if user != "" {
				who = user + ", the account its drive copies use"
			}
			a.replRunPushOpt("Pair", row.ID, replAgentHost(row.Address), user, password, replRegisterPortFrom(row.Address), false, false, replAgentComputer(row), remKey, fmt.Sprintf("its agent no longer takes this console's key; pairing it again with %s, without reinstalling or restarting it", who))
			return
		}
		a.mu.Lock()
		if a.repl.pushing || a.closing {
			a.mu.Unlock()
			return
		}
	}
	// A test build leaves the agents of real servers at the version they have:
	// going back to the installed version wouldn't take theirs back. Update
	// agent still works.
	if testBuild() {
		a.mu.Unlock()
		return
	}
	row, ok := replAgentUpdateNext(rows, appVersion, &a.repl.update, time.Now())
	if !ok {
		a.mu.Unlock()
		return
	}
	if _, waiting := a.repl.update.Waiting[row.ID]; waiting || vsBusy[row.ID] {
		a.mu.Unlock()
		return
	}
	// A paired Windows agent (3.5.54+) that advertises directUpdate can receive
	// this console's signed binary directly over its pinned TLS + API-key
	// channel with zero WinRM or Windows password needed, even from a workgroup
	// target VM with Remember sign-ins turned off.
	if row.Live.DirectUpdate {
		a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
		a.mu.Unlock()
		a.replRunDirectUpdate(console, row.ID, replAgentHost(row.Address), fmt.Sprintf("its agent is %s and this console is %s; updating it directly over its paired TLS connection (no Windows password needed)", row.Live.Version, appVersion))
		return
	}
	if replSignInIsLocal(os.Getenv("USERDOMAIN"), computer) {
		// The drive copies of a live target move hold the old server's
		// domain account in memory, or the operator chose Remember for this
		// server's agent: either reaches it without a local sign-in (rule 211).
		if user, password := heldUser, heldPassword; user != "" && vsHeldMatch(heldAgent, heldUser, heldSource, replAgentHost(row.Address), row.ID, replAgentComputer(row)) {
			a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
			a.mu.Unlock()
			a.replRunUpdate(row.ID, replAgentHost(row.Address), user, password, replRegisterPortFrom(row.Address), fmt.Sprintf("its agent is %s and this console is %s; updating it with %s, the account its drive copies use", row.Live.Version, appVersion, user))
			return
		}
		if ru, rp, rk, ok := replFindRememberedPushAccount(store, replAgentHost(row.Address), replAgentComputer(row), computer); ok {
			a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
			a.mu.Unlock()
			a.replRunPushOpt("Install", row.ID, replAgentHost(row.Address), ru, rp, replRegisterPortFrom(row.Address), false, false, replAgentComputer(row), rk, fmt.Sprintf("its agent is %s and this console is %s; updating it with remembered account %s", row.Live.Version, appVersion, ru))
			return
		}
		a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
		if a.repl.update.Errors[row.ID] != replLocalSignInText {
			a.repl.update.Errors[row.ID] = replLocalSignInText
			a.repl.serial++
			a.mu.Unlock()
			a.replLog(fmt.Sprintf("%s: its agent is %s and this console is %s; not updated by itself because %s.", replAgentHost(row.Address), row.Live.Version, appVersion, replLocalSignInText))
			return
		}
		a.mu.Unlock()
		return
	}
	a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
	a.mu.Unlock()
	a.replRunUpdate(row.ID, replAgentHost(row.Address), "", "", replRegisterPortFrom(row.Address), fmt.Sprintf("its agent is %s and this console is %s; updating it with your sign-in", row.Live.Version, appVersion))
}

// replRunDirectUpdate updates one paired agent over its pinned TLS channel in
// the background without WinRM or a Windows password.
func (a *application) replRunDirectUpdate(console *replConsole, id, host, why string) bool {
	return a.replRunDirectUpdateAsked(console, id, host, why, time.Time{})
}

// replRunDirectUpdateAsked reports whether the update started. asked is when
// it was first asked for, kept when the agent turns out to be copying.
func (a *application) replRunDirectUpdateAsked(console *replConsole, id, host, why string, asked time.Time) bool {
	if !a.beginCriticalOperation() {
		return false
	}
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		a.endCriticalOperation()
		return false
	}
	if a.repl.update.Errors == nil {
		a.repl.update.Errors = map[string]string{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	a.repl.pushing, a.repl.cancel = true, cancel
	a.repl.update.Running = id
	a.repl.serial++
	a.mu.Unlock()
	a.replLog(fmt.Sprintf("%s: %s. Its jobs carry on after the update.", host, why))
	go func() {
		defer a.endCriticalOperation()
		defer cancel()
		err := a.replDirectUpdateOne(ctx, console, id, host, a.replLog)
		a.mu.Lock()
		a.repl.pushing, a.repl.cancel, a.repl.update.Running = false, nil, ""
		if replUpdateIsBusy(err) {
			a.replQueueUpdateLocked(id, replDeferredUpdate{Host: host, Port: replAgentPort, DirectUpdate: true, At: asked, Retry: time.Now().Add(replBusyRetry)})
		} else if err != nil {
			a.repl.update.Errors[id] = err.Error()
		} else {
			delete(a.repl.update.Errors, id)
		}
		a.repl.serial++
		a.mu.Unlock()
		if replUpdateIsBusy(err) {
			a.replLog(replUpdateBusyLog(host, err))
		} else if err != nil {
			a.replLog(fmt.Sprintf("%s: the agent was not updated: %v.", host, err))
		}
	}()
	return true
}

// replRunUpdate pushes this console's version to one agent in the
// background; its jobs carry on after.
func (a *application) replRunUpdate(id, host, user, password string, port int, why string) {
	a.replRunPush("Install", id, host, user, password, port, why)
}

// replRunPush runs one push in the background. Mode Pair is the key
// repair: it never installs, so an agent busy with a round is not
// restarted (rule 209); an older agent is updated later, once the
// console can read that its jobs are idle.
func (a *application) replRunPush(mode, id, host, user, password string, port int, why string) {
	a.replRunPushOpt(mode, id, host, user, password, port, false, false, "", "", why)
}

// replStartLog also writes the lines of an agent's start to the logs of its
// jobs, which are kept when the application closes, and names the server
// where the address says nothing, such as 127.0.0.1 (rule 523).
func (a *application) replStartLog(row replAgentRow) func(string) {
	return func(line string) {
		line = replNamedLine(line, replAgentHost(row.Address), replAgentComputer(row))
		a.replLog(line)
		for _, j := range row.Live.Jobs {
			a.jobLogs().Append(j.Spec.ID, uiLogStamp(time.Now())+" "+line)
		}
	}
}

func (a *application) replRunPushOpt(mode, id, host, user, password string, port int, remember, typed bool, agentComputer, remKey, why string, log ...func(string)) bool {
	say := a.replLog
	if len(log) > 0 {
		say = log[0]
	}
	if !a.beginCriticalOperation() {
		return false
	}
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		a.endCriticalOperation()
		return false
	}
	if a.repl.update.Errors == nil {
		a.repl.update.Errors = map[string]string{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	a.repl.pushing, a.repl.cancel = true, cancel
	a.repl.update.Running = id
	a.repl.serial++
	a.mu.Unlock()
	if mode == "Pair" || mode == "Start" {
		say(fmt.Sprintf("%s: %s. Its jobs carry on.", host, why))
	} else {
		say(fmt.Sprintf("%s: %s. Its jobs carry on after the update.", host, why))
	}
	go func() {
		defer a.endCriticalOperation()
		defer cancel()
		saveCreds := func() {
			if user == "" || password == "" {
				return
			}
			store := a.vcRememberStore()
			if typed && remember {
				if serr := store.SetEnabled(true); serr != nil {
					say(host + ": Remember sign-ins could not be enabled: " + serr.Error())
				}
			}
			if store.Enabled() {
				if replRememberPushAccount(store, host, user, password, os.Getenv("COMPUTERNAME"), time.Now()) {
					if typed && remember {
						say("Remember sign-ins is on, so the password typed for " + user + " is kept encrypted for this Windows account and an update never asks for it again.")
					}
				} else if typed && remember {
					if !vsDomainAccount(user, host, os.Getenv("COMPUTERNAME")) {
						say(host + ": " + user + " was not remembered because only domain accounts (DOMAIN\\user or user@domain.tld) are saved for remote pushes.")
					} else {
						say(host + ": the remembered sign-in for " + user + " could not be saved to Settings\\vcenter-signins.json.")
					}
				}
			}
		}
		err := a.replPushOneModeAuth(ctx, mode, host, user, password, port, say, saveCreds)
		if err == nil && user != "" && password != "" {
			if typed && a.vsOfferAgentPassword(host, id, agentComputer, user, password) {
				say(host + ": the drive copies use " + user + " too, so they have its password now.")
			}
		} else if err != nil && remKey != "" && replPushAuthRefused(err) {
			_ = a.vcRememberStore().Forget(remKey, "The remembered account "+user+" for "+host+" was refused, so it was forgotten. Type the account again.")
		}
		a.mu.Lock()
		a.repl.pushing, a.repl.cancel, a.repl.update.Running = false, nil, ""
		if err != nil {
			a.repl.update.Errors[id] = err.Error()
		} else {
			delete(a.repl.update.Errors, id)
		}
		a.repl.serial++
		a.mu.Unlock()
		if err != nil && mode == "Start" {
			say(fmt.Sprintf("%s: the agent service was not started: %v. Press Start agent in its row to use another account.", host, err))
		} else if err != nil && mode == "Pair" {
			say(fmt.Sprintf("%s: the agent was not paired again: %v. Press Pair again in its row to use another account.", host, err))
		} else if err != nil {
			say(fmt.Sprintf("%s: the agent was not updated: %v. Press Update agent in its row to use another account.", host, err))
		} else if mode == "Start" {
			// replWaitAgentPort said it.
		} else if mode == "Pair" {
			say(fmt.Sprintf("%s: the agent takes this console's key again.", host))
		} else {
			say(fmt.Sprintf("%s: the agent is updated to %s.", host, appVersion))
		}
	}()
	return true
}

// replKeepHolds looks after the jobs paused for an agent update (rule 375):
// it resumes those no update waits for any more, also after the console was
// closed in the middle, and holds the idle jobs of an agent on which some job
// is always copying, so the update gets its turn.
func (a *application) replKeepHolds(console *replConsole, rows []replAgentRow) {
	holds := a.replHolds()
	if !holds.mu.TryLock() {
		return // an update is using them
	}
	defer holds.mu.Unlock()
	a.mu.Lock()
	waiting := map[string]time.Time{}
	for id, wait := range a.repl.update.Waiting {
		waiting[id] = wait.At
	}
	busy := a.repl.pushing || a.closing
	a.mu.Unlock()
	if busy {
		return
	}
	for _, row := range rows {
		asked, waits := waiting[row.ID]
		if !row.Live.Reachable || !waits && len(holds.Jobs[row.ID]) == 0 {
			continue
		}
		client, err := console.Client(row.ID)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		if waits && replUpdateDrain(row, asked, time.Now()) {
			a.replLog(replAgentHost(row.Address) + ": its jobs take turns copying, so those between rounds wait until the agent is updated.")
			if err = holds.hold(ctx, client, row.ID, row.Live.Jobs, time.Now()); err != nil {
				a.replLog(replAgentHost(row.Address) + ": " + err.Error())
			}
		} else if !waits || replUpdateCutoverNear(row.Live.Jobs, time.Now()) != "" {
			_ = holds.release(ctx, client, row.ID)
		}
		cancel()
	}
}

func (a *application) replUpdateMapsLocked() {
	if a.repl.update.Tried == nil {
		a.repl.update.Tried = map[string]time.Time{}
		a.repl.update.Errors = map[string]string{}
	}
}

// replAgentSilentStopped returns the agent that gives no answer although its
// server does, or "". It connects, so it runs without a.mu.
func (a *application) replAgentSilentStopped(rows []replAgentRow) string {
	a.mu.Lock()
	a.replUpdateMapsLocked()
	row, ok := replAgentSilentNext(rows, &a.repl.update, time.Now())
	if ok {
		a.repl.update.Tried[row.ID+"|silent"] = time.Now()
	}
	a.mu.Unlock()
	if host := replAgentHost(row.Address); ok && (replAgentStartsHere(host) || replServerAnswers(host)) {
		return row.ID
	}
	return ""
}

// replAgentStartsHere reports an agent this window can start directly.
func replAgentStartsHere(host string) bool {
	computer, _ := os.Hostname()
	return isAdministrator() && replAgentIsHere(host, computer, vmLocalAddresses())
}
