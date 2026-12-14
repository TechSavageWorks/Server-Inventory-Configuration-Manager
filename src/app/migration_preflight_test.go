package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMigrationPreflightWriterAndProtectionEvidence(t *testing.T) {
	for _, tc := range []struct {
		state, code    uint32
		status, detail string
	}{
		{1, 0, "pass", "Stable"}, {2, 0, "warn", "Waiting"}, {8, 0, "fail", "Failed"}, {1, 0x800423f2, "fail", "timed out"}, {0, 0, "unknown", "unavailable"}, {999, 0, "unknown", "unavailable"},
	} {
		r := pfWriterEvidence("SQL Writer", tc.state, tc.code)
		if r.Status != tc.status || !strings.Contains(r.Detail, tc.detail) {
			t.Fatal(r)
		}
	}
	for _, tc := range []struct {
		p, c   int
		status string
	}{{-1, -1, "unknown"}, {2, 0, "unknown"}, {0, 1, "warn"}, {1, 1, "warn"}, {0, 0, "pass"}, {0, 3, "warn"}} {
		if r := pfProtectionEvidence("C:", tc.p, tc.c); r.Status != tc.status {
			t.Fatal(r)
		}
	}
}

func TestMigrationPreflightExplainsWriterFailuresConsistently(t *testing.T) {
	// vsserror.h distinguishes a failure reaching the writer infrastructure
	// from a missing reply and a timeout during a snapshot.
	for _, tc := range []struct {
		code uint32
		want string
	}{
		{0x80042304, "not registered"},
		{0x8004230D, "already exists"},
		{0x80042318, "could not contact"},
		{0x80042319, "did not respond"},
		{0x80042320, "No shadow copies were imported"},
		{0x800423F0, "missing volumes"},
		{0x800423F1, "ran out"},
		{0x800423F2, "timed out"},
		{0x800423F3, "temporary"},
		{0x800423F4, "before retrying"},
	} {
		w := pfWriterEvidence("Example", 1, tc.code)
		got := vssError{step: "Reading status", code: tc.code}.Error()
		if w.Status != rdyFail || !strings.Contains(w.Detail, tc.want) || !strings.HasSuffix(got, w.Detail) ||
			strings.Contains(w.Detail, "Stable") || strings.Contains(w.Detail, "timed out") != (tc.code == 0x800423F2) {
			t.Errorf("0x%08X: %+v, %q", tc.code, w, got)
		}
	}
	failed := pfWriterEvidence("", 9, 0x800423F2)
	if failed.Status != rdyFail || failed.Name != "Unnamed writer" || !strings.Contains(failed.Detail, "Failed at freeze") || !strings.Contains(failed.Detail, "Writer timed out (0x800423F2)") {
		t.Errorf("missing writer name hid the failure: %+v", failed)
	}
	unknown := pfWriterEvidence("Example", 1, 0x88112233)
	if unknown.Status != rdyFail || unknown.Detail != "Writer reported an error (0x88112233)" {
		t.Fatalf("unknown failure appeared healthy: %+v", unknown)
	}
	if pfWriterEvidence("", 1, 0).Status != rdyUnknown {
		t.Fatal("a missing writer identity cannot prove a pass")
	}
}

func TestMigrationPreflightRejectsAChangedDestination(t *testing.T) {
	old := pfDeviceID("SN01", "Sample", "Model", 1000, 512)
	if old == "" || pfDeviceID("", "Sample", "Model", 1000, 512) != "" {
		t.Fatal("missing serial cannot prove identity")
	}
	in := rdyTestInput(time.Now())
	disk := replDiskMap{Source: "0", Target: "disk-1", TargetDevice: old, Size: 1000}
	in.View.Spec.Disks = []replDiskMap{disk}
	rev := rdyRevision(in)
	offered := vmReceiverDisk{Name: disk.Target, Device: old, Size: 1000, Identity: "gpt:old"}
	if err := pfMatchDevices(in.View.Spec, []vmReceiverDisk{offered}); err != nil {
		t.Fatal(err)
	}
	offered.Identity = "gpt:copied"
	if err := pfMatchDevices(in.View.Spec, []vmReceiverDisk{offered}); err != nil {
		t.Fatal("a copy changed the partition table, not the device", err)
	}
	for _, list := range [][]vmReceiverDisk{nil, {offered, offered}, {{Name: "disk-1", Device: old, Size: 999}}, {{Name: "disk-1", Size: 1000}}, {{Name: "disk-1", Size: 1000, Device: pfDeviceID("SN02", "Sample", "Model", 1000, 512)}}} {
		if pfMatchDevices(in.View.Spec, list) == nil {
			t.Fatal("changed or missing disk", list)
		}
	}
	changed := disk
	changed.TargetDevice = pfDeviceID("SN02", "Sample", "Model", 1000, 512)
	in.View.Spec.Disks[0] = changed
	if rev == rdyRevision(in) || replSameDisks([]replDiskMap{disk}, []replDiskMap{changed}) {
		t.Fatal("destination change retained approval")
	}
}
func TestMigrationPreflightConfirmsReceiverBeforeOpeningACopy(t *testing.T) {
	a, _, _, receiver, _ := replTestSetup(t)
	spec := replTestSpec(receiver)
	spec.Disks = []replDiskMap{{Target: "disk-0", TargetDevice: pfDeviceID("Serial", "Lab", "Disk", 100, 512)}}
	calls := 0
	a.probeReceiver = func(context.Context, string, string, string) (bool, []vmReceiverDisk, error) {
		calls++
		if calls == 1 {
			return false, nil, errors.New("no answer")
		}
		d := vmReceiverDisk{Name: "disk-0", Size: 100}
		if calls == 3 {
			d.Device = spec.Disks[0].TargetDevice
		}
		return false, []vmReceiverDisk{d}, nil
	}
	for n := 1; n <= 3; n++ {
		err := a.pfVerifyDevices(context.Background(), spec)
		if (err == nil) != (n == 3) {
			t.Fatal(n, err)
		}
	}
	spec.Disks[0].TargetDevice = ""
	if err := a.pfVerifyDevices(context.Background(), spec); err != nil || calls != 3 {
		t.Fatal("legacy job was silently rebound")
	}
}

func TestMigrationPreflightOlderEditorCannotEraseAnExistingDiskIdentity(t *testing.T) {
	_, _, _, receiver, _ := replTestSetup(t)
	old := replTestSpec(receiver)
	old.Disks = []replDiskMap{{Source: "0", Target: "disk-0", TargetDevice: strings.Repeat("a", 64)}}
	if err := validateReplSpec(&old, nil); err != nil {
		t.Fatal(err)
	}
	change := old
	change.Disks = []replDiskMap{{Source: "0", Target: "disk-0"}}
	if err := validateReplSpec(&change, &old); err != nil || change.Disks[0].TargetDevice != old.Disks[0].TargetDevice {
		t.Fatal("lost hardware binding", err)
	}
	change.Disks[0].TargetDevice = strings.Repeat("b", 64)
	if validateReplSpec(&change, &old) == nil {
		t.Fatal("silently accepted a different disk")
	}
}
