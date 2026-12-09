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
	heldAgent, heldUser, heldPassword := a.vsHeldAccount()
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		return
	}
	if a.repl.update.Tried == nil {
		a.repl.update.Tried = map[string]time.Time{}
		a.repl.update.Errors = map[string]string{}
	}
	// An update asked for by hand while a round copied runs first, with
	// the account given then, once the agent no longer copies.
	if id, ok := replDeferredReady(rows, a.repl.update.Waiting); ok {
		wait := a.repl.update.Waiting[id]
		delete(a.repl.update.Waiting, id)
		a.repl.serial++
		a.mu.Unlock()
		a.replRunUpdate(id, wait.Host, wait.User, wait.Password, wait.Port, "the round ended, so the update you asked for runs now")
		return
	}
	row, ok := replAgentUpdateNext(rows, appVersion, &a.repl.update, time.Now())
	if !ok {
		a.mu.Unlock()
		return
	}
	if _, waiting := a.repl.update.Waiting[row.ID]; waiting {
		a.mu.Unlock()
		return
	}
	if replSignInIsLocal(os.Getenv("USERDOMAIN"), os.Getenv("COMPUTERNAME")) {
		// The drive copies of a live target move hold the old server's
		// domain account in memory: it reaches that server, so the update
		// uses it (a local account never pushes, rule 211).
		if user, password := heldUser, heldPassword; user != "" && heldAgent == row.ID {
			a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
			a.mu.Unlock()
			a.replRunUpdate(row.ID, replAgentHost(row.Address), user, password, replRegisterPortFrom(row.Address), fmt.Sprintf("its agent is %s and this console is %s; updating it with %s, the account its drive copies use", row.Live.Version, appVersion, user))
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

// replRunUpdate pushes this console's version to one agent in the
// background; its jobs carry on after.
func (a *application) replRunUpdate(id, host, user, password string, port int, why string) {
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
	a.mu.Unlock()
	a.replLog(fmt.Sprintf("%s: %s. Its jobs carry on after the update.", host, why))
	go func() {
		defer a.endCriticalOperation()
		defer cancel()
		err := a.replPushOne(ctx, host, user, password, port, a.replLog)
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
			a.replLog(fmt.Sprintf("%s: the agent was not updated: %v. Press Update agent in its row to use another account.", host, err))
		} else {
			a.replLog(fmt.Sprintf("%s: the agent is updated to %s.", host, appVersion))
		}
	}()
}
