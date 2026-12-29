package main

import (
	"strings"
	"testing"
)

// What the new host can't give the new VM is found before the old VM is shut
// down, or left out with a note; it never stops the cutover halfway (rule 606).
func TestTheNewVMFitsWhatItsHostCanDo(t *testing.T) {
	disk := vmHyperVOptions{Folder: `D:\VMs`, Disks: []string{`D:\a.vhdx`}}
	for name, c := range map[string]struct {
		vm   vmMachine
		want string
	}{
		"64 processors, BIOS": {vmMachine{Name: "APP01", CPUs: 64, MemoryMB: 1 << 20}, ""},
		"80 processors, BIOS": {vmMachine{Name: "APP01", CPUs: 80, MemoryMB: 4096}, "at most 64 processors; it has 80"},
		"80 processors, UEFI": {vmMachine{Name: "APP01", CPUs: 80, MemoryMB: 4096, Firmware: "efi"}, ""},
		"2 TB memory, BIOS":   {vmMachine{Name: "APP01", CPUs: 4, MemoryMB: 2 << 20}, "at most 1 TB of memory"},
		"2 TB memory, UEFI":   {vmMachine{Name: "APP01", CPUs: 4, MemoryMB: 2 << 20, Firmware: "efi"}, ""},
	} {
		_, err := vmHyperVPlanFor(c.vm, nil, disk)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	big := &vmHyperVPlan{Name: "APP01", Generation: 2, CPUs: 80}
	if err := hvRemoteCheckSize(&hvRemoteInfo{Computer: "HV-OLD", Build: 9600}, big); err == nil || !strings.Contains(err.Error(), "HV-OLD gives a VM at most 64") {
		t.Errorf("2012 R2: %v", err)
	}
	for _, build := range []int{0, 14393, 26100} {
		if err := hvRemoteCheckSize(&hvRemoteInfo{Build: build}, big); err != nil {
			t.Errorf("build %d: %v", build, err)
		}
	}
}

// Windows Server 2012 R2 has neither Secure Boot templates nor virtual TPMs:
// naming either stopped the creation with the old VM already off.
func TestTheNewVMIsCreatedOnWindowsServer2012R2(t *testing.T) {
	disk := vmHyperVOptions{Folder: `D:\VMs`, Disks: []string{`D:\a.vhdx`}}
	vm := vmMachine{Name: "APP01", CPUs: 2, MemoryMB: 4096, Firmware: "efi", SecureBoot: true, VTPM: true, GuestID: "windows9_64Guest"}
	windows, err := vmHyperVPlanFor(vm, nil, disk)
	if err != nil {
		t.Fatal(err)
	}
	script := windows.Script()
	asked, named := strings.Index(script, "Parameters.ContainsKey('SecureBootTemplate')"), strings.Index(script, "-SecureBootTemplate '")
	if asked < 0 || named < asked || !strings.Contains(script, "else { Hyper-V\\Set-VMFirmware -VM $vm -EnableSecureBoot On }") || strings.Contains(script, vmSecureBootLeftOff) {
		t.Errorf("Windows keeps Secure Boot on a host without templates:\n%s", script)
	}
	if asks, makes := strings.Index(script, "if (Get-Command Hyper-V\\Enable-VMTPM"), strings.Index(script, "Enable-VMTPM -VM"); asks < 0 || makes < asks {
		t.Errorf("the host is asked for virtual TPMs first:\n%s", script)
	}
	vm.GuestID, vm.VTPM = "ubuntu64Guest", false
	linux, _ := vmHyperVPlanFor(vm, nil, disk)
	linux.Remote = true
	if script = linux.Script(); !strings.Contains(script, "else { Hyper-V\\Set-VMFirmware -VM $vm -EnableSecureBoot Off; Write-Output ('"+vmSecureBootLeftOff+"') }") {
		t.Errorf("Linux starts without Secure Boot there:\n%s", script)
	}
	if notes := strings.Join(windows.CreationNotes("", t.TempDir()), "\n"); !strings.Contains(notes, vmTPMSignInNote) {
		t.Errorf("with a TPM: %s", notes)
	}
	id, err := hvRemoteCreatedID([]string{vmTPMLeftOut, vmSecureBootLeftOff, "0b9a1d2e-1111-2222-3333-444455556666"}, windows)
	notes := strings.Join(windows.CreationNotes("", t.TempDir()), "\n")
	if err != nil || id == "" || !strings.Contains(notes, vmTPMLeftOutNote) || !strings.Contains(notes, vmSecureBootLeftOffNote) || strings.Contains(notes, vmTPMSignInNote) {
		t.Errorf("without: %v %q %s", err, id, notes)
	}
}
