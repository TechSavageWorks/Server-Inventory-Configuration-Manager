package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A KVM host managed by libvirt (any distribution: RHEL, Rocky, Ubuntu,
// Debian, SUSE...) as a migration source. It is read over SSH with virsh
// against qemu:///system. Nothing is changed by the read.

const kvmVirsh = "virsh -c qemu:///system"

func libvirtReadScript() string {
	return strings.Join([]string{
		`command -v virsh >/dev/null 2>&1 || { echo "virsh was not found: this host does not run libvirt" >&2; exit 3; }`,
		`echo "@@host"; hostname -f 2>/dev/null || hostname`,
		`echo "@@nodeinfo"; ` + kvmVirsh + ` nodeinfo || exit 4`,
		`echo "@@version"; ` + kvmVirsh + ` version --daemon 2>/dev/null`,
		`echo "@@os"; . /etc/os-release 2>/dev/null && echo "$PRETTY_NAME"`,
		`for u in $(` + kvmVirsh + ` list --all --uuid); do`,
		`  echo "@@state $u"; ` + kvmVirsh + ` domstate "$u"`,
		`  echo "@@xml $u"; ` + kvmVirsh + ` dumpxml "$u"`,
		`  for t in $(` + kvmVirsh + ` domblklist "$u" --details | awk '$2=="disk"{print $3}'); do echo "@@blk $u $t"; ` + kvmVirsh + ` domblkinfo "$u" "$t" 2>/dev/null; done`,
		`  echo "@@snaps $u"; ` + kvmVirsh + ` snapshot-list "$u" --name 2>/dev/null`,
		`done`,
		`echo "@@pools"; ` + kvmVirsh + ` pool-list --all --name 2>/dev/null | while read p; do [ -n "$p" ] && echo "$p $(` + kvmVirsh + ` pool-dumpxml "$p" 2>/dev/null | sed -n 's:.*<path>\(.*\)</path>.*:\1:p' | head -1)"; done`,
		`echo "@@localkeys $(hostname)"; cat /etc/ssh/ssh_host_*_key.pub 2>/dev/null`,
	}, "\n")
}

type libvirtDomain struct {
	Type        string `xml:"type,attr"`
	Name        string `xml:"name"`
	UUID        string `xml:"uuid"`
	Title       string `xml:"title"`
	Description string `xml:"description"`
	Memory      struct {
		Unit  string `xml:"unit,attr"`
		Value int64  `xml:",chardata"`
	} `xml:"memory"`
	VCPU int `xml:"vcpu"`
	CPU  struct {
		Topology struct {
			Sockets int `xml:"sockets,attr"`
			Cores   int `xml:"cores,attr"`
		} `xml:"topology"`
	} `xml:"cpu"`
	OS struct {
		Firmware string `xml:"firmware,attr"`
		Type     struct {
			Machine string `xml:"machine,attr"`
		} `xml:"type"`
		Loader struct {
			Type   string `xml:"type,attr"`
			Secure string `xml:"secure,attr"`
			Path   string `xml:",chardata"`
		} `xml:"loader"`
		Boot []struct {
			Dev string `xml:"dev,attr"`
		} `xml:"boot"`
	} `xml:"os"`
	Metadata struct {
		LibOSInfo struct {
			OS struct {
				ID string `xml:"id,attr"`
			} `xml:"os"`
		} `xml:"libosinfo"`
	} `xml:"metadata"`
	Devices struct {
		Disks []struct {
			Type   string `xml:"type,attr"`
			Device string `xml:"device,attr"`
			Driver struct {
				Type string `xml:"type,attr"`
			} `xml:"driver"`
			Source struct {
				File     string `xml:"file,attr"`
				Dev      string `xml:"dev,attr"`
				Name     string `xml:"name,attr"`
				Protocol string `xml:"protocol,attr"`
				Pool     string `xml:"pool,attr"`
				Volume   string `xml:"volume,attr"`
			} `xml:"source"`
			BackingStore *struct {
				Source *struct {
					File string `xml:"file,attr"`
				} `xml:"source"`
			} `xml:"backingStore"`
			Target struct {
				Dev string `xml:"dev,attr"`
				Bus string `xml:"bus,attr"`
			} `xml:"target"`
			Boot *struct {
				Order int `xml:"order,attr"`
			} `xml:"boot"`
			Shareable *struct{} `xml:"shareable"`
		} `xml:"disk"`
		Interfaces []struct {
			Type string `xml:"type,attr"`
			MAC  struct {
				Address string `xml:"address,attr"`
			} `xml:"mac"`
			Source struct {
				Network string `xml:"network,attr"`
				Bridge  string `xml:"bridge,attr"`
				Dev     string `xml:"dev,attr"`
			} `xml:"source"`
			Model struct {
				Type string `xml:"type,attr"`
			} `xml:"model"`
			VLAN struct {
				Tags []struct {
					ID string `xml:"id,attr"`
				} `xml:"tag"`
			} `xml:"vlan"`
			Link struct {
				State string `xml:"state,attr"`
			} `xml:"link"`
		} `xml:"interface"`
		TPM      []struct{} `xml:"tpm"`
		HostDevs []struct {
			Type string `xml:"type,attr"`
		} `xml:"hostdev"`
		Serials  []struct{} `xml:"serial"`
		Channels []struct {
			Target struct {
				Name  string `xml:"name,attr"`
				State string `xml:"state,attr"`
			} `xml:"target"`
		} `xml:"channel"`
	} `xml:"devices"`
}

type libvirtRead struct {
	Host     string
	OS       string
	Version  string
	CPUModel string
	CPUs     int
	Sockets  int
	Cores    int
	Threads  int
	Memory   int64
	Domains  []libvirtDomain
	States   map[string]string
	Blocks   map[string]map[string][2]int64 // uuid -> target -> capacity, allocation
	Snaps    map[string][]string
	Pools    map[string]string
	Keys     []string
	Warnings []string
}

func parseLibvirtRead(output string) (*libvirtRead, error) {
	read := &libvirtRead{States: map[string]string{}, Blocks: map[string]map[string][2]int64{}, Snaps: map[string][]string{}, Pools: map[string]string{}}
	node := false
	for _, s := range kvmSections(output) {
		text := strings.TrimSpace(s.Text)
		switch s.Tag {
		case "host":
			read.Host = text
		case "os":
			read.OS = text
		case "version":
			for _, line := range strings.Split(text, "\n") {
				if _, v, ok := strings.Cut(line, ":"); ok && strings.Contains(strings.ToLower(line), "running hypervisor") {
					read.Version = strings.TrimSpace(v)
				}
			}
		case "nodeinfo":
			node = true
			for _, line := range strings.Split(text, "\n") {
				key, value, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				value = strings.TrimSpace(value)
				number, _ := strconv.ParseInt(strings.Fields(value + " 0")[0], 10, 64)
				switch strings.TrimSpace(key) {
				case "CPU model":
					read.CPUModel = value
				case "CPU(s)":
					read.Threads = int(number)
				case "CPU socket(s)":
					read.Sockets = int(number)
				case "Core(s) per socket":
					read.Cores = int(number)
				case "Memory size":
					read.Memory = number * 1024
				}
			}
		case "state":
			if len(s.Args) == 1 {
				read.States[s.Args[0]] = text
			}
		case "xml":
			var domain libvirtDomain
			if err := xml.Unmarshal([]byte(s.Text), &domain); err != nil {
				read.Warnings = append(read.Warnings, "The configuration of a VM could not be read: "+err.Error())
				continue
			}
			read.Domains = append(read.Domains, domain)
		case "blk":
			if len(s.Args) == 2 {
				if read.Blocks[s.Args[0]] == nil {
					read.Blocks[s.Args[0]] = map[string][2]int64{}
				}
				var sizes [2]int64
				for _, line := range strings.Split(text, "\n") {
					key, value, _ := strings.Cut(line, ":")
					n, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
					switch strings.TrimSpace(key) {
					case "Capacity":
						sizes[0] = n
					case "Allocation":
						sizes[1] = n
					}
				}
				read.Blocks[s.Args[0]][s.Args[1]] = sizes
			}
		case "snaps":
			if len(s.Args) == 1 {
				for _, line := range strings.Split(text, "\n") {
					if line = strings.TrimSpace(line); line != "" {
						read.Snaps[s.Args[0]] = append(read.Snaps[s.Args[0]], line)
					}
				}
			}
		case "pools":
			for _, line := range strings.Split(text, "\n") {
				name, dir, _ := strings.Cut(strings.TrimSpace(line), " ")
				if name != "" {
					read.Pools[name] = strings.TrimSpace(dir)
				}
			}
		case "localkeys":
			read.Keys = append(read.Keys, kvmKeyFingerprints(s.Text)...)
		}
	}
	if !node {
		return nil, errors.New("the host did not answer as a libvirt host")
	}
	return read, nil
}

// libvirtDiskPath is the path qemu-nbd opens for a disk and why it cannot
// be read agentless ("" when it can).
func libvirtDiskPath(source struct {
	File     string `xml:"file,attr"`
	Dev      string `xml:"dev,attr"`
	Name     string `xml:"name,attr"`
	Protocol string `xml:"protocol,attr"`
	Pool     string `xml:"pool,attr"`
	Volume   string `xml:"volume,attr"`
}, kind string, pools map[string]string) (string, string) {
	switch {
	case source.File != "":
		return source.File, ""
	case source.Dev != "":
		return source.Dev, ""
	case source.Pool != "" && source.Volume != "":
		if dir := pools[source.Pool]; strings.HasPrefix(dir, "/") {
			return path.Join(dir, source.Volume), ""
		}
		return "", "the disk is a volume of storage pool " + source.Pool + ", which is not a folder"
	case source.Protocol != "":
		return "", "the disk is on " + source.Protocol + " network storage"
	}
	return "", "the disk has no source"
}

func libvirtInventory(server string, read *libvirtRead, now time.Time) *vmInventory {
	host := vmNonEmpty(read.Host, server)
	datacenter := host
	inventory := &vmInventory{Schema: 1, Server: server, ServerType: kvmServerLibvirt, Product: strings.TrimSpace("KVM with libvirt " + read.Version), APIVersion: read.Version, CollectedAt: now.UTC(), Datacenters: []string{datacenter}, Warnings: append([]string{}, read.Warnings...), OSType: read.OS}
	inventory.Hosts = []vmHost{{Name: host, Datacenter: datacenter, CPUModel: read.CPUModel, Sockets: read.Sockets, Cores: read.Sockets * read.Cores, Threads: read.Threads, MemoryBytes: read.Memory, Version: read.Version, ConnectionState: "connected", PowerState: "poweredOn", Reach: server}}
	for name, dir := range read.Pools {
		inventory.Datastores = append(inventory.Datastores, vmDatastore{Name: name, Datacenter: datacenter, Type: "libvirt pool", Accessible: true, URL: dir, Hosts: []string{host}})
	}
	networks := map[string]bool{}
	for _, d := range read.Domains {
		uuid := strings.ToLower(d.UUID)
		vm := vmMachine{Name: d.Name, ID: uuid, InstanceUUID: uuid, BIOSUUID: uuid, Datacenter: datacenter, Host: host, Source: vmSourceKVM, Disks: []vmDisk{}, NICs: []vmNIC{}, Snapshots: []vmSnapshot{}, ConnectedMedia: []string{}, Passthrough: []string{}, GuestDisks: []vmGuestDisk{}}
		state := strings.ToLower(read.States[d.UUID] + read.States[uuid])
		if strings.Contains(state, "running") || strings.Contains(state, "paused") || strings.Contains(state, "blocked") {
			vm.PowerState = "poweredOn"
		} else {
			vm.PowerState = "poweredOff"
		}
		vm.CPUs = d.VCPU
		if d.CPU.Topology.Cores > 0 {
			vm.CoresPerSocket = d.CPU.Topology.Cores
		}
		memory := d.Memory.Value
		switch strings.ToLower(d.Memory.Unit) {
		case "", "kib", "k":
			memory /= 1024
		case "gib", "g":
			memory *= 1024
		case "b", "bytes":
			memory /= 1 << 20
		}
		vm.MemoryMB = memory
		vm.HardwareVersion = d.OS.Type.Machine
		vm.Firmware = "bios"
		if d.OS.Firmware == "efi" || d.OS.Loader.Type == "pflash" || strings.Contains(strings.ToLower(d.OS.Loader.Path), "ovmf") {
			vm.Firmware = "efi"
			vm.SecureBoot = d.OS.Loader.Secure == "yes"
		}
		vm.VTPM = len(d.Devices.TPM) > 0
		osID := strings.ToLower(d.Metadata.LibOSInfo.OS.ID)
		switch {
		case strings.Contains(osID, "win/11"), strings.Contains(osID, "win/2k22"), strings.Contains(osID, "win/2k25"):
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("win11")
		case strings.Contains(osID, "win/10"), strings.Contains(osID, "win/2k16"), strings.Contains(osID, "win/2k19"):
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("win10")
		case strings.Contains(osID, "win/"):
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("win8")
		case osID != "":
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("l26")
		default:
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("")
		}
		for _, channel := range d.Devices.Channels {
			if channel.Target.Name == "org.qemu.guest_agent.0" {
				vm.ToolsStatus = "qemu-guest-agent"
				vm.ToolsRunning = channel.Target.State == "connected"
			}
		}
		bootFirst := len(d.OS.Boot) > 0 && d.OS.Boot[0].Dev == "hd"
		for i, disk := range d.Devices.Disks {
			if disk.Device == "cdrom" || disk.Device == "floppy" {
				if disk.Source.File != "" {
					vm.MediaImages = append(vm.MediaImages, disk.Source.File)
					vm.ConnectedMedia = append(vm.ConnectedMedia, disk.Source.File)
				}
				continue
			}
			if disk.Device != "disk" && disk.Device != "" {
				continue
			}
			file, why := libvirtDiskPath(disk.Source, disk.Type, read.Pools)
			sizes := read.Blocks[d.UUID][disk.Target.Dev]
			if sizes == [2]int64{} {
				sizes = read.Blocks[uuid][disk.Target.Dev]
			}
			item := vmDisk{Label: disk.Target.Dev, Controller: disk.Target.Bus, Unit: i, CapacityBytes: sizes[0], File: file, Datastore: path.Dir(file), Provisioning: "thin", Mode: "persistent", Format: vmNonEmpty(disk.Driver.Type, "raw")}
			if file == "" {
				item.File = vmNonEmpty(disk.Source.Name, disk.Source.Volume)
				item.Datastore = vmNonEmpty(disk.Source.Pool, disk.Source.Protocol)
			}
			for name, dir := range read.Pools {
				if dir != "" && strings.HasPrefix(file, strings.TrimSuffix(dir, "/")+"/") {
					item.Datastore = name
				}
			}
			if why != "" {
				item.NoSnapshot = why
			}
			if disk.Shareable != nil {
				item.Sharing = "sharingMultiWriter"
			}
			if disk.BackingStore != nil && disk.BackingStore.Source != nil && disk.BackingStore.Source.File != "" {
				item.ParentPath = disk.BackingStore.Source.File
			}
			item.BootCandidate = (disk.Boot != nil && disk.Boot.Order == 1) || (bootFirst && len(vm.Disks) == 0)
			vm.UsedBytes += sizes[1]
			vm.Disks = append(vm.Disks, item)
		}
		for i, nic := range d.Devices.Interfaces {
			name, sw := "", ""
			switch {
			case nic.Source.Network != "":
				name, sw = nic.Source.Network, nic.Source.Network
			case nic.Source.Bridge != "":
				name, sw = nic.Source.Bridge, nic.Source.Bridge
			case nic.Source.Dev != "":
				name, sw = nic.Source.Dev+" (direct)", nic.Source.Dev
			}
			vlan := ""
			if len(nic.VLAN.Tags) == 1 {
				vlan = nic.VLAN.Tags[0].ID
				name += " VLAN " + vlan
			}
			kvmNetworkFor(inventory, networks, name, "libvirt "+vmNonEmpty(nic.Type, "network"), sw, vlan)
			vm.NICs = append(vm.NICs, vmNIC{Label: fmt.Sprintf("net%d", i), AdapterType: vmNonEmpty(nic.Model.Type, "virtio"), Network: name, MAC: strings.ToLower(nic.MAC.Address), ManualMAC: true, Connected: nic.Link.State != "down" && vm.PowerState == "poweredOn", NotConnecting: nic.Link.State == "down", IPAddresses: []string{}})
		}
		for _, dev := range d.Devices.HostDevs {
			if dev.Type == "usb" {
				vm.USBDevices++
			} else {
				vm.Passthrough = append(vm.Passthrough, "host "+vmNonEmpty(dev.Type, "device"))
			}
		}
		vm.SerialPorts = len(d.Devices.Serials)
		for _, name := range read.Snaps[d.UUID] {
			vm.Snapshots = append(vm.Snapshots, vmSnapshot{Name: name})
		}
		inventory.VMs = append(inventory.VMs, vm)
	}
	kvmFinishInventory(inventory)
	return inventory
}

// libvirt copy commands.

func libvirtStateCommand(uuid string) (string, error) {
	if !kvmUUIDPattern.MatchString(uuid) {
		return "", errors.New("the VM ID is not a libvirt UUID")
	}
	return `echo "@@state"; ` + kvmVirsh + ` domstate ` + uuid + `; echo "@@disks"; ` + kvmVirsh + ` domblklist ` + uuid + ` --details; echo "@@xml"; ` + kvmVirsh + ` dumpxml ` + uuid, nil
}

// libvirtOverlayPath is where a round's snapshot writes: beside a file disk,
// or in libvirt's image folder for a block device.
func libvirtOverlayPath(uuid, target, source string) string {
	if strings.HasPrefix(source, "/dev/") || source == "" {
		return "/var/lib/libvirt/images/" + uuid + "-" + target + kvmOverlaySuffix
	}
	return strings.TrimSuffix(source, path.Ext(source)) + kvmOverlaySuffix
}

// libvirtSnapshotCommand freezes the listed disks with an external
// disk-only snapshot: the VM writes to a new overlay from now on, so the
// disks themselves hold this moment and can be read. Other disks and drives
// are left out. Quiesce asks the guest agent to flush first.
func libvirtSnapshotCommand(uuid string, disks map[string]string, others []string, quiesce bool) (string, error) {
	if !kvmUUIDPattern.MatchString(uuid) {
		return "", errors.New("the VM ID is not a libvirt UUID")
	}
	command := kvmVirsh + " snapshot-create-as " + uuid + " " + kvmSnapshotName + " --disk-only --atomic --no-metadata"
	if quiesce {
		command += " --quiesce"
	}
	targets := make([]string, 0, len(disks))
	for target := range disks {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	for _, target := range targets {
		if !kvmTargetPattern.MatchString(target) || !kvmSafePath(disks[target]) || strings.ContainsAny(disks[target], ",") {
			return "", fmt.Errorf("the disk %s cannot be snapshotted safely", target)
		}
		command += " --diskspec " + kvmQuote(target+",snapshot=external,file="+disks[target])
	}
	for _, target := range others {
		if !kvmTargetPattern.MatchString(target) {
			return "", fmt.Errorf("the drive %s cannot be named safely", target)
		}
		command += " --diskspec " + kvmQuote(target+",snapshot=no")
	}
	return command, nil
}

// libvirtCommitCommand merges the overlay back into the disk and makes the
// disk active again, then removes the overlay once libvirt no longer uses
// it.
func libvirtCommitCommand(uuid, target, overlay string) (string, error) {
	if !kvmUUIDPattern.MatchString(uuid) || !kvmTargetPattern.MatchString(target) || !strings.HasSuffix(overlay, kvmOverlaySuffix) || !kvmSafePath(overlay) {
		return "", errors.New("the overlay cannot be merged safely")
	}
	return kvmVirsh + " blockcommit " + uuid + " " + target + " --active --shallow --pivot --wait && " +
		"! " + kvmVirsh + " domblklist " + uuid + " | grep -qF " + kvmQuote(overlay) + " && rm -f " + kvmQuote(overlay), nil
}

func libvirtShutdownCommand(uuid string) string {
	return kvmVirsh + " shutdown " + uuid + " --mode acpi,agent 2>/dev/null || " + kvmVirsh + " shutdown " + uuid
}

func libvirtStartCommand(uuid string) string { return kvmVirsh + " start " + uuid }

// libvirtDestroyCommand turns a domain off at once; its definition and
// disks stay.
func libvirtDestroyCommand(uuid string) string { return kvmVirsh + " destroy " + uuid }

func libvirtPowerState(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	if strings.Contains(text, "shut off") || strings.Contains(text, "crashed") || text == "" {
		return "poweredOff"
	}
	return "poweredOn"
}

// libvirtBlockList reads domblklist --details into target, kind and
// source (device "disk" only) and the other drives.
func libvirtBlockList(text string) (map[string]string, []string) {
	disks, others := map[string]string{}, []string{}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] == "Type" || strings.HasPrefix(fields[0], "-") {
			continue
		}
		if fields[1] == "disk" {
			disks[fields[2]] = strings.Join(fields[3:], " ")
		} else {
			others = append(others, fields[2])
		}
	}
	return disks, others
}
