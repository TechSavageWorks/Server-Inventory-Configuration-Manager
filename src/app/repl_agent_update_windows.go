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
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		return
	}
	if a.repl.update.Tried == nil {
		a.repl.update.Tried = map[string]time.Time{}
		a.repl.update.Errors = map[string]string{}
	}
	for _, r := range rows {
		if !replAgentNotRunning(r) && a.repl.update.Errors[r.ID] == replStartNeedsAccountText {
			delete(a.repl.update.Errors, r.ID)
			a.repl.serial++
		}
	}
	// An update asked for by hand while a round copied runs first, with
	// the account given then (or directly over TLS when supported), once
	// the agent no longer copies.
	if id, ok := replDeferredReady(rows, a.repl.update.Waiting); ok {
		wait := a.repl.update.Waiting[id]
		delete(a.repl.update.Waiting, id)
		a.repl.serial++
		a.mu.Unlock()
		if wait.DirectUpdate {
			a.replRunDirectUpdate(console, id, wait.Host, "the round ended, so the update you asked for runs now directly over its paired TLS connection")
			return
		}
		a.replRunPushOpt("Install", id, wait.Host, wait.User, wait.Password, wait.Port, wait.Remember, wait.Typed, wait.AgentComputer, "", "the round ended, so the update you asked for runs now")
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
	if row, ok := replAgentStartNext(rows, &a.repl.update, time.Now()); ok {
		local := replSignInIsLocal(os.Getenv("USERDOMAIN"), computer)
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
			who := "your sign-in"
			if remKey != "" {
				who = user + ", the remembered account"
			} else if user != "" {
				who = user + ", the account its drive copies use"
			}
			a.replRunPushOpt("Start", row.ID, replAgentHost(row.Address), user, password, replRegisterPortFrom(row.Address), false, false, replAgentComputer(row), remKey, fmt.Sprintf("its agent has refused connections since %s, so its service is not running; starting it with %s, without reinstalling it", uiClock(row.Live.LastContact), who))
			return
		}
		if a.repl.update.Errors[row.ID] != replStartNeedsAccountText {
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
func (a *application) replRunDirectUpdate(console *replConsole, id, host, why string) {
	if !a.beginCriticalOperation() {
		return
	}
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		a.endCriticalOperation()
		return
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
		if err != nil {
			a.repl.update.Errors[id] = err.Error()
		} else {
			delete(a.repl.update.Errors, id)
		}
		a.repl.serial++
		a.mu.Unlock()
		if err != nil {
			a.replLog(fmt.Sprintf("%s: the agent was not updated: %v.", host, err))
		}
	}()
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

func (a *application) replRunPushOpt(mode, id, host, user, password string, port int, remember, typed bool, agentComputer, remKey, why string) {
	if !a.beginCriticalOperation() {
		return
	}
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		a.endCriticalOperation()
		return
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
		a.replLog(fmt.Sprintf("%s: %s. Its jobs carry on.", host, why))
	} else {
		a.replLog(fmt.Sprintf("%s: %s. Its jobs carry on after the update.", host, why))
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
					a.replLog(host + ": Remember sign-ins could not be enabled: " + serr.Error())
				}
			}
			if store.Enabled() {
				if replRememberPushAccount(store, host, user, password, os.Getenv("COMPUTERNAME"), time.Now()) {
					if typed && remember {
						a.replLog("Remember sign-ins is on, so the password typed for " + user + " is kept encrypted for this Windows account and an update never asks for it again.")
					}
				} else if typed && remember {
					if !vsDomainAccount(user, host, os.Getenv("COMPUTERNAME")) {
						a.replLog(host + ": " + user + " was not remembered because only domain accounts (DOMAIN\\user or user@domain.tld) are saved for remote pushes.")
					} else {
						a.replLog(host + ": the remembered sign-in for " + user + " could not be saved to Settings\\vcenter-signins.json.")
					}
				}
			}
		}
		err := a.replPushOneModeAuth(ctx, mode, host, user, password, port, a.replLog, saveCreds)
		if err == nil && user != "" && password != "" {
			if typed && a.vsOfferAgentPassword(host, id, agentComputer, user, password) {
				a.replLog(host + ": the drive copies use " + user + " too, so they have its password now.")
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
			a.replLog(fmt.Sprintf("%s: the agent service was not started: %v. Press Start agent in its row to use another account.", host, err))
		} else if err != nil && mode == "Pair" {
			a.replLog(fmt.Sprintf("%s: the agent was not paired again: %v. Press Pair again in its row to use another account.", host, err))
		} else if err != nil {
			a.replLog(fmt.Sprintf("%s: the agent was not updated: %v. Press Update agent in its row to use another account.", host, err))
		} else if mode == "Start" {
			// replWaitAgentPort said it.
		} else if mode == "Pair" {
			a.replLog(fmt.Sprintf("%s: the agent takes this console's key again.", host))
		} else {
			a.replLog(fmt.Sprintf("%s: the agent is updated to %s.", host, appVersion))
		}
	}()
}
