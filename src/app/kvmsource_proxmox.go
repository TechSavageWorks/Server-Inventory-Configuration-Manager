package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Proxmox VE as a migration source. The cluster is read over SSH with pvesh,
// Proxmox's own API client, as JSON, so one sign-in to any node reads every
// node, VM and storage of the cluster. Nothing is changed by the read.

// proxmoxReadScript prints the cluster's version, status and resources,
// then each VM's configuration and pending snapshots, and every node's host
// keys from the cluster's own known_hosts (so copies reach any node with a
// key the operator already trusts through this one).
func proxmoxReadScript() string {
	return strings.Join([]string{
		`set -e`,
		`command -v pvesh >/dev/null 2>&1 || { echo "pvesh was not found: this is not a Proxmox VE node" >&2; exit 3; }`,
		`echo "@@version"; pvesh get /version --output-format json`,
		`echo "@@status"; pvesh get /cluster/status --output-format json`,
		`echo "@@resources"; pvesh get /cluster/resources --output-format json`,
		`echo "@@storage"; pvesh get /storage --output-format json`,
		`set +e`,
		`pvesh get /cluster/resources --type vm --output-format json | tr '{' '\n' | sed -n 's/.*"id":"qemu\/\([0-9]*\)".*"node":"\([^"]*\)".*/\2 \1/p;s/.*"node":"\([^"]*\)".*"id":"qemu\/\([0-9]*\)".*/\1 \2/p' | sort -u | while read node vmid; do`,
		`  echo "@@config $node $vmid"; pvesh get "/nodes/$node/qemu/$vmid/config" --output-format json 2>/dev/null`,
		`  echo "@@snapshots $node $vmid"; pvesh get "/nodes/$node/qemu/$vmid/snapshot" --output-format json 2>/dev/null`,
		`done`,
		`for f in /etc/pve/nodes/*/ssh_known_hosts; do [ -f "$f" ] || continue; n=$(basename "$(dirname "$f")"); echo "@@keys $n"; cat "$f"; done`,
		`echo "@@localkeys $(hostname)"; cat /etc/ssh/ssh_host_*_key.pub 2>/dev/null`,
	}, "\n")
}

type proxmoxResource struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	Node     string  `json:"node"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	VMID     int     `json:"vmid"`
	MaxCPU   float64 `json:"maxcpu"`
	MaxMem   int64   `json:"maxmem"`
	Mem      int64   `json:"mem"`
	MaxDisk  int64   `json:"maxdisk"`
	Disk     int64   `json:"disk"`
	Template int     `json:"template"`
	Storage  string  `json:"storage"`
	Plugin   string  `json:"plugintype"`
	Shared   int     `json:"shared"`
	Uptime   int64   `json:"uptime"`
	CPU      float64 `json:"cpu"`
}

type proxmoxStatus struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Online int    `json:"online"`
	Local  int    `json:"local"`
}

type proxmoxStorage struct {
	Storage string `json:"storage"`
	Type    string `json:"type"`
	Pool    string `json:"pool"`
	VGName  string `json:"vgname"`
	Thin    string `json:"thinpool"`
	Path    string `json:"path"`
	Shared  int    `json:"shared"`
}

type proxmoxRead struct {
	Version   string
	Cluster   string
	Nodes     []proxmoxStatus
	Resources []proxmoxResource
	Storage   map[string]proxmoxStorage
	Configs   map[string]map[string]any
	Snapshots map[string][]string
	Keys      map[string][]string
	Warnings  []string
}

// parseProxmoxRead parses proxmoxReadScript's output.
func parseProxmoxRead(output string) (*proxmoxRead, error) {
	read := &proxmoxRead{Storage: map[string]proxmoxStorage{}, Configs: map[string]map[string]any{}, Snapshots: map[string][]string{}, Keys: map[string][]string{}}
	found := false
	for _, s := range kvmSections(output) {
		switch s.Tag {
		case "version":
			var v struct {
				Version string `json:"version"`
				Release string `json:"release"`
			}
			if json.Unmarshal([]byte(s.Text), &v) == nil {
				read.Version = v.Version
			}
		case "status":
			var list []proxmoxStatus
			if err := json.Unmarshal([]byte(s.Text), &list); err != nil {
				return nil, errors.New("the cluster status could not be read: " + err.Error())
			}
			for _, item := range list {
				if item.Type == "cluster" {
					read.Cluster = item.Name
				} else if item.Type == "node" {
					read.Nodes = append(read.Nodes, item)
				}
			}
		case "resources":
			if err := json.Unmarshal([]byte(s.Text), &read.Resources); err != nil {
				return nil, errors.New("the cluster resources could not be read: " + err.Error())
			}
			found = true
		case "storage":
			var list []proxmoxStorage
			if json.Unmarshal([]byte(s.Text), &list) == nil {
				for _, item := range list {
					read.Storage[item.Storage] = item
				}
			}
		case "config":
			if len(s.Args) == 2 {
				config := map[string]any{}
				if err := json.Unmarshal([]byte(s.Text), &config); err != nil {
					read.Warnings = append(read.Warnings, "The configuration of VM "+s.Args[1]+" could not be read.")
					continue
				}
				read.Configs[s.Args[1]] = config
			}
		case "snapshots":
			if len(s.Args) == 2 {
				var list []struct {
					Name string `json:"name"`
				}
				if json.Unmarshal([]byte(s.Text), &list) == nil {
					for _, item := range list {
						if item.Name != "current" && item.Name != "" {
							read.Snapshots[s.Args[1]] = append(read.Snapshots[s.Args[1]], item.Name)
						}
					}
				}
			}
		case "keys", "localkeys":
			if len(s.Args) == 1 {
				read.Keys[s.Args[0]] = append(read.Keys[s.Args[0]], kvmKeyFingerprints(s.Text)...)
			}
		}
	}
	if !found {
		return nil, errors.New("the host did not answer as a Proxmox VE node")
	}
	return read, nil
}

// kvmKeyFingerprints reads the keys in known_hosts or .pub lines, each as
// "<type> <SHA256 fingerprint>".
func kvmKeyFingerprints(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
			out = append(out, key.Type()+" "+ssh.FingerprintSHA256(key))
			continue
		}
		if _, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line)); err == nil {
			out = append(out, key.Type()+" "+ssh.FingerprintSHA256(key))
		}
	}
	return out
}

var (
	proxmoxDiskKey = regexp.MustCompile(`^(ide|sata|scsi|virtio)([0-9]{1,2})$`)
	proxmoxNetKey  = regexp.MustCompile(`^net([0-9]{1,2})$`)
	proxmoxHostPCI = regexp.MustCompile(`^hostpci[0-9]{1,2}$`)
	proxmoxUSB     = regexp.MustCompile(`^usb[0-9]{1,2}$`)
	proxmoxSerial  = regexp.MustCompile(`^serial[0-9]$`)
	proxmoxMAC     = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)
)

// proxmoxOptions splits a "value,key=value,..." configuration line into
// its first plain value ("" when the first part is key=value) and options.
func proxmoxOptions(line string) (string, map[string]string) {
	options := map[string]string{}
	first := ""
	for i, part := range strings.Split(line, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			if i == 0 {
				first = part
			}
			continue
		}
		options[key] = value
	}
	if first == "" {
		first = options["file"]
	}
	return first, options
}

func proxmoxString(config map[string]any, key string) string {
	switch v := config[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "1"
		}
		return "0"
	}
	return ""
}

func proxmoxInt(config map[string]any, key string, fallback int) int {
	if n, err := strconv.Atoi(proxmoxString(config, key)); err == nil && n > 0 {
		return n
	}
	return fallback
}

// proxmoxSnapshotRead says how a running VM's disk on storage is read from
// its snapshot, or why it cannot be.
func proxmoxSnapshotRead(storage proxmoxStorage) (string, string) {
	switch storage.Type {
	case "dir", "nfs", "cifs", "glusterfs", "cephfs", "btrfs":
		return "qcow2", ""
	case "lvmthin":
		return "lvmthin", ""
	case "zfspool":
		return "zfs", ""
	case "rbd":
		return "rbd", ""
	case "lvm":
		return "", "thick LVM storage has no snapshots"
	case "iscsi", "iscsidirect":
		return "", "iSCSI LUNs used directly have no snapshots"
	case "zfs":
		return "", "ZFS over iSCSI is read only through its own target"
	}
	if storage.Type == "" {
		return "", "the storage could not be read"
	}
	return "", "storage of type " + storage.Type + " is not read agentless"
}

// proxmoxInventory builds the inventory of a Proxmox cluster or single node.
func proxmoxInventory(server string, read *proxmoxRead, now time.Time) *vmInventory {
	datacenter := vmNonEmpty(read.Cluster, server)
	inventory := &vmInventory{Schema: 1, Server: server, ServerType: kvmServerProxmox, Product: "Proxmox Virtual Environment " + read.Version, APIVersion: read.Version, CollectedAt: now.UTC(), Datacenters: []string{datacenter}, Warnings: append([]string{}, read.Warnings...)}
	nodeIP := map[string]string{}
	online := map[string]bool{}
	for _, n := range read.Nodes {
		nodeIP[n.Name], online[n.Name] = n.IP, n.Online == 1
	}
	if read.Cluster != "" {
		inventory.Clusters = append(inventory.Clusters, vmCluster{Name: read.Cluster, Datacenter: datacenter})
	}
	storageSeen := map[string]bool{}
	for _, r := range read.Resources {
		switch r.Type {
		case "node":
			state := "connected"
			if r.Status != "online" {
				state = "notResponding"
			}
			host := vmHost{Name: r.Node, Datacenter: datacenter, Cluster: read.Cluster, Threads: int(r.MaxCPU), MemoryBytes: r.MaxMem, Version: read.Version, ConnectionState: state, PowerState: "poweredOn"}
			if ip := nodeIP[r.Node]; ip != "" {
				host.Addresses = []string{ip}
				host.Reach = ip
			}
			inventory.Hosts = append(inventory.Hosts, host)
			if inventory.Clusters != nil {
				inventory.Clusters[0].Hosts++
				inventory.Clusters[0].CPUCores += int(r.MaxCPU)
				inventory.Clusters[0].MemoryBytes += r.MaxMem
			}
		case "storage":
			if storageSeen[r.Storage] && r.Shared == 1 {
				continue
			}
			storageSeen[r.Storage] = true
			name := r.Storage
			if r.Shared != 1 {
				name = r.Storage + " on " + r.Node
			}
			inventory.Datastores = append(inventory.Datastores, vmDatastore{Name: name, Datacenter: datacenter, Type: r.Plugin, CapacityBytes: r.MaxDisk, FreeBytes: r.MaxDisk - r.Disk, Accessible: r.Status == "available", Shared: r.Shared == 1, Hosts: []string{r.Node}})
		}
	}
	networks := map[string]bool{}
	for _, r := range read.Resources {
		if r.Type != "qemu" {
			continue
		}
		id := strconv.Itoa(r.VMID)
		config := read.Configs[id]
		if config == nil {
			inventory.Warnings = append(inventory.Warnings, "VM "+id+" ("+r.Name+") was listed but its configuration could not be read.")
			continue
		}
		vm := vmMachine{Name: vmNonEmpty(proxmoxString(config, "name"), r.Name), ID: id, Datacenter: datacenter, Cluster: read.Cluster, Host: r.Node, Folder: "", Template: r.Template == 1, Source: vmSourceProxmox, Disks: []vmDisk{}, NICs: []vmNIC{}, Snapshots: []vmSnapshot{}, ConnectedMedia: []string{}, Passthrough: []string{}, GuestDisks: []vmGuestDisk{}}
		vm.InstanceUUID = proxmoxSMBIOSUUID(proxmoxString(config, "smbios1"))
		vm.BIOSUUID = vm.InstanceUUID
		if r.Status == "running" {
			vm.PowerState = "poweredOn"
		} else {
			vm.PowerState = "poweredOff"
		}
		sockets, cores := proxmoxInt(config, "sockets", 1), proxmoxInt(config, "cores", 1)
		vm.CPUs, vm.CoresPerSocket = sockets*cores, cores
		vm.MemoryMB = int64(proxmoxInt(config, "memory", 512))
		vm.GuestID, vm.GuestOS = kvmGuestFromOSType(proxmoxString(config, "ostype"))
		vm.HardwareVersion = vmNonEmpty(proxmoxString(config, "machine"), "i440fx")
		vm.Firmware = "bios"
		if proxmoxString(config, "bios") == "ovmf" {
			vm.Firmware = "efi"
			if _, options := proxmoxOptions(proxmoxString(config, "efidisk0")); options["pre-enrolled-keys"] == "1" {
				vm.SecureBoot = true
			}
		}
		vm.VTPM = proxmoxString(config, "tpmstate0") != ""
		if agent, _ := proxmoxOptions(proxmoxString(config, "agent")); agent == "1" || strings.HasPrefix(proxmoxString(config, "agent"), "enabled=1") {
			vm.ToolsStatus, vm.ToolsRunning = "qemu-guest-agent", vm.PowerState == "poweredOn"
		}
		boot := proxmoxBootOrder(config)
		keys := make([]string, 0, len(config))
		for key := range config {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool { return proxmoxKeyLess(keys[i], keys[j]) })
		for _, key := range keys {
			value := proxmoxString(config, key)
			switch {
			case proxmoxDiskKey.MatchString(key):
				volume, options := proxmoxOptions(value)
				if options["media"] == "cdrom" {
					if volume != "" && volume != "none" && volume != "cdrom" {
						vm.MediaImages = append(vm.MediaImages, volume)
						vm.ConnectedMedia = append(vm.ConnectedMedia, volume)
					}
					continue
				}
				storageName, _, _ := strings.Cut(volume, ":")
				disk := vmDisk{Label: key, Controller: proxmoxDiskKey.FindStringSubmatch(key)[1], File: volume, CapacityBytes: kvmSizeBytes(options["size"]), Datastore: storageName, Provisioning: "thin", Mode: "persistent", Format: proxmoxVolumeFormat(volume)}
				disk.Unit, _ = strconv.Atoi(proxmoxDiskKey.FindStringSubmatch(key)[2])
				if storage, ok := read.Storage[storageName]; ok {
					if storage.Shared != 1 {
						disk.Datastore = storageName + " on " + r.Node
					}
					if kind, why := proxmoxSnapshotRead(storage); why != "" {
						disk.NoSnapshot = why
					} else if kind == "qcow2" && disk.Format != "qcow2" {
						disk.NoSnapshot = "a " + vmNonEmpty(disk.Format, "raw") + " file on " + storage.Type + " storage has no snapshots"
					}
				}
				if strings.HasPrefix(volume, "/dev/") {
					disk.NoSnapshot = "a host disk passed through has no snapshots"
				}
				if options["shared"] == "1" {
					disk.Sharing = "sharingMultiWriter"
				}
				disk.BootCandidate = boot == key || (boot == "" && len(vm.Disks) == 0)
				vm.Disks = append(vm.Disks, disk)
			case proxmoxNetKey.MatchString(key):
				_, options := proxmoxOptions(value)
				model, mac := "", ""
				for _, m := range []string{"virtio", "e1000", "e1000e", "rtl8139", "vmxnet3"} {
					if options[m] != "" {
						model, mac = m, options[m]
					}
				}
				bridge := options["bridge"]
				network := bridge
				if tag := options["tag"]; tag != "" {
					network = bridge + " VLAN " + tag
				}
				kvmNetworkFor(inventory, networks, network, "Linux bridge", bridge, options["tag"])
				nic := vmNIC{Label: key, AdapterType: model, Network: network, MAC: strings.ToLower(mac), ManualMAC: true, Connected: options["link_down"] != "1" && vm.PowerState == "poweredOn", IPAddresses: []string{}}
				nic.NotConnecting = options["link_down"] == "1"
				vm.NICs = append(vm.NICs, nic)
			case proxmoxHostPCI.MatchString(key):
				vm.Passthrough = append(vm.Passthrough, key+" "+value)
			case proxmoxUSB.MatchString(key):
				vm.USBDevices++
			case proxmoxSerial.MatchString(key):
				vm.SerialPorts++
			}
		}
		for _, name := range read.Snapshots[id] {
			vm.Snapshots = append(vm.Snapshots, vmSnapshot{Name: name})
		}
		vm.UsedBytes = r.Disk
		inventory.VMs = append(inventory.VMs, vm)
	}
	kvmFinishInventory(inventory)
	return inventory
}

func proxmoxSMBIOSUUID(line string) string {
	_, options := proxmoxOptions(line)
	if uuid := options["uuid"]; kvmUUIDPattern.MatchString(uuid) {
		return strings.ToLower(uuid)
	}
	return ""
}

// proxmoxBootOrder is the first hard disk of "order=ide2;scsi0;net0" (or
// the older "cdn" form with bootdisk). Optical drives and slots the
// configuration does not hold are passed over: Proxmox boots CD-ROMs from
// the same list.
func proxmoxBootOrder(config map[string]any) string {
	isDisk := func(device string) bool {
		if !proxmoxDiskKey.MatchString(device) {
			return false
		}
		if _, ok := config[device]; !ok {
			return false
		}
		volume, options := proxmoxOptions(proxmoxString(config, device))
		return options["media"] != "cdrom" && volume != "" && volume != "none"
	}
	_, options := proxmoxOptions(proxmoxString(config, "boot"))
	for _, device := range strings.Split(options["order"], ";") {
		if device = strings.TrimSpace(device); isDisk(device) {
			return device
		}
	}
	if device := proxmoxString(config, "bootdisk"); isDisk(device) {
		return device
	}
	return ""
}

func proxmoxKeyLess(a, b string) bool {
	ma, mb := proxmoxDiskKey.FindStringSubmatch(a), proxmoxDiskKey.FindStringSubmatch(b)
	if ma != nil && mb != nil {
		order := map[string]int{"virtio": 0, "scsi": 1, "sata": 2, "ide": 3}
		if ma[1] != mb[1] {
			return order[ma[1]] < order[mb[1]]
		}
		na, _ := strconv.Atoi(ma[2])
		nb, _ := strconv.Atoi(mb[2])
		return na < nb
	}
	na, nb := proxmoxNetKey.FindStringSubmatch(a), proxmoxNetKey.FindStringSubmatch(b)
	if na != nil && nb != nil {
		x, _ := strconv.Atoi(na[1])
		y, _ := strconv.Atoi(nb[1])
		return x < y
	}
	return a < b
}

func proxmoxVolumeFormat(volume string) string {
	lower := strings.ToLower(volume)
	switch {
	case strings.HasSuffix(lower, ".qcow2"):
		return "qcow2"
	case strings.HasSuffix(lower, ".vmdk"):
		return "vmdk"
	}
	return "raw"
}

// Proxmox copy commands. Every value is checked and quoted; qm and pvesm are
// Proxmox's own tools.

// proxmoxStateCommand prints the VM's status and its disks' paths.
func proxmoxStateCommand(vmid string, volumes []string) (string, error) {
	if !kvmVMIDPattern.MatchString(vmid) {
		return "", errors.New("the VM ID is not a Proxmox VM ID")
	}
	lines := []string{`echo "@@status"; qm status ` + vmid}
	for _, volume := range volumes {
		if strings.HasPrefix(volume, "/dev/") && kvmSafePath(volume) {
			lines = append(lines, `echo "@@path `+strings.ReplaceAll(volume, " ", "")+`"; echo `+kvmQuote(volume))
			continue
		}
		if !proxmoxVolumePattern.MatchString(volume) {
			return "", fmt.Errorf("the disk %q is not a Proxmox volume", volume)
		}
		lines = append(lines, `echo "@@path `+volume+`"; pvesm path `+kvmQuote(volume))
	}
	lines = append(lines, `echo "@@config"; qm config `+vmid+` --current 1`)
	lines = append(lines, `echo "@@snapshots"; qm listsnapshot `+vmid+` 2>/dev/null`)
	return strings.Join(lines, "\n"), nil
}

var proxmoxVolumePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}:[A-Za-z0-9_./+-]{1,255}$`)

// proxmoxPowerState reads "status: running" from qm status.
func proxmoxPowerState(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "status:"); ok {
			if strings.TrimSpace(value) == "running" {
				return "poweredOn"
			}
			return "poweredOff"
		}
	}
	return ""
}

// proxmoxSnapshotSpec turns a disk's path and storage into how its snapshot
// is exported: the qemu-nbd source, its format, and commands to run before
// and after (activate and deactivate a thin LV, clone and destroy a ZFS
// snapshot).
func proxmoxSnapshotSpec(path string, storage proxmoxStorage, vmid string, index int) (kvmReadSpec, error) {
	kind, why := proxmoxSnapshotRead(storage)
	if why != "" {
		return kvmReadSpec{}, errors.New(why)
	}
	switch kind {
	case "qcow2":
		if !strings.HasSuffix(strings.ToLower(path), ".qcow2") {
			return kvmReadSpec{}, errors.New("a raw file on directory storage has no snapshots")
		}
		return kvmReadSpec{Path: path, Format: "qcow2", Snapshot: kvmSnapshotName}, nil
	case "lvmthin":
		// /dev/<vg>/<lv> becomes <vg>/snap_<lv>_<snapshot>.
		parts := strings.Split(strings.TrimPrefix(path, "/dev/"), "/")
		if len(parts) != 2 || !proxmoxLVPattern.MatchString(parts[0]) || !proxmoxLVPattern.MatchString(parts[1]) {
			return kvmReadSpec{}, errors.New("the thin volume's path " + path + " was not understood")
		}
		lv := parts[0] + "/snap_" + parts[1] + "_" + kvmSnapshotName
		return kvmReadSpec{Path: "/dev/" + lv, Format: "raw", Before: "lvchange -ay -K " + kvmQuote(lv), After: "lvchange -an " + kvmQuote(lv)}, nil
	case "zfs":
		dataset := strings.TrimPrefix(path, "/dev/zvol/")
		if dataset == path || !proxmoxDatasetPattern.MatchString(dataset) {
			return kvmReadSpec{}, errors.New("the ZFS volume's path " + path + " was not understood")
		}
		pool, _, _ := strings.Cut(dataset, "/")
		clone := pool + "/migration-manager-read-" + vmid + "-" + strconv.Itoa(index)
		return kvmReadSpec{Path: "/dev/zvol/" + clone, Format: "raw",
			Before: "zfs destroy " + kvmQuote(clone) + " 2>/dev/null; zfs clone -o readonly=on " + kvmQuote(dataset+"@"+kvmSnapshotName) + " " + kvmQuote(clone) + " && udevadm settle && test -e " + kvmQuote("/dev/zvol/"+clone),
			After:  "zfs destroy " + kvmQuote(clone)}, nil
	case "rbd":
		// pvesm path gives rbd:<pool>/<image>:<options>; the snapshot goes
		// after the image name.
		rest, ok := strings.CutPrefix(path, "rbd:")
		if !ok {
			return kvmReadSpec{}, errors.New("the Ceph volume's path was not understood")
		}
		image, options, _ := strings.Cut(rest, ":")
		uri := "rbd:" + image + "@" + kvmSnapshotName
		if options != "" {
			uri += ":" + options
		}
		return kvmReadSpec{Path: uri, Format: "raw"}, nil
	}
	return kvmReadSpec{}, errors.New("this storage is not read agentless")
}

var (
	proxmoxLVPattern      = regexp.MustCompile(`^[A-Za-z0-9+_.-]{1,127}$`)
	proxmoxDatasetPattern = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{1,255}$`)
)

// proxmoxSnapshotCommands take and remove this application's snapshot. A
// snapshot of the same name left by an interrupted round is removed first:
// it is this application's own.
func proxmoxSnapshotCommand(vmid string, leftover bool) string {
	command := ""
	if leftover {
		command = "qm delsnapshot " + vmid + " " + kvmSnapshotName + " && "
	}
	return command + "qm snapshot " + vmid + " " + kvmSnapshotName + " --description " + kvmQuote("Taken and removed again by Server Inventory and Migration Manager while it copies this VM.")
}

func proxmoxRemoveSnapshotCommand(vmid string) string {
	return "qm delsnapshot " + vmid + " " + kvmSnapshotName
}

// proxmoxShutdownCommand asks the guest to shut down (ACPI, or the guest
// agent when it is on) and never forces it off.
func proxmoxShutdownCommand(vmid string) string {
	return "qm shutdown " + vmid + " --timeout " + strconv.Itoa(int(kvmShutdownWait/time.Second)) + " --forceStop 0; qm status " + vmid
}

func proxmoxStartCommand(vmid string) string { return "qm start " + vmid }

// proxmoxStopCommand turns a VM off at once.
func proxmoxStopCommand(vmid string) string { return "qm stop " + vmid }

// proxmoxSnapshotNames reads qm listsnapshot.
func proxmoxSnapshotNames(text string) []string {
	names := []string{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(strings.TrimLeft(line, " `->|"))
		if len(fields) > 0 && fields[0] != "current" {
			names = append(names, fields[0])
		}
	}
	return names
}

// proxmoxDial reaches a node of the cluster: the server read in Discovery
// itself with the key the operator trusted, or another node at its address
// with a key the cluster's own known_hosts lists.
func proxmoxNodeTarget(session *kvmSession, node string) (replSSHTarget, error) {
	target := session.SSH
	if node == "" {
		return target, nil
	}
	address := session.NodeAddress[node]
	if address == "" || hypervSameHost(node, session.Server) || address == session.Server {
		return target, nil
	}
	keys := session.NodeKeys[node]
	if len(keys) == 0 {
		return target, fmt.Errorf("the host key of node %s is not in the cluster's known hosts, so it cannot be reached safely; read the cluster through %s in Discovery", node, node)
	}
	target.Host, target.HostKey, target.HostKeys, target.HostKeyTypes = address, "", nil, nil
	seen := map[string]bool{}
	for _, key := range keys {
		kind, fingerprint, _ := strings.Cut(key, " ")
		target.HostKeys = append(target.HostKeys, fingerprint)
		if !seen[kind] {
			seen[kind] = true
			target.HostKeyTypes = append(target.HostKeyTypes, kind)
		}
	}
	return target, nil
}

// proxmoxStorageOf is a disk's storage from its volume.
func proxmoxStorageOf(read map[string]proxmoxStorage, volume string) proxmoxStorage {
	name, _, _ := strings.Cut(volume, ":")
	return read[name]
}

// proxmoxReadStorage lists the cluster's storage definitions (for copies).
func proxmoxReadStorage(ctx context.Context, shell kvmShell) (map[string]proxmoxStorage, error) {
	out, err := shell.Run(ctx, "pvesh get /storage --output-format json")
	if err != nil {
		return nil, err
	}
	var list []proxmoxStorage
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, errors.New("the storage list could not be read")
	}
	storage := map[string]proxmoxStorage{}
	for _, item := range list {
		storage[item.Storage] = item
	}
	return storage, nil
}

// proxmoxConfigDisks lists the disks qm config shows attached now (CD/DVD
// drives left out), by key, so a round never copies a disk list that changed
// since Discovery read the VM.
func proxmoxConfigDisks(text string) map[string]string {
	disks := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || !proxmoxDiskKey.MatchString(key) {
			continue
		}
		volume, options := proxmoxOptions(strings.TrimSpace(value))
		if options["media"] == "cdrom" || volume == "" || volume == "none" {
			continue
		}
		disks[key] = volume
	}
	return disks
}
