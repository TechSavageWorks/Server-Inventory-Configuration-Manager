package main

import (
	"bytes"
	"context"
	"testing"
	"time"
)

// The system disk holds the agent journal. When a second disk is
// attached, all workload objects, permissions and writes live there.
type tripDataDisk struct {
	*tripDisk
	number string
	target string
}

func attachTripData(t *testing.T, a, b *tripDisk) {
	t.Helper()
	a.extra = &tripDataDisk{newTripDisk(t, "original-data"), "2", "disk-3"}
	b.extra = &tripDataDisk{newTripDisk(t, "replacement-data"), "9", "disk-7"}
	d := a.extra.data
	d[450], d[510], d[511] = 0xee, 0x55, 0xaa
	copy(d[512:], "EFI PART")
	copy(d[512+56:], "example-disk-id2")
	d[len(d)-1] = 0xa5
}

func (d *tripDisk) listenWithData(t *testing.T, overwrite bool, address string) (replReceiverLink, func()) {
	t.Helper()
	offer := func(d *tripDisk, name string) vmReceiverDisk {
		return vmReceiverDisk{Name: name, Device: nativeHash(d.id), Identity: vmReadDiskIdentity(bytes.NewReader(d.data)), Size: d.Size(), SectorSize: d.SectorSize(), Overwrite: overwrite,
			open: func() (vmBlockDevice, error) { d.closed = false; return d, nil }}
	}
	disks := []vmReceiverDisk{offer(d.extra.tripDisk, d.extra.target), offer(d, "disk-0")}
	receiver, err := startVMReceiverWith(address, vmReceiverConfig{Disks: disks, Records: d.records, Identity: d.media}, nil)
	returnOK(t, err)
	return trackTripReceiver(t, receiver)
}

func (d *tripDisk) workload() []byte {
	if d.extra != nil {
		d = d.extra.tripDisk
	}
	return d.data[5<<20 : 6<<20]
}

func (d *tripDisk) sameImages(b *tripDisk) bool {
	return bytes.Equal(d.data, b.data) && (d.extra == nil && b.extra == nil || d.extra != nil && b.extra != nil && bytes.Equal(d.extra.data, b.extra.data))
}

func (p *tripPlatform) ListDisks() ([]replDiskInfo, error) {
	list, err := p.returnTestPlatform.ListDisks()
	for i := range list {
		list[i].System = list[i].Serial == p.disk.id
	}
	return list, err
}

func checkTripMappings(t *testing.T, a, b *tripDisk, forward, reverse replJobSpec, disks []rvDisk) {
	t.Helper()
	if len(disks) != 2 || !disks[0].System || disks[1].System || len(forward.Disks) != 2 || len(reverse.Disks) != 2 {
		t.Fatal("lost system or data disk")
	}
	reverse.ID = "test-reverse" // Evaluate isolation eligibility as a saved job.
	if accessJob(forward) || accessJob(reverse) {
		t.Fatal("unexpected automatic isolation for multiple disks")
	}
	// The enumeration order on both receivers puts the data disk first.
	for i, expected := range []struct {
		source, target string
		device         *tripDisk
	}{
		{"4", "disk-0", a}, {b.extra.number, a.extra.target, a.extra.tripDisk},
	} {
		m := reverse.Disks[i]
		if m.Source != expected.source || m.Target != expected.target || m.TargetDevice != nativeHash(expected.device.id) || m.ReturnIdentity != vmReadDiskIdentity(bytes.NewReader(expected.device.data)) {
			t.Fatal("wrong reverse mapping", i, m)
		}
	}
}

func TestRecoveryConfigurationTwoDisks(t *testing.T) {
	// Manual isolation and power confirmations. Automatic Hyper-V
	// isolation intentionally requires one disk per VM.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runServerConfiguration(t, ctx, false, nil, true, nil)
}
