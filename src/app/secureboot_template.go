package main

// The Secure Boot template of a new Hyper-V VM (rule 577). A Generation 2 VM
// with the wrong template does not start: the one for Linux refuses the
// Windows boot loader, and the other way round. A Hyper-V host names a VM's
// operating system only while the VM runs and answers, so an empty name is
// unknown, never Linux.

import (
	"fmt"
	"strings"
)

const (
	secureBootWindows  = "MicrosoftWindows"
	secureBootUEFI     = "MicrosoftUEFICertificateAuthority"
	secureBootShielded = "OpenSourceShieldedVM"
)

// hypervSecureBootTemplate names a template Hyper-V gave by its ID or name;
// "" when it is not one every host has.
func hypervSecureBootTemplate(id string) string {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(id), "{}")) {
	case "1734c6e8-3154-4dda-ba5f-a874cc483422", strings.ToLower(secureBootWindows):
		return secureBootWindows
	case "272e7447-90a4-4563-a4b9-8e4ab00526ce", strings.ToLower(secureBootUEFI):
		return secureBootUEFI
	case "4292ae2b-ee2c-42b5-a969-dd8f8689f6f3", strings.ToLower(secureBootShielded):
		return secureBootShielded
	}
	return ""
}

// vmSecureBootTemplateFor is the template the new VM gets: the old Hyper-V
// VM's own, else the one its operating system needs, else Windows'.
func vmSecureBootTemplateFor(vm vmMachine) string {
	if own := hypervSecureBootTemplate(vm.SecureBootTemplate); own != "" {
		return own
	}
	if classifyGuestOS(vm).Family == "windows" {
		return secureBootWindows
	}
	if strings.TrimSpace(vm.GuestID+vm.GuestOS+vm.GuestOSRunning) == "" {
		return secureBootWindows
	}
	return secureBootUEFI
}

// hypervKeepKnownGuests gives a VM that was off, or did not answer, at this
// read the operating system an earlier read of the same VM named.
func hypervKeepKnownGuests(inventory, before *vmInventory) {
	if inventory == nil || before == nil {
		return
	}
	known := map[string]vmMachine{}
	for _, vm := range before.VMs {
		if vm.ID != "" && vm.GuestOS != "" {
			known[strings.ToLower(vm.ID)] = vm
		}
	}
	for i := range inventory.VMs {
		vm := &inventory.VMs[i]
		if vm.GuestOS != "" {
			continue
		}
		if old, ok := known[strings.ToLower(vm.ID)]; ok {
			vm.GuestOS = old.GuestOS
			if old.GuestID != "" {
				vm.GuestID = old.GuestID
			}
		}
	}
}

// mbDiagLinuxSecureBoot is true for a Windows VM that does not answer and
// whose Secure Boot is set up for Linux, so its boot loader is refused.
func mbDiagLinuxSecureBoot(f *mbDiagFacts) bool {
	return f != nil && f.Found && f.Generation == 2 && f.SecureBoot && strings.EqualFold(f.Template, secureBootUEFI) &&
		!mbDiagHeartbeatOK(f.Heartbeat) && (f.OS == "windows" || f.Disk != nil && f.Disk.Windows)
}

// mbDiagMaybeLinuxSecureBoot is the same VM when nothing says yet which
// system it holds; its disk does, once the VM is off.
func mbDiagMaybeLinuxSecureBoot(f *mbDiagFacts) bool {
	return f != nil && f.Found && f.Generation == 2 && f.SecureBoot && strings.EqualFold(f.Template, secureBootUEFI) &&
		!mbDiagHeartbeatOK(f.Heartbeat) && f.Disk == nil && (f.OS == "" || f.OS == "unknown")
}

// mbDiagSecureBootScript gives the VM with this ID the Windows template and
// starts it. A running VM is turned off first, only while Windows does not
// answer on it (mbDiagTurnOffScript).
func mbDiagSecureBootScript(id, name string) string {
	return mbDiagTurnOffScript(id, name) + fmt.Sprintf(`$vm = Hyper-V\Get-VM -Id %s -ErrorAction Stop
$fw = Hyper-V\Get-VMFirmware -VM $vm -ErrorAction Stop
if ([string]$fw.SecureBootTemplate -ne '%s') { throw ('The Secure Boot template is ' + [string]$fw.SecureBootTemplate + ' now; nothing more was changed.') }
Hyper-V\Set-VMFirmware -VM $vm -SecureBootTemplate '%s' -ErrorAction Stop
Hyper-V\Start-VM -VM $vm -ErrorAction Stop
`, vmPSQuote(strings.ToLower(id)), secureBootUEFI, secureBootWindows)
}
