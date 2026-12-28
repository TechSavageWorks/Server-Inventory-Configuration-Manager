package main

import (
	"strings"
	"testing"
	"time"
)

// A VM read while it was off has no operating system name. Its own template
// decides, and an unknown system never gets the template for Linux, which
// refuses Windows (lab, 2026-12-28).
func TestNewVMGetsTheRightSecureBootTemplate(t *testing.T) {
	cases := []struct {
		name string
		vm   vmMachine
		want string
	}{
		{"off, own template Windows", vmMachine{SecureBootTemplate: secureBootWindows}, secureBootWindows},
		{"off, own template Linux", vmMachine{SecureBootTemplate: secureBootUEFI}, secureBootUEFI},
		{"own template wins over the name", vmMachine{GuestOS: "Ubuntu 24.04", SecureBootTemplate: secureBootShielded}, secureBootShielded},
		{"nothing known", vmMachine{}, secureBootWindows},
		{"Windows by name", vmMachine{GuestOS: "Windows Server 2022 Standard"}, secureBootWindows},
		{"Windows named only by the running guest", vmMachine{GuestID: "otherGuest64", GuestOSRunning: "Microsoft Windows Server 2019 (64-bit)"}, secureBootWindows},
		{"Linux by name", vmMachine{GuestID: "ubuntu64Guest"}, secureBootUEFI},
	}
	for _, c := range cases {
		c.vm.Name, c.vm.Firmware, c.vm.SecureBoot, c.vm.MemoryMB = "APP01", "efi", true, 2048
		plan, err := vmHyperVPlanFor(c.vm, nil, vmHyperVOptions{Folder: `D:\VMs`, Disks: []string{`D:\a.vhdx`}})
		if err != nil || plan.SecureBootTemplate != c.want {
			t.Errorf("%s: template %v, want %s (%v)", c.name, plan, c.want, err)
		}
	}
}

func TestHyperVReadKeepsTheSecureBootTemplate(t *testing.T) {
	const id = `"secureBoot":true,"tpm":true`
	read := func(template, os string) vmMachine {
		text := strings.Replace(hypervFixture, id, id+`,"secureBootTemplate":"`+template+`"`, 1)
		text = strings.Replace(text, `"guestOs":"Windows Server 2019 Datacenter"`, `"guestOs":"`+os+`"`, 1)
		report, err := parseHypervResult([]byte("\xef\xbb\xbf" + text))
		if err != nil {
			t.Fatal(err)
		}
		return hypervInventoryFromReport(*report, false, time.Now(), "test").VMs[0]
	}
	// WMI writes the ID in capitals, PowerShell in small letters.
	off := read("1734C6E8-3154-4DDA-BA5F-A874CC483422", "")
	if off.SecureBootTemplate != secureBootWindows || classifyGuestOS(off).Family != "windows" || lxIsLinux(off) {
		t.Errorf("a Windows VM that is off: %q, %+v", off.SecureBootTemplate, classifyGuestOS(off))
	}
	if vm := read("272e7447-90a4-4563-a4b9-8e4ab00526ce", ""); vm.SecureBootTemplate != secureBootUEFI || vm.GuestID != "" {
		t.Errorf("a Linux VM that is off: %q %q", vm.SecureBootTemplate, vm.GuestID)
	}
	if vm := read("", ""); vm.SecureBootTemplate != "" || vmSecureBootTemplateFor(vm) != secureBootWindows {
		t.Errorf("an empty template: %+v", vm)
	}
}

func TestAReadWithoutAnAnswerKeepsTheKnownSystem(t *testing.T) {
	before := &vmInventory{VMs: []vmMachine{{ID: "AA", GuestOS: "Ubuntu 24.04"}, {ID: "BB", GuestOS: "Windows Server 2012 R2", GuestID: "windows"}, {ID: "CC", GuestOS: "Windows Server 2016"}}}
	now := &vmInventory{VMs: []vmMachine{{ID: "aa"}, {ID: "bb"}, {ID: "cc", GuestOS: "Windows Server 2022"}, {ID: "dd"}}}
	hypervKeepKnownGuests(now, before)
	hypervKeepKnownGuests(now, nil)
	for i, want := range []string{"Ubuntu 24.04", "Windows Server 2012 R2", "Windows Server 2022", ""} {
		if now.VMs[i].GuestOS != want {
			t.Errorf("%s: %q, want %q", now.VMs[i].ID, now.VMs[i].GuestOS, want)
		}
	}
	if now.VMs[1].GuestID != "windows" || vmSecureBootTemplateFor(now.VMs[0]) != secureBootUEFI {
		t.Errorf("%+v", now.VMs)
	}
}

// A new Windows VM whose Secure Boot is set up for Linux is named as such,
// and one press corrects it and starts it.
func TestDiagnoseCorrectsALinuxSecureBoot(t *testing.T) {
	fake := &mbFakeTarget{}
	target := &mbDiagFake{mbFakeTarget: fake, facts: mbDiagFacts{Found: true, ID: "x", Name: "app01", State: "Running", Heartbeat: "NoContact", UptimeSeconds: 900, Generation: 2, SecureBoot: true, Template: secureBootUEFI, OS: "linux"}}
	runner, now := mbTestRunner(t, fake)
	runner.target = target
	plan, _ := runner.Create("Wave 1", "hv01", mbSettings{StartAt: *now, SyncMinutes: 30, Concurrency: 2}, mbVMs("app01"))
	runner.Sweep()
	_ = runner.ScheduleCutover(plan.ID, []string{"vm-app01"}, *now)
	runner.Sweep()
	check := func() *mbVM {
		if err := runner.BeginDiagnose(plan.ID, "vm-app01"); err != nil {
			t.Fatal(err)
		}
		return mbDiagWait(t, runner, plan.ID, "vm-app01")
	}
	if f := mbDiagFinds(check().Diag, "secureboot"); f != nil {
		t.Fatalf("a Linux VM with the template for Linux was blamed: %+v", f)
	}
	if err := runner.BeginDiagSecureBoot(plan.ID, "vm-app01"); err == nil || target.secured != 0 {
		t.Fatal("a Linux VM's Secure Boot was changed")
	}
	target.facts.OS = "unknown"
	vm := check()
	if f := mbDiagFinds(vm.Diag, "secureboot-maybe"); f == nil || f.Fix != "" || mbDiagFinds(vm.Diag, "nostart") == nil || mbDiagFinds(vm.Diag, "secureboot") != nil {
		t.Fatalf("an unknown system is not mentioned, or already changed: %+v", vm.Diag.Findings)
	}
	target.facts.OS = "windows"
	vm = check()
	if f := mbDiagFinds(vm.Diag, "secureboot"); f == nil || f.Fix != "secureBoot" || vm.Diag.Headline != f.Say {
		t.Fatalf("not named: %q %+v", vm.Diag.Headline, vm.Diag.Findings)
	}
	// Rolled back it is refused; migrated again and cut over, the earlier roll
	// back no longer counts (rule 583).
	back := func(rb *mbRollback) {
		runner.mu.Lock()
		mbFindVM(runner.plans[0], "vm-app01").RolledBack = rb
		runner.mu.Unlock()
	}
	back(&mbRollback{At: *now})
	if err := runner.BeginDiagSecureBoot(plan.ID, "vm-app01"); err == nil || target.secured != 0 {
		t.Fatal("a rolled-back VM's new VM was started")
	}
	back(&mbRollback{At: *now, Again: *now})
	if err := runner.BeginDiagSecureBoot(plan.ID, "vm-app01"); err != nil {
		t.Fatal(err)
	}
	vm = mbDiagWait(t, runner, plan.ID, "vm-app01")
	if target.secured != 1 || mbDiagFinds(vm.Diag, "secureboot") != nil || mbDiagFinds(vm.Diag, "running") == nil {
		t.Fatalf("not corrected: %+v", vm.Diag.Findings)
	}
}

func TestSecureBootScriptChangesOnlyAVMWithoutWindows(t *testing.T) {
	script := mbDiagSecureBootScript("AAAA", "APP O'01")
	last := -1
	for _, part := range []string{"if ($vm.Name -ne 'APP O''01')", "-like 'Ok*') { throw", "Stop-VM -VM $vm -TurnOff", "-ne 'MicrosoftUEFICertificateAuthority') { throw", "Set-VMFirmware -VM $vm -SecureBootTemplate 'MicrosoftWindows'", "Start-VM -VM $vm"} {
		at := strings.Index(script, part)
		if at <= last {
			t.Fatalf("%q is missing or out of order:\n%s", part, script)
		}
		last = at
	}
}
