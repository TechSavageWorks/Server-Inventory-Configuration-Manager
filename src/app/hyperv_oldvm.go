package main

// The old Hyper-V VM after its cutover (rule 636). A cutover made before
// 3.6.133 left an old VM with automatic start "Always" as it was, so a restart
// of its host brought it back beside the new one, with the same name and MAC
// address (proven by the Hyper-V lab, 2026-12-29). The old VM of each cut-over
// Hyper-V VM in Jobs is read again, and the row says so while it runs or still
// starts by itself. Nothing is changed before a person presses the button.

import (
	"sync"
	"time"
)

const (
	hypervOldVMRunningFix = "Shut the old VM down"
	hypervOldVMStartFix   = "Stop the old VM from starting by itself"
	// The longest time between two reads of one old VM. Each read is a step
	// on its host, so few old VMs are read more often (hypervOldVMWait).
	hypervOldVMEvery = 30 * time.Minute
	// A read that failed is tried again sooner: a host that just restarted
	// doesn't answer yet, and that is when an old VM comes back.
	hypervOldVMRetry = 5 * time.Minute
)

// hypervOldVMReport has lines only while something is wrong: what the
// cutover and the fix-up wrote about the old VM stays true otherwise.
func hypervOldVMReport(read vmOldVMRead, now time.Time) mbOldVM {
	out := mbOldVM{Checked: now.UTC(), Name: read.Name, PowerState: read.PowerState, Missing: read.Missing, Source: vmSourceHyperV}
	switch {
	case read.Missing:
	case read.PowerState == "poweredOn":
		out.Pending, out.Fix = true, hypervOldVMRunningFix
		out.Lines = []mbOldVMLine{{Text: "The old VM " + read.Name + " runs again on its old host. The new VM has the same name and address, so people can end up on either of them. Shut the old one down.", Warn: true}}
	case read.StartsAlways:
		out.Pending, out.Fix = true, hypervOldVMStartFix
		out.Lines = []mbOldVMLine{{Text: "The old VM " + read.Name + " is off, but it starts by itself when its old host restarts. Then it would run beside the new VM, with the same name and address.", Warn: true}}
	}
	return out
}

// hypervOldVMWait is the time between two reads of an old VM when count of
// them are watched: a minute for each, from 10 to 30.
func hypervOldVMWait(count int) time.Duration {
	wait := time.Duration(count) * time.Minute
	if wait < 10*time.Minute {
		return 10 * time.Minute
	}
	if wait > hypervOldVMEvery {
		return hypervOldVMEvery
	}
	return wait
}

// hypervOldVMDue: read until its host answered that the VM is gone.
func hypervOldVMDue(vm *mbVM, now time.Time, wait time.Duration) bool {
	return vm.State == mbDone && !mbRolledBackHeld(vm) && !vm.CutOver.IsZero() && (vm.OldVM == nil || !vm.OldVM.Missing && now.Sub(vm.OldVM.Checked) >= wait)
}

// hypervOldVMWarning is the line that puts a cut-over row under Needs you.
func hypervOldVMWarning(vm *mbVM) string {
	if vm.State != mbDone || mbRolledBackHeld(vm) || vm.OldVM == nil || vm.OldVM.Source != vmSourceHyperV {
		return ""
	}
	for _, line := range vm.OldVM.Lines {
		if line.Warn {
			return line.Text
		}
	}
	return ""
}

// hypervOldVMTries spaces the reads of a host that does not answer. An answer
// ends it (hypervOldVMRead).
var hypervOldVMTries = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

func hypervOldVMTry(key string, now time.Time) bool {
	hypervOldVMTries.Lock()
	defer hypervOldVMTries.Unlock()
	if last, ok := hypervOldVMTries.at[key]; ok && now.Sub(last) < hypervOldVMRetry {
		return false
	}
	hypervOldVMTries.at[key] = now
	return true
}

func hypervOldVMRead(key string) {
	hypervOldVMTries.Lock()
	defer hypervOldVMTries.Unlock()
	delete(hypervOldVMTries.at, key)
}
