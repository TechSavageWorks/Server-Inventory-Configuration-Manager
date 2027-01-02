//go:build windows

package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var hvRemoteLastInit sync.Mutex

// hvRemoteLastStore is Settings\hvremote-last.json.
func (a *application) hvRemoteLastStore() *hvRemoteLast {
	hvRemoteLastInit.Lock()
	defer hvRemoteLastInit.Unlock()
	if a.hvRemoteLast == nil {
		a.hvRemoteLast = newHVRemoteLast(filepath.Join(a.update.settingsDir, "hvremote-last.json"))
	}
	return a.hvRemoteLast
}

// startHVRemoteConnect reads a Hyper-V host or cluster over PowerShell
// remoting in the background and keeps the connection for Move VMs and
// migration plans. auto is "" for the operator's Connect, or the
// hvRemoteAutoChoice an automatic connection uses. where is true for Connect
// in Where, which then shows this host; a host connected for a plan gets its
// own connection beside it (rule 656).
func (a *application) startHVRemoteConnect(host, user, password, auto string, where bool) (int, string) {
	if status, message := a.startVMwareAction("hvconnect"); status != 0 {
		return status, message
	}
	ctx, cancel := context.WithCancel(context.Background())
	idle := a.vmwareIdleStatus()
	key := vcRememberKey(host)
	a.mu.Lock()
	before, above := a.vmware.message, a.vmware.inventory != nil
	a.vmware.cancel = cancel
	a.vmware.status = "hvconnecting"
	a.vmware.message = "Connecting to Hyper-V host " + host + "."
	if a.hvAuto == nil {
		a.hvAuto = map[string]hvAutoTry{}
	}
	if auto != "" {
		a.hvAuto[key] = hvAutoTry{At: time.Now(), Choice: auto, User: user, Running: true}
	} else {
		a.hvAuto[key] = hvHandTry(user, "")
	}
	a.mu.Unlock()
	switch {
	case auto == hvAutoCurrent:
		a.vmwareLog("Connecting to Hyper-V host %s again with this computer's Windows sign-in, for the migration plans that go to it.", host)
	case auto != "":
		a.vmwareLog("Connecting to Hyper-V host %s again with the remembered account %s, for the migration plans that go to it.", host, user)
	default:
		a.vmwareLog("Connecting to Hyper-V host %s through PowerShell remoting.", host)
	}
	go func() {
		defer cancel()
		info, err := a.hvRemoteRead(ctx, host, user, password)
		used := a.planHostsUsed()
		a.mu.Lock()
		if err == nil {
			hvConnPlace(&a.hvRemote, a.hvBesideLocked(), hvRemoteRuntime{host: host, user: user, password: password, info: info, message: "Connected to " + info.Computer + "."}, where, used)
			delete(a.hvAuto, key)
		} else {
			stopped := errors.Is(err, context.Canceled)
			if stopped {
				err = errors.New("Stopped. Nothing was read.")
			}
			if where {
				a.hvRemote.message, a.hvRemote.failed = err.Error(), true
				a.hvRemote.own = a.hvRemote.info == nil
				a.hvRemote.serial++
			}
			if auto != "" {
				a.hvAuto[key] = hvAutoTry{At: time.Now(), Choice: auto, User: user, Failed: err.Error()}
			} else if stopped {
				delete(a.hvAuto, key)
			} else {
				a.hvAuto[key] = hvHandTry(user, err.Error())
			}
		}
		a.mu.Unlock()
		if err != nil {
			if auto == hvAutoRemembered && hvRemoteRefused(err.Error()) {
				a.vcRememberStore().Forget(hvRememberKey(host), "The remembered account "+user+" for Hyper-V host "+host+" was refused, so it was forgotten. Connect again.")
			}
			password = ""
			a.vmwareLog("%s", err.Error())
			if auto != "" {
				// Nobody asked for this try, and the plans that wait for the
				// host say why themselves. Left in the line every VM tool
				// shows, the error stayed there for good (rule 724).
				a.mu.Lock()
				a.vmware.message = before
				a.mu.Unlock()
				a.finishVMwareAction(idle, "")
				return
			}
			a.finishVMwareAction(idle, "Connecting to Hyper-V host "+host+" failed: "+err.Error())
			return
		}
		if noteErr := a.hvRemoteLastStore().Note(host, user); noteErr != nil {
			a.vmwareLog("The account used for %s could not be noted: %s", host, noteErr.Error())
		}
		if store := a.vcRememberStore(); user != "" && store.Enabled() {
			if rememberErr := store.Remember(hvRememberKey(host), user, password, "", time.Now()); rememberErr != nil {
				a.vmwareLog("The account for %s could not be remembered: %s", host, rememberErr.Error())
			}
		}
		password = ""
		name := info.Computer
		if info.Cluster != "" {
			name += " in failover cluster " + info.Cluster
		}
		message := "Connected to Hyper-V host " + name + ". " + info.Support
		a.vmwareLog("%s", message)
		if above && before != "" {
			// Virtualization Platforms shows this line above the inventory it
			// has open, which is not this host's.
			message = before
		}
		a.finishVMwareAction(idle, message)
		if runner := a.plansRunner(); runner != nil {
			go runner.Sweep()
		}
	}()
	return 0, ""
}

// hvRemoteRefused says whether a remoting error means the account was
// refused (and not that the host could not be reached).
func hvRemoteRefused(message string) bool {
	m := strings.ToLower(message)
	return strings.Contains(m, "access is denied") || strings.Contains(m, "user name or password is incorrect") || strings.Contains(m, "logon failure")
}

// plansRunner is the migration plans' runner, or nil before it starts.
func (a *application) plansRunner() *mbRunner {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.plans.runner
}

// planHostsUsed has the Hyper-V hosts migration plans go to. Never call it
// with a.mu held.
func (a *application) planHostsUsed() map[string]bool {
	if runner := a.plansRunner(); runner != nil {
		return runner.RemoteHostsUsed()
	}
	return map[string]bool{}
}

// hvBesideLocked is a.hvBeside, made on first use. Caller holds a.mu.
func (a *application) hvBesideLocked() map[string]*hvRemoteRuntime {
	if a.hvBeside == nil {
		a.hvBeside = map[string]*hvRemoteRuntime{}
	}
	return a.hvBeside
}

// hvConnLocked is the connection to a Hyper-V host or cluster, or nil. Caller
// holds a.mu.
func (a *application) hvConnLocked(host string) *hvRemoteRuntime {
	return hvConnFor(&a.hvRemote, a.hvBeside, host)
}

// hvConnsLocked are all connections, the one in Where first. Caller holds
// a.mu.
func (a *application) hvConnsLocked() []*hvRemoteRuntime {
	return hvConnList(&a.hvRemote, a.hvBeside)
}

// hvConnReachingLocked is the connection whose host or cluster has node, or
// nil. Caller holds a.mu.
func (a *application) hvConnReachingLocked(node string) *hvRemoteRuntime {
	for _, c := range a.hvConnsLocked() {
		if hvConnReaches(c, node) {
			return c
		}
	}
	return nil
}

// connectPlanHostAgain connects a waiting plan's Hyper-V host again by
// itself, beside any other host, unless it is connected already, another
// VMware step runs, or the last connection used a typed account that is not
// remembered. force (Sync now, Retry) ignores the wait after a failure.
func (a *application) connectPlanHostAgain(host string, force bool) {
	host = strings.TrimSpace(host)
	if host == "" {
		return
	}
	key := vcRememberKey(host)
	now := time.Now()
	a.mu.Lock()
	busy := a.vmware.action != "" || a.closing || a.installing
	held := a.hvConnLocked(host) != nil
	last := a.hvAuto[key]
	a.mu.Unlock()
	if busy || held || !hvAutoDue(last, now, force) {
		return
	}
	store := a.vcRememberStore()
	lastUser, recorded := a.hvRemoteLastStore().User(host)
	choice := hvRemoteAutoChoice(store.Has(hvRememberKey(host)), lastUser, recorded)
	user, password := "", ""
	switch choice {
	case "":
		return
	case hvAutoRemembered:
		var ok bool
		if user, password, _, ok = store.Get(hvRememberKey(host)); !ok {
			store.Forget(hvRememberKey(host), "The remembered account for Hyper-V host "+host+" could not be read on this computer, so it was forgotten. Connect again.")
			return
		}
	}
	a.startHVRemoteConnect(host, user, password, choice, false)
}

// notePlanHostWaiting adds a host to the hosts plans wait for at once
// (Sync now), before the next 20-second refresh.
func (a *application) notePlanHostWaiting(host string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hvWaitHosts = hvHostsWith(a.hvWaitHosts, host)
}

// connectWaitingPlanHosts connects the Hyper-V host of every remote plan
// that waits for it (runVCAutoSignIn calls it every 20 seconds).
func (a *application) connectWaitingPlanHosts() {
	runner := a.plansRunner()
	if runner == nil {
		return
	}
	hosts := runner.WaitingRemoteHosts()
	recent := runner.RecentRemoteHosts()
	a.mu.Lock()
	// A host whose account a roll back or fix-up asked for stays listed
	// until it is connected.
	for key, host := range a.hvAsked {
		if a.hvConnLocked(host) != nil {
			delete(a.hvAsked, key)
		} else {
			hosts = hvHostsWith(hosts, host)
		}
	}
	a.hvWaitHosts = hosts
	// The hosts of recent cutovers are tried once after a start: their new
	// VMs can still be rolled back, fixed up and opened (fault 300).
	finished := []string{}
	for _, host := range recent {
		if a.hvConnLocked(host) == nil && a.hvAuto[vcRememberKey(host)] == (hvAutoTry{}) {
			finished = append(finished, host)
		}
	}
	a.mu.Unlock()
	for _, host := range hosts {
		a.connectPlanHostAgain(host, false)
	}
	for _, host := range finished {
		a.connectPlanHostAgain(host, false)
	}
}

// askPlanHostAccount lists a host among those that need an account, so the
// window for it opens from the message that names it.
func (a *application) askPlanHostAccount(host string) {
	a.mu.Lock()
	if a.hvAsked == nil {
		a.hvAsked = map[string]string{}
	}
	a.hvAsked[vcRememberKey(host)] = host
	a.mu.Unlock()
	a.notePlanHostWaiting(host)
}

// hvWaitViewsLocked lists the hosts plans wait for. Caller holds a.mu.
func (a *application) hvWaitViewsLocked() []hvWaitView {
	list := []hvWaitView{}
	for _, host := range a.hvWaitHosts {
		if a.hvConnLocked(host) != nil {
			continue
		}
		last := a.hvAuto[vcRememberKey(host)]
		user, _ := a.hvRemoteLastStore().User(host)
		if last.User != "" {
			user = last.User
		}
		list = append(list, hvWaitView{Host: host, Text: a.hvRemoteWaitLocked(host), Connecting: last.Running, User: user, Details: hvWaitDetails(last)})
	}
	return list
}

// hvRemoteWaitLocked says why a remote plan waits for its host. Caller
// holds a.mu.
func (a *application) hvRemoteWaitLocked(host string) string {
	lastUser, recorded := a.hvRemoteLastStore().User(host)
	last := a.hvAuto[vcRememberKey(host)]
	if last == (hvAutoTry{}) {
		// Not tried yet: say what the next try (within 20 seconds) uses.
		store := a.vcRememberStore()
		switch hvRemoteAutoChoice(store.Has(hvRememberKey(host)), lastUser, recorded) {
		case hvAutoRemembered:
			user, _, _, _ := store.Get(hvRememberKey(host))
			last = hvAutoTry{Running: true, User: user}
		case hvAutoCurrent:
			last = hvAutoTry{Running: true}
		}
	}
	return hvRemoteWaitText(host, last, lastUser)
}
