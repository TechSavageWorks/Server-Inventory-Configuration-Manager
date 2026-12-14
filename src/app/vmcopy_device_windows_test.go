//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// Two storage identifiers as returned by a Server 2025 Hyper-V system
// disk. The vendor identifier is shared. The NAA and vendor bytes here
// are synthetic. Both strides include four bytes of padding.
func vmTestDeviceDescriptor() []byte {
	b := make([]byte, 92)
	b[0], b[4], b[8] = 16, 92, 2
	b[12], b[16], b[20], b[22] = 1, 1, 24, 44
	copy(b[28:], "Example virtual disk")
	b[56], b[60], b[64], b[66] = 1, 3, 16, 36
	copy(b[72:], []byte{0x60, 0, 0x12, 0x34, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	return b
}

func TestReceiverDeviceNAA(t *testing.T) {
	const want = "600012340102030405060708090a0b0c"
	desc := vmTestDeviceDescriptor()
	if got := vmDeviceNAA(desc); got != want {
		t.Fatalf("device = %q", got)
	}
	for i := 0; i < len(desc); i++ {
		if got := vmDeviceNAA(desc[:i]); got != "" {
			t.Fatalf("accepted truncated descriptor at %d", i)
		}
	}
	for _, test := range []struct {
		name  string
		at    int
		value byte
	}{
		{"version", 0, 12}, {"short size", 4, 91}, {"count too big", 8, 3},
		{"missing stride", 22, 0}, {"overlap", 22, 39}, {"out of bounds", 22, 255},
		{"not binary", 56, 2}, {"wrong type", 60, 2}, {"wrong length", 64, 8},
		{"past value", 65, 1}, {"bad last stride", 66, 35}, {"port", 68, 1},
		{"target", 68, 2}, {"wrong format", 72, 0},
	} {
		b := bytes.Clone(desc)
		b[test.at] = test.value
		if got := vmDeviceNAA(b); got != "" {
			t.Errorf("%s selected %q", test.name, got)
		}
	}
	duplicate := append(bytes.Clone(desc), desc[56:]...)
	binary.LittleEndian.PutUint32(duplicate[4:], uint32(len(duplicate)))
	duplicate[8]++
	if vmDeviceNAA(duplicate) != "" {
		t.Fatal("ambiguous identity accepted")
	}
	duplicate[56+12] = 1 // port entry followed by the actual device name
	duplicate[92+10] = 0 // terminal offset of zero
	if got := vmDeviceNAA(duplicate); got != want {
		t.Fatalf("port masked the device: %q", got)
	}
}

func TestReceiverDevicePinFollowsHardware(t *testing.T) {
	d := vmWindowsDiskInfo{Size: 40 << 30, SectorSize: 512, Vendor: "Example", Product: "Virtual Disk"}
	if d.deviceID() != "" {
		t.Fatal("disk geometry alone must not supply a pin")
	}
	d.naa = vmDeviceNAA(vmTestDeviceDescriptor())
	pin, resume := d.deviceID(), d.Identity()
	if !recoveryDigest(pin) {
		t.Fatal("missing pin")
	}
	d.TableID, d.Number = "gpt:copied", 2
	if d.deviceID() != pin || d.Identity() != resume {
		t.Fatal("changing partitions or disk number changed hardware")
	}
	b := vmTestDeviceDescriptor()
	b[87]++
	d.naa = vmDeviceNAA(b)
	if d.deviceID() == pin || d.Identity() == resume {
		t.Fatal("another disk with the copied partition table reused a pin")
	}
	d.Serial = "S001"
	if d.deviceID() != pfDeviceID(d.Serial, d.Vendor, d.Product, d.Size, d.SectorSize) {
		t.Fatal("changed an existing serial-based pin")
	}
}
