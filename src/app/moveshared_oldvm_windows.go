//go:build windows

package main

import (
	"context"
	"sync/atomic"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// msOldVMDone is the cut-over live server jobs whose old VM was already
// handled (or found to be none), by agent|job, so each is done once.
func (a *application) msOldVMDonePath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "plan-old-vms.json")
}

func (a *application) msOldVMDone() map[string]string {
	done := map[string]string{}
	if raw, err := os.ReadFile(a.msOldVMDonePath()); err == nil {
		json.Unmarshal(raw, &done)
	}
	return done
}

func (a *application) msSaveOldVMDone(done map[string]string) {
	raw, err := json.MarshalIndent(done, "", "  ")
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(a.msOldVMDonePath()), 0o700)
	os.WriteFile(a.msOldVMDonePath(), raw, 0o600)
}

// msOldVMs disconnects and renames the old VMware VM of each cut-over live
// server job in a plan that says so (rule 371), as a plan's VM cutover
// does (afterCutover): only the one powered-off VM that carries the
// server's name, with the vSphere sign-in this console holds. A SQL Server
// or domain controller, or a plan in its rollback window, keeps its name
// for now (roleChecksHoldSource) and is tried again later.
var msOldVMBusy atomic.Bool

func (a *application) msOldVMs(work []msOldVM) {
	if len(work) == 0 || !msOldVMBusy.CompareAndSwap(false, true) {
		return
	}
	defer msOldVMBusy.Store(false)
	done := a.msOldVMDone()
	changed := false
	for _, w := range work {
		if _, ok := done[w.Key]; ok {
			continue
		}
		a.mu.Lock()
		inventory := a.vmware.inventory
		var connect vmConnectOptions
		signed := false
		if inventory != nil {
			connect, signed = a.vmware.signInFor(inventory.Server)
		}
		a.mu.Unlock()
		vm, why := msOldVMOf(inventory, w.Server)
		if vm == nil {
			// A physical source has no VM; a later inventory can still
			// find it, so only a clear no-match is recorded.
			if inventory != nil && strings.HasPrefix(why, "no VMware VM") {
				done[w.Key], changed = why, true
			}
			continue
		}
		if !signed {
			continue // tried again once this console signs in to vSphere
		}
		log := func(text string) { a.vmwareLog("Plan %s: %s", w.PlanName, text) }
		folder := filepath.Join(a.vmwareRoot(), safeName(strings.ToLower(inventory.Server)), "Move")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		notes := []string{}
		if _, ok := done[w.Key+"#disconnect"]; w.Disconnect && !ok {
			n, _, err := vmDisconnectSourceAdaptersRecord(ctx, connect, vm.ID, vm.Name, folder, log)
			switch {
			case err != nil:
				notes = append(notes, "the old VM's network adapters were not disconnected: "+err.Error())
			case n > 0:
				notes = append(notes, "the old VM's network adapters were set to not connect")
			}
			if err == nil {
				done[w.Key+"#disconnect"], changed = time.Now().UTC().Format(time.RFC3339), true
			}
		}
		renamed := !w.Rename
		if w.Rename {
			if hold := a.roleChecksHoldSource(vm.Name); hold != "" {
				log(vm.Name + ": " + hold)
			} else if name, _, err := vmMarkSourceMigrated(ctx, connect, vm.ID, vm.Name, "the live server job's target", folder, log); err != nil {
				notes = append(notes, "the old VM was not renamed: "+err.Error())
			} else {
				notes, renamed = append(notes, "the old VM was renamed "+name), true
			}
		}
		cancel()
		for _, note := range notes {
			log(vm.Name + ": " + note + ".")
		}
		if renamed {
			done[w.Key], changed = vm.Name+" handled "+time.Now().UTC().Format(time.RFC3339), true
		}
	}
	if changed {
		a.msSaveOldVMDone(done)
	}
}
