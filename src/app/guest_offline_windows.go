//go:build windows

package main

// The Windows side of Fix up without an account (guest_offline.go): the
// host scripts run here when this computer holds the VM, or on the
// connected Hyper-V host's node through PowerShell remoting.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	// guestOfflineWait is how long the host waits for the guest's report
	// after it started the VM.
	guestOfflineWait      = 30 * time.Minute
	guestOfflinePollEvery = 20 * time.Second
)

// runHostScript runs a generated script on the Hyper-V host: here from a
// file (the scripts are too long for a command line), or on host through
// PowerShell remoting with the connected host's account.
func (a *application) runHostScript(ctx context.Context, host, script string) ([]string, error) {
	if host == "" || strings.EqualFold(host, a.computerName) {
		runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
		if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
			return nil, err
		}
		directory, err := os.MkdirTemp(runtimeRoot, "HostScript-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(directory)
		path := filepath.Join(directory, "Host-Step.ps1")
		if err := os.WriteFile(path, []byte(script), 0600); err != nil {
			return nil, err
		}
		command := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", path)
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		out, err := command.CombinedOutput()
		lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
		if err != nil {
			if parseErr := guestOfflineParse(lines, &struct{}{}); parseErr == nil {
				return lines, nil
			}
			return lines, fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return lines, nil
	}
	a.mu.Lock()
	user, password := a.hostAccountLocked(host)
	a.mu.Unlock()
	var result struct {
		Lines []string `json:"lines"`
	}
	err := a.runHVRemote(ctx, host, user, password, "Create", script, &result)
	return result.Lines, err
}

// guestOfflineReport returns the print pattern for where the script runs.
func (a *application) guestOfflineReport(host string) string {
	if host == "" || strings.EqualFold(host, a.computerName) {
		return "[Console]::Out.WriteLine(%s)"
	}
	return "Write-Output (%s)"
}

// startOfflineFixup fixes a new VM up without a guest account, in the
// background. The VM is shut down through Windows, so it is a critical
// operation until the VM runs again.
func (a *application) startOfflineFixup(vm vmMachine, hyperVID, host string) error {
	if err := a.rollingBack(hyperVID); err != nil {
		return err
	}
	a.fixups.Release(hyperVID, false)
	if !vmHyperVIDPattern.MatchString(hyperVID) {
		return errors.New("the new VM's Hyper-V ID is not known")
	}
	if lxIsLinux(vm) {
		return errors.New(vm.Name + " runs Linux; use A Linux machine, over SSH in Prepare and fix up")
	}
	if host == "" && !vmHyperVHere() {
		return errors.New("this computer is not a Hyper-V host")
	}
	if host != "" && !strings.EqualFold(host, a.computerName) {
		a.localCluster()
		a.mu.Lock()
		err := a.guestCheckHostLocked(host)
		a.mu.Unlock()
		if err != nil {
			return err
		}
	}
	plan, err := guestAutoFixPlanWith(vm, guestAutoFixDefaults(), a.cxGuestExtra(vm, hyperVID))
	if err != nil {
		return err
	}
	plan = guestAddIdentityCheck(plan, hyperVID)
	engine, err := embeddedPayloads.ReadFile(guestEngineName)
	if err != nil {
		return err
	}
	var capture []byte
	kept := guestKeptForVM(a.guestTargetsRoot(), vm)
	if kept.Path != "" {
		capture, _ = os.ReadFile(kept.Path)
	}
	run := guestOfflineNewRun()
	input := guestOfflineInput{VMID: hyperVID, VMName: vm.Name, Run: run, Engine: engine, Plan: plan, Capture: capture, ShutdownMinutes: 10, Report: a.guestOfflineReport(host), Move: mfFiles(mfScript, "", nil, vm.Name, nil)}
	if err := guestOfflineCheck(input); err != nil {
		return err
	}
	if previous := a.fixups.Get(vm.Name); previous != nil && (previous.State == guestFixWaiting || previous.State == guestFixRunning) {
		return errors.New("the fix-up of " + vm.Name + " is still running")
	}
	if !a.beginCriticalOperation() {
		return errors.New("an update is being installed")
	}
	now := time.Now().UTC()
	starting := guestFixStatus{VM: vm.Name, HyperVID: hyperVID, Host: host, Via: guestOfflineVia, State: guestFixRunning, Message: "Shutting " + vm.Name + " down through Windows to write the fix-up onto its disk.", Started: now}
	a.fixups.Set(starting)
	go func() {
		defer a.endCriticalOperation()
		log := func(text string) { a.vmwareLogFor(vm.Name, "%s", text) }
		noWindows := false
		finish := func(state, message string, report *guestAutoFixReport) {
			status := guestFixStatus{VM: vm.Name, HyperVID: hyperVID, Host: host, Via: guestOfflineVia, State: state, Message: message, Started: now, Finished: time.Now().UTC(), NoWindows: noWindows}
			if report != nil {
				status.Steps = report.Steps
			}
			a.fixups.Set(status)
			log(message)
			if state == guestFixDone || state == guestFixWarning {
				a.markSourceAfterFixup(vm.Name)
			}
			a.cxRunAfter(vm.Name, hyperVID, state)
		}
		if err := a.oldVMOffBeforeStart(context.Background(), vm.Name, hyperVID, host, "run the fix-up again", func(text string) {
			a.fixups.Set(guestFixStatus{VM: vm.Name, HyperVID: hyperVID, Host: host, Via: guestOfflineVia, State: guestFixRunning, Message: text, Started: now})
			log(text)
		}); err != nil {
			finish(guestFixFailed, err.Error(), nil)
			return
		}
		a.fixups.Set(starting)
		a.checkpointBeforeFixup(vm.Name, hyperVID, host)
		log("Fixing up " + vm.Name + " without a guest account: shutting it down through Windows, writing a one-time startup fix-up onto its disk from the Hyper-V host, then starting it.")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		lines, err := a.runHostScript(ctx, host, guestOfflineStageScript(input))
		cancel()
		var stage guestOfflineStage
		if parseErr := guestOfflineParse(lines, &stage); parseErr != nil && err == nil {
			err = parseErr
		}
		cause := ""
		if stage.RepairLog != "" {
			log("Windows Startup Repair's log on " + vm.Name + "'s disk (SrtTrail.txt, written " + stage.RepairAt + "):\n" + stage.RepairLog)
			if c := guestOfflineRepairCause(stage.RepairLog); c != "" {
				cause = " Windows' own repair log " + guestOfflineLogWhen(stage.RepairAt) + " says why it did not start: " + c + "."
			}
		}
		if err == nil && stage.Error != "" {
			err = errors.New(stage.Error)
		}
		if err != nil {
			if stage.NoWindows {
				noWindows = true
				finish(guestFixFailed, err.Error(), nil)
			} else {
				finish(guestFixFailed, vm.Name+" was not fixed up offline: "+err.Error()+cause, nil)
			}
			return
		}
		if cause != "" {
			log(strings.TrimSpace(cause))
		}
		log("Wrote the fix-up into " + vm.Name + " (" + stage.Disk + ") and started it. Waiting for its report through Hyper-V data exchange.")
		a.fixups.Set(guestFixStatus{VM: vm.Name, HyperVID: hyperVID, Host: host, Via: guestOfflineVia, State: guestFixWaiting, Message: vm.Name + " is starting; the fix-up runs before anyone signs in and reports back here.", Started: now, WaitUntil: time.Now().UTC().Add(guestOfflineWait)})
		deadline := time.Now().Add(guestOfflineWait)
		last, answered := "", false
		for time.Now().Before(deadline) {
			a.kicks.Wait(waitKickKey("fixup", vm.Name), guestOfflinePollEvery)
			if a.fixups.Held(hyperVID) {
				if a.rollingBack(hyperVID) != nil {
					// Its end is not known yet, and a failed one goes on here.
					deadline = deadline.Add(guestOfflinePollEvery)
					continue
				}
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			lines, err := a.runHostScript(ctx, host, guestOfflinePollScript(hyperVID, vm.Name, a.guestOfflineReport(host)))
			cancel()
			var poll guestOfflinePoll
			if err == nil {
				err = guestOfflineParse(lines, &poll)
			}
			if err != nil {
				last = err.Error()
				continue
			}
			if !poll.Found {
				finish(guestFixFailed, "The VM "+vm.Name+" with the ID the cutover recorded is no longer on the host; its offline fix-up result is unknown.", nil)
				return
			}
			report, state, message, ok := guestOfflineResult(poll.Value, run)
			if ok {
				if message != "" {
					finish(state, vm.Name+" was not fixed up offline: "+strings.TrimRight(message, ". ")+".", nil)
				} else {
					state = guestFixStaticNotPutBack(vm, report, state, kept.Static...)
					finish(state, guestFixSummary(vm.Name, state, report), report)
				}
				return
			}
			// Windows that answered once is up, also while it restarts.
			answered = answered || poll.Guest
			poll.Guest = answered
			last = poll.waiting(vm.Name, run)
			a.fixups.Tried(vm.Name, last)
		}
		finish(guestFixFailed, vm.Name+" did not report its offline fix-up within "+fmt.Sprint(int(guestOfflineWait/time.Minute))+" minutes ("+last+"). Open its console: the fix-up keeps its log in C:\\ProgramData\\Server Inventory and Migration Manager\\Guest-Migration\\Guest-Migration.log. A domain policy that turns off local Group Policy, or turned-off Data exchange, stops it. If the log shows it finished, use Mark as fixed up.", nil)
	}()
	return nil
}

// guestFixVMFor finds a VM by name in any inventory open in Discovery,
// the one shown first.
func (a *application) guestFixVMFor(name string) *vmMachine {
	a.mu.Lock()
	defer a.mu.Unlock()
	inventories := []*vmInventory{a.vmware.inventory}
	for _, c := range a.vmware.waiting() {
		inventories = append(inventories, c.inventory)
	}
	for _, inventory := range inventories {
		if inventory == nil {
			continue
		}
		for index := range inventory.VMs {
			if strings.EqualFold(inventory.VMs[index].Name, strings.TrimSpace(name)) {
				vm := inventory.VMs[index]
				return &vm
			}
		}
	}
	return nil
}

// guestFixFindVM finds the old VM a fix-up needs: in a tab open in
// Discovery, else in the read saved on this computer of the server the
// migration plan came from (guest_fixsource.go). It returns the message to
// show when neither has it.
func (a *application) guestFixFindVM(name string) (*vmMachine, error) {
	if vm := a.guestFixVMFor(name); vm != nil {
		return vm, nil
	}
	sources := a.plansRunner().FixSources(name)
	last := a.discoveryLastStore().Last()
	root := a.vmwareOutputRoot()
	tried := map[string]bool{}
	for _, source := range sources {
		for _, folder := range guestFixSavedFolders(last, root, source.Server, safeName(source.Server)) {
			if tried[strings.ToLower(folder)] {
				continue
			}
			tried[strings.ToLower(folder)] = true
			inventory, err := readVMwareInventoryFolder(folder)
			if err != nil || !strings.EqualFold(inventory.Server, source.Server) {
				continue
			}
			if vm := guestFixPickVM(inventory, source.VMID, name); vm != nil {
				a.vmwareLogFor(vm.Name, "Using the read of %s saved in %s for %s's network adapters and IP settings, because no tab in Discovery has it open.", inventory.Server, folder, vm.Name)
				return vm, nil
			}
		}
	}
	return nil, guestFixNotFound(strings.TrimSpace(name), sources)
}

// guestFixLocateScript says where a Hyper-V VM runs, read only: HERE when
// this computer has it, NODE <name> when this computer's failover cluster
// gives it to another node, else NOTFOUND.
func guestFixLocateScript(id string) string {
	return `$ErrorActionPreference = 'Stop'
$id = ` + vmPSQuote(id) + `
try { if (Hyper-V\Get-VM -Id $id -ErrorAction SilentlyContinue) { [Console]::Out.WriteLine('HERE'); return } } catch { }
try {
    Import-Module FailoverClusters -ErrorAction Stop
    foreach ($r in @(FailoverClusters\Get-ClusterResource -ErrorAction Stop | Where-Object { [string]$_.ResourceType -eq 'Virtual Machine' })) {
        $p = $r | FailoverClusters\Get-ClusterParameter -Name VmID -ErrorAction SilentlyContinue
        if ($p -and ([string]$p.Value) -eq $id) { [Console]::Out.WriteLine('NODE ' + [string]$r.OwnerNode.Name); return }
    }
} catch { }
[Console]::Out.WriteLine('NOTFOUND')
`
}

// guestFixHostFor works out which Hyper-V computer runs the new VM now and
// makes sure this computer can reach it (AGENTS rule 160). The host recorded
// at the cutover is only a hint: a cluster moves VMs between nodes
// (failover, Make room, live migration), and PowerShell Direct reaches a VM
// only on the node it runs on now, so the owner is asked of this computer,
// its cluster and the connected host or cluster each time. A node that is
// not connected yet is connected by itself with the remembered account or
// this Windows sign-in; only when that cannot work is the message returned,
// with a button that connects.
func (a *application) guestFixHostFor(name, hyperVID, host string) (string, error) {
	host = strings.TrimSpace(host)
	if mbSameNode(host, a.computerName) {
		host = ""
	}
	if host == "" && !vmHyperVHere() && hyperVID == "" {
		return host, &userMsg{Say: "This computer is not a Hyper-V host, and " + name + "'s Hyper-V host is not known", Do: "Open this application on the Hyper-V host that runs " + name + ", or connect to that host in Move VMs"}
	}
	node, err := a.vmOwnerNode(context.Background(), hyperVID, name, host, func(text string) { a.vmwareLogFor(name, "%s", text) })
	if err != nil {
		return host, &userMsg{Say: "This computer could not find which Hyper-V host runs " + name + " now", Do: "Check that the Hyper-V hosts of its cluster are on and reachable, then try again", Fix: &userFix{Label: "Open Move VMs", Action: "tool", Tool: "movevms"}, Details: err.Error()}
	}
	if node == "" {
		if !vmHyperVHere() {
			return "", &userMsg{Say: name + " is not on this computer, and no Hyper-V host answered that it runs " + name, Do: "Open this application on the Hyper-V host that runs " + name + ", or connect to that host in Move VMs", Fix: &userFix{Label: "Open Move VMs", Action: "tool", Tool: "movevms"}}
		}
		return "", nil
	}
	return node, a.guestFixReach(name, node)
}

// vmShortHost is a computer's name without its domain (an address stays
// whole).
func vmShortHost(name string) string {
	name = strings.TrimSpace(name)
	if net.ParseIP(name) != nil {
		return strings.ToLower(name)
	}
	if dot := strings.Index(name, "."); dot > 0 {
		name = name[:dot]
	}
	return strings.ToLower(name)
}

// guestFixReach makes sure node is the connected Hyper-V host or one of its
// cluster nodes, connecting it by itself beside any other host.
func (a *application) guestFixReach(name, node string) error {
	a.localCluster()
	a.mu.Lock()
	err := a.guestCheckHostLocked(node)
	a.mu.Unlock()
	if err == nil {
		return nil
	}
	// The account is kept under the name that the plan uses for the host.
	target := node
	if runner := a.plansRunner(); runner != nil {
		if host := runner.RemoteHostFor(node); host != "" {
			target = host
		}
	}
	connect := &userFix{Label: "Connect to " + target, Action: "hvask", Host: target}
	user, password := "", ""
	store := a.vcRememberStore()
	lastUser, recorded := a.hvRemoteLastStore().User(target)
	switch hvRemoteAutoChoice(store.Has(hvRememberKey(target)), lastUser, recorded) {
	case hvAutoRemembered:
		user, password, _, _ = store.Get(hvRememberKey(target))
	case hvAutoCurrent:
	default:
		a.askPlanHostAccount(target)
		return &userMsg{Say: name + " runs on " + node + ", which is not connected", Do: "Connect to " + target + " with the account you used last time, then try again", Fix: connect}
	}
	choice := hvAutoCurrent
	if user != "" {
		choice = hvAutoRemembered
	}
	// Another host may just be connecting, or this one after a start.
	for wait := time.Now().Add(2 * time.Minute); time.Now().Before(wait); time.Sleep(time.Second) {
		a.mu.Lock()
		busy, reached := a.vmware.action == "hvconnect", a.guestCheckHostLocked(node) == nil
		a.mu.Unlock()
		if reached {
			return nil
		}
		if !busy {
			break
		}
	}
	if status, _ := a.startHVRemoteConnect(target, user, password, choice, false); status != 0 {
		return &userMsg{Say: name + " runs on " + node + ", which is not connected, and another step is running", Do: "Wait for it to finish, then try again", Fix: connect}
	}
	password = ""
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		a.mu.Lock()
		running := a.vmware.action == "hvconnect"
		err = a.guestCheckHostLocked(node)
		failed := a.hvAuto[vcRememberKey(target)].Failed
		a.mu.Unlock()
		if err == nil {
			return nil
		}
		if !running {
			a.askPlanHostAccount(target)
			return &userMsg{Say: name + " runs on " + node + ", and this computer could not connect to it", Do: "Connect to " + target + " with an account that is an administrator there, then try again", Fix: connect, Details: failed}
		}
	}
	return &userMsg{Say: name + " runs on " + node + ", and connecting to it is taking a while", Do: "Try again in a minute", Fix: connect}
}

// planFixUpOffline says whether the migration plan named plan fixes new VMs
// up from the host when no guest account is held.
func (a *application) planFixUpOffline(plan, vmName string) bool {
	a.mu.Lock()
	runner := a.plans.runner
	a.mu.Unlock()
	return runner.FixUpOffline(plan, vmName)
}
