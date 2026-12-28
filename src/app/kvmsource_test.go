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
	"strconv"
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
	script, err := kvmExportScript(kvmReadSpec{Path: "/var/lib/vz/drive, 1.qcow2", Format: "qcow2", Snapshot: kvmSnapshotName})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"qemu-nbd --read-only --image-opts", "driver=qcow2,file.driver=file,file.filename=/var/lib/vz/drive,, 1.qcow2,read-only=on,force-share=on", "-l '" + kvmSnapshotName + "'", "trap finish EXIT", `rm -rf "$d"`, "cat >/dev/null", `chown "$SUDO_USER"`} {
		if !strings.Contains(script, want) {
			t.Fatalf("missing %q in\n%s", want, script)
		}
	}
	for _, bad := range []string{"--force-share", "--persistent", " -t ", "qm stop", "virsh destroy"} {
		if strings.Contains(script, bad) {
			t.Fatalf("unexpected %q", bad)
		}
	}
	for _, bad := range []kvmReadSpec{
		{Path: "/x", Format: "qcow2", Snapshot: "other"},
		{Path: "relative", Format: "qcow2", Snapshot: kvmSnapshotName},
		{Path: "/x", Format: "raw", Snapshot: kvmSnapshotName},
		{Path: "/x", Format: "qcow2", Snapshot: kvmSnapshotName, Bitmap: "MigrationManager-1765263600"},
	} {
		if _, err := kvmExportScript(bad); err == nil {
			t.Fatalf("invalid snapshot export accepted: %+v", bad)
		}
	}
	for _, format := range []string{"raw", "qcow2", "vmdk", "vpc", "vhdx"} {
		plain, err := kvmExportScript(kvmReadSpec{Path: "/disk", Format: format})
		if err != nil || !strings.Contains(plain, `qemu-nbd --read-only -f `+format+` -k "$d/s" -- '/disk'`) || strings.Contains(plain, "force-share") {
			t.Fatalf("ordinary %s export: %v\n%s", format, err, plain)
		}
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

type kvmMemDirty struct {
	*kvmMemImage
	dirty []vmCopyRange
}

func (m *kvmMemDirty) Dirty(context string) ([]vmCopyRange, error) {
	if !strings.HasPrefix(context, "qemu:dirty-bitmap:") {
		return nil, errors.New("wrong context " + context)
	}
	return m.dirty, nil
}

type kvmFakeHost struct {
	// checkpoint turns on change tracking: each round reports the chunks
	// written since the last one (dirty), Base the last round's tag.
	checkpoint int
	dirty      []vmCopyRange
	dones      []bool
	power      string
	disks      [][]byte
	frozen     int
	thawed     int
	shutdowns  int
	openFails  bool
	noSnap     bool
	closed     int
}

func (f *kvmFakeHost) State(ctx context.Context, vm vmMachine) (*kvmVMState, error) {
	state := &kvmVMState{Power: f.power}
	for i := range f.disks {
		state.Disks = append(state.Disks, kvmDiskRef{Key: vm.Disks[i].Label, Volume: vm.Disks[i].File, Path: "/dev/pve/" + vm.Disks[i].Label, Format: "raw"})
	}
	return state, nil
}
func (f *kvmFakeHost) Freeze(ctx context.Context, vm vmMachine, state *kvmVMState, log func(string)) (*kvmFreeze, error) {
	if f.noSnap {
		return nil, &kvmNoSnapshotError{Why: "thick LVM storage has no snapshots"}
	}
	f.frozen++
	freeze := &kvmFreeze{Thaw: func(context.Context) error { f.thawed++; return nil }}
	if f.checkpoint > 0 {
		f.checkpoint++
		freeze.Tag = "test:" + strconv.Itoa(f.checkpoint)
		if f.checkpoint > 2 {
			freeze.Base = "test:" + strconv.Itoa(f.checkpoint-1)
		}
		freeze.Done = func(_ context.Context, ok bool) error { f.dones = append(f.dones, ok); return nil }
	}
	for _, d := range state.Disks {
		spec := kvmReadSpec{Path: d.Path + "@snap", Format: "raw"}
		if freeze.Base != "" {
			spec.Bitmap = "qemu:dirty-bitmap:backup-" + d.Key
		}
		freeze.Specs = append(freeze.Specs, spec)
	}
	return freeze, nil
}
func (f *kvmFakeHost) Off(ctx context.Context, vm vmMachine, state *kvmVMState, cutover bool, log func(string)) (*kvmFreeze, error) {
	freeze := &kvmFreeze{}
	for _, d := range state.Disks {
		freeze.Specs = append(freeze.Specs, kvmReadSpec{Path: d.Path, Format: d.Format})
	}
	return freeze, nil
}
func (f *kvmFakeHost) Open(ctx context.Context, vm vmMachine, spec kvmReadSpec, name string) (vmDiskImage, error) {
	if f.openFails {
		return nil, errors.New("qemu-nbd did not start")
	}
	for i, d := range vm.Disks {
		if strings.HasPrefix(spec.Path, "/dev/pve/"+d.Label) {
			image := &kvmMemImage{data: f.disks[i], name: name, closed: &f.closed}
			if spec.Bitmap != "" {
				return &kvmMemDirty{kvmMemImage: image, dirty: f.dirty}, nil
			}
			return image, nil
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
	hypercore := vmMachine{Name: "H1", Source: vmSourceHyperCore, Disks: []vmDisk{{Label: "virtio 0"}}}
	if _, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: hypercore}, nil); err == nil || !strings.Contains(err.Error(), "export share") {
		t.Fatalf("hypercore %v", err)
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
	agentless := false
	for _, r := range fs.Readiness {
		if r.Target == vmTargetHyperV && r.Status != vmStatusBlocked {
			for _, f := range r.Findings {
				agentless = agentless || f.Code == "copy-method"
			}
		}
	}
	if !agentless {
		t.Fatal("a Nutanix VM is copied without an agent")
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

func TestKVMRoundsReadOnlyWhatTheDirtyBitmapMarks(t *testing.T) {
	dir := t.TempDir()
	disk := nbdTestData(8 << 20)
	vm := vmMachine{Name: "DB01", ID: "0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22", Source: vmSourceKVM, Disks: []vmDisk{{Label: "vda", File: "/var/lib/libvirt/images/db01.qcow2"}}}
	host := &kvmFakeHost{power: "poweredOn", disks: [][]byte{disk}, checkpoint: 1}
	run := func() *vmReplicaDiskResult {
		t.Helper()
		result, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: dir, chunkSize: 1 << 20}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return &result.Round.Disks[0]
	}
	// The first round has no base: it reads everything and starts the tag.
	if d := run(); d.Read != "nbd" || d.Mode != "full" {
		t.Fatalf("seed %+v", d)
	}
	// Two chunks change; the bitmap marks only the first. Only it is read.
	disk[1<<20] ^= 0xff
	disk[6<<20] ^= 0xff
	host.dirty = []vmCopyRange{{Start: 1 << 20, Length: 65536}}
	d := run()
	if d.Read != "nbd-changed" || d.Mode != "changed" || d.Changed != 1 || d.BytesRead != 1<<20 || d.Tracked != 65536 {
		t.Fatalf("changed round %+v", d)
	}
	if len(host.dones) != 2 || !host.dones[0] || !host.dones[1] {
		t.Fatalf("done %v", host.dones)
	}
	// A copy whose record does not carry the base is read in full once.
	host.checkpoint = 10
	if d := run(); d.Read != "nbd" || !strings.Contains(d.Why, "does not match the last checkpoint") {
		t.Fatalf("mismatch %+v", d)
	}
	// A full read is forced when change tracking is not trusted (rolecut).
	ctx := vmWithFullRead(context.Background(), "a SQL Server cutover")
	result, err := kvmMoveRound(ctx, host, kvmMoveRequest{VM: vm, CopyFolder: dir, chunkSize: 1 << 20}, nil)
	if err != nil || !result.Round.Disks[0].FullRead {
		t.Fatalf("forced %+v %v", result.Round.Disks[0], err)
	}
}

func TestLibvirtCheckpointsAndProxmoxBitmapsAreDescribedSafely(t *testing.T) {
	uuid := "0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22"
	command, err := libvirtBackupBeginCommand(uuid, "MigrationManager-1765260000", "MigrationManager-1765263600", 40123, []string{"vda", "vdb"}, []string{"sda"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<incremental>MigrationManager-1765260000</incremental>", `transport="tcp" name="127.0.0.1" port="40123"`, `<disk name="vda" backup="yes"/>`, `<disk name="sda" backup="no"/>`, "<name>MigrationManager-1765263600</name>", `checkpoint="bitmap"`, "backup-begin " + uuid, `rm -rf "$d"`} {
		if !strings.Contains(command, want) {
			t.Fatalf("missing %q in %s", want, command)
		}
	}
	if _, err := libvirtBackupBeginCommand(uuid, "other", "MigrationManager-1765263600", 40123, []string{"vda"}, nil); err == nil {
		t.Fatal("only this application's checkpoints are a base")
	}
	if _, err := libvirtCheckpointDeleteCommand(uuid, []string{"nightly-backup"}); err == nil {
		t.Fatal("another checkpoint must never be deleted")
	}
	if got := kvmOurs([]string{"MigrationManager-1765263600", "nightly", "MigrationManager-1765260000", ""}, kvmCheckpointPattern); len(got) != 2 || got[1] != "MigrationManager-1765263600" {
		t.Fatalf("ours %v", got)
	}
	if name := kvmNewName("MigrationManager-", time.Unix(1765260000, 0), []string{"MigrationManager-1765260000"}); name != "MigrationManager-1765260001" {
		t.Fatalf("new name %s", name)
	}
	if why := libvirtCheckpointsReady(&kvmVMState{Disks: []kvmDiskRef{{Key: "vda", Path: "/dev/vg0/data", Format: "raw"}}}); !strings.Contains(why, "qcow2") {
		t.Fatalf("why %q", why)
	}
	// Proxmox: the drives and the newest bitmap every drive has.
	drives, err := proxmoxDrives(`[{"device":"drive-scsi0","inserted":{"node-name":"#block123"},"dirty-bitmaps":[{"name":"mm-1765260000"},{"name":"mm-1765263600"},{"name":"pbs-incremental"}]},{"device":"drive-scsi1","inserted":{"node-name":"#block456"},"dirty-bitmaps":[{"name":"mm-1765260000"}]},{"device":"drive-ide2"}]`)
	if err != nil || len(drives) != 2 || drives["scsi0"].Inserted.NodeName != "#block123" {
		t.Fatalf("drives %+v %v", drives, err)
	}
	base, ours := proxmoxBitmapBase(drives, []string{"scsi0", "scsi1"})
	if base != "mm-1765260000" || len(ours) != 2 {
		t.Fatalf("base %s ours %v", base, ours)
	}
	line, err := proxmoxQMPCommand("100", "block-export-add", map[string]any{"id": "x", "writable": false})
	if err != nil || !strings.Contains(line, "PVE::QemuServer::Monitor") || !strings.Contains(line, `'{"id":"x","writable":false}'`) {
		t.Fatalf("qmp %s %v", line, err)
	}
	for _, refused := range []string{"system_reset", "quit", "block-commit", "human-monitor-command"} {
		if _, err := proxmoxQMPCommand("100", refused, nil); err == nil {
			t.Fatalf("%s must be refused", refused)
		}
	}
	script, err := kvmExportScript(kvmReadSpec{Path: "/var/lib/libvirt/images/db01.qcow2", Format: "qcow2", Bitmap: "MigrationManager-1765263600"})
	if err != nil || !strings.Contains(script, "-B 'MigrationManager-1765263600'") {
		t.Fatalf("export %s %v", script, err)
	}
}

func TestNutanixRoundsCopyFromImagesAndDeleteThem(t *testing.T) {
	disk := nbdTestData(6 << 20)
	created, deleted, downloads := []string{}, []string{}, 0
	power := "ON"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/nutanix/v3/vms/vm-1":
			json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"uuid": "vm-1"}, "spec": map[string]any{"resources": map[string]any{"power_state": power}},
				"status": map[string]any{"resources": map[string]any{"power_state": power, "disk_list": []any{map[string]any{"uuid": "disk-1", "device_properties": map[string]any{"device_type": "DISK"}}, map[string]any{"uuid": "cd", "device_properties": map[string]any{"device_type": "CDROM"}}}}}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/nutanix/v3/vms/vm-1":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if vmAnyString(body, "spec", "resources", "power_state_mechanism", "mechanism") != "ACPI" {
				t.Errorf("the guest must be shut down through ACPI, never forced")
			}
			power = "OFF"
			json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"execution_context": map[string]any{"task_uuid": "t-power"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/nutanix/v3/images":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			if vmAnyString(body, "spec", "resources", "data_source_reference", "uuid") != "disk-1" || !kvmImageNamePattern.MatchString(vmAnyString(body, "spec", "name")) {
				t.Errorf("image %v", body)
			}
			created = append(created, "img-"+strconv.Itoa(len(created)))
			json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"uuid": created[len(created)-1]}, "status": map[string]any{"execution_context": map[string]any{"task_uuid": "t-1"}}})
		case strings.HasPrefix(r.URL.Path, "/api/nutanix/v3/tasks/"):
			json.NewEncoder(w).Encode(map[string]any{"status": "SUCCEEDED"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/file"):
			downloads++
			w.Header().Set("Content-Length", strconv.Itoa(len(disk)))
			w.Write(disk)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/nutanix/v3/images/"):
			deleted = append(deleted, strings.TrimPrefix(r.URL.Path, "/api/nutanix/v3/images/"))
			json.NewEncoder(w).Encode(map[string]any{})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := newVMNutanix(vmTargetConnection{Server: strings.TrimPrefix(server.URL, "https://"), User: "admin", Password: "secret", client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	client.http.pollDelay = time.Millisecond
	host := &kvmRESTHost{source: vmSourceNutanix, nutanix: client, staging: t.TempDir()}
	vm := vmMachine{Name: "FS01", ID: "vm-1", Source: vmSourceNutanix, Disks: []vmDisk{{Label: "scsi.0", File: "disk-1", CapacityBytes: int64(len(disk))}}}
	dir := t.TempDir()
	if _, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: dir, chunkSize: 1 << 20}, nil); err != nil {
		t.Fatal(err)
	}
	disk[3<<20] ^= 0xff
	result, err := kvmMoveRound(context.Background(), host, kvmMoveRequest{VM: vm, CopyFolder: dir, Cutover: true, chunkSize: 1 << 20}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.ShutDown || result.Round.Disks[0].Changed != 1 || !result.Round.Disks[0].Verified {
		t.Fatalf("cutover %+v", result.Round.Disks[0])
	}
	if len(created) != 2 || len(deleted) != 2 || deleted[0] != created[0] || deleted[1] != created[1] {
		t.Fatalf("images made %v deleted %v", created, deleted)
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
}

func TestHyperCoreExportShareAndFileMatching(t *testing.T) {
	uri, err := kvmShareURI(kvmExportShare{UNC: `\\nas01.example.com\exports\hc3`, User: `EXAMPLE\svc-export`, Password: "p@ss word"}, "MigrationManager-DC01-20261209-120000")
	if err != nil || uri != "smb://EXAMPLE;svc-export:p%40ss%20word@nas01.example.com/exports/hc3/MigrationManager-DC01-20261209-120000" {
		t.Fatalf("uri %s %v", uri, err)
	}
	for _, bad := range []kvmExportShare{{UNC: `C:\exports`, User: "u", Password: "p"}, {UNC: `\\nas01\exports\..`, User: "u", Password: "p"}, {UNC: `\\nas01\exports`, User: "u"}} {
		if _, err := kvmShareURI(bad, "MigrationManager-x"); err == nil {
			t.Fatalf("%+v must be refused", bad)
		}
	}
	if _, err := kvmShareURI(kvmExportShare{UNC: `\\nas01\exports`, User: "u", Password: "p"}, "Users"); err == nil {
		t.Fatal("only this application's export folders")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.raw"), filepath.Join(dir, "b.raw")
	os.WriteFile(a, make([]byte, 2<<20), 0600)
	os.WriteFile(b, make([]byte, 3<<20), 0600)
	order, err := kvmMatchFilesBySize([]string{a, b}, []int64{3 << 20, 2 << 20}, openDiskImage)
	if err != nil || order[0] != b || order[1] != a {
		t.Fatalf("order %v %v", order, err)
	}
	if _, err := kvmMatchFilesBySize([]string{a, b}, []int64{2 << 20, 2 << 20}, openDiskImage); err == nil {
		t.Fatal("two disks of one size must not be guessed")
	}
	findings := kvmFindings(vmMachine{Source: vmSourceHyperCore, PowerState: "poweredOn"}, vmTargetHyperV, true)
	if len(findings) == 0 || findings[0].Code != "export-share" || findings[0].Severity != vmSeverityBlocker {
		t.Fatalf("without a share %+v", findings)
	}
	findings = kvmFindings(vmMachine{Source: vmSourceHyperCore, CopyPath: kvmCopyPathExport, PowerState: "poweredOn"}, vmTargetHyperV, true)
	if findings[0].Code != "copy-method" || findings[0].Severity != vmSeverityWarning || !strings.Contains(findings[0].Action, "Replicate servers") {
		t.Fatalf("with a share %+v", findings)
	}
}

func TestProxmoxBootDiskSkipsOpticalDrives(t *testing.T) {
	config := map[string]any{
		"boot":    "order=ide2;sata1;scsi0;virtio0;net0",
		"ide2":    "local:iso/win.iso,media=cdrom",
		"scsi0":   "local-lvm:vm-100-disk-0,size=60G",
		"virtio0": "local-lvm:vm-100-disk-1,size=200G",
	}
	if got := proxmoxBootOrder(config); got != "scsi0" {
		t.Fatalf("boot disk = %q, want scsi0", got)
	}
	legacy := map[string]any{"boot": "cdn", "bootdisk": "virtio0", "virtio0": "local:100/a.qcow2,size=1G"}
	if got := proxmoxBootOrder(legacy); got != "virtio0" {
		t.Fatalf("legacy boot disk = %q, want virtio0", got)
	}
	if got := proxmoxBootOrder(map[string]any{"boot": "order=ide2", "ide2": "none,media=cdrom"}); got != "" {
		t.Fatalf("CD-only boot order = %q, want none", got)
	}
}

type kvmRecordedCommand struct {
	Node    string
	Command string
}

type kvmFakeMarkShell struct {
	host *kvmFakeMarkHost
	node string
}

func (s *kvmFakeMarkShell) Run(ctx context.Context, command string) (string, error) {
	return s.host.run(s.node, command)
}

type kvmFakeMarkHost struct {
	source string
	calls  []kvmRecordedCommand

	// Proxmox state
	pveID      string
	pveNode    string
	pveName    string
	pvePower   string
	pveDesc    string
	pveNets    map[string]string
	pveMissing bool

	// Libvirt state
	kvmUUID  string
	kvmName  string
	kvmPower string
	kvmDesc  string
	kvmNICs  []struct {
		mac  string
		down bool
	}
	kvmMissing bool

	failOn   string
	onModify func(node, command string)
}

func (f *kvmFakeMarkHost) ShellForNode(ctx context.Context, node string) (kvmShell, error) {
	return &kvmFakeMarkShell{host: f, node: node}, nil
}

func (f *kvmFakeMarkHost) modifyingCalls() []kvmRecordedCommand {
	out := []kvmRecordedCommand{}
	for _, c := range f.calls {
		if strings.HasPrefix(c.Command, "qm set ") ||
			strings.Contains(c.Command, "domif-setlink") ||
			strings.Contains(c.Command, "domrename") ||
			strings.Contains(c.Command, " desc ") {
			out = append(out, c)
		}
	}
	return out
}

func (f *kvmFakeMarkHost) run(node, command string) (string, error) {
	f.calls = append(f.calls, kvmRecordedCommand{Node: node, Command: command})
	if f.failOn != "" && strings.Contains(command, f.failOn) {
		return "", errors.New("simulated host error")
	}
	tokens, ok := kvmSplitCommandTokens(command)
	if !ok {
		return "", errors.New("bad test command syntax: " + command)
	}
	if f.source == vmSourceProxmox {
		switch {
		case command == "pvesh get /cluster/resources --type vm --output-format json":
			if f.pveMissing {
				return "[]", nil
			}
			vmid, _ := strconv.Atoi(f.pveID)
			status := "stopped"
			if f.pvePower == "poweredOn" {
				status = "running"
			}
			raw, _ := json.Marshal([]proxmoxResource{{ID: "qemu/" + f.pveID, Type: "qemu", VMID: vmid, Node: f.pveNode, Name: f.pveName, Status: status}})
			return string(raw), nil
		case strings.HasPrefix(command, "qm status "):
			if f.pveMissing || (node != "" && node != f.pveNode) {
				return "", errors.New("Configuration file 'nodes/" + node + "/qemu-server/" + f.pveID + ".conf' does not exist")
			}
			if f.pvePower == "poweredOn" {
				return "status: running\n", nil
			}
			return "status: stopped\n", nil
		case len(tokens) == 5 && tokens[0].Text == "pvesh" && tokens[1].Text == "get":
			if f.pveMissing {
				return "", errors.New("Configuration file does not exist")
			}
			cfg := map[string]any{"name": f.pveName}
			if f.pveDesc != "" {
				cfg["description"] = f.pveDesc
			}
			for k, v := range f.pveNets {
				cfg[k] = v
			}
			raw, _ := json.Marshal(cfg)
			return string(raw), nil
		case len(tokens) >= 4 && tokens[0].Text == "qm" && tokens[1].Text == "set":
			if f.pveMissing || (node != "" && node != f.pveNode) {
				return "", errors.New("wrong node or missing VM")
			}
			if f.onModify != nil {
				f.onModify(node, command)
			}
			for i := 3; i < len(tokens); i++ {
				flag := tokens[i].Text
				switch {
				case flag == "--name" && i+1 < len(tokens):
					f.pveName = tokens[i+1].Text
					i++
				case flag == "--description" && i+1 < len(tokens):
					f.pveDesc = tokens[i+1].Text
					i++
				case flag == "--delete" && i+1 < len(tokens) && tokens[i+1].Text == "description":
					f.pveDesc = ""
					i++
				case strings.HasPrefix(flag, "--net") && i+1 < len(tokens):
					if f.pveNets == nil {
						f.pveNets = map[string]string{}
					}
					f.pveNets[strings.TrimPrefix(flag, "--")] = tokens[i+1].Text
					i++
				}
			}
			return "", nil
		}
		return "", errors.New("unexpected proxmox command: " + command)
	}
	// libvirt
	switch {
	case command == kvmVirsh+" list --all --uuid":
		if f.kvmMissing {
			return "", nil
		}
		return f.kvmUUID + "\n", nil
	case strings.HasPrefix(command, kvmVirsh+" domstate "):
		if f.kvmMissing {
			return "", errors.New("error: failed to get domain")
		}
		if f.kvmPower == "poweredOn" {
			return "running\n", nil
		}
		return "shut off\n", nil
	case strings.HasPrefix(command, kvmVirsh+" dumpxml "):
		if f.kvmMissing {
			return "", errors.New("error: failed to get domain")
		}
		var b strings.Builder
		b.WriteString("<domain type='kvm'><name>" + xmlEscapeText(f.kvmName) + "</name><uuid>" + f.kvmUUID + "</uuid>")
		if f.kvmDesc != "" {
			b.WriteString("<description>" + xmlEscapeText(f.kvmDesc) + "</description>")
		}
		b.WriteString("<devices>")
		for _, nic := range f.kvmNICs {
			link := ""
			if nic.down {
				link = "<link state='down'/>"
			}
			b.WriteString("<interface type='bridge'><mac address='" + nic.mac + "'/><source bridge='br0'/>" + link + "<model type='virtio'/></interface>")
		}
		b.WriteString("</devices></domain>")
		return b.String(), nil
	case len(tokens) == 8 && tokens[3].Text == "domif-setlink":
		if f.onModify != nil {
			f.onModify(node, command)
		}
		mac := tokens[5].Text
		down := tokens[6].Text == "down"
		for i := range f.kvmNICs {
			if strings.EqualFold(f.kvmNICs[i].mac, mac) {
				f.kvmNICs[i].down = down
			}
		}
		return "", nil
	case len(tokens) == 6 && tokens[3].Text == "domrename":
		if f.onModify != nil {
			f.onModify(node, command)
		}
		f.kvmName = tokens[5].Text
		return "", nil
	case len(tokens) == 8 && tokens[3].Text == "desc":
		if f.onModify != nil {
			f.onModify(node, command)
		}
		f.kvmDesc = tokens[7].Text
		return "", nil
	}
	return "", errors.New("unexpected libvirt command: " + command)
}

func xmlEscapeText(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "'", "&apos;", `"`, "&quot;")
	return r.Replace(s)
}

type kvmFakeRollbackOps struct {
	calls     []string
	source    string
	host      kvmShellOpener
	saveDir   string
	state     string
	stateErr  error
	stopErr   error
	startHits int
}

func (o *kvmFakeRollbackOps) StopNew(ctx context.Context, rec *rbRecord, turnOff bool, log func(string)) ([]rbAdapter, error) {
	o.calls = append(o.calls, "stop")
	if o.stopErr != nil {
		return nil, o.stopErr
	}
	return []rbAdapter{{Name: "Network Adapter", Switch: "LAN"}}, nil
}
func (o *kvmFakeRollbackOps) NewState(ctx context.Context, rec *rbRecord) (string, error) {
	o.calls = append(o.calls, "state")
	return o.state, o.stateErr
}
func (o *kvmFakeRollbackOps) RenameSource(ctx context.Context, rec *rbRecord, log func(string)) (bool, error) {
	if rec.Source.NameRecord == "" {
		return false, nil
	}
	o.calls = append(o.calls, "rename")
	return kvmUnmarkSource(ctx, o.host, o.source, rec.Source.VMID, rec.Source.NameRecord, log)
}
func (o *kvmFakeRollbackOps) ReconnectSource(ctx context.Context, rec *rbRecord, log func(string)) (int, error) {
	if rec.Source.AdapterRecord == "" {
		return 0, nil
	}
	o.calls = append(o.calls, "reconnect")
	return kvmReconnectSourceAdapters(ctx, o.host, o.source, rec.Source.VMID, rec.Source.Name, rec.Source.AdapterRecord, o.saveDir, log)
}
func (o *kvmFakeRollbackOps) StartSource(ctx context.Context, rec *rbRecord, log func(string)) error {
	o.calls = append(o.calls, "start")
	o.startHits++
	live, _, err := kvmReadSourceVM(ctx, o.host, o.source, rec.Source.VMID)
	if err != nil {
		return err
	}
	if live.Name != rec.Source.Name {
		return &vmRenamedError{Now: live.Name, Want: rec.Source.Name}
	}
	return nil
}
func (o *kvmFakeRollbackOps) RollbackAgent(ctx context.Context, rec *rbRecord, log func(string)) error {
	return nil
}

func TestKVMOldVMDisconnectAndRenameAfterCutover(t *testing.T) {
	// Proxmox VE names must stay DNS-valid and within 63 characters; libvirt
	// keeps MIGRATED - DO NOT POWER ON - <name> within 80 runes without slashes.
	if got := proxmoxMigratedName("APP01"); got != "MIGRATED-DO-NOT-POWER-ON-APP01" || !proxmoxValidVMName(got) {
		t.Fatalf("proxmox short name: %q", got)
	}
	longPVE := proxmoxMigratedName("Very_Long_App_Name." + strings.Repeat("a", 60) + ".corp.local")
	if len(longPVE) > proxmoxNameLimit || !strings.HasPrefix(longPVE, proxmoxMigratedPrefix) || !proxmoxValidVMName(longPVE) {
		t.Fatalf("proxmox long name invalid: %q (%d)", longPVE, len(longPVE))
	}
	if idem := proxmoxMigratedName("MIGRATED-DO-NOT-POWER-ON-APP01"); idem != "MIGRATED-DO-NOT-POWER-ON-APP01" {
		t.Fatalf("proxmox name must be idempotent: %q", idem)
	}
	if got := libvirtMigratedName("DB01/prod"); got != "MIGRATED - DO NOT POWER ON - DB01-prod" || !libvirtValidVMName(got) {
		t.Fatalf("libvirt name: %q", got)
	}
	if longKVM := libvirtMigratedName(strings.Repeat("x", 100)); len([]rune(longKVM)) > vmNameLimit || !libvirtValidVMName(longKVM) {
		t.Fatalf("libvirt long name: %q", longKVM)
	}

	// Only allowed host commands may run.
	uuid := "0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22"
	for _, tc := range []struct {
		source string
		cmd    string
	}{
		{vmSourceProxmox, "qm stop 100"},
		{vmSourceProxmox, "qm destroy 100"},
		{vmSourceProxmox, "qm set 100 --name 'APP01'; rm -rf /"},
		{vmSourceProxmox, "qm set 100 --name 'bad_name'"},
		{vmSourceProxmox, "qm set 100 --bootdisk scsi0"},
		{vmSourceKVM, kvmVirsh + " destroy " + uuid},
		{vmSourceKVM, kvmVirsh + " undefine " + uuid},
		{vmSourceKVM, kvmVirsh + " domif-setlink " + uuid + " 'not-a-mac' down --config"},
		{vmSourceKVM, kvmVirsh + " domrename " + uuid + " 'bad/name'"},
	} {
		if err := kvmCheckSourceCommand(tc.source, tc.cmd); err == nil {
			t.Fatalf("command must be refused (%s): %s", tc.source, tc.cmd)
		}
	}

	// Proxmox VE cluster cutover: routes changes to the VM's node (pve2),
	// writes both JSON records before executing qm set, disconnects active
	// net0 only, and renames + sets description.
	pveFolder := t.TempDir()
	sawAdapterRecordBeforeModify := false
	sawNameRecordBeforeModify := false
	pve := &kvmFakeMarkHost{
		source:   vmSourceProxmox,
		pveID:    "100",
		pveNode:  "pve2",
		pveName:  "APP01",
		pvePower: "poweredOff",
		pveDesc:  "Owner: billing",
		pveNets: map[string]string{
			"net0": "virtio=BC:24:11:AA:BB:01,bridge=vmbr0,tag=20",
			"net1": "e1000=BC:24:11:AA:BB:02,bridge=vmbr1,link_down=1",
		},
		onModify: func(node, cmd string) {
			if strings.Contains(cmd, "--net") {
				if files, _ := filepath.Glob(filepath.Join(pveFolder, "*-adapters.json")); len(files) == 1 {
					sawAdapterRecordBeforeModify = true
				}
			}
			if strings.Contains(cmd, "--name") {
				if files, _ := filepath.Glob(filepath.Join(pveFolder, "*-name.json")); len(files) == 1 {
					sawNameRecordBeforeModify = true
				}
			}
		},
	}
	changed, adapterRec, err := kvmDisconnectSourceAdaptersRecord(context.Background(), pve, vmSourceProxmox, "100", "APP01", pveFolder, nil)
	if err != nil || changed != 1 || adapterRec == "" || !sawAdapterRecordBeforeModify {
		t.Fatalf("proxmox disconnect: changed=%d rec=%q before=%v err=%v", changed, adapterRec, sawAdapterRecordBeforeModify, err)
	}
	if pve.pveNets["net0"] != "virtio=BC:24:11:AA:BB:01,bridge=vmbr0,tag=20,link_down=1" || pve.pveNets["net1"] != "e1000=BC:24:11:AA:BB:02,bridge=vmbr1,link_down=1" {
		t.Fatalf("proxmox nets after disconnect: %+v", pve.pveNets)
	}
	mods := pve.modifyingCalls()
	if len(mods) != 1 || mods[0].Node != "pve2" || mods[0].Command != "qm set 100 --net0 'virtio=BC:24:11:AA:BB:01,bridge=vmbr0,tag=20,link_down=1'" {
		t.Fatalf("proxmox disconnect commands: %+v", mods)
	}
	if again, rec2, err := kvmDisconnectSourceAdaptersRecord(context.Background(), pve, vmSourceProxmox, "100", "APP01", pveFolder, nil); err != nil || again != 0 || rec2 != "" {
		t.Fatalf("second disconnect must do nothing: %d %q %v", again, rec2, err)
	}
	newName, nameRec, err := kvmMarkSourceMigrated(context.Background(), pve, vmSourceProxmox, "100", "APP01", "HV01", pveFolder, nil)
	if err != nil || newName != "MIGRATED-DO-NOT-POWER-ON-APP01" || nameRec == "" || !sawNameRecordBeforeModify {
		t.Fatalf("proxmox mark: name=%q rec=%q before=%v err=%v", newName, nameRec, sawNameRecordBeforeModify, err)
	}
	if pve.pveName != newName || !strings.HasPrefix(pve.pveDesc, "MIGRATED ") || !strings.Contains(pve.pveDesc, "HV01") || !strings.HasSuffix(pve.pveDesc, "Owner: billing") {
		t.Fatalf("proxmox marked state: name=%q desc=%q", pve.pveName, pve.pveDesc)
	}

	// Libvirt cutover: writes records before changing, links down only the up
	// interface by MAC, renames and adds description.
	kvmFolder := t.TempDir()
	kvmSawAdapter, kvmSawName := false, false
	kvm := &kvmFakeMarkHost{
		source:   vmSourceKVM,
		kvmUUID:  uuid,
		kvmName:  "DB01",
		kvmPower: "poweredOff",
		kvmDesc:  "SQL DB",
		kvmNICs: []struct {
			mac  string
			down bool
		}{
			{mac: "52:54:00:12:34:56", down: false},
			{mac: "52:54:00:12:34:99", down: true},
		},
		onModify: func(node, cmd string) {
			if strings.Contains(cmd, "domif-setlink") {
				if files, _ := filepath.Glob(filepath.Join(kvmFolder, "*-adapters.json")); len(files) == 1 {
					kvmSawAdapter = true
				}
			}
			if strings.Contains(cmd, "domrename") {
				if files, _ := filepath.Glob(filepath.Join(kvmFolder, "*-name.json")); len(files) == 1 {
					kvmSawName = true
				}
			}
		},
	}
	changed, kvmAdapterRec, err := kvmDisconnectSourceAdaptersRecord(context.Background(), kvm, vmSourceKVM, uuid, "DB01", kvmFolder, nil)
	if err != nil || changed != 1 || kvmAdapterRec == "" || !kvmSawAdapter || !kvm.kvmNICs[0].down || !kvm.kvmNICs[1].down {
		t.Fatalf("libvirt disconnect: changed=%d rec=%q before=%v nics=%+v err=%v", changed, kvmAdapterRec, kvmSawAdapter, kvm.kvmNICs, err)
	}
	kvmNewName, kvmNameRec, err := kvmMarkSourceMigrated(context.Background(), kvm, vmSourceKVM, uuid, "DB01", "HV02", kvmFolder, nil)
	if err != nil || kvmNewName != "MIGRATED - DO NOT POWER ON - DB01" || kvmNameRec == "" || !kvmSawName {
		t.Fatalf("libvirt mark: name=%q rec=%q before=%v err=%v", kvmNewName, kvmNameRec, kvmSawName, err)
	}
	if kvm.kvmName != kvmNewName || !strings.HasPrefix(kvm.kvmDesc, "MIGRATED ") || !strings.HasSuffix(kvm.kvmDesc, "SQL DB") {
		t.Fatalf("libvirt marked state: name=%q desc=%q", kvm.kvmName, kvm.kvmDesc)
	}

	// Refusals when powered on or renamed: zero modifying commands, zero records.
	onPVE := &kvmFakeMarkHost{source: vmSourceProxmox, pveID: "100", pveNode: "pve1", pveName: "APP01", pvePower: "poweredOn", pveNets: map[string]string{"net0": "virtio=BC:24:11:AA:BB:01,bridge=vmbr0"}}
	onDir := t.TempDir()
	if _, _, err := kvmDisconnectSourceAdaptersRecord(context.Background(), onPVE, vmSourceProxmox, "100", "APP01", onDir, nil); err == nil || !strings.Contains(err.Error(), "not powered off") {
		t.Fatalf("powered-on proxmox disconnect must fail: %v", err)
	}
	if _, _, err := kvmMarkSourceMigrated(context.Background(), onPVE, vmSourceProxmox, "100", "APP01", "HV01", onDir, nil); err == nil || !strings.Contains(err.Error(), "not powered off") {
		t.Fatalf("powered-on proxmox mark must fail: %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(onDir, "*.json")); len(files) != 0 || len(onPVE.modifyingCalls()) != 0 {
		t.Fatalf("powered-on refusal must write no records or commands: files=%v mods=%+v", files, onPVE.modifyingCalls())
	}
	renamedKVM := &kvmFakeMarkHost{source: vmSourceKVM, kvmUUID: uuid, kvmName: "DB01-other", kvmPower: "poweredOff", kvmNICs: []struct {
		mac  string
		down bool
	}{{mac: "52:54:00:12:34:56"}}}
	renDir := t.TempDir()
	var renamedErr *vmRenamedError
	if _, _, err := kvmDisconnectSourceAdaptersRecord(context.Background(), renamedKVM, vmSourceKVM, uuid, "DB01", renDir, nil); !errors.As(err, &renamedErr) {
		t.Fatalf("renamed libvirt disconnect must return *vmRenamedError: %v", err)
	}
	if _, _, err := kvmMarkSourceMigrated(context.Background(), renamedKVM, vmSourceKVM, uuid, "DB01", "HV02", renDir, nil); !errors.As(err, &renamedErr) {
		t.Fatalf("renamed libvirt mark must return *vmRenamedError: %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(renDir, "*.json")); len(files) != 0 || len(renamedKVM.modifyingCalls()) != 0 {
		t.Fatalf("renamed refusal must write no records or commands: files=%v mods=%+v", files, renamedKVM.modifyingCalls())
	}
}

func TestKVMOldVMReadingAndRollbackOrder(t *testing.T) {
	uuid := "0d4ce7b0-5a59-4c1a-9a43-8d7b3f0f1a22"
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	// Cut over Proxmox VM (including an empty original description, so
	// rollback uses --delete description) and verify live old-VM reading,
	// per-VM settings overrides and rollback ordering.
	pveDir := t.TempDir()
	pve := &kvmFakeMarkHost{
		source:   vmSourceProxmox,
		pveID:    "100",
		pveNode:  "pve2",
		pveName:  "APP01",
		pvePower: "poweredOff",
		pveNets: map[string]string{
			"net0": "virtio=BC:24:11:AA:BB:01,bridge=vmbr0,tag=20",
			"net1": "e1000=BC:24:11:AA:BB:02,bridge=vmbr1,link_down=1",
		},
	}
	if _, err := kvmReadOldVMs(context.Background(), pve, vmSourceProxmox, []string{"100", "999"}); err != nil {
		t.Fatal(err)
	}
	beforeReads, err := kvmReadOldVMs(context.Background(), pve, vmSourceProxmox, []string{"100", "999"})
	if err != nil {
		t.Fatal(err)
	}
	if r := beforeReads["100"]; r.Name != "APP01" || r.PowerState != "poweredOff" || r.Adapters != 2 || r.Connecting != 1 || r.Source != vmSourceProxmox {
		t.Fatalf("unexpected pre-cutover Proxmox read: %+v", r)
	}
	if !beforeReads["999"].Missing {
		t.Fatalf("missing Proxmox VMID must read Missing: %+v", beforeReads["999"])
	}
	pendingRep := mbOldVMReport("APP01", mbSettings{DisconnectSource: true}, beforeReads["100"], now)
	if !pendingRep.Pending || pendingRep.Fix != "Disconnect and rename the old VM now" || !strings.Contains(mbOldVMLinesText(pendingRep.Lines), "MIGRATED-DO-NOT-POWER-ON") {
		t.Fatalf("pending Proxmox old-VM report: %+v", pendingRep)
	}
	overrideSettings := mbSettingsFor(mbSettings{DisconnectSource: true, KeepSourceName: false}, &mbVM{ID: "100", Overrides: &mbOverrides{KeepSourceName: boolPtr(true), DisconnectSource: boolPtr(false)}})
	if settled := mbOldVMReport("APP01", overrideSettings, beforeReads["100"], now); settled.Pending || settled.Fix != "" {
		t.Fatalf("per-VM KeepSourceName/DisconnectSource override must settle report: %+v", settled)
	}

	_, adapterRec, err := kvmDisconnectSourceAdaptersRecord(context.Background(), pve, vmSourceProxmox, "100", "APP01", pveDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	newName, nameRec, err := kvmMarkSourceMigrated(context.Background(), pve, vmSourceProxmox, "100", "APP01", "HV01", pveDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	afterReads, err := kvmReadOldVMs(context.Background(), pve, vmSourceProxmox, []string{"100"})
	if err != nil {
		t.Fatal(err)
	}
	if r := afterReads["100"]; r.Name != newName || r.Connecting != 0 || !vmOldVMRenamed(r.Name) {
		t.Fatalf("post-cutover Proxmox read: %+v", r)
	}
	if rep := mbOldVMReport("APP01", mbSettings{DisconnectSource: true}, afterReads["100"], now); rep.Pending || rep.Fix != "" {
		t.Fatalf("settled Proxmox report expected: %+v", rep)
	}

	// Roll back Proxmox through rbRun: stop -> check -> name -> network -> start.
	rec := rbNewRecord(rbMethodMove, rbSource{Kind: vmSourceProxmox, Server: "pve1.example.com", VMID: "100", Name: "APP01", Host: "pve2", AdapterRecord: adapterRec, NameRecord: nameRec},
		rbNew{Kind: "hyperv", ID: "6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f", Name: "APP01"}, &vmMachine{Name: "APP01", ID: "100", Source: vmSourceProxmox})
	opts := rbOptions{TurnOff: true, Reconnect: true, Start: true}
	if steps := rbPlanSteps(rec, opts); len(steps) != 5 || steps[2].Key != "name" || steps[3].Key != "network" || steps[4].Key != "start" {
		t.Fatalf("unexpected rollback steps: %+v", steps)
	}
	ops := &kvmFakeRollbackOps{source: vmSourceProxmox, host: pve, saveDir: pveDir, state: "off"}
	ended := rbRun(context.Background(), rec, opts, ops, nil)
	if ended.State != rbStateDone || strings.Join(ops.calls, ",") != "stop,state,rename,reconnect,start" || ops.startHits != 1 {
		t.Fatalf("proxmox rollback failed: state=%s calls=%v msg=%q", ended.State, ops.calls, ended.Message)
	}
	if pve.pveName != "APP01" || pve.pveDesc != "" || pve.pveNets["net0"] != "virtio=BC:24:11:AA:BB:01,bridge=vmbr0,tag=20" || pve.pveNets["net1"] != "e1000=BC:24:11:AA:BB:02,bridge=vmbr1,link_down=1" {
		t.Fatalf("proxmox state not restored cleanly: name=%q desc=%q nets=%+v", pve.pveName, pve.pveDesc, pve.pveNets)
	}
	if rbFiles, _ := filepath.Glob(filepath.Join(pveDir, "*-rollback-adapters.json")); len(rbFiles) != 1 {
		t.Fatalf("rollback adapter record missing: %v", rbFiles)
	}

	// Failure in RenameSource or ReconnectSource must stop rbRun before StartSource.
	brokenRenameHost := &kvmFakeMarkHost{source: vmSourceProxmox, pveID: "100", pveNode: "pve2", pveName: "RENAMED-BY-HAND", pvePower: "poweredOff"}
	badRenameOps := &kvmFakeRollbackOps{source: vmSourceProxmox, host: brokenRenameHost, saveDir: pveDir, state: "off"}
	if partial := rbRun(context.Background(), rec, opts, badRenameOps, nil); partial.State != rbStatePartial || badRenameOps.startHits != 0 || !strings.Contains(partial.Message, "Proxmox VE") {
		t.Fatalf("failed proxmox rename must stop partial before start: %+v", partial)
	}

	// Cut over and roll back libvirt, including failing reconnect before start.
	kvmDir := t.TempDir()
	kvm := &kvmFakeMarkHost{
		source:   vmSourceKVM,
		kvmUUID:  uuid,
		kvmName:  "DB01",
		kvmPower: "poweredOff",
		kvmDesc:  "Original note",
		kvmNICs: []struct {
			mac  string
			down bool
		}{
			{mac: "52:54:00:12:34:56", down: false},
			{mac: "52:54:00:12:34:99", down: true},
		},
	}
	_, kAdapterRec, err := kvmDisconnectSourceAdaptersRecord(context.Background(), kvm, vmSourceKVM, uuid, "DB01", kvmDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, kNameRec, err := kvmMarkSourceMigrated(context.Background(), kvm, vmSourceKVM, uuid, "DB01", "HV02", kvmDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	kRec := rbNewRecord(rbMethodMove, rbSource{Kind: vmSourceKVM, Server: "kvm01.example.com", VMID: uuid, Name: "DB01", AdapterRecord: kAdapterRec, NameRecord: kNameRec},
		rbNew{Kind: "hyperv", ID: "6f1c7a3e-1b2c-4d5e-8f90-0a1b2c3d4e5f", Name: "DB01"}, &vmMachine{Name: "DB01", ID: uuid, Source: vmSourceKVM})
	kvm.failOn = "domif-setlink"
	failNetOps := &kvmFakeRollbackOps{source: vmSourceKVM, host: kvm, saveDir: kvmDir, state: "off"}
	if partial := rbRun(context.Background(), kRec, opts, failNetOps, nil); partial.State != rbStatePartial || failNetOps.startHits != 0 || !strings.Contains(partial.Message, "virsh") {
		t.Fatalf("failed libvirt reconnect must stop partial before start: %+v", partial)
	}
	// Reset name back to migrated state (since rename succeeded before net failed) and retry full rollback.
	kvm.failOn = ""
	_, freshRec, err := kvmMarkSourceMigrated(context.Background(), kvm, vmSourceKVM, uuid, "DB01", "HV02", kvmDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	kvm.kvmDesc = "Edited by admin later"
	okKvmOps := &kvmFakeRollbackOps{source: vmSourceKVM, host: kvm, saveDir: kvmDir, state: "off"}
	kRec.Source.NameRecord = freshRec
	endedKVM := rbRun(context.Background(), kRec, opts, okKvmOps, nil)
	if endedKVM.State != rbStateDone || okKvmOps.startHits != 1 || kvm.kvmName != "DB01" || kvm.kvmNICs[0].down || !kvm.kvmNICs[1].down || kvm.kvmDesc != "Edited by admin later" {
		t.Fatalf("libvirt rollback state invalid: ended=%+v name=%q desc=%q nics=%+v", endedKVM, kvm.kvmName, kvm.kvmDesc, kvm.kvmNICs)
	}
	kvmReads, err := kvmReadOldVMs(context.Background(), kvm, vmSourceKVM, []string{uuid, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"})
	if err != nil || kvmReads[uuid].Name != "DB01" || kvmReads[uuid].Connecting != 1 || !kvmReads["aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"].Missing {
		t.Fatalf("libvirt old-VM reads: %+v %v", kvmReads, err)
	}
}

func boolPtr(v bool) *bool { return &v }
