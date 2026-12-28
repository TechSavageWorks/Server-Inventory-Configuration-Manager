package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func keptTestVM(name, id, computer, mac, static string) vmMachine {
	nic := vmNIC{Label: "Network Adapter", MAC: mac, GuestKnown: true, DHCP: static == ""}
	if static != "" {
		nic.StaticAddresses = []string{static}
	}
	return vmMachine{Name: name, ID: id, Source: vmSourceHyperV, GuestHostName: computer, NICs: []vmNIC{nic}}
}

func keptWrite(t *testing.T, folder, file string, value any) string {
	t.Helper()
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, file)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func keptRecord(t *testing.T, root string, vm vmMachine, folder string) string {
	t.Helper()
	capture, err := vmGuestCaptureFromInventory(vm, time.Date(2026, 12, 28, 4, 56, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return keptWrite(t, filepath.Join(root, folder), guestCaptureFileFor(vm), capture)
}

// Lab 2026-12-28: APPSRV2 is a copy whose Windows is still named APPSRV1. Its
// DHCP recording replaced the static one of APPSRV1.
func TestACloneNeverGivesItsNetworkSettingsToAnotherVM(t *testing.T) {
	root := t.TempDir()
	first := keptTestVM("APPSRV1", "id-1", "APPSRV1.lab.example.com", "00:15:5d:00:00:01", "10.0.0.61/24")
	clone := keptTestVM("APPSRV2", "id-2", "APPSRV1.lab.example.com", "00:15:5d:00:00:02", "")
	one := keptRecord(t, root, first, guestCaptureFolderFor(first))
	two := keptRecord(t, root, clone, guestCaptureFolderFor(clone))
	if one == two {
		t.Fatal("two VMs share one file")
	}
	kept := guestKeptForVM(root, first)
	if kept.Path != one || strings.Join(kept.Static, " ") != "10.0.0.61/24" {
		t.Fatalf("first %+v", kept)
	}
	if got := guestKeptForVM(root, clone); got.Path != two || len(got.Static) != 0 {
		t.Fatalf("clone %+v", got)
	}
	if got := guestKeptForName(root, "APPSRV1", ""); got.Path != one {
		t.Fatalf("by VM name %+v", got)
	}
	if got := guestKeptForName(root, "", "APPSRV1.lab.example.com"); got.Path != "" {
		t.Fatalf("a computer name of two VMs is guessed: %+v", got)
	}

	// The VM was read again after it was shut down: no addresses any more.
	off := first
	off.NICs = []vmNIC{{Label: "Network Adapter", MAC: "00:15:5d:00:00:01"}}
	report := &guestAutoFixReport{NetworkOk: true, Steps: []guestAutoFixStep{{Step: "IP settings", Status: "skipped", Message: "Every recorded adapter used DHCP, so the new adapters keep DHCP."}}}
	if state := guestFixStaticNotPutBack(off, report, guestFixDone, kept.Static...); state != guestFixWarning || !strings.Contains(report.Steps[0].Message, "10.0.0.61") {
		t.Fatalf("a lost static address counts as in place: %s %+v", state, report.Steps)
	}
}

// Recordings of versions up to 3.6.102 are used only for the VM they are of.
func TestOldRecordingsAreCheckedBeforeTheyAreUsed(t *testing.T) {
	root := t.TempDir()
	first := keptTestVM("APPSRV1", "id-1", "APPSRV1", "00:15:5d:00:00:01", "10.0.0.61/24")
	clone := keptTestVM("APPSRV2", "id-2", "APPSRV1", "00:15:5d:00:00:02", "")
	old := func(vm vmMachine) vmMachine { vm.ID = ""; return vm }
	keptRecord(t, root, old(clone), "APPSRV1")
	if got := guestKeptForVM(root, first); got.Path != "" {
		t.Fatalf("the clone's recording is used: %+v", got)
	}
	if got := guestKeptForName(root, "APPSRV1", ""); got.Path != "" {
		t.Fatalf("by name: %+v", got)
	}
	own := keptRecord(t, root, old(first), "APPSRV1")
	if got := guestKeptForVM(root, first); got.Path != own {
		t.Fatalf("its own older recording is not used: %+v", got)
	}
	// One recorded inside Windows of the clone is another machine's.
	inside := func(mac string, chosen bool) map[string]any {
		return map[string]any{"Schema": 1, "Chosen": chosen, "CapturedAt": "2026-12-28T05:00:00Z", "State": map[string]any{"ComputerName": "APPSRV1", "Platform": map[string]string{"Name": "Hyper-V"}, "Adapters": []any{map[string]any{"MacAddress": mac}}}}
	}
	full := keptWrite(t, filepath.Join(root, "APPSRV1"), guestCaptureFull, inside("00-15-5D-00-00-02", false))
	if got := guestKeptForVM(root, first); got.Path != own {
		t.Fatalf("%+v", got)
	}
	if got := guestKeptForName(root, "APPSRV1", ""); got.Path != own {
		t.Fatalf("%+v", got)
	}
	keptWrite(t, filepath.Join(root, "APPSRV1"), guestCaptureFull, inside("00-15-5D-00-00-01", false))
	if got := guestKeptForVM(root, first); got.Path != full {
		t.Fatalf("its own full recording comes first: %+v", got)
	}
	keptWrite(t, filepath.Join(root, "APPSRV1"), guestCaptureFull, inside("00-15-5D-00-00-09", true))
	if got := guestKeptForName(root, "APPSRV1", ""); got.Path != full {
		t.Fatalf("a file the user chose is used: %+v", got)
	}
}

// Two VMs with one name on two hosts: never guessed between, until the user
// records one of them.
func TestTwoVMsWithOneNameAreNotGuessed(t *testing.T) {
	root := t.TempDir()
	a := keptTestVM("APP", "id-1", "APP", "00:15:5d:00:00:01", "10.0.0.61/24")
	b := keptTestVM("APP", "id-2", "APP", "00:15:5d:00:00:02", "10.0.0.62/24")
	pathA := keptRecord(t, root, a, guestCaptureFolderFor(a))
	keptRecord(t, root, b, guestCaptureFolderFor(b))
	if got := guestKeptForVM(root, a); got.Path != pathA {
		t.Fatalf("%+v", got)
	}
	if got := guestKeptForName(root, "APP", ""); got.Path != "" {
		t.Fatalf("guessed %+v", got)
	}
	chosen := keptRecord(t, root, b, guestCaptureKey("APP"))
	if got := guestKeptForName(root, "APP", ""); got.Path != chosen {
		t.Fatalf("%+v", got)
	}
	if got := guestKeptForVM(root, a); got.Path != pathA {
		t.Fatalf("%+v", got)
	}
}
