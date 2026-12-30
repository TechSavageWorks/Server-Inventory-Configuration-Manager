package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// mbDownReading lets one pass read at a time: Check now and the loop would
// otherwise read the same hosts twice.
var mbDownReading sync.Mutex

// runDownChecks reads the VMs of stopped cutovers every minute, on its own:
// the checks of all other old VMs can take minutes with a host that is gone
// (lab fault 277).
func (a *application) runDownChecks() {
	ticker := time.NewTicker(mbOldVMLoopEvery)
	defer ticker.Stop()
	for range ticker.C {
		a.mu.Lock()
		closing := a.closing
		a.mu.Unlock()
		if closing {
			return
		}
		a.recheckDownVMs()
	}
}

// recheckDownVMs reads the old VMs a stopped cutover may have left off.
func (a *application) recheckDownVMs() {
	runner, _ := a.mbRunner()
	if runner == nil {
		return
	}
	mbDownReading.Lock()
	defer mbDownReading.Unlock()
	failed := map[string]error{}
	for _, check := range runner.DownsDue() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		read, err := a.readSourceVM(ctx, check)
		cancel()
		problem := ""
		if err != nil {
			problem = "It could not be read from " + check.Server + ": " + strings.TrimSuffix(err.Error(), ".") + "."
			if errors.Is(err, errMBOldVMNoSignIn) {
				problem = "Read " + check.Server + " in Discovery, so this row can say whether the old VM runs."
			}
		}
		runner.SetDown(check.Plan, check.VMID, read, problem)
		ctx, cancel = context.WithTimeout(context.Background(), 2*time.Minute)
		runner.ReadDownNew(ctx, check.Plan, check.VMID, failed)
		cancel()
	}
}

// readSourceVM reads one old VM's power state from its own host now.
func (a *application) readSourceVM(ctx context.Context, check mbOldVMCheck) (vmOldVMRead, error) {
	if options, ok := a.vSphereOptionsFor(check.Server); ok {
		defer func() { options.Password = "" }()
		reads, err := vmReadOldVMs(ctx, options, []string{check.VMID}, nil)
		return mbDownRead(reads, check.VMID, err)
	}
	if session := a.kvm.Get(check.Server); session != nil {
		if !kvmAgentless(session.Source) {
			return vmOldVMRead{}, errors.New("look at it on " + kvmPlatformWords(session.Source))
		}
		host := newKVMSSHHost(session)
		defer host.Close()
		reads, err := kvmReadOldVMs(ctx, host, session.Source, []string{check.VMID})
		return mbDownRead(reads, check.VMID, err)
	}
	rec := a.downRecord(check.Server, check.VMID, check.Name)
	if rec.Source.Kind != "hyperv" {
		return vmOldVMRead{}, errMBOldVMNoSignIn
	}
	state, err := a.hypervSourceHostNow(ctx, rec, nil).State(ctx, check.VMID)
	if hypervSaysNoSuchVM(err) {
		return hypervOldVMGone(a.oldVMHosts(rec, true), func(host string) error {
			_, err := a.hypervHostFor(host, nil).State(ctx, check.VMID)
			return err
		})
	}
	if err != nil {
		return vmOldVMRead{}, err
	}
	return vmOldVMRead{Name: state.Name, PowerState: state.PowerState, StartsAlways: state.StartAction == 4, Source: vmSourceHyperV}, nil
}

func mbDownRead(reads map[string]vmOldVMRead, id string, err error) (vmOldVMRead, error) {
	if err != nil {
		return vmOldVMRead{}, err
	}
	read, ok := reads[id]
	if !ok {
		return vmOldVMRead{}, errors.New("it gave no answer about this VM")
	}
	return read, nil
}

// downRecord describes the old VM as a rollback record does, so the same
// code starts it. Its kind is empty when the server is not open here.
func (a *application) downRecord(server, vmID, name string) *rbRecord {
	rec := &rbRecord{Name: name}
	rec.Source.Server, rec.Source.VMID, rec.Source.Name = server, vmID, name
	a.mu.Lock()
	defer a.mu.Unlock()
	inventory := a.vmware.inventoryFor(server)
	if inventory == nil {
		return rec
	}
	for i := range inventory.VMs {
		if vm := &inventory.VMs[i]; vm.ID == vmID {
			rec.Source.Host, rec.Source.Datacenter = vm.Host, vm.Datacenter
		}
	}
	switch source := kvmSourceOfServerType(inventory.ServerType); {
	case source != "":
		rec.Source.Kind = source
	case strings.EqualFold(inventory.ServerType, hypervServerType):
		rec.Source.Kind = "hyperv"
	default:
		rec.Source.Kind = "vmware"
	}
	return rec
}

// StartOld starts a plan VM's old VM again after its cutover was given up.
func (t *mbHostTarget) StartOld(ctx context.Context, plan *mbPlan, vm *mbVM, log func(string)) error {
	if !t.a.beginCriticalOperation() {
		return errors.New("an update is being installed")
	}
	defer t.a.endCriticalOperation()
	rec := t.a.downRecord(plan.Server, vm.ID, vm.Name)
	if rec.Source.Kind == "" {
		return errors.New("read " + plan.Server + " in Discovery first")
	}
	return (&rbWindowsOps{a: t.a}).StartSource(ctx, rec, log)
}
