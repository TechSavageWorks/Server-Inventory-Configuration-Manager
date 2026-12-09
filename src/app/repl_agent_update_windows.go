package main

import (
	"context"
	"fmt"
	"time"
)

// replAutoUpdateAgents starts the update of one agent older than this
// console, in the background (see repl_agent_update.go).
func (a *application) replAutoUpdateAgents(console *replConsole) {
	rows, _ := console.Rows()
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		return
	}
	if a.repl.update.Tried == nil {
		a.repl.update.Tried = map[string]time.Time{}
		a.repl.update.Errors = map[string]string{}
	}
	row, ok := replAgentUpdateNext(rows, appVersion, &a.repl.update, time.Now())
	if !ok {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if !a.beginCriticalOperation() {
		return
	}
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		a.endCriticalOperation()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	a.repl.pushing, a.repl.cancel = true, cancel
	a.repl.update.Tried[row.ID+"|"+row.Live.Version] = time.Now()
	a.repl.update.Running = row.ID
	a.mu.Unlock()
	host := replAgentHost(row.Address)
	a.replLog(fmt.Sprintf("%s: its agent is %s and this console is %s; updating it with your sign-in. Its jobs carry on after the update.", host, row.Live.Version, appVersion))
	go func() {
		defer a.endCriticalOperation()
		defer cancel()
		err := a.replPushOne(ctx, host, "", "", replRegisterPortFrom(row.Address), a.replLog)
		a.mu.Lock()
		a.repl.pushing, a.repl.cancel, a.repl.update.Running = false, nil, ""
		if err != nil {
			a.repl.update.Errors[row.ID] = err.Error()
		} else {
			delete(a.repl.update.Errors, row.ID)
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
