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
	vm := vmMachine{Name: "APP01", ID: "11111111-2222-4333-8444-555555555555", PowerState: "poweredOn", Source: vmSourceHyperV, NICs: []vmNIC{hypervNICFrom(guestNowNIC("192.0.2.1"), 0)}}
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
	for _, part := range []string{"$config.DHCPEnabled", "$config.IPAddresses", "$config.Subnets", "$config.DefaultGateways", "$config.DNSServers", "guestKnown = $false", "staticMac = ", "$nic.port = [string]@($port.VirtualSystemIdentifiers)[0]"} {
		if !strings.Contains(step, part) || !strings.Contains(read, part) {
			t.Errorf("Move-HyperVVM.ps1 and Read-HyperVHost.ps1 must both read %s", part)
		}
	}
}

// For a VM that is off, Hyper-V answers "DHCP, no address". That is no
// reading: it never replaces a recording, however new it is, and it is never
// recorded as DHCP (rule 582; lab, 2026-12-28, fault 179).
func TestAVMThatIsOffNeverCountsAsDHCP(t *testing.T) {
	recorded := time.Date(2026, 12, 28, 13, 51, 11, 0, time.UTC)
	read := recorded.Add(3 * time.Minute)
	empty := hypervNICReport{Name: "Network Adapter", MAC: "00155D0A0001", GuestKnown: true, DHCP: true, Port: "2b0c7a11-0000-4000-8000-00000000000a"}
	old := vmMachine{Name: "APP02", ID: "11111111-2222-4333-8444-555555555555", Source: vmSourceHyperV}
	kept := guestKeptFile{Path: "kept", At: recorded.Format(time.RFC3339), MACs: []string{"00155D0A0001"}, Static: []string{"192.0.2.10/24"}}
	off := hypervGuestNow(old, hypervGuestReport{PowerState: "poweredOff", NICs: []hypervNICReport{empty}})
	if off.NICs[0].GuestKnown || off.NICs[0].DHCP {
		t.Fatalf("a VM that is off reported its settings: %+v", off.NICs[0])
	}
	// The adapter's own GUID is known for a VM that is off too, and reaches the
	// fix-up, which finds the adapter in Windows' registry by it.
	if plan, err := guestAutoFixPlan(off, guestAutoFixDefaults()); err != nil || !strings.Contains(string(plan), `"oldPort":"2B0C7A11-0000-4000-8000-00000000000A"`) {
		t.Errorf("the plan doesn't name the old adapter: %s %v", plan, err)
	}
	// A read saved by an earlier version still says that they are known.
	saved := off
	saved.NICs = []vmNIC{hypervNICFrom(empty, 0)}
	for name, vm := range map[string]vmMachine{"now": off, "saved read": saved} {
		use, at, note := guestRoundSettings(vm, off, nil, kept, read)
		if use != nil || !at.Equal(recorded) || !strings.Contains(note, "are kept") {
			t.Errorf("%s: the recording is replaced: %+v %s %q", name, use, at, note)
		}
		if use, _, note := guestRoundSettings(vm, off, nil, guestKeptFile{}, read); use != nil || !strings.Contains(note, "not known") {
			t.Errorf("%s: DHCP is recorded for a VM that is off: %+v %q", name, use, note)
		}
	}
	// Still starting: DHCP without an address says nothing about a VM that had a static one.
	starting := hypervGuestNow(old, hypervGuestReport{PowerState: "poweredOn", NICs: []hypervNICReport{empty}})
	if use, _, _ := guestRoundSettings(off, starting, nil, kept, read); use != nil {
		t.Errorf("a starting VM replaced the recording: %+v", use)
	}
	// A running VM that really uses DHCP is recorded, and marked as confirmed.
	leased := empty
	leased.Addresses, leased.Subnets = []string{"192.0.2.77"}, []string{"255.255.255.0"}
	use, at, note := guestRoundSettings(off, hypervGuestNow(old, hypervGuestReport{PowerState: "poweredOn", NICs: []hypervNICReport{leased}}), nil, kept, read)
	if use == nil || note != "" {
		t.Fatalf("a real change to DHCP is not recorded: %q", note)
	}
	if capture, err := vmGuestCaptureFromInventory(*use, at); err != nil || !capture.Confirmed || !capture.State.Adapters[0].Dhcp {
		t.Fatalf("capture %+v %v", capture, err)
	}
	if capture, err := vmGuestCaptureFromInventory(saved, read); err == nil && capture.Confirmed {
		t.Fatal("a read of a VM that is off is marked as confirmed")
	}
}

// An adapter the old VM got after its host was last read is on the new VM too,
// without a network, and the log and the notes name it. Until 3.6.112 it was
// left out without a word (rule 594; lab, 2026-12-28, fault 193).
func TestAnAdapterAddedAfterTheReadIsNotLost(t *testing.T) {
	first := vmNIC{Label: "Network Adapter", Network: "LAN", MAC: "00:15:5D:0A:00:01", HostPort: "2B0C7A11-0000-4000-8000-00000000000A"}
	second := vmNIC{Label: "Backup", MAC: "00:00:00:00:00:00", HostPort: "2B0C7A11-0000-4000-8000-00000000000B", NotConnecting: true}
	added := guestAddedNICs([]vmNIC{first}, []vmNIC{second, first})
	if len(added) != 1 || added[0].Label != "Backup" || !added[0].Added {
		t.Fatalf("added: %+v", added)
	}
	other := first
	other.MAC, other.HostPort = "00:15:5D:0A:00:99", ""
	for name, now := range map[string][]vmNIC{"the same": {first}, "another MAC address": {other}, "one less": {}} {
		if got := guestAddedNICs([]vmNIC{first}, now); len(got) != 0 {
			t.Errorf("%s counts as added: %+v", name, got)
		}
	}
	// An inventory of an older version knows no ports.
	old := first
	old.HostPort = ""
	if got := guestAddedNICs([]vmNIC{old}, []vmNIC{first, second}); len(got) != 1 || got[0].Label != "Backup" {
		t.Errorf("without ports: %+v", got)
	}

	fields := vmConnFields{inventory: &vmInventory{VMs: []vmMachine{{ID: "vm-1", NICs: []vmNIC{first}}}}}
	changed := vmMachine{CPUs: 4, MemoryMB: 6144}
	fields.setHardware("vm-1", changed, added)
	fields.setHardware("vm-1", changed, added)
	vm := fields.inventory.VMs[0]
	if len(vm.NICs) != 2 {
		t.Fatalf("a second round added it again: %+v", vm.NICs)
	}
	if vm.CPUs != 4 || vm.MemoryMB != 6144 {
		t.Errorf("the changed hardware is not kept: %+v", vm)
	}
	if got := strings.Join(hardwareChanges(vmMachine{CPUs: 2, MemoryMB: 512}, changed), "; "); got != "its memory is now 6.0 GB, not 512 MB; it now has 4 processors, not 2" {
		t.Errorf("changes: %q", got)
	}
	vm.ReadCPUs, vm.ReadMemoryMB = 2, 512
	if now := hypervGuestNow(vm, hypervGuestReport{PowerState: "poweredOff"}); now.CPUs != 4 || now.MemoryMB != 6144 || len(hardwareChanges(vm, now)) != 0 {
		t.Errorf("a host that doesn't say changes the hardware: %+v", now)
	}
	vm.Name, vm.Source, vm.Firmware = "APP02", vmSourceHyperV, "efi"
	plan, err := vmHyperVPlanFor(vm, nil, vmHyperVOptions{Disks: []string{`C:\VMs\app02.vhdx`}, Switches: map[string]string{"LAN": "External", vmUnconnectedNetwork: "External"}, KeepMAC: true})
	if err != nil || len(plan.Adapters) != 2 || plan.Adapters[0].Switch != "External" || plan.Adapters[1].Switch != "" || plan.Adapters[1].MAC != "" {
		t.Fatalf("plan: %+v, %v", plan, err)
	}
	if notes := strings.Join(plan.CreationNotes("", t.TempDir()), "\n"); !strings.Contains(notes, "(Backup) that was added after its host was last read") || !strings.Contains(notes, "its memory is now 6.0 GB, not 512 MB, and it now has 4 processors, not 2") {
		t.Errorf("the notes don't name it: %s", notes)
	}
}

// The lab's VM was planned before its first start, so its adapter had no MAC
// address. It got one later, but Windows in it reported nothing: the new VM got
// another address, although the plan keeps it (rule 682; fault 355).
func TestTheMACAddressIsTheHostsToSay(t *testing.T) {
	const port, other = "2B0C7A11-0000-4000-8000-00000000000A", "2B0C7A11-0000-4000-8000-00000000000B"
	planned := vmMachine{Name: "APP03", ID: "vm-3", Source: vmSourceHyperV, Firmware: "efi", CPUs: 2, MemoryMB: 1024, NICs: []vmNIC{{Label: "Network Adapter", Network: "LAN", HostPort: port}}}
	now := hypervGuestNow(planned, hypervGuestReport{PowerState: "poweredOff", NICs: []hypervNICReport{{Name: "Network Adapter", MAC: "00155D0A0003", Port: port, Kept: &hypervKeptPort{MACSpoofing: true}}}, Kept: &hypervKeptReport{}})
	if use, _, _ := guestRoundSettings(planned, now, nil, guestKeptFile{}, time.Now()); use != nil {
		t.Fatal("a VM that is off gave its network settings")
	}
	fields := vmConnFields{inventory: &vmInventory{VMs: []vmMachine{planned}}}
	fields.setHardware("vm-3", now, nil)
	fields.setKept("vm-3", now)
	vm := fields.inventory.VMs[0]
	if len(vm.NICs) != 1 || vm.NICs[0].MAC != "00:15:5d:0a:00:03" || vm.NICs[0].Network != "LAN" || vm.NICs[0].Added || vm.NICs[0].Kept == nil || planned.NICs[0].MAC != "" {
		t.Fatalf("adapters: %+v", vm.NICs)
	}
	plan, err := vmHyperVPlanFor(vm, nil, vmHyperVOptions{Disks: []string{`C:\VMs\app03.vhdx`}, Switches: map[string]string{"LAN": "External"}, KeepMAC: true})
	if err != nil || plan.Adapters[0].MAC != "00155D0A0003" || strings.Contains(strings.Join(plan.Warnings, " "), "no MAC address") {
		t.Errorf("plan: %+v, %v", plan, err)
	}
	if fix, err := guestAutoFixPlan(vm, guestAutoFixDefaults()); err != nil || !strings.Contains(string(fix), "Network Adapter 1") {
		t.Errorf("the fix-up doesn't know the adapter: %s, %v", fix, err)
	}

	nic := func(label, mac, port string) vmNIC { return vmNIC{Label: label, MAC: mac, HostPort: port} }
	one, two := "00:15:5d:0a:00:01", "00:15:5d:0a:00:02"
	for name, c := range map[string]struct {
		before, now   []vmNIC
		macs, changes string
	}{
		"the same":            {[]vmNIC{nic("A", one, port)}, []vmNIC{nic("A", strings.ToUpper(one), port)}, one, ""},
		"not read":            {[]vmNIC{nic("A", one, port)}, nil, one, ""},
		"still without":       {[]vmNIC{nic("A", one, port)}, []vmNIC{nic("A", "", port)}, one, ""},
		"another address":     {[]vmNIC{nic("A", one, port)}, []vmNIC{nic("A", two, port)}, two, "its adapter A has the MAC address " + two},
		"an older read":       {[]vmNIC{nic("A", "", ""), nic("B", one, "")}, []vmNIC{nic("B", one, other), nic("A", two, port)}, two + " " + one, "its adapter A has the MAC address " + two},
		"other order":         {[]vmNIC{nic("N", "", port), nic("N", "", other)}, []vmNIC{nic("N", two, other), nic("N", one, port)}, one + " " + two, "its adapter N has the MAC address " + one + "; its adapter N has the MAC address " + two},
		"can't be told apart": {[]vmNIC{nic("N", "", ""), nic("N", "", "")}, []vmNIC{nic("N", one, port), nic("N", two, other)}, " ", ""},
		"replaced":            {[]vmNIC{nic("A", one, port)}, []vmNIC{nic("B", two, other)}, two, "its adapter A has the MAC address " + two},
		"one removed":         {[]vmNIC{nic("A", one, port), nic("B", two, other)}, []vmNIC{nic("B", two, other)}, two, "its adapter A was removed"},
		"one added beside it": {[]vmNIC{nic("A", "", port)}, []vmNIC{nic("A", one, port), nic("A", two, other)}, one, "its adapter A has the MAC address " + one},
	} {
		got, changes := guestSameNICs(c.before, c.now)
		macs := []string{}
		for _, nic := range got {
			macs = append(macs, nic.MAC)
		}
		if strings.Join(macs, " ") != c.macs || strings.Join(changes, "; ") != c.changes {
			t.Errorf("%s: %q, %q", name, macs, changes)
		}
	}
}
