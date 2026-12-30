package main

// The old VM after a migration plan's cutover (owner 2026-11-29, 3.3.6: the
// plan row of ORDERWorkspaceLocal still said "the old VM was not renamed"
// and "its adapters were not changed" hours after vCenter showed it powered
// off and named MIGRATED - DO NOT POWER ON). The notes the cutover wrote
// described the old VM at that moment only. Each cut-over VMware VM of a plan
// is now read again from vCenter (mbOldVMCheckEvery, and at once after a fix
// or a fix-up) and its row shows what is true now (mbVM.OldVM), replacing the
// cutover's old-VM notes. When the plan's choices (DisconnectSource,
// KeepSourceName) are not yet true and the old VM is off, the row offers to
// finish them (Disconnect and rename now), through the same
// vmDisconnectSourceAdaptersRecord and vmMarkSourceMigrated the cutover uses.

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// mbOldVMCheckEvery is how often a cut-over VM's old VM is read again while
// something about it still needs doing; mbOldVMSettledEvery once nothing
// does; mbOldVMCheckFor is how long after its cutover it is read at all.
const (
	mbOldVMCheckEvery   = 5 * time.Minute
	mbOldVMSettledEvery = 6 * time.Hour
	mbOldVMCheckFor     = 30 * 24 * time.Hour
)

// errMBOldVMNoSignIn: the old VM's server is not open here.
var errMBOldVMNoSignIn = errors.New("no sign-in")

// vmOldVMRead is what vCenter or the source host says about an old VM now.
type vmOldVMRead struct {
	Missing    bool
	Name       string
	PowerState string
	// Adapters is how many network adapters it has, Connecting how many
	// connect when it starts or are connected now.
	Adapters   int
	Connecting int
	Source     string
	// StartsAlways: a Hyper-V VM that starts with its host.
	StartsAlways bool
	// Heartbeat is what the host sees of the system inside, in Hyper-V's
	// words: ok, noContact and so on; "" when it can't tell.
	Heartbeat string
}

// mbOldVMLine is one line about the old VM on the plan row.
type mbOldVMLine struct {
	Text string `json:"text"`
	Warn bool   `json:"warn,omitempty"`
}

// mbOldVM is the last reading of a cut-over VM's old VM.
type mbOldVM struct {
	Checked    time.Time `json:"checked"`
	Name       string    `json:"name,omitempty"`
	PowerState string    `json:"powerState,omitempty"`
	Missing    bool      `json:"missing,omitempty"`
	// Source is set for Hyper-V only (hyperv_oldvm.go).
	Source string        `json:"source,omitempty"`
	Lines  []mbOldVMLine `json:"lines,omitempty"`
	// Fix names what Disconnect and rename now would do ("" when nothing,
	// or when it cannot run yet: the old VM is on).
	Fix string `json:"fix,omitempty"`
	// Pending is true while something the plan chose is not true yet.
	Pending bool `json:"pending,omitempty"`
}

// vmOldVMRenamed says whether the old VM already carries a migrated name.
func vmOldVMRenamed(name string) bool {
	return strings.HasPrefix(name, vmMigratedPrefix) || strings.HasPrefix(name, proxmoxMigratedPrefix) || vmAlreadyMovedPattern.MatchString(strings.ToLower(name))
}

func kvmMigratedLabel(source string) string {
	if source == vmSourceProxmox {
		return strings.TrimSuffix(proxmoxMigratedPrefix, "-")
	}
	return strings.TrimSuffix(vmMigratedPrefix, " - ")
}

// mbOldVMReport turns a reading into the row's lines and the fix it offers.
// Until holdName (the end of the plan's rollback window) the old VM's name
// is not offered for renaming.
func mbOldVMReport(original string, settings mbSettings, read vmOldVMRead, now time.Time, holdName ...time.Time) mbOldVM {
	out := mbOldVM{Checked: now.UTC(), Name: read.Name, PowerState: read.PowerState, Missing: read.Missing}
	label := kvmMigratedLabel(read.Source)
	if read.Missing {
		missingText := "The old VM " + original + " is no longer in vCenter (deleted or removed from the inventory)."
		if kvmAgentless(read.Source) {
			missingText = "The old VM " + original + " is no longer on " + kvmPlatformWords(read.Source) + " (deleted or removed)."
		}
		out.Lines = []mbOldVMLine{{Text: missingText}}
		return out
	}
	renamed := vmOldVMRenamed(read.Name)
	called := ""
	if read.Name != original {
		called = " and called " + read.Name
	}
	wantRename := !settings.KeepSourceName && !renamed && read.Name == original
	held := wantRename && len(holdName) > 0 && holdName[0].After(now)
	if held {
		wantRename = false
	}
	wantDisconnect := settings.DisconnectSource && read.Connecting > 0
	if read.PowerState != "poweredOff" {
		out.Pending = true
		whereStop := "in vSphere"
		if kvmAgentless(read.Source) {
			whereStop = "on " + kvmPlatformWords(read.Source)
		}
		text := "Warning: the old VM is running" + strings.Replace(called, " and called", " as", 1) + ". It was shut down for the cutover, but something started it again. Shut it down " + whereStop + " now, before the new VM's addresses are used twice."
		if wantRename || wantDisconnect {
			text += " Then " + strings.ToLower(mbOldVMFixName(wantDisconnect, wantRename)) + " here."
		}
		out.Lines = append(out.Lines, mbOldVMLine{Text: text, Warn: true})
		return out
	}
	out.Lines = append(out.Lines, mbOldVMLine{Text: "The old VM is powered off" + called + "."})
	if read.Name != original && !renamed {
		out.Lines = append(out.Lines, mbOldVMLine{Text: "It was renamed outside this application, so it is not renamed " + label + "."})
	}
	if settings.DisconnectSource {
		switch {
		case read.Adapters == 0:
		case read.Connecting == 0:
			out.Lines = append(out.Lines, mbOldVMLine{Text: "Its network adapters are set to not connect."})
		default:
			out.Lines = append(out.Lines, mbOldVMLine{Text: fmt.Sprintf("Its %d network adapter(s) still connect when it starts.", read.Connecting), Warn: true})
		}
	}
	if wantRename {
		out.Lines = append(out.Lines, mbOldVMLine{Text: "It is not renamed " + label + " yet.", Warn: true})
	}
	if held {
		out.Lines = append(out.Lines, mbOldVMLine{Text: "It keeps its own name until " + uiWhen(holdName[0]) + ", the end of this plan's rollback window, so it stays the way back. It is renamed " + label + " then."})
	}
	if wantRename || wantDisconnect {
		out.Pending = true
		out.Fix = mbOldVMFixName(wantDisconnect, wantRename)
	}
	return out
}

func mbOldVMFixName(disconnect, rename bool) string {
	switch {
	case disconnect && rename:
		return "Disconnect and rename the old VM now"
	case disconnect:
		return "Disconnect the old VM's network now"
	case rename:
		return "Rename the old VM now"
	}
	return ""
}

// mbOldVMNote is a note the cutover wrote about the old VM. A reading
// replaces them, because they described the old VM only at the cutover.
func mbOldVMNote(note string) bool {
	return strings.HasPrefix(note, "The old VM") || note == vmSourceRunningAgain
}

// mbOldVMCheck is one cut-over VM whose old VM is due to be read.
type mbOldVMCheck struct {
	Plan     string
	Server   string
	Settings mbSettings
	VMID     string
	Name     string
}

// mbOldVMDue says whether a cut-over VM's old VM should be read now.
func mbOldVMDue(plan *mbPlan, vm *mbVM, now time.Time, hypervWait time.Duration) bool {
	if vm.Source == vmSourceHyperV {
		return hypervOldVMDue(vm, now, hypervWait)
	}
	if vm.State != mbDone || vm.CutOver.IsZero() || now.Sub(vm.CutOver) > mbOldVMCheckFor {
		return false
	}
	if s := mbSettingsFor(plan.Settings, vm); !s.DisconnectSource && s.KeepSourceName {
		return false
	}
	if vm.OldVM == nil {
		return true
	}
	if vm.OldVM.Missing {
		return false
	}
	every := mbOldVMSettledEvery
	if vm.OldVM.Pending {
		every = mbOldVMCheckEvery
	}
	return now.Sub(vm.OldVM.Checked) >= every
}

// NameSources names the platform of VMs of plans made before 3.6.74, which
// didn't keep it, so every rule that goes by it holds for them too. kindOf
// gives the platform of a plan's server from its inventory, "" while it is
// VMware's or not read yet. The ID alone doesn't tell: other platforms use
// the same form as Hyper-V.
func (r *mbRunner) NameSources(kindOf func(server string) string) {
	r.mu.Lock()
	kinds := map[string]string{}
	for _, plan := range r.plans {
		for _, vm := range plan.VMs {
			if vm.Source == "" {
				kinds[plan.Server] = ""
			}
		}
	}
	r.mu.Unlock()
	known := false
	for server := range kinds {
		// Asked without r.mu: kindOf takes the application's own lock.
		kinds[server] = kindOf(server)
		known = known || kinds[server] != ""
	}
	if !known {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, plan := range r.plans {
		for _, vm := range plan.VMs {
			if vm.Source == "" {
				vm.Source = kinds[plan.Server]
			}
		}
	}
	r.saveLocked()
}

// OldVMsDue lists the cut-over VMs of the plans read from server ("" for
// every server) whose old VM is due to be read (all of them with force).
func (r *mbRunner) OldVMsDue(server string, force bool) []mbOldVMCheck {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := []mbOldVMCheck{}
	watched := 0
	for _, plan := range r.plans {
		for _, vm := range plan.VMs {
			if vm.Source == vmSourceHyperV && hypervOldVMDue(vm, now, 0) {
				watched++
			}
		}
	}
	for _, plan := range r.plans {
		if server != "" && !strings.EqualFold(plan.Server, server) {
			continue
		}
		for _, vm := range plan.VMs {
			if vm.State != mbDone || vm.Source == vmSourceHyperV && mbRolledBackHeld(vm) || !(force || mbOldVMDue(plan, vm, now, hypervOldVMWait(watched))) {
				continue
			}
			out = append(out, mbOldVMCheck{Plan: plan.ID, Server: plan.Server, Settings: mbSettingsFor(plan.Settings, vm), VMID: vm.ID, Name: vm.Name})
		}
	}
	return out
}

// OldVMTarget returns the plan VM a fix of its old VM acts on.
func (r *mbRunner) OldVMTarget(id, vmID string) (mbOldVMCheck, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return mbOldVMCheck{}, err
	}
	vm := mbFindVM(plan, vmID)
	if vm == nil {
		return mbOldVMCheck{}, fmt.Errorf("the VM is no longer in the plan")
	}
	if vm.State != mbDone {
		return mbOldVMCheck{}, fmt.Errorf("%s is not cut over yet", vm.Name)
	}
	if vm.Source == vmSourceHyperV && mbRolledBackHeld(vm) {
		return mbOldVMCheck{}, fmt.Errorf("%s was rolled back, so its old VM is the one in use", vm.Name)
	}
	return mbOldVMCheck{Plan: plan.ID, Server: plan.Server, Settings: mbSettingsFor(plan.Settings, vm), VMID: vm.ID, Name: vm.Name}, nil
}

// SetOldVM records a reading of a cut-over VM's old VM and drops the notes
// the cutover wrote about it.
func (r *mbRunner) SetOldVM(id, vmID string, read vmOldVMRead) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return err
	}
	vm := mbFindVM(plan, vmID)
	if vm == nil || vm.State != mbDone || read.Source == vmSourceHyperV && mbRolledBackHeld(vm) {
		return nil
	}
	settings := mbSettingsFor(plan.Settings, vm)
	report := mbOldVMReport(vm.Name, settings, read, r.now(), mbRenameWindowEnds(settings, vm, r.now()))
	if read.Source == vmSourceHyperV {
		report = hypervOldVMReport(read, r.now())
	}
	before := ""
	if vm.OldVM != nil {
		before = mbOldVMLinesText(vm.OldVM.Lines)
	}
	vm.OldVM = &report
	notes := []string{}
	for _, note := range vm.Notes {
		if report.Source == vmSourceHyperV || !mbOldVMNote(note) {
			notes = append(notes, note)
		}
	}
	vm.Notes = notes
	if text := mbOldVMLinesText(report.Lines); text != before && text != "" {
		r.logFor(vm.Name, text)
	}
	return r.saveLocked()
}

func mbOldVMLinesText(lines []mbOldVMLine) string {
	parts := []string{}
	for _, line := range lines {
		parts = append(parts, line.Text)
	}
	return strings.Join(parts, " ")
}
