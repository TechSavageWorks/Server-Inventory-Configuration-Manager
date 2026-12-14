package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A USB disk unplugged, a disk detached or a disk renumbered after a
// restart is left out of a round with a plain reason, never fails the round
// and never copies the wrong disk into an existing copy (rule 196).
func TestReplicationLeavesOutADiskThatIsNoLongerAttached(t *testing.T) {
	agent, platform, clock, receiver, folder := replTestSetup(t)
	platform.serials = map[string]string{"0": "SYS-0001", "1": "USB-AAAA"}
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	if d := view.Spec.Disks[1]; d.Size != 36<<20 || d.Serial != "USB-AAAA" {
		t.Fatalf("the disk's identity was not recorded: %+v", d)
	}
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.Rounds != 1 || !view.Status.Consistent {
		t.Fatalf("first round: %+v", view.Status)
	}
	copyOne := vmReadVHDX(t, filepath.Join(folder, "APP01-disk1.vhdx"))

	// The USB disk is unplugged: disk 0 still replicates, disk 1 says why.
	platform.mu.Lock()
	unplugged := platform.disks["1"]
	delete(platform.disks, "1")
	platform.disks["0"][3<<20] ^= 0xff
	platform.mu.Unlock()
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.State != replStateIdle || view.Status.Failures != 0 || view.Status.Rounds != 2 {
		t.Fatalf("a missing disk failed the round: %+v", view.Status)
	}
	if !strings.Contains(view.Status.Disks[1].Error, "not attached") || view.Status.Disks[0].Error != "" || view.Status.Disks[0].Changed != 1 {
		t.Fatalf("disks: %+v", view.Status.Disks)
	}
	if !strings.Contains(view.Status.Message, "Left out: 1 disk") || view.Status.Consistent {
		t.Fatalf("message %q consistent %v", view.Status.Message, view.Status.Consistent)
	}
	if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "APP01-disk0.vhdx")), platform.disks["0"]) {
		t.Fatal("disk 0 was not copied")
	}

	// Another disk now has number 1 (renumbered after a restart): left out,
	// its copy is not touched.
	platform.mu.Lock()
	platform.disks["1"] = vmTestDiskBytes(40 << 20)
	platform.serials["1"] = "OTHER-BBBB"
	platform.mu.Unlock()
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.Failures != 0 || !strings.Contains(view.Status.Disks[1].Error, "now a different disk") || !strings.Contains(view.Status.Disks[1].Error, "OTHER-BBBB") {
		t.Fatalf("renumbered disk: %+v", view.Status.Disks[1])
	}
	if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "APP01-disk1.vhdx")), copyOne) {
		t.Fatal("a different disk was copied into disk 1's copy")
	}
	// Saving the job with a disk that is not the one it saw is refused
	// unless the editor sends the disk as it is now.
	spec := view.Spec
	spec.Receiver.Code = receiver.Code()
	if _, err := agent.SaveJob(spec); err == nil || !strings.Contains(err.Error(), "now a different disk") {
		t.Fatalf("save with a renumbered disk: %v", err)
	}

	// Nothing attached: the job waits, it does not fail.
	platform.mu.Lock()
	saved0 := platform.disks["0"]
	platform.disks = map[string][]byte{}
	platform.mu.Unlock()
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.State != replStateIdle || view.Status.Failures != 0 || !strings.Contains(view.Status.Message, "None of this job's disks is attached") {
		t.Fatalf("no disks: %+v", view.Status)
	}

	// Plugged in again: both disks replicate and the copy is whole again.
	platform.mu.Lock()
	platform.disks["0"], platform.disks["1"] = saved0, unplugged
	platform.serials["1"] = "USB-AAAA"
	platform.mu.Unlock()
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.Failures != 0 || !view.Status.Consistent || view.Status.Disks[1].Error != "" || strings.Contains(view.Status.Message, "Left out") {
		t.Fatalf("plugged in again: %+v", view.Status)
	}

	// Saving without a disk that is gone works; saving with it is refused.
	platform.mu.Lock()
	delete(platform.disks, "1")
	platform.mu.Unlock()
	spec = view.Spec
	spec.Receiver.Code = receiver.Code()
	if _, err := agent.SaveJob(spec); err == nil || !strings.Contains(err.Error(), "not attached") {
		t.Fatalf("save with an unplugged disk: %v", err)
	}
	spec.Disks = spec.Disks[:1]
	if _, err := agent.SaveJob(spec); err != nil {
		t.Fatalf("save without the unplugged disk: %v", err)
	}
}

func TestReplDiskIdentityRules(t *testing.T) {
	if same, _ := replSameDisk(replDiskMap{Serial: "abc"}, replDiskInfo{Serial: "ABC", Size: 5}, 0); !same {
		t.Fatal("serials compare without case")
	}
	if same, _ := replSameDisk(replDiskMap{Size: 10}, replDiskInfo{Size: 11}, 0); same {
		t.Fatal("a size change without serials counts as another disk")
	}
	if same, _ := replSameDisk(replDiskMap{}, replDiskInfo{Size: 11}, 10); same {
		t.Fatal("an old job compares with the last copy's size")
	}
	if same, _ := replSameDisk(replDiskMap{}, replDiskInfo{Size: 11}, 0); !same {
		t.Fatal("nothing recorded means nothing to compare")
	}
	for path, want := range map[string]string{
		"/sys/devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host6/target6:0:0/6:0:0:0/block/sdb": "USB",
		"/sys/devices/pci0000:00/0000:00:1d.0/nvme/nvme0/nvme0n1":                                   "NVMe",
		"/sys/devices/pci0000:00/0000:00:17.0/ata1/host0/target0:0:0/0:0:0:0/block/sda":             "",
	} {
		if got := replLinuxBus(path); got != want {
			t.Fatalf("%s: %q", path, got)
		}
	}
	if !replRemovableBus(replWindowsBusName(7)) || replRemovableBus(replWindowsBusName(11)) || replWindowsBusName(17) != "NVMe" {
		t.Fatal("bus names")
	}
}
