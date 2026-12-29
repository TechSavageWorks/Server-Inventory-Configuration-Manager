//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

func (a *application) msOldVMDonePath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "plan-old-vms.json")
}

// msOldVMSince is when this console first ran a version that changes old VMs
// by itself only for cutovers made from then on (rule 409). A file that
// cannot be read or written counts as now, so nothing older is changed.
func (a *application) msOldVMSince() time.Time {
	path := filepath.Join(a.update.appDataRoot, "Replication", "plan-old-vms-since.json")
	return msReadSince(path, time.Now())
}

func (a *application) msOldVMDone() map[string]msOldVMRecord {
	done := map[string]msOldVMRecord{}
	if raw, err := os.ReadFile(a.msOldVMDonePath()); err == nil {
		json.Unmarshal(raw, &done)
	}
	return done
}

func (a *application) msSaveOldVMDone(done map[string]msOldVMRecord) {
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

// msOldVMHeld are the old VMs of cutovers from before the update, by
// agent|job: only a person's press changes them (rule 409).
var msOldVMHeld atomic.Pointer[map[string]msOldVMWaits]

// asNoteOldVMs offers those old VMs' fix on their job's row.
func asNoteOldVMs(rows []asRow) {
	held := msOldVMHeld.Load()
	if held == nil {
		return
	}
	msNoteOldVMs(rows, *held)
}

// msPressOldVM lets the plan's choice for the old VM of agent|job happen.
func (a *application) msPressOldVM(console *replConsole, key string) error {
	held := msOldVMHeld.Load()
	if held == nil || (*held)[key].VM == "" {
		return errors.New("its old VM was already changed, or is not found powered off in the open VMware inventory any more")
	}
	if !msOldVMBusy.CompareAndSwap(false, true) {
		return errors.New("an old VM is being changed now; press again in a moment")
	}
	done := a.msOldVMDone()
	rec := done[key]
	rec.Pressed = true
	done[key] = rec
	a.msSaveOldVMDone(done)
	msOldVMBusy.Store(false)
	a.msTick(console)
	return nil
}

func (a *application) msOldVMs(work []msOldVM, since time.Time, consolePath string) {
	if len(work) == 0 {
		msOldVMHeld.Store(&map[string]msOldVMWaits{})
		return
	}
	if !msOldVMBusy.CompareAndSwap(false, true) {
		return
	}
	defer msOldVMBusy.Store(false)
	done := a.msOldVMDone()
	seen := lmLoadPower(consolePath)
	changed := false
	held := map[string]msOldVMWaits{}
	defer func() { msOldVMHeld.Store(&held) }()
	for _, w := range work {
		rec := done[w.Key]
		if rec.Done {
			continue
		}
		byItself := msOldVMByItself(w, rec, since)
		a.mu.Lock()
		inventory := a.vmware.inventory
		var connect vmConnectOptions
		signed := false
		if inventory != nil {
			connect, signed = a.vmware.signInFor(inventory.Server)
		}
		a.mu.Unlock()
		agent := strings.SplitN(w.Key, "|", 2)[0]
		vm, why := msOldVMOf(inventory, w.Server, seen[agent])
		if vm == nil {
			// A physical source has no VM. Anything else is logged once and
			// tried again, so a newer inventory can still confirm it.
			if byItself && why != rec.Note && inventory != nil {
				rec.Note, changed = why, true
				done[w.Key] = rec
				a.vmwareLog("Plan %s: the old VM of the live server job for %s was left as it is: %s.", w.PlanName, w.Server, why)
			}
			continue
		}
		if rec.VMID != "" && rec.VMID != vm.ID {
			continue // a different VM than the one already changed
		}
		if !byItself {
			held[w.Key] = msOldVMWaits{VM: vm.Name, Fix: mbOldVMFixName(w.Disconnect, w.Rename)}
			continue
		}
		rec.Server, rec.VMID, rec.Name = inventory.Server, vm.ID, vm.Name
		if !signed {
			continue // tried again once this console signs in to vSphere
		}
		log := func(text string) { a.vmwareLog("Plan %s: %s", w.PlanName, vmLogBare(text)) }
		folder := filepath.Join(a.vmwareRoot(), safeName(strings.ToLower(inventory.Server)), "Move")
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		notes := []string{}
		if w.Disconnect && !rec.Disconnected {
			n, record, err := vmDisconnectSourceAdaptersRecord(ctx, connect, vm.ID, vm.Name, folder, log)
			switch {
			case err != nil:
				notes = append(notes, "the old VM's network adapters were not disconnected: "+err.Error())
			case n > 0:
				notes = append(notes, "the old VM's network adapters were set to not connect")
			}
			if err == nil {
				rec.Disconnected, rec.AdapterRecord = true, record
				done[w.Key], changed = rec, true
			}
		}
		renamed := !w.Rename
		if w.Rename {
			if hold := a.roleChecksHoldSource(vm.Name); hold != "" {
				log(vm.Name + ": " + hold)
			} else if name, record, err := vmMarkSourceMigrated(ctx, connect, vm.ID, vm.Name, "the live server job's target", folder, log); err != nil {
				notes = append(notes, "the old VM was not renamed: "+err.Error())
			} else {
				notes, renamed = append(notes, "the old VM was renamed "+name), true
				rec.NameRecord = record
			}
		}
		cancel()
		for _, note := range notes {
			log(vm.Name + ": " + note + ".")
		}
		if renamed && (!w.Disconnect || rec.Disconnected) {
			rec.Done, rec.Note = true, "handled "+time.Now().UTC().Format(time.RFC3339)
			done[w.Key], changed = rec, true
		}
	}
	if changed {
		a.msSaveOldVMDone(done)
	}
}

// msOfflineError says the old VM's adapters could not be connected again,
// so a rollback offers to start it without its network (lmPowerOn).
type msOfflineError struct{ err error }

func (e msOfflineError) Error() string {
	return "its network adapters could not be connected again (" + e.err.Error() + "). Start it without its network, then connect its adapters in vSphere"
}

// msRestoreOldVM undoes what msOldVMs did to the old VM vmID of the live
// server job agent, before a rollback starts it (lmPowerOn): its adapters
// connect again (tried twice) and its name comes back. A name that cannot
// be put back is only a warning, so a rollback never stops on it; adapters
// that cannot be connected return msOfflineError unless noNetwork says to
// start it without them.
func (a *application) msRestoreOldVM(ctx context.Context, agent, server, vmID string, noNetwork bool, log func(string)) ([]string, error) {
	done := a.msOldVMDone()
	warnings := []string{}
	for key, rec := range done {
		if !strings.HasPrefix(key, agent+"|") || !strings.EqualFold(rec.VMID, vmID) || (rec.AdapterRecord == "" && rec.NameRecord == "") {
			continue
		}
		rb := &rbRecord{Name: rec.Name, Source: rbSource{Kind: "vmware", Server: vmNonEmpty(rec.Server, server), VMID: rec.VMID, Name: rec.Name, AdapterRecord: rec.AdapterRecord, NameRecord: rec.NameRecord}}
		ops := &rbWindowsOps{a: a}
		if rec.AdapterRecord != "" {
			_, err := ops.ReconnectSource(ctx, rb, log)
			if err != nil {
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
					_, err = ops.ReconnectSource(ctx, rb, log)
				}
			}
			switch {
			case err != nil && !noNetwork:
				return nil, msOfflineError{err}
			case err != nil:
				warnings = append(warnings, rec.Name+" starts without its network: connect its adapters in vSphere.")
			default:
				rec.AdapterRecord = ""
			}
		}
		if rec.NameRecord != "" {
			if _, err := ops.RenameSource(ctx, rb, log); err != nil {
				warnings = append(warnings, rec.Name+"'s name was not put back ("+err.Error()+"); rename it in vSphere.")
			} else {
				rec.NameRecord = ""
			}
		}
		if rec.AdapterRecord == "" && rec.NameRecord == "" {
			delete(done, key)
		} else {
			done[key] = rec
		}
		a.msSaveOldVMDone(done)
	}
	return warnings, nil
}
