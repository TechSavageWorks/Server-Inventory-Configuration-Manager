package main

// What a Hyper-V VM keeps on its new host besides its size, disks and
// networks (3.6.133, found by the Hyper-V lab 2026-12-29): automatic start and
// stop, processor limits, time synchronization, the security settings and
// speed limit of its adapters, and the owner's notes. New-VM gives a VM
// Hyper-V's defaults for all of these, and nothing said so. Each setting is
// set and read back on its own; one that a host refuses never fails the move,
// it is named in the notes of the move (rule 633).

import (
	"fmt"
	"regexp"
	"strings"
)

// hypervKept is read by Get-KeptSettings (Read-HyperVHost.ps1 and
// Move-HyperVVM.ps1). A nil pointer means an older version read the host.
type hypervKept struct {
	StartAction   int  `json:"startAction,omitempty"` // 2 nothing, 3 if it ran before, 4 always
	StartDelay    int  `json:"startDelay,omitempty"`  // seconds
	StopAction    int  `json:"stopAction,omitempty"`  // 2 turn off, 3 save, 4 shut down
	CPUReserve    int  `json:"cpuReserve,omitempty"`  // thousandths of a percent, like the limit
	CPULimit      int  `json:"cpuLimit,omitempty"`
	CPUWeight     int  `json:"cpuWeight,omitempty"`
	CPUCompatible bool `json:"cpuCompatible,omitempty"`
	CPUOlder      bool `json:"cpuOlder,omitempty"`
	Nested        bool `json:"nested,omitempty"`
	TimeSyncOff   bool `json:"timeSyncOff,omitempty"`
	DiskLimits    bool `json:"diskLimits,omitempty"`
	Checkpoints   int  `json:"checkpoints,omitempty"` // 2 off, 3 production (the default), 4 production only, 5 standard
	// Notes stay in memory: people write anything in them.
	Notes string `json:"-"`
}

// hypervKeptReport is what the scripts write, notes included.
type hypervKeptReport struct {
	hypervKept
	Notes string `json:"notes"`
}

func (r *hypervKeptReport) kept() *hypervKept {
	if r == nil {
		return nil
	}
	kept := r.hypervKept
	kept.Notes = r.Notes
	return &kept
}

// hypervKeptPort is the same for one network adapter (Get-KeptPort).
type hypervKeptPort struct {
	MACSpoofing  bool  `json:"macSpoofing,omitempty"`
	DHCPGuard    bool  `json:"dhcpGuard,omitempty"`
	RouterGuard  bool  `json:"routerGuard,omitempty"`
	Teaming      bool  `json:"teaming,omitempty"`
	PriorityTag  bool  `json:"priorityTag,omitempty"`
	Mirror       int   `json:"mirror,omitempty"`       // 1 destination, 2 source
	MaxBandwidth int64 `json:"maxBandwidth,omitempty"` // bits per second
	MinBandwidth bool  `json:"minBandwidth,omitempty"`
	Trunk        bool  `json:"trunk,omitempty"`
	DeviceNaming bool  `json:"deviceNaming,omitempty"`
}

// hypervKeptItem is one setting: Set changes it on the VM in $vm, and Is is
// the PowerShell expression that is true when the host has it.
type hypervKeptItem struct {
	Key  string `json:"key"`
	Text string `json:"text"`
	Set  string `json:"-"`
	Is   string `json:"-"`
}

const (
	vmKeptDone    = "VM-KEPT "
	vmKeptFailed  = "VM-KEPT-FAILED "
	vmKeptReserve = "reserve"
)

// hypervKeptItems lists what differs from the defaults of a new VM.
func hypervKeptItems(vm vmMachine, clusterRole, timeSyncOff bool) []hypervKeptItem {
	k := vm.Kept
	if vm.Source != vmSourceHyperV || k == nil {
		return nil
	}
	items := []hypervKeptItem{}
	add := func(key, text, set, is string) {
		items = append(items, hypervKeptItem{Key: key, Text: text, Set: set, Is: is})
	}
	// A cluster starts its VMs itself, and sets this to nothing on them.
	action := map[int]string{2: "Nothing", 3: "StartIfRunning", 4: "Start"}[k.StartAction]
	if action != "" && !clusterRole && !(k.StartAction == 2 && vm.Cluster != "") && (k.StartAction != 3 || k.StartDelay > 0) {
		text := map[int]string{2: "no automatic start", 3: "automatic start if it was running", 4: "automatic start always"}[k.StartAction]
		if k.StartDelay > 0 && k.StartAction != 2 {
			text += fmt.Sprintf(" with a delay of %s", vmPlural(k.StartDelay, "second", "seconds"))
		}
		add("start", text, fmt.Sprintf("Hyper-V\\Set-VM -VM $vm -AutomaticStartAction %s -AutomaticStartDelay %d", action, k.StartDelay),
			fmt.Sprintf("([string]$now.AutomaticStartAction -eq '%s') -and ([int]$now.AutomaticStartDelay -eq %d)", action, k.StartDelay))
	}
	if stop := map[int]string{2: "TurnOff", 4: "ShutDown"}[k.StopAction]; stop != "" {
		text := "automatic stop by shutting the VM down"
		if k.StopAction == 2 {
			text = "automatic stop by turning the VM off"
		}
		add("stop", text, "Hyper-V\\Set-VM -VM $vm -AutomaticStopAction "+stop, "[string]$now.AutomaticStopAction -eq '"+stop+"'")
	}
	percent := func(value int) int { return (value + 500) / 1000 }
	cpu := func(key, text, parameter, property, value string) {
		add(key, text, "Hyper-V\\Set-VMProcessor -VM $vm -"+parameter+" "+value, "(Hyper-V\\Get-VMProcessor -VM $vm)."+property+" -eq "+value)
	}
	if n := percent(k.CPULimit); n > 0 && n < 100 {
		cpu("limit", fmt.Sprintf("processor limit %d%%", n), "Maximum", "Maximum", fmt.Sprint(n))
	}
	if n := percent(k.CPUReserve); n > 0 && n <= 100 {
		cpu(vmKeptReserve, fmt.Sprintf("processor reserve %d%%", n), "Reserve", "Reserve", fmt.Sprint(n))
	}
	if k.CPUWeight > 0 && k.CPUWeight != 100 && k.CPUWeight <= 10000 {
		cpu("weight", fmt.Sprintf("processor weight %d", k.CPUWeight), "RelativeWeight", "RelativeWeight", fmt.Sprint(k.CPUWeight))
	}
	// The new host gives every VM a buffer of 20%. With Dynamic Memory it is
	// set with the range (vmHyperVPlan.DynamicBuffer).
	if n := vm.MemoryBuffer; !vm.DynamicMemory && n >= 5 && n <= 2000 && n != 20 {
		add("buffer", fmt.Sprintf("memory buffer %d%%", n), fmt.Sprintf("Hyper-V\\Set-VMMemory -VM $vm -Buffer %d", n), fmt.Sprintf("[int](Hyper-V\\Get-VMMemory -VM $vm).Buffer -eq %d", n))
	}
	if k.CPUCompatible {
		cpu("compatible", "processor compatibility for moves", "CompatibilityForMigrationEnabled", "CompatibilityForMigrationEnabled", "$true")
	}
	if k.CPUOlder {
		cpu("older", "processor compatibility for older systems", "CompatibilityForOlderOperatingSystemsEnabled", "CompatibilityForOlderOperatingSystemsEnabled", "$true")
	}
	if k.Nested {
		cpu("nested", "nested virtualization", "ExposeVirtualizationExtensions", "ExposeVirtualizationExtensions", "$true")
	}
	if k.TimeSyncOff && !timeSyncOff {
		service := "(Hyper-V\\Get-VMIntegrationService -VM $vm | Where-Object { [string]$_.Id -like '*" + vmTimeSyncServiceID + "*' } | Select-Object -First 1)"
		add("timesync", "time synchronization with the host off", service+" | Hyper-V\\Disable-VMIntegrationService", "-not "+service+".Enabled")
	}
	for index, nic := range vm.NICs {
		p := nic.Kept
		if p == nil {
			continue
		}
		name := vmPSQuote(vmNewAdapterName(index))
		port := func(key, text, parameter, value, is string) {
			add(fmt.Sprintf("%s%d", key, index+1), text+" on "+vmNICName(nic), "Hyper-V\\Get-VMNetworkAdapter -VM $vm -Name "+name+" | Hyper-V\\Set-VMNetworkAdapter -"+parameter+" "+value,
				strings.ReplaceAll(is, "$nic", "(Hyper-V\\Get-VMNetworkAdapter -VM $vm -Name "+name+")"))
		}
		if p.MACSpoofing {
			port("spoofing", "MAC address spoofing", "MacAddressSpoofing", "On", "[string]$nic.MacAddressSpoofing -eq 'On'")
		}
		if p.DHCPGuard {
			port("dhcpguard", "DHCP guard", "DhcpGuard", "On", "[string]$nic.DhcpGuard -eq 'On'")
		}
		if p.RouterGuard {
			port("routerguard", "router advertisement guard", "RouterGuard", "On", "[string]$nic.RouterGuard -eq 'On'")
		}
		if p.Teaming {
			port("teaming", "NIC teaming", "AllowTeaming", "On", "[string]$nic.AllowTeaming -eq 'On'")
		}
		if p.PriorityTag {
			port("priority", "priority tags", "IeeePriorityTag", "On", "[string]$nic.IeeePriorityTag -eq 'On'")
		}
		if mirror := map[int]string{1: "Destination", 2: "Source"}[p.Mirror]; mirror != "" {
			port("mirror", "port mirroring ("+strings.ToLower(mirror)+")", "PortMirroring", mirror, "[string]$nic.PortMirroringMode -eq '"+mirror+"'")
		}
		if p.DeviceNaming {
			port("naming", "device naming", "DeviceNaming", "On", "[string]$nic.DeviceNaming -eq 'On'")
		}
		if p.MaxBandwidth > 0 {
			// The host rounds to a multiple of eight.
			port("bandwidth", "maximum bandwidth "+hypervMbpsText(p.MaxBandwidth), "MaximumBandwidth", fmt.Sprint(p.MaxBandwidth), fmt.Sprintf("[math]::Abs([long]$nic.BandwidthSetting.MaximumBandwidth - %d) -le 8", p.MaxBandwidth))
		}
	}
	// Last, because everything above finds an adapter by this application's
	// own name for it.
	for index := range vm.NICs {
		if name := vmOwnAdapterName(vm, index); name != "" {
			before, after := vmPSQuote(vmNewAdapterName(index)), vmPSQuote(name)
			add(fmt.Sprintf("name%d", index+1), "the adapter name "+name, "Hyper-V\\Get-VMNetworkAdapter -VM $vm -Name "+before+" | Hyper-V\\Rename-VMNetworkAdapter -NewName "+after,
				"@(Hyper-V\\Get-VMNetworkAdapter -VM $vm | Where-Object { $_.Name -eq "+after+" }).Count -eq 1")
		}
	}
	return items
}

// vmOwnAdapterName is the name an adapter had on its old Hyper-V host, when it
// was given one of its own: a name used twice, or one like this application's,
// can't tell the adapters of the new VM apart.
func vmOwnAdapterName(vm vmMachine, index int) string {
	name := vm.NICs[index].Label
	if vm.Source != vmSourceHyperV || vm.NICs[index].Kept == nil || vm.NICs[index].Added || strings.TrimSpace(name) == "" || strings.ContainsAny(name, "*?[]`") ||
		strings.HasPrefix(strings.ToLower(name), "network adapter") {
		return ""
	}
	for other := range vm.NICs {
		if other != index && strings.EqualFold(vm.NICs[other].Label, name) {
			return ""
		}
	}
	return name
}

// vmNewAdapterName is the name of the new VM's adapter with this index.
func vmNewAdapterName(index int) string { return fmt.Sprintf("Network Adapter %d", index+1) }

func hypervMbpsText(bits int64) string {
	if bits < 1000000 {
		return fmt.Sprintf("%d kbps", (bits+500)/1000)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(bits)/1e6), ".0") + " Mbps"
}

// hypervNotCarried names the settings that depend on the new host, so the
// person sets them there. Review shows it before the start.
func hypervNotCarried(vm vmMachine) []string {
	out := []string{}
	if vm.Source != vmSourceHyperV {
		return out
	}
	if vm.Kept != nil && vm.Kept.DiskLimits {
		out = append(out, "the speed limits of its disks")
	}
	if vm.Kept != nil {
		// The checkpoint before the first start needs the new host's default.
		if text := map[int]string{2: "that checkpoints are turned off", 4: "the checkpoint type Production only", 5: "the checkpoint type Standard"}[vm.Kept.Checkpoints]; text != "" {
			out = append(out, text)
		}
	}
	for _, nic := range vm.NICs {
		if nic.Kept == nil {
			continue
		}
		if nic.Kept.MinBandwidth {
			out = append(out, "the minimum bandwidth of "+vmNICName(nic))
		}
		if nic.Kept.Trunk {
			out = append(out, "the VLAN trunk of "+vmNICName(nic))
		}
	}
	return out
}

// hypervMovedNote is this application's own line at the start of the notes,
// left by an earlier move of the same VM.
var hypervMovedNote = regexp.MustCompile(`^\s*Moved [^\r\n]*Server Inventory and Migration Manager\.\s*`)

// hypervOwnerNotes are the notes of the old VM without this application's.
func hypervOwnerNotes(vm vmMachine) string {
	if vm.Source != vmSourceHyperV || vm.Kept == nil {
		return ""
	}
	notes := vmMigratedNotePattern.ReplaceAllString(vm.Kept.Notes, "")
	return strings.TrimSpace(hypervMovedNote.ReplaceAllString(notes, ""))
}

// notesScript is the PowerShell value of the new VM's notes: the
// application's line first (mbLeftoverOurNote), then the owner's.
func (p *vmHyperVPlan) notesScript(own string) string {
	if p.OwnerNotes == "" {
		return vmPSQuote(own)
	}
	lines := []string{vmPSQuote(own), "''"}
	for _, line := range strings.Split(strings.ReplaceAll(p.OwnerNotes, "\r\n", "\n"), "\n") {
		lines = append(lines, vmPSQuote(strings.TrimRight(line, "\r")))
	}
	return "(@(" + strings.Join(lines, ", ") + ") -join [Environment]::NewLine)"
}

// keptScript sets each item and reads it back.
func (p *vmHyperVPlan) keptScript(report string) string {
	var s strings.Builder
	for _, item := range p.Kept {
		fmt.Fprintln(&s, "try {")
		fmt.Fprintln(&s, "  "+item.Set)
		fmt.Fprintln(&s, "  $now = Hyper-V\\Get-VM -Id $vm.Id")
		fmt.Fprintln(&s, "  if (-not ("+item.Is+")) { throw 'the host kept another value' }")
		fmt.Fprintf(&s, "  "+report+"\n", "'"+vmKeptDone+item.Key+"'")
		fmt.Fprintf(&s, "} catch { "+report+" }\n", "'"+vmKeptFailed+item.Key+" ' + ([string]$_.Exception.Message -replace '\\s+', ' ')")
	}
	return s.String()
}

// vmStartWaited is the line of a start that worked only after more tries.
const vmStartWaited = "VM-START-WAITED "

// vmStartRetryScript starts $vm and tries again for two minutes when the host
// refuses for a reason that passes by itself: Windows still holds the memory
// of a large copy, or a disk file is still open (lab fault 302). The old
// server is off by then, so one refusal must not end the cutover. The codes
// are there for hosts in other languages. Any other error ends it at once.
func vmStartRetryScript(report string) string {
	s := `$startUntil = (Get-Date).AddSeconds(120)
$startWaits = 0
while ($true) {
  try { Hyper-V\Start-VM -VM $vm -ErrorAction Stop; break } catch {
    $startText = [string]$_.FullyQualifiedErrorId + ' ' + [string]$_.Exception.Message
    if ($startText -notmatch 'not enough memory|OutOfMemory|0x8007000E|0x800705AA|Insufficient system resources|0x80070020|being used by another process' -or (Get-Date) -ge $startUntil) { throw }
    $startWaits++
    Start-Sleep -Seconds 10
  }
}
`
	if report != "" {
		s += fmt.Sprintf("if ($startWaits -gt 0) { "+report+" }\n", "'"+vmStartWaited+"' + $startWaits")
	}
	return s
}

// startScript starts the new VM. A processor reserve the new host can't give
// must not leave the server off.
func (p *vmHyperVPlan) startScript(report string) string {
	for _, item := range p.Kept {
		if item.Key == vmKeptReserve {
			return "try {\n" + vmStartRetryScript(report) + "} catch {\n  Hyper-V\\Set-VMProcessor -VM $vm -Reserve 0\n  Hyper-V\\Start-VM -VM $vm\n" +
				fmt.Sprintf("  "+report+"\n", "'"+vmKeptFailed+vmKeptReserve+" the new VM started only without it'") + "}\n"
		}
	}
	return vmStartRetryScript(report)
}

// KeptNotes says what the host confirmed and what it did not take.
func (p *vmHyperVPlan) KeptNotes() []string {
	if len(p.Kept) == 0 {
		return nil
	}
	done, failed := map[string]bool{}, map[string]string{}
	for _, line := range p.KeptResults {
		if strings.HasPrefix(line, vmKeptFailed) {
			rest := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(line, vmKeptFailed)), " ", 2)
			failed[rest[0]] = ""
			if len(rest) == 2 {
				failed[rest[0]] = strings.TrimRight(rest[1], ". ")
			}
		} else {
			done[strings.TrimSpace(strings.TrimPrefix(line, vmKeptDone))] = true
		}
	}
	kept, notes := []string{}, []string{}
	for _, item := range p.Kept {
		why, bad := failed[item.Key]
		switch {
		case bad:
			notes = append(notes, "Not taken over from the old VM: "+item.Text+" ("+vmNonEmpty(why, "the host gave no reason")+"). Set it in Hyper-V Manager if the new VM needs it.")
		case done[item.Key]:
			kept = append(kept, item.Text)
		default:
			notes = append(notes, "The host did not say whether the new VM has this setting of the old VM: "+item.Text+". Check it in Hyper-V Manager.")
		}
	}
	if len(kept) > 0 {
		notes = append([]string{"Checked on the host, taken over from the old VM: " + strings.Join(kept, ", ") + "."}, notes...)
	}
	return notes
}
