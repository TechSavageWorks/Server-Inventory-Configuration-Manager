//go:build windows

package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// readHypervOldVMs reads the old VMs of checks from their Hyper-V hosts. One
// that can't be read doesn't keep the others from being read.
func (a *application) readHypervOldVMs(due []mbOldVMCheck, force bool) (map[string]vmOldVMRead, error) {
	if a.downRecord(due[0].Server, due[0].VMID, due[0].Name).Source.Kind != "hyperv" {
		return nil, errMBOldVMNoSignIn
	}
	reads := map[string]vmOldVMRead{}
	var first error
	failed := 0
	for _, check := range due {
		if !force && !hypervOldVMTry(check.Plan+"|"+check.VMID, time.Now()) {
			continue
		}
		if !force && failed >= 2 {
			continue // The host doesn't answer: the others wait for the next try.
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		read, err := a.readSourceVM(ctx, check)
		cancel()
		if err != nil {
			failed++
		}
		if err == nil {
			failed = 0
			reads[check.VMID] = read
			hypervOldVMRead(check.Plan + "|" + check.VMID)
		} else if first == nil {
			first = err
		}
	}
	return reads, first
}

// fixHypervOldVM shuts the old VM down when it runs, and stops it from
// starting with its host. Roll back starts it and puts the start back.
func (a *application) fixHypervOldVM(runner *mbRunner, target mbOldVMCheck) error {
	if !a.beginCriticalOperation() {
		return errors.New("an update is being installed")
	}
	defer a.endCriticalOperation()
	mbOldVMReading.Lock()
	defer mbOldVMReading.Unlock()
	// Never while the VM is being rolled back (rule 584).
	a.rollback.names.Lock()
	defer a.rollback.names.Unlock()
	a.mu.Lock()
	store := a.rbStoreLocked()
	a.mu.Unlock()
	if list, err := store.List(); err == nil {
		if rec := rbLatestFor(list, target.Name); rec != nil && strings.EqualFold(rec.Source.VMID, target.VMID) && rec.State == rbStateRunning {
			return errors.New(target.Name + " is being rolled back, so its old VM is not changed")
		}
	}
	log := func(text string) { a.vmwareLogFor(target.Name, "%s", text) }
	ctx := context.Background()
	read, err := a.readSourceVM(ctx, target)
	if err != nil {
		return err
	}
	if !read.Missing {
		host := a.hypervSourceHostNow(ctx, a.downRecord(target.Server, target.VMID, target.Name), log)
		if read.PowerState != "poweredOff" {
			a.noteOldVMRan(target, read)
			log("Shutting down the old VM " + read.Name + " through Windows, because the new VM has taken over.")
			state, err := host.Shutdown(ctx, target.VMID)
			if err != nil || state != "poweredOff" {
				why := "It was asked to shut down 20 minutes ago and still runs."
				if err != nil {
					why = err.Error()
				}
				log("The old VM " + read.Name + " did not shut down: " + why)
				return &userMsg{Say: "The old VM " + read.Name + " did not shut down.", Do: "Turn it off in Hyper-V Manager on its old host, then check the old VM again.", Details: why}
			}
			log("The old VM " + read.Name + " was shut down.")
		}
		var result struct {
			Held bool `json:"held"`
		}
		if err := host.run(ctx, "HoldStart", target.VMID, []string{"-VMName", read.Name}, &result); err != nil {
			return err
		}
		if result.Held {
			if list, err := store.List(); err == nil {
				if rec := rbLatestFor(list, target.Name); rec != nil && strings.EqualFold(rec.Source.VMID, target.VMID) {
					if _, err := store.Update(rec.ID, func(r *rbRecord) error { r.Source.StartHeld = true; return nil }); err == nil {
						a.rbRefresh()
					}
				}
			}
		}
		if read, err = a.readSourceVM(ctx, target); err != nil {
			return err
		}
	}
	return runner.SetOldVM(target.Plan, target.VMID, read)
}
