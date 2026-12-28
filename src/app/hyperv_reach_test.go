package main

import (
	"errors"
	"io/fs"
	"net"
	"strings"
	"testing"
)

func TestHypervSourceHostsSayWhatToOpen(t *testing.T) {
	dial, stat := hypervDial445, hypervStatDisk
	defer func() { hypervDial445, hypervStatDisk = dial, stat }()
	dialed := map[string]error{
		"HV01": nil,
		"HV02": errors.New("i/o timeout"),
		"HV03": nil,
		"HV04": &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "HV04"}},
	}
	hypervDial445 = func(host string) error {
		err, ok := dialed[host]
		if !ok {
			return errors.New("must not be asked: " + host)
		}
		return err
	}
	hypervStatDisk = func(path string) error {
		if strings.HasPrefix(path, `\\HV03\`) {
			return &fs.PathError{Op: "stat", Path: path, Err: fs.ErrPermission}
		}
		return &fs.PathError{Op: "stat", Path: path, Err: fs.ErrNotExist}
	}
	vm := func(name, host, disk string) vmMachine {
		return vmMachine{ID: name, Name: name, Host: host, Source: vmSourceHyperV, Disks: []vmDisk{{File: disk}}}
	}
	vms := []vmMachine{
		vm("APP01", "HV01", `D:\VMs\a.vhdx`), vm("APP02", "HV02", `D:\VMs\b.vhdx`), vm("APP03", "HV02", `D:\VMs\c.vhdx`),
		vm("APP04", "HV03", `D:\VMs\d.vhdx`), vm("APP05", "HV04", `D:\VMs\e.vhdx`),
		vm("APP06", "HERE", `D:\VMs\f.vhdx`),                // this computer's own disks
		vm("APP07", "HV05", `\\files.example.com\v\g.vhdx`), // a file server's share
		{ID: "VMW", Name: "VMW", Host: "esx01"},
	}
	if hypervTargetError("HV01") != "" || !strings.Contains(hypervTargetError("HV02"), "write the copied disks") {
		t.Fatalf("the new host: %q", hypervTargetError("HV02"))
	}
	hosts := hypervSourceHostsWith(&vmInventory{Server: "HV01"}, vms, func(host string) bool { return host == "HERE" })
	if len(hosts) != 4 {
		t.Fatalf("hosts %+v", hosts)
	}
	if hosts[0].Error != "" {
		t.Fatalf("a checkpoint may have renamed the disk, which is no fault: %q", hosts[0].Error)
	}
	for index, want := range map[int]string{1: "TCP port 445", 2: "administrator on HV03", 3: "Check the name and DNS"} {
		if !strings.Contains(hosts[index].Error, want) {
			t.Fatalf("host %s: %q lacks %q", hosts[index].Host, hosts[index].Error, want)
		}
	}
	if len(hosts[1].VMs) != 2 {
		t.Fatalf("both VMs of the host are listed: %+v", hosts[1])
	}
}

func TestHypervGuestsAre64Bit(t *testing.T) {
	for _, vm := range []vmMachine{
		{Source: vmSourceHyperV, Generation: 2, Firmware: "efi", GuestOS: "Windows Server 2025 Standard"},
		{Source: vmSourceHyperV, Generation: 1, Firmware: "bios", GuestOS: "Windows Server 2016 Datacenter"},
		{Source: vmSourceHyperV, Generation: 2, Firmware: "efi", GuestOS: "Windows 10 Pro"},
	} {
		if !classifyGuestOS(vm).Bits64 {
			t.Fatalf("%s generation %d is 64-bit", vm.GuestOS, vm.Generation)
		}
	}
	if classifyGuestOS(vmMachine{GuestOS: "Microsoft Windows Server 2008 (32-bit)", GuestID: "winLonghornGuest"}).Bits64 {
		t.Fatal("a 32-bit Windows Server 2008 stays 32-bit")
	}
}

func TestHypervShareFaultNamesTheClosedPort(t *testing.T) {
	dial := hypervDial445
	defer func() { hypervDial445 = dial }()
	hypervDial445 = func(string) error { return errors.New("timeout") }
	if got := hypervShareFault("HV-NEW", errors.New("access denied")).Error(); !strings.Contains(got, "TCP port 445") || strings.Contains(got, "access denied") {
		t.Fatal(got)
	}
	hypervDial445 = func(string) error { return nil }
	if got := hypervShareFault("HV-NEW", errors.New("access denied")).Error(); got != "access denied" {
		t.Fatal(got)
	}
}
