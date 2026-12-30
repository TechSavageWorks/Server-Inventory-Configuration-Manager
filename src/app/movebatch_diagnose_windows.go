//go:build windows

package main

// The Windows side of Diagnose start problem (movebatch_diagnose.go). Every
// script runs where the new VM is: here, another node of this computer's
// cluster, or the node of a plan run from an admin computer
// (runPlanHostScriptOn). The boot test is the plan's own test VM path
// (StartTest with bootTest set) and is removed through the same end-test
// script, by its ID and name.

import (
	"context"
	"errors"
	"strings"
	"time"
)

// diagNode is the node the new VM was found on last, else where the plan
// started it.
func diagNode(plan *mbPlan, vm *mbVM) string {
	if d := vm.Diag; d != nil && d.Facts != nil {
		if d.Facts.Found && d.Facts.Host != "" {
			return d.Facts.Host
		}
		if d.Facts.Elsewhere != "" {
			return d.Facts.Elsewhere
		}
	}
	return mbVMNode(plan, vm)
}

// diagNodeNow asks where the new VM runs now (AGENTS rule 160), starting
// from the node it was found on last.
func (t *mbHostTarget) diagNodeNow(ctx context.Context, plan *mbPlan, vm *mbVM, id string) (string, error) {
	return t.planVMNodeNow(ctx, plan, vm, id, diagNode(plan, vm), nil)
}

func (t *mbHostTarget) diagRun(ctx context.Context, plan *mbPlan, node string, script func(report string) string) ([]string, error) {
	lines, runErr, err := t.runPlanHostScriptOn(ctx, plan, node, script)
	if err != nil {
		return lines, err
	}
	return lines, runErr
}

func (t *mbHostTarget) DiagRead(ctx context.Context, plan *mbPlan, vm *mbVM, id string, readDisk bool) (mbDiagFacts, error) {
	read := func(node string) (mbDiagFacts, error) {
		lines, runErr := t.diagRun(ctx, plan, node, func(report string) string { return mbDiagScript(id, readDisk, report) })
		facts, err := mbDiagParse(lines)
		if err != nil && runErr != nil {
			return facts, runErr
		}
		if m, merr := t.a.diagMachine(plan, vm); merr == nil {
			facts.OS = classifyGuestOS(m).Family
		}
		return facts, err
	}
	node, err := t.diagNodeNow(ctx, plan, vm, id)
	if err != nil {
		return mbDiagFacts{}, err
	}
	facts, err := read(node)
	if err == nil && !facts.Found && facts.Elsewhere != "" && !mbSameNode(facts.Elsewhere, node) {
		// The cluster gives the VM's role to another node: read it there.
		if there, err2 := read(facts.Elsewhere); err2 == nil {
			return there, nil
		}
	}
	return facts, err
}

func (t *mbHostTarget) DiagTurnOff(ctx context.Context, plan *mbPlan, vm *mbVM, id string) error {
	node, err := t.diagNodeNow(ctx, plan, vm, id)
	if err != nil {
		return err
	}
	_, err = t.diagRun(ctx, plan, node, func(string) string { return mbDiagTurnOffScript(id, mbDiagVMName(vm)) })
	return err
}

// DiagSecureBoot sets a Windows VM's Secure Boot up for Windows and starts it.
func (t *mbHostTarget) DiagSecureBoot(ctx context.Context, plan *mbPlan, vm *mbVM, id string) error {
	node, err := t.diagNodeNow(ctx, plan, vm, id)
	if err != nil {
		return err
	}
	if err = t.oldVMOffNow(ctx, plan, vm); err != nil {
		return err
	}
	if _, err = t.diagRun(ctx, plan, node, func(string) string { return mbDiagSecureBootScript(id, mbDiagVMName(vm)) }); err != nil {
		return err
	}
	if mbSettingsFor(plan.Settings, vm).FixUp {
		t.a.fixUpAfterStart(plan, vm, id, node)
	}
	return nil
}

// oldVMOffNow asks the old VM's own host, by the VM's ID, right before a new
// VM is started (rule 589).
func (t *mbHostTarget) oldVMOffNow(ctx context.Context, plan *mbPlan, vm *mbVM) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	read, err := t.a.readSourceVM(ctx, mbOldVMCheck{Plan: plan.ID, Server: plan.Server, VMID: vm.ID, Name: vm.Name})
	if err = mbOldVMOff(vm.Name, plan.Server, "start the new VM", read, err); err != nil {
		return err
	}
	return t.a.rollingBack(vm.HyperVID)
}

// oldVMOffBeforeStart is the same check for work that ends with a start of
// a new VM: the fix-up without an account and going back to a checkpoint
// (rule 591). A new VM that is on is not asked about, because nothing new
// comes on, and one without a recorded cutover has no old VM to ask for.
func (a *application) oldVMOffBeforeStart(ctx context.Context, name, hyperVID, host, next string, asking func(string)) (err error) {
	// Asked last, because reading both hosts can take minutes (rule 602).
	defer func() {
		if err == nil {
			err = a.rollingBack(hyperVID)
		}
	}()
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	list, err := store.List()
	if err != nil {
		return errors.New("the record of " + name + "'s cutover could not be read, so the app can't see whether its old VM is off: " + err.Error())
	}
	rec := oldVMRecordOf(list, hyperVID)
	if rec == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if node, err := a.vmOwnerNode(ctx, hyperVID, name, host, nil); err == nil {
		host = node
	}
	var poll guestOfflinePoll
	lines, err := a.runHostScript(ctx, host, guestOfflinePollScript(hyperVID, name, a.guestOfflineReport(host)))
	if err == nil {
		err = guestOfflineParse(lines, &poll)
	}
	if err == nil && poll.Found && poll.State == "Running" {
		return nil
	}
	// This takes a minute or more on a slow host, so it says what it waits for.
	asking("Checking on " + rec.Source.Server + " that the old VM of " + name + " is off.")
	read, err := a.readSourceVM(ctx, mbOldVMCheck{Plan: rec.Plan, Server: rec.Source.Server, VMID: rec.Source.VMID, Name: rec.Source.Name})
	return mbOldVMOff(name, rec.Source.Server, next, read, err)
}

// startNewVM starts a new VM where it is now, once its old VM's own host has
// said that the old VM is off.
func (t *mbHostTarget) startNewVM(ctx context.Context, plan *mbPlan, vm *mbVM, id, name string) (string, error) {
	node, err := t.diagNodeNow(ctx, plan, vm, id)
	if err != nil {
		return "", err
	}
	if err = t.oldVMOffNow(ctx, plan, vm); err != nil {
		return "", err
	}
	_, err = t.diagRun(ctx, plan, node, func(string) string { return mbDiagStartScript(id, name) })
	return node, err
}

// StartMade starts the VM a cutover made and could not start, before it is
// used as the new VM. The steps after a cutover follow in AfterAdopt.
func (t *mbHostTarget) StartMade(ctx context.Context, plan *mbPlan, vm *mbVM, id string) error {
	name := vm.Name
	if vm.Leftover != nil && vm.Leftover.Name != "" {
		name = vm.Leftover.Name
	}
	_, err := t.startNewVM(ctx, plan, vm, id, name)
	return err
}

// DiagStart starts a new VM that is off after its cutover.
func (t *mbHostTarget) DiagStart(ctx context.Context, plan *mbPlan, vm *mbVM, id string) error {
	node, err := t.startNewVM(ctx, plan, vm, id, mbDiagVMName(vm))
	if err != nil {
		return err
	}
	// A fix-up that is done, or done by hand, is not run again.
	if now := t.a.fixups.Get(vm.Name); mbSettingsFor(plan.Settings, vm).FixUp && (now == nil || now.State == guestFixFailed) {
		t.a.fixUpAfterStart(plan, vm, id, node)
	}
	return nil
}

// fixUpAfterStart runs the fix-up a new VM missed because Windows did not
// start on it. One that still waits for Windows carries on by itself.
func (a *application) fixUpAfterStart(plan *mbPlan, vm *mbVM, id, node string) {
	if now := a.fixups.Get(vm.Name); now != nil && (now.State == guestFixWaiting || now.State == guestFixRunning) {
		return
	}
	m, err := a.diagMachine(plan, vm)
	if err == nil {
		m.Name = vm.Name
		a.mu.Lock()
		user := a.guestAuto.user
		a.mu.Unlock()
		if wanted, _ := guestAutoFixWanted(m, true, user); !wanted && a.planFixUpOffline(plan.Name, vm.Name) {
			err = a.startOfflineFixup(m, id, node)
		} else {
			err = a.startAutoFixup(m, id, node, false)
		}
	}
	if err != nil {
		a.vmwareLogFor(vm.Name, "The fix-up did not start again: %s. Run it from this VM's row once Windows has started.", err.Error())
	}
}

func (t *mbHostTarget) DiagNewIdentity(ctx context.Context, plan *mbPlan, vm *mbVM, id, guid, serial string) ([]string, error) {
	node, err := t.diagNodeNow(ctx, plan, vm, id)
	if err != nil {
		return nil, err
	}
	return t.diagRun(ctx, plan, node, func(report string) string {
		return mbDiagIdentityScript(id, mbDiagVMName(vm), guid, serial, report)
	})
}

func (t *mbHostTarget) BootTestStart(ctx context.Context, plan *mbPlan, vm *mbVM, log func(string)) (*mbBootTest, error) {
	test := *vm
	test.bootTest = true
	test.Test = nil
	test.testPoint = time.Time{}
	made, err := t.StartTest(ctx, plan, &test, log)
	if made == nil {
		return nil, err
	}
	bt := &mbBootTest{Name: made.Name, VMID: made.VMID, Folder: made.Folder, Copies: made.Copies, Children: made.Children, Started: made.Started}
	if mbRemote(plan) {
		bt.Node = mbHANode(plan)
	}
	return bt, err
}

func (t *mbHostTarget) BootTestState(ctx context.Context, plan *mbPlan, bt *mbBootTest) (string, string, error) {
	if bt.VMID == "" {
		return "", "", errors.New("the boot test VM has no recorded ID")
	}
	lines, runErr := t.diagRun(ctx, plan, bt.Node, func(report string) string { return mbBootTestStateScript(bt, report) })
	state, heartbeat, err := mbBootTestStateParse(lines)
	if err != nil && runErr != nil {
		return "", "", runErr
	}
	return state, heartbeat, err
}

func (t *mbHostTarget) BootTestEnd(ctx context.Context, plan *mbPlan, bt *mbBootTest, log func(string)) error {
	test := &mbTest{Name: bt.Name, VMID: bt.VMID, Folder: bt.Folder, Copies: bt.Copies, Children: bt.Children}
	log("Removing the boot test VM " + bt.Name + " and its child disks.")
	_, err := t.diagRun(ctx, plan, bt.Node, func(string) string { return mbEndTestScript(test) })
	return err
}

// diagMachine finds the plan VM's source VM for a boot test: the old VM
// is usually renamed MIGRATED after the cutover, and its server may not be
// open in Discovery any more, so it is found by ID in any open tab, then in
// the saved reads of the plan's server.
func (a *application) diagMachine(plan *mbPlan, vm *mbVM) (vmMachine, error) {
	a.mu.Lock()
	inventory := a.vmware.inventoryFor(plan.Server)
	a.mu.Unlock()
	if m := guestFixPickVM(inventory, vm.ID, vm.Name); m != nil {
		return *m, nil
	}
	last := a.discoveryLastStore().Last()
	for _, folder := range guestFixSavedFolders(last, a.vmwareOutputRoot(), plan.Server, safeName(plan.Server)) {
		saved, err := readVMwareInventoryFolder(folder)
		if err != nil || !strings.EqualFold(saved.Server, plan.Server) {
			continue
		}
		if m := guestFixPickVM(saved, vm.ID, vm.Name); m != nil {
			return *m, nil
		}
	}
	return vmMachine{}, errors.New("the old VM's settings were not found: read " + plan.Server + " again in Discovery, then run the boot test again")
}

// earlierRead is what is known of a server from before: the inventory open
// now, else its last saved read; nil when there is none.
func (a *application) earlierRead(server string) *vmInventory {
	a.mu.Lock()
	inventory := a.vmware.inventoryFor(server)
	a.mu.Unlock()
	if inventory != nil {
		return inventory
	}
	for _, folder := range guestFixSavedFolders(a.discoveryLastStore().Last(), a.vmwareOutputRoot(), server, safeName(server)) {
		if saved, err := readVMwareInventoryFolder(folder); err == nil && strings.EqualFold(saved.Server, server) {
			return saved
		}
	}
	return nil
}
