package main

import (
	"context"
	"crypto/tls"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vmware/govmomi/find"
	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25/types"
)

func guestNowNIC(gateways ...string) hypervNICReport {
	return hypervNICReport{Name: "Network Adapter", MAC: "00155D0A0001", GuestKnown: true, Addresses: []string{"192.0.2.10", "fe80::1"}, Subnets: []string{"255.255.255.0", "/64"}, Gateways: gateways, DNS: []string{"192.0.2.53"}}
}

// Rule 573: a gateway set in the old VM after its host was read goes along.
func TestRoundRecordsTheSettingsTheVMHasNow(t *testing.T) {
	read := time.Date(2026, 12, 28, 4, 54, 0, 0, time.UTC)
	vm := vmMachine{Name: "APP01", ID: "11111111-2222-4333-8444-555555555555", Source: vmSourceHyperV, PowerState: "poweredOn", NICs: []vmNIC{hypervNICFrom(guestNowNIC(), 0)}}
	now := hypervGuestNow(vm, hypervGuestReport{PowerState: "poweredOn", NICs: []hypervNICReport{guestNowNIC("192.0.2.1")}})
	use, at, note := guestRoundSettings(vm, now, nil, guestKeptFile{Path: "old", At: read.Format(time.RFC3339)}, read)
	if use == nil || note != "" || time.Since(at) > time.Minute {
		t.Fatalf("use %+v at %s note %q", use, at, note)
	}
	capture, err := vmGuestCaptureFromInventory(*use, at)
	if err != nil || len(capture.State.Adapters) != 1 || len(capture.State.Adapters[0].Gateways) != 1 || capture.State.Adapters[0].Gateways[0].NextHop != "192.0.2.1" || capture.State.Adapters[0].Addresses[0].Address != "192.0.2.10" {
		t.Fatalf("capture %+v %v", capture, err)
	}
	if len(vm.NICs[0].Gateways) != 0 {
		t.Fatal("the inventory's own VM must not change")
	}
}

// What can't be read now never replaces a recording, and the inventory's
// settings keep the inventory's time.
func TestRoundKeepsTheRecordingWhenTheVMReportsNothing(t *testing.T) {
	read := time.Date(2026, 12, 28, 4, 54, 0, 0, time.UTC)
	vm := vmMachine{Name: "APP01", ID: "11111111-2222-4333-8444-555555555555", Source: vmSourceHyperV, NICs: []vmNIC{hypervNICFrom(guestNowNIC("192.0.2.1"), 0)}}
	kept := guestKeptFile{Path: "kept", At: read.Add(time.Hour).Format(time.RFC3339), MACs: []string{"00155D0A0001"}}
	silent, bare := guestNowNIC(), guestNowNIC()
	silent.GuestKnown = false
	bare.Addresses, bare.Subnets = nil, nil
	for name, item := range map[string]struct {
		report hypervGuestReport
		err    error
	}{
		"off":        {hypervGuestReport{PowerState: "poweredOff", NICs: []hypervNICReport{guestNowNIC()}}, nil},
		"silent":     {hypervGuestReport{PowerState: "poweredOn", NICs: []hypervNICReport{silent}}, nil},
		"no address": {hypervGuestReport{PowerState: "poweredOn", NICs: []hypervNICReport{bare}}, nil},
		"no adapter": {hypervGuestReport{PowerState: "poweredOn"}, nil},
		"host":       {hypervGuestReport{}, errors.New("the host didn't answer.")},
	} {
		now := hypervGuestNow(vm, item.report)
		if use, _, note := guestRoundSettings(vm, now, item.err, kept, read); use != nil || !strings.Contains(note, "are kept") {
			t.Errorf("%s: with a recording use %+v note %q", name, use, note)
		}
		use, at, note := guestRoundSettings(vm, now, item.err, guestKeptFile{}, read)
		if use == nil || !at.Equal(read) || !strings.Contains(note, "last read of its host") || len(use.NICs) != 1 || len(use.NICs[0].Gateways) != 1 {
			t.Errorf("%s: without a recording use %+v at %s note %q", name, use, at, note)
		}
		// The host was read again after the recording, while the VM still ran.
		if use, at, _ := guestRoundSettings(vm, now, item.err, kept, read.Add(2*time.Hour)); use == nil || !at.Equal(read.Add(2*time.Hour)) {
			t.Errorf("%s: a newer read must be used: %+v %s", name, use, at)
		}
	}
}

func TestVMwareGuestSettingsAreReadAgain(t *testing.T) {
	model := simulator.VPX()
	model.Machine = 1
	defer model.Remove()
	if err := model.Create(); err != nil {
		t.Fatal(err)
	}
	model.Service.TLS = new(tls.Config)
	server := model.Service.NewServer()
	defer server.Close()
	password, _ := server.URL.User.Password()
	options := vmConnectOptions{Server: server.URL.Host, User: server.URL.User.Username(), Password: password, insecureForTest: true}
	ctx := context.Background()
	session, err := openVSphereSession(ctx, options, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer session.logout()
	finder := find.NewFinder(session.client, true)
	datacenter, _ := finder.DefaultDatacenter(ctx)
	finder.SetDatacenter(datacenter)
	machines, err := finder.VirtualMachineList(ctx, "*")
	if err != nil || len(machines) == 0 {
		t.Fatal(err)
	}
	name, _ := machines[0].ObjectName(ctx)
	vm := vmMachine{Name: name, ID: machines[0].Reference().Value, Datacenter: "DC0"}
	machine := simulator.Map.Get(machines[0].Reference()).(*simulator.VirtualMachine)
	key := int32(0)
	for _, device := range machine.Config.Hardware.Device {
		if card, ok := device.(types.BaseVirtualEthernetCard); ok {
			key = card.GetVirtualEthernetCard().Key
		}
	}
	machine.Guest.Net = []types.GuestNicInfo{{DeviceConfigId: key, MacAddress: "00:50:56:aa:bb:01", IpConfig: &types.NetIpConfigInfo{IpAddress: []types.NetIpConfigInfoIpAddress{{IpAddress: "192.0.2.10", PrefixLength: 24, Origin: "manual"}}}}}
	machine.Guest.IpStack = []types.GuestStackInfo{{IpRouteConfig: &types.NetIpRouteConfigInfo{IpRoute: []types.NetIpRouteConfigInfoIpRoute{{Network: "0.0.0.0", Gateway: types.NetIpRouteConfigInfoGateway{IpAddress: "192.0.2.1", Device: "0"}}}}}}
	now, err := vmGuestNow(ctx, options, vm)
	if err != nil || now.PowerState != "poweredOn" || len(now.NICs) != 1 || strings.Join(now.NICs[0].Gateways, ",") != "192.0.2.1" || strings.Join(now.NICs[0].StaticAddresses, ",") != "192.0.2.10/24" {
		t.Fatalf("now %+v %v", now, err)
	}
	vm.Name = "other"
	if _, err := vmGuestNow(ctx, options, vm); err == nil {
		t.Fatal("a VM with another name must be refused")
	}
}

// Both ways of copying read the VM before each round, the last one too, and
// the host step returns the names the inventory read uses.
func TestEveryRoundReadsTheGuestSettings(t *testing.T) {
	text := func(name string) string {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if strings.Count(text("hyperv_move_windows.go"), "a.saveCaptureForRound(ctx, inventory, vm, options, log)") != 2 || strings.Count(text("hyperv_remote_windows.go"), "a.saveCaptureForRound(ctx, inventory, vm, options, log)") != 1 {
		t.Error("a round does not record the VM's settings")
	}
	step, read := text("Move-HyperVVM.ps1"), text("Read-HyperVHost.ps1")
	for _, part := range []string{"$config.DHCPEnabled", "$config.IPAddresses", "$config.Subnets", "$config.DefaultGateways", "$config.DNSServers", "guestKnown = $false", "staticMac = "} {
		if !strings.Contains(step, part) || !strings.Contains(read, part) {
			t.Errorf("Move-HyperVVM.ps1 and Read-HyperVHost.ps1 must both read %s", part)
		}
	}
}
