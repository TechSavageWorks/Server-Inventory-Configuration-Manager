package main

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestProxmoxRawFileOnDirectoryStorageCopiesAtCutover(t *testing.T) {
	out := strings.Replace(proxmoxTestOutput, `"scsi0":"local-lvm:vm-100-disk-0,iothread=1,size=64G"`, `"scsi0":"local:100/vm-100-disk-0.raw,size=64G","scsi1":"local:100/vm-100-disk-1.qcow2,size=10G"`, 1)
	read, err := parseProxmoxRead(out)
	if err != nil {
		t.Fatal(err)
	}
	inventory := proxmoxInventory("pve1.example.com", read, time.Now())
	app := inventory.VMs[0]
	byLabel := map[string]vmDisk{}
	for _, d := range app.Disks {
		byLabel[d.Label] = d
	}
	if len(app.Disks) != 2 || byLabel["scsi0"].NoSnapshot == "" || byLabel["scsi1"].NoSnapshot != "" {
		t.Fatalf("disks %+v", app.Disks)
	}
	if !kvmNeedsOffline(app) {
		t.Fatal("a running VM with a raw file on directory storage must copy at its cutover")
	}
}

func TestProxmoxRoundRefusesADiskListThatChanged(t *testing.T) {
	disks := []vmDisk{{Label: "scsi0", File: "local-lvm:vm-100-disk-0"}}
	out := "@@status\nstatus: running\n@@config\nscsi0: local-lvm:vm-100-disk-0,size=64G\nide2: local:iso/x.iso,media=cdrom\n@@path local-lvm:vm-100-disk-0\n/dev/pve/vm-100-disk-0\n@@snapshots\n"
	if state, err := proxmoxParseState(out, disks); err != nil || len(state.Disks) != 1 {
		t.Fatalf("unchanged: %v %+v", err, state)
	}
	added := strings.Replace(out, "ide2:", "scsi1: local-lvm:vm-100-disk-5,size=1G\nide2:", 1)
	if _, err := proxmoxParseState(added, disks); err == nil || !strings.Contains(err.Error(), "scsi1") {
		t.Fatalf("added disk: %v", err)
	}
	replaced := strings.Replace(out, "scsi0: local-lvm:vm-100-disk-0", "scsi0: local-lvm:vm-100-disk-9", 1)
	if _, err := proxmoxParseState(replaced, disks); err == nil {
		t.Fatal("a replaced disk must be refused")
	}
	noConfig := strings.Replace(out, "@@config\nscsi0: local-lvm:vm-100-disk-0,size=64G\nide2: local:iso/x.iso,media=cdrom\n", "", 1)
	if _, err := proxmoxParseState(noConfig, disks); err == nil {
		t.Fatal("a state without the VM's configuration must be refused")
	}
	command, err := proxmoxStateCommand("100", []string{"local-lvm:vm-100-disk-0"})
	if err != nil || !strings.Contains(command, "qm config 100 --current 1") {
		t.Fatalf("command %q %v", command, err)
	}
}

func TestDiskChannelClosesOnCancelAndDeadline(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	ctx, cancel := context.WithCancel(context.Background())
	c := kvmWatchConn(ctx, a)
	done := make(chan error, 1)
	go func() { _, err := c.Read(make([]byte, 1)); done <- err }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("read must fail once the round is cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled round left the read blocked")
	}
	x, y := net.Pipe()
	defer y.Close()
	d := kvmWatchConn(context.Background(), x)
	defer d.Close()
	d.SetDeadline(time.Now().Add(50 * time.Millisecond))
	go func() { _, err := d.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("read must fail at its deadline")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a passed deadline left the read blocked")
	}
}

func TestKVMSessionCountsAsALiveSource(t *testing.T) {
	var sessions kvmSessions
	inventory := &vmInventory{Server: "pve1.example.com", ServerType: kvmServerProxmox}
	if kvmLiveSource(inventory, &sessions, "", "") {
		t.Fatal("no session held")
	}
	sessions.Set(&kvmSession{Server: "pve1.example.com"})
	if !kvmLiveSource(inventory, &sessions, "", "") {
		t.Fatal("a held Proxmox session must count as live")
	}
	vc := &vmInventory{Server: "vc.example.com"}
	if kvmLiveSource(vc, &sessions, "", "vc.example.com") {
		t.Fatal("vSphere still needs its password")
	}
	if !kvmLiveSource(vc, &sessions, "secret", "vc.example.com") || !kvmLiveSource(&vmInventory{ServerType: hypervServerType}, &sessions, "", "") {
		t.Fatal("vSphere with a password and Hyper-V are live")
	}
}
