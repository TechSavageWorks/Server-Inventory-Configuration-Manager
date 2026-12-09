package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const proxmoxTestOutput = `@@version
{"version":"8.2.4","release":"8.2"}
@@status
[{"type":"cluster","name":"pve-cluster","nodes":2},{"type":"node","name":"pve1","ip":"192.0.2.11","online":1,"local":1},{"type":"node","name":"pve2","ip":"192.0.2.12","online":1}]
@@resources
[{"id":"node/pve1","type":"node","node":"pve1","status":"online","maxcpu":32,"maxmem":274877906944},
 {"id":"node/pve2","type":"node","node":"pve2","status":"online","maxcpu":32,"maxmem":274877906944},
 {"id":"storage/pve1/local-lvm","type":"storage","node":"pve1","storage":"local-lvm","plugintype":"lvmthin","status":"available","maxdisk":1000000000000,"disk":400000000000,"shared":0},
 {"id":"storage/pve2/san","type":"storage","node":"pve2","storage":"san","plugintype":"lvm","status":"available","maxdisk":2000000000000,"disk":500000000000,"shared":1},
 {"id":"qemu/100","type":"qemu","vmid":100,"name":"APP01","node":"pve1","status":"running","maxmem":8589934592,"maxcpu":4,"maxdisk":68719476736,"disk":0},
 {"id":"qemu/101","type":"qemu","vmid":101,"name":"WEB01","node":"pve2","status":"running","maxmem":2147483648,"maxcpu":2,"maxdisk":34359738368,"disk":0}]
@@storage
[{"storage":"local-lvm","type":"lvmthin","vgname":"pve","thinpool":"data"},{"storage":"san","type":"lvm","vgname":"san","shared":1},{"storage":"local","type":"dir","path":"/var/lib/vz"}]
@@config pve1 100
{"name":"APP01","ostype":"win11","bios":"ovmf","efidisk0":"local-lvm:vm-100-disk-1,efitype=4m,pre-enrolled-keys=1,size=4M","tpmstate0":"local-lvm:vm-100-disk-2,size=4M,version=v2.0","sockets":1,"cores":4,"memory":"8192","scsi0":"local-lvm:vm-100-disk-0,iothread=1,size=64G","ide2":"local:iso/virtio-win.iso,media=cdrom,size=600M","net0":"virtio=BC:24:11:AA:BB:01,bridge=vmbr0,tag=20","boot":"order=scsi0;ide2;net0","agent":"1","smbios1":"uuid=6a2f3c1e-1b2c-4d5e-8f90-0a1b2c3d4e5f","onboot":1}
@@snapshots pve1 100
[{"name":"before-patch","description":""},{"name":"current","running":1}]
@@config pve2 101
{"name":"WEB01","ostype":"l26","sockets":1,"cores":2,"memory":2048,"virtio0":"san:vm-101-disk-0,size=32G","virtio1":"san:vm-101-disk-1,size=100G","net0":"e1000=BC:24:11:AA:BB:02,bridge=vmbr1,link_down=1"}
@@snapshots pve2 101
[{"name":"current"}]
@@keys pve2
pve2 ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl
`

func TestProxmoxClusterIsReadIntoTheInventory(t *testing.T) {
	read, err := parseProxmoxRead(proxmoxTestOutput)
	if err != nil {
		t.Fatal(err)
	}
	inventory := proxmoxInventory("pve1.example.com", read, time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC))
	if inventory.ServerType != kvmServerProxmox || len(inventory.Hosts) != 2 || inventory.Clusters[0].Name != "pve-cluster" || inventory.Clusters[0].Hosts != 2 {
		t.Fatalf("inventory %+v", inventory)
	}
	if len(inventory.VMs) != 2 {
		t.Fatalf("vms %d", len(inventory.VMs))
	}
	app := inventory.VMs[0]
	if app.Name != "APP01" || app.Source != vmSourceProxmox || app.CPUs != 4 || app.MemoryMB != 8192 || app.Firmware != "efi" || !app.SecureBoot || !app.VTPM || app.Host != "pve1" {
		t.Fatalf("APP01 %+v", app)
	}
	if len(app.Disks) != 1 || app.Disks[0].File != "local-lvm:vm-100-disk-0" || app.Disks[0].CapacityBytes != 64<<30 || app.Disks[0].Datastore != "local-lvm on pve1" || app.Disks[0].NoSnapshot != "" || !app.Disks[0].BootCandidate {
		t.Fatalf("APP01 disks %+v", app.Disks)
	}
	if len(app.NICs) != 1 || app.NICs[0].MAC != "bc:24:11:aa:bb:01" || app.NICs[0].Network != "vmbr0 VLAN 20" || app.NICs[0].AdapterType != "virtio" {
		t.Fatalf("APP01 nics %+v", app.NICs)
	}
	if len(app.ConnectedMedia) != 1 || len(app.Snapshots) != 1 || app.BIOSUUID != "6a2f3c1e-1b2c-4d5e-8f90-0a1b2c3d4e5f" {
		t.Fatalf("APP01 media %v snapshots %v uuid %s", app.ConnectedMedia, app.Snapshots, app.BIOSUUID)
	}
	web := inventory.VMs[1]
	if len(web.Disks) != 2 || web.Disks[0].Label != "virtio0" || web.Disks[0].NoSnapshot == "" || !web.NICs[0].NotConnecting {
		t.Fatalf("WEB01 %+v", web)
	}
	if !kvmNeedsOffline(web) || kvmNeedsOffline(app) {
		t.Fatal("only WEB01 must be copied at its cutover")
	}
	readiness := func(vm vmMachine) map[string]vmFinding {
		out := map[string]vmFinding{}
		for _, r := range vm.Readiness {
			if r.Target == vmTargetHyperV {
				for _, f := range r.Findings {
					out[f.Code] = f
				}
			}
		}
		return out
	}
	a := readiness(app)
	if a["copy-method"].Severity != vmSeverityInfo || a["static-ip"].Code == "" || a["snapshots"].Severity != vmSeverityInfo {
		t.Fatalf("APP01 readiness %+v", a)
	}
	for code := range a {
		if strings.HasPrefix(code, "tools-") || code == "vmware-infrastructure" {
			t.Fatalf("a VMware finding for a Proxmox VM: %s", code)
		}
	}
	if w := readiness(web); w["live-copy"].Severity != vmSeverityWarning {
		t.Fatalf("WEB01 readiness %+v", w)
	}
	if keys := read.Keys["pve2"]; len(keys) != 1 || !strings.HasPrefix(keys[0], "ssh-ed25519 SHA256:") {
		t.Fatalf("keys %v", read.Keys)
	}
	session := &kvmSession{Server: "pve1.example.com", SSH: replSSHTarget{Host: "pve1.example.com", User: "root", HostKey: "SHA256:trusted"}, NodeAddress: map[string]string{"pve1": "192.0.2.11", "pve2": "192.0.2.12"}, NodeKeys: read.Keys}
	target, err := proxmoxNodeTarget(session, "pve2")
	if err != nil || target.Host != "192.0.2.12" || target.HostKey != "" || len(target.HostKeys) != 1 || target.HostKeyTypes[0] != "ssh-ed25519" {
		t.Fatalf("node target %+v %v", target, err)
	}
	if _, err := proxmoxNodeTarget(&kvmSession{Server: "x", NodeAddress: map[string]string{"pve3": "192.0.2.13"}}, "pve3"); err == nil {
		t.Fatal("a node without a known key must not be reached")
	}
}

func TestProxmoxSnapshotReadsEachStorageTheWayItKeepsSnapshots(t *testing.T) {
	cases := []struct {
		path    string
		storage proxmoxStorage
		want    kvmReadSpec
		fails   bool
	}{
		{"/var/lib/vz/images/100/vm-100-disk-0.qcow2", proxmoxStorage{Type: "dir"}, kvmReadSpec{Path: "/var/lib/vz/images/100/vm-100-disk-0.qcow2", Format: "qcow2", Snapshot: kvmSnapshotName}, false},
		{"/var/lib/vz/images/100/vm-100-disk-0.raw", proxmoxStorage{Type: "dir"}, kvmReadSpec{}, true},
		{"/dev/pve/vm-100-disk-0", proxmoxStorage{Type: "lvmthin"}, kvmReadSpec{Path: "/dev/pve/snap_vm-100-disk-0_" + kvmSnapshotName, Format: "raw"}, false},
		{"/dev/san/vm-100-disk-0", proxmoxStorage{Type: "lvm"}, kvmReadSpec{}, true},
		{"/dev/zvol/rpool/data/vm-100-disk-0", proxmoxStorage{Type: "zfspool"}, kvmReadSpec{Path: "/dev/zvol/rpool/migration-manager-read-100-0", Format: "raw"}, false},
		{"rbd:ceph/vm-100-disk-0:mon_host=192.0.2.20:id=admin", proxmoxStorage{Type: "rbd"}, kvmReadSpec{Path: "rbd:ceph/vm-100-disk-0@" + kvmSnapshotName + ":mon_host=192.0.2.20:id=admin", Format: "raw"}, false},
	}
	for _, c := range cases {
		got, err := proxmoxSnapshotSpec(c.path, c.storage, "100", 0)
		if c.fails {
			if err == nil {
				t.Fatalf("%s: expected a refusal", c.path)
			}
			continue
		}
		if err != nil || got.Path != c.want.Path || got.Format != c.want.Format || got.Snapshot != c.want.Snapshot {
			t.Fatalf("%s: %+v %v", c.path, got, err)
		}
	}
	thin, _ := proxmoxSnapshotSpec("/dev/pve/vm-100-disk-0", proxmoxStorage{Type: "lvmthin"}, "100", 0)
	if !strings.Contains(thin.Before, "lvchange -ay -K") || !strings.Contains(thin.After, "lvchange -an") {
		t.Fatalf("thin %+v", thin)
	}
	zfs, _ := proxmoxSnapshotSpec("/dev/zvol/rpool/data/vm-100-disk-0", proxmoxStorage{Type: "zfspool"}, "100", 0)
	if !strings.Contains(zfs.Before, "zfs clone -o readonly=on 'rpool/data/vm-100-disk-0@"+kvmSnapshotName+"'") || !strings.Contains(zfs.After, "zfs destroy 'rpool/migration-manager-read-100-0'") {
		t.Fatalf("zfs %+v", zfs)
	}
	if !strings.Contains(proxmoxShutdownCommand("100"), "--forceStop 0") || strings.Contains(proxmoxShutdownCommand("100"), "qm stop") {
		t.Fatal("a cutover must never force the guest off")
	}
	if _, err := proxmoxStateCommand("100; rm -rf /", nil); err == nil {
		t.Fatal("a bad VM ID must be refused")
	}
	if _, err := proxmoxStateCommand("100", []string{"local:$(reboot)"}); err == nil {
		t.Fatal("a bad volume must be refused")
	}
}

const libvirtTestXML = `<domain type='kvm'>
  <name>DB01</name>
  <uuid>0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22</uuid>
  <memory unit='KiB'>16777216</memory>
  <vcpu placement='static'>4</vcpu>
  <metadata><libosinfo:libosinfo xmlns:libosinfo="http://libosinfo.org/xmlns/libvirt/domain/1.0"><libosinfo:os id="http://microsoft.com/win/2k22"/></libosinfo:libosinfo></metadata>
  <os firmware='efi'><type arch='x86_64' machine='pc-q35-8.2'>hvm</type><loader secure='yes'/></os>
  <devices>
    <disk type='file' device='disk'><driver name='qemu' type='qcow2'/><source file='/var/lib/libvirt/images/db01.qcow2'/><target dev='vda' bus='virtio'/><boot order='1'/></disk>
    <disk type='block' device='disk'><driver name='qemu' type='raw'/><source dev='/dev/vg0/db01-data'/><target dev='vdb' bus='virtio'/></disk>
    <disk type='network' device='disk'><driver name='qemu' type='raw'/><source protocol='rbd' name='pool/db01-logs'/><target dev='vdc' bus='virtio'/></disk>
    <disk type='file' device='cdrom'><source file='/isos/virtio.iso'/><target dev='sda' bus='sata'/></disk>
    <interface type='bridge'><mac address='52:54:00:12:34:56'/><source bridge='br0'/><vlan><tag id='30'/></vlan><model type='virtio'/></interface>
    <channel type='unix'><target type='virtio' name='org.qemu.guest_agent.0' state='connected'/></channel>
    <tpm model='tpm-crb'/>
  </devices>
</domain>`

func libvirtTestOutput() string {
	return "@@host\nkvm01.example.com\n@@nodeinfo\nCPU model:           x86_64\nCPU(s):              16\nCPU socket(s):       1\nCore(s) per socket:  8\nMemory size:         65536000 KiB\n@@version\nRunning hypervisor: QEMU 8.2.2\n@@os\nUbuntu 24.04 LTS\n" +
		"@@state 0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22\nrunning\n@@xml 0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22\n" + libvirtTestXML + "\n" +
		"@@blk 0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22 vda\nCapacity:       85899345920\nAllocation:     21474836480\nPhysical:       21474836480\n" +
		"@@blk 0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22 vdb\nCapacity:       107374182400\nAllocation:     107374182400\n" +
		"@@snaps 0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22\n@@pools\ndefault /var/lib/libvirt/images\n"
}

func TestLibvirtHostIsReadIntoTheInventory(t *testing.T) {
	read, err := parseLibvirtRead(libvirtTestOutput())
	if err != nil {
		t.Fatal(err)
	}
	inventory := libvirtInventory("kvm01.example.com", read, time.Now())
	if inventory.ServerType != kvmServerLibvirt || len(inventory.Hosts) != 1 || inventory.Hosts[0].Threads != 16 || inventory.Hosts[0].MemoryBytes != 65536000*1024 {
		t.Fatalf("host %+v", inventory.Hosts)
	}
	if len(inventory.VMs) != 1 {
		t.Fatalf("vms %d", len(inventory.VMs))
	}
	db := inventory.VMs[0]
	if db.Name != "DB01" || db.MemoryMB != 16384 || db.CPUs != 4 || db.Firmware != "efi" || !db.SecureBoot || !db.VTPM || db.PowerState != "poweredOn" || db.ToolsStatus != "qemu-guest-agent" || !strings.Contains(db.GuestOS, "Windows") {
		t.Fatalf("DB01 %+v", db)
	}
	if len(db.Disks) != 3 || db.Disks[0].Datastore != "default" || db.Disks[0].CapacityBytes != 80<<30 || db.Disks[1].File != "/dev/vg0/db01-data" || db.Disks[2].NoSnapshot == "" {
		t.Fatalf("DB01 disks %+v", db.Disks)
	}
	if db.NICs[0].Network != "br0 VLAN 30" || db.NICs[0].MAC != "52:54:00:12:34:56" || len(db.ConnectedMedia) != 1 {
		t.Fatalf("DB01 nics %+v media %v", db.NICs, db.ConnectedMedia)
	}
	command, err := libvirtSnapshotCommand(db.ID, map[string]string{"vda": libvirtOverlayPath(db.ID, "vda", "/var/lib/libvirt/images/db01.qcow2")}, []string{"sda"}, true)
	if err != nil || !strings.Contains(command, "--disk-only --atomic --no-metadata --quiesce") || !strings.Contains(command, "'vda,snapshot=external,file=/var/lib/libvirt/images/db01"+kvmOverlaySuffix+"'") || !strings.Contains(command, "'sda,snapshot=no'") {
		t.Fatalf("snapshot %q %v", command, err)
	}
	if _, err := libvirtSnapshotCommand(db.ID, map[string]string{"vda": "/tmp/a,b"}, nil, false); err == nil {
		t.Fatal("a path with a comma must be refused")
	}
	commit, err := libvirtCommitCommand(db.ID, "vda", "/var/lib/libvirt/images/db01"+kvmOverlaySuffix)
	if err != nil || !strings.Contains(commit, "blockcommit "+db.ID+" vda --active --shallow --pivot --wait") || !strings.Contains(commit, "rm -f") {
		t.Fatalf("commit %q %v", commit, err)
	}
	if _, err := libvirtCommitCommand(db.ID, "vda", "/var/lib/libvirt/images/db01.qcow2"); err == nil {
		t.Fatal("only this application's own overlay may be removed")
	}
	state, err := libvirtParseState("@@state\nrunning\n@@disks\n Type   Device   Target   Source\n------------------------------\n file   disk     vda      /var/lib/libvirt/images/db01.qcow2\n file   cdrom    sda      /isos/virtio.iso\n@@xml\n" + libvirtTestXML)
	if err == nil {
		t.Fatalf("a disk without a source must be refused: %+v", state)
	}
}

func TestExportScriptIsReadOnlyAndCleansUp(t *testing.T) {
	script, err := kvmExportScript(kvmReadSpec{Path: "/var/lib/vz/images/100/vm-100-disk-0.qcow2", Format: "qcow2", Snapshot: kvmSnapshotName})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"qemu-nbd --read-only --force-share -f qcow2", "-l '" + kvmSnapshotName + "'", "trap finish EXIT", `rm -rf "$d"`, "cat >/dev/null", `chown "$SUDO_USER"`} {
		if !strings.Contains(script, want) {
			t.Fatalf("missing %q in\n%s", want, script)
		}
	}
	for _, bad := range []string{"--persistent", " -t ", "qm stop", "virsh destroy"} {
		if strings.Contains(script, bad) {
			t.Fatalf("unexpected %q", bad)
		}
	}
	if _, err := kvmExportScript(kvmReadSpec{Path: "/x", Format: "qcow2", Snapshot: "other"}); err == nil {
		t.Fatal("another snapshot must not be read")
	}
	if _, err := kvmExportScript(kvmReadSpec{Path: "/x\n", Format: "raw"}); err == nil {
		t.Fatal("a path with a line break must be refused")
	}
	if got := kvmQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("quote %s", got)
	}
}

// kvmMemImage is a disk image in memory.
type kvmMemImage struct {
	data   []byte
	name   string
	closed *int
}

func (m *kvmMemImage) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(m.data)) {
		return 0, io.EOF
	}
	n := copy(p, m.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
func (m *kvmMemImage) Size() int64              { return int64(len(m.data)) }
func (m *kvmMemImage) Describe() string         { return m.name }
func (m *kvmMemImage) Close() error             { *m.closed++; return nil }
func (m *kvmMemImage) Info() vmDiskInfo         { return vmDiskInfo{} }
func (m *kvmMemImage) Allocated() []vmCopyRange { return nil }

type kvmFakeHost struct {
	power     string
	disks     [][]byte
	frozen    int
	thawed    int
	shutdowns int
	openFails bool
	noSnap    bool
	closed    int
}

func (f *kvmFakeHost) State(ctx context.Context, vm vmMachine) (*kvmVMState, error) {
	state := &kvmVMState{Power: f.power}
	for i := range f.disks {
		state.Disks = append(state.Disks, kvmDiskRef{Key: vm.Disks[i].Label, Volume: vm.Disks[i].File, Path: "/dev/pve/" + vm.Disks[i].Label, Format: "raw"})
	}
	return state, nil
}
func (f *kvmFakeHost) Freeze(ctx context.Context, vm vmMachine, state *kvmVMState, log func(string)) ([]kvmReadSpec, func(context.Context) error, error) {
	if f.noSnap {
		return nil, nil, &kvmNoSnapshotError{Why: "thick LVM storage has no snapshots"}
	}
	f.frozen++
	specs := []kvmReadSpec{}
	for _, d := range state.Disks {
		specs = append(specs, kvmReadSpec{Path: d.Path + "@snap", Format: "raw"})
	}
	return specs, func(context.Context) error { f.thawed++; return nil }, nil
}
func (f *kvmFakeHost) Open(ctx context.Context, vm vmMachine, spec kvmReadSpec, name string) (vmDiskImage, error) {
	if f.openFails {
		return nil, errors.New("qemu-nbd did not start")
	}
	for i, d := range vm.Disks {
		if strings.HasPrefix(spec.Path, "/dev/pve/"+d.Label) {
			return &kvmMemImage{data: f.disks[i], name: name, closed: &f.closed}, nil
		}
	}
	return nil, errors.New("no such disk")
}
func (f *kvmFakeHost) Shutdown(ctx context.Context, vm vmMachine) (string, error) {
	f.shutdowns++
	f.power = "poweredOff"
	return "poweredOff", nil
}
func (f *kvmFakeHost) Start(ctx context.Context, vm vmMachine) error { return nil }
func (f *kvmFakeHost) Volumes(ctx context.Context, vm vmMachine, state *kvmVMState) []pgVolume {
	return nil
}

func TestKVMRoundsSnapshotCopyAndCutOverWithAGuestShutdown(t *testing.T) {
	dir := t.TempDir()
	disk := nbdTestData(9 << 20)
	vm := vmMachine{Name: "APP01", ID: "100", Source: vmSourceProxmox, Disks: []vmDisk{{Label: "scsi0", File: "local-lvm:vm-100-disk-0"}}}
	host := &kvmFakeHost{power: "poweredOn", disks: [][]byte{disk}}
	result, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: dir, chunkSize: 1 << 20}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host.frozen != 1 || host.thawed != 1 || host.shutdowns != 0 || len(result.Disks) != 1 || result.Round.Disks[0].Read != "nbd" {
		t.Fatalf("round %+v host %+v", result, host)
	}
	// The source changes; the next round writes only the changed chunk.
	disk[5<<20] ^= 0xff
	result, err = kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: dir, chunkSize: 1 << 20}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := result.Round.Disks[0]; d.Changed != 1 || d.Mode != "delta" {
		t.Fatalf("delta %+v", d)
	}
	// The cutover shuts the guest down, reads without a snapshot and
	// verifies.
	result, err = kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: dir, Cutover: true, chunkSize: 1 << 20}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.ShutDown || host.shutdowns != 1 || host.frozen != 2 || !result.Round.Disks[0].Verified {
		t.Fatalf("cutover %+v host %+v", result, host)
	}
	image, err := openDiskImage(result.Disks[0])
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	got := make([]byte, len(disk))
	image.ReadAt(got, 0)
	if !bytes.Equal(got, disk) {
		t.Fatal("the copy differs from the source")
	}
	if host.closed != 3 {
		t.Fatalf("exports closed %d", host.closed)
	}
}

func TestKVMRoundRemovesTheSnapshotWhenTheCopyFailsAndExplainsStorageWithoutSnapshots(t *testing.T) {
	vm := vmMachine{Name: "APP01", ID: "100", Source: vmSourceProxmox, Disks: []vmDisk{{Label: "scsi0", File: "local-lvm:vm-100-disk-0"}}}
	host := &kvmFakeHost{power: "poweredOn", disks: [][]byte{nbdTestData(1 << 20)}, openFails: true}
	if _, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: t.TempDir()}, nil); err == nil || host.thawed != 1 {
		t.Fatalf("err %v thawed %d", err, host.thawed)
	}
	host = &kvmFakeHost{power: "poweredOn", disks: [][]byte{nbdTestData(1 << 20)}, noSnap: true}
	_, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: t.TempDir()}, nil)
	var noSnap *kvmNoSnapshotError
	if !errors.As(err, &noSnap) || !strings.Contains(err.Error(), "Copy at cutover") {
		t.Fatalf("err %v", err)
	}
	nutanix := vmMachine{Name: "N1", Source: vmSourceNutanix, Disks: []vmDisk{{Label: "scsi.0"}}}
	if _, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: nutanix}, nil); err == nil || !strings.Contains(err.Error(), "Replicate servers") {
		t.Fatalf("nutanix %v", err)
	}
}

func TestNutanixAndHyperCoreAreReadIntoTheInventory(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/list") {
			t.Errorf("a change was sent: %s %s", r.Method, r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/nutanix/v3/clusters/list":
			json.NewEncoder(w).Encode(map[string]any{"entities": []any{map[string]any{"status": map[string]any{"name": "NTX01"}}}, "metadata": map[string]any{"total_matches": 1}})
		case "/api/nutanix/v3/hosts/list":
			json.NewEncoder(w).Encode(map[string]any{"entities": []any{map[string]any{"status": map[string]any{"name": "ahv1", "cluster_reference": map[string]any{"name": "NTX01"}, "resources": map[string]any{"num_cpu_cores": 24, "memory_capacity_mib": 262144}}}}, "metadata": map[string]any{"total_matches": 1}})
		case "/api/nutanix/v3/vms/list":
			json.NewEncoder(w).Encode(map[string]any{"entities": []any{map[string]any{
				"metadata": map[string]any{"uuid": "8c1f6f3e-1111-2222-3333-444455556666"},
				"status": map[string]any{"name": "FS01", "cluster_reference": map[string]any{"name": "NTX01"}, "resources": map[string]any{
					"power_state": "ON", "num_sockets": 2, "num_vcpus_per_socket": 2, "memory_size_mib": 8192, "boot_config": map[string]any{"boot_type": "UEFI"},
					"disk_list": []any{map[string]any{"uuid": "d1", "disk_size_bytes": 53687091200, "device_properties": map[string]any{"device_type": "DISK", "disk_address": map[string]any{"adapter_type": "SCSI", "device_index": 0}}}},
					"nic_list":  []any{map[string]any{"mac_address": "50:6B:8D:00:00:01", "subnet_reference": map[string]any{"name": "VLAN10"}, "ip_endpoint_list": []any{map[string]any{"ip": "192.0.2.50"}}}},
				}}}}, "metadata": map[string]any{"total_matches": 1}})
		case "/rest/v1/Cluster":
			json.NewEncoder(w).Encode([]any{map[string]any{"clusterName": "HC3", "icosVersion": "9.4.30.217736"}})
		case "/rest/v1/Node":
			json.NewEncoder(w).Encode([]any{map[string]any{"uuid": "n1", "lanIP": "192.0.2.31", "numCores": 16, "memSize": 137438953472}})
		case "/rest/v1/VirDomain":
			json.NewEncoder(w).Encode([]any{map[string]any{"uuid": "v1", "name": "DC01", "state": "RUNNING", "numVCPU": 2, "mem": 4294967296, "machineType": "scale-uefi-tpm-9.2", "operatingSystem": "os_windows_server_2019", "nodeUUID": "n1",
				"blockDevs": []any{map[string]any{"uuid": "b1", "type": "VIRTIO_DISK", "capacity": 64424509440, "slot": 0}, map[string]any{"uuid": "b2", "type": "IDE_CDROM", "path": "virtio.iso"}, map[string]any{"type": "VTPM"}},
				"netDevs":   []any{map[string]any{"vlan": 20, "macAddress": "7C:4C:58:00:00:01", "connected": true, "type": "VIRTIO"}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "https://")
	connection := vmTargetConnection{Server: host, User: "admin", Password: "secret", client: server.Client()}
	nutanix, err := newVMNutanix(connection)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := nutanixSourceInventory(context.Background(), nutanix, host, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if inventory.ServerType != kvmServerNutanix || len(inventory.VMs) != 1 || len(inventory.Hosts) != 1 {
		t.Fatalf("nutanix %+v", inventory)
	}
	fs := inventory.VMs[0]
	if fs.CPUs != 4 || fs.Firmware != "efi" || fs.Disks[0].CapacityBytes != 50<<30 || fs.NICs[0].Network != "VLAN10" || fs.NICs[0].IPAddresses[0] != "192.0.2.50" {
		t.Fatalf("FS01 %+v", fs)
	}
	blocked := false
	for _, r := range fs.Readiness {
		if r.Target == vmTargetHyperV && r.Status == vmStatusBlocked {
			for _, f := range r.Findings {
				blocked = blocked || f.Code == "agent-needed"
			}
		}
	}
	if !blocked {
		t.Fatal("a Nutanix VM must say it moves with the agent")
	}
	hypercore, err := newVMHyperCore(connection)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err = hyperCoreSourceInventory(context.Background(), hypercore, host, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dc := inventory.VMs[0]
	if inventory.ServerType != kvmServerHyperCore || dc.Name != "DC01" || !dc.VTPM || dc.Firmware != "efi" || len(dc.Disks) != 1 || dc.NICs[0].Network != "VLAN 20" || dc.Host != "192.0.2.31" || len(dc.ConnectedMedia) != 1 {
		t.Fatalf("HyperCore %+v", dc)
	}
	_ = tls.VersionTLS12
	_ = os.Getenv
	_ = filepath.Join
}

func TestGuestFixUpOfAKVMVMReadsTheOldAdaptersFromWindows(t *testing.T) {
	data, err := guestAutoFixPlan(vmMachine{Name: "APP01", Source: vmSourceProxmox, NICs: []vmNIC{{MAC: "bc:24:11:aa:bb:01"}}}, guestAutoFixDefaults())
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"tools":false`) || !strings.Contains(text, `"oldPlatform":"Other"`) {
		t.Fatalf("plan %s", text)
	}
	if vmIsVMwareSource(vmMachine{Source: vmSourceKVM}) || !vmIsVMwareSource(vmMachine{}) {
		t.Fatal("only VMware VMs are VMware sources")
	}
}
