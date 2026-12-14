package main

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Nutanix AHV (Prism Central v3) and Scale HyperCore (REST v1) as migration
// sources. Both are read with GET and list requests only. Their VMs move
// with the in-guest agent (Replicate servers): neither API reads a running
// VM's disk without making an image or an export on the platform first.

func vmAnyString(value any, path ...string) string {
	current := value
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	switch v := current.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func vmAnyNumber(value any, path ...string) int64 {
	n, _ := strconv.ParseFloat(vmAnyString(value, path...), 64)
	return int64(n)
}

func vmAnyList(value any, path ...string) []any {
	current := value
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}
	list, _ := current.([]any)
	return list
}

// nutanixSourceInventory reads every VM, host and cluster Prism Central
// lists.
func nutanixSourceInventory(ctx context.Context, client *vmNutanix, server string, now time.Time) (*vmInventory, error) {
	list := func(kind string) ([]map[string]any, error) {
		out := []map[string]any{}
		offset := 0
		for page := 0; page < 200; page++ {
			var answer struct {
				Entities []map[string]any `json:"entities"`
				Metadata map[string]any   `json:"metadata"`
			}
			body := map[string]any{"kind": kind, "length": 250, "offset": offset}
			if err := client.http.do(ctx, http.MethodPost, "/"+kind+"s/list", nil, body, "", 0, &answer); err != nil {
				return nil, err
			}
			out = append(out, answer.Entities...)
			total := int(vmAnyNumber(answer.Metadata, "total_matches"))
			offset += len(answer.Entities)
			if len(answer.Entities) == 0 || offset >= total {
				break
			}
		}
		return out, nil
	}
	inventory := &vmInventory{Schema: 1, Server: server, ServerType: kvmServerNutanix, Product: "Nutanix Prism Central (v3 API)", CollectedAt: now.UTC(), Warnings: []string{}}
	clusters, err := list("cluster")
	if err != nil {
		return nil, err
	}
	for _, c := range clusters {
		name := vmAnyString(c, "status", "name")
		if name == "" || strings.EqualFold(name, "Unnamed") || vmAnyString(c, "status", "resources", "config", "service_list") == "PRISM_CENTRAL" {
			continue
		}
		inventory.Datacenters = append(inventory.Datacenters, name)
		inventory.Clusters = append(inventory.Clusters, vmCluster{Name: name, Datacenter: name})
	}
	if hosts, err := list("host"); err == nil {
		for _, h := range hosts {
			cluster := vmAnyString(h, "status", "cluster_reference", "name")
			host := vmHost{Name: vmNonEmpty(vmAnyString(h, "status", "name"), vmAnyString(h, "metadata", "uuid")), Datacenter: cluster, Cluster: cluster, CPUModel: vmAnyString(h, "status", "resources", "cpu_model"), Sockets: int(vmAnyNumber(h, "status", "resources", "num_cpu_sockets")), Cores: int(vmAnyNumber(h, "status", "resources", "num_cpu_cores")), MemoryBytes: vmAnyNumber(h, "status", "resources", "memory_capacity_mib") << 20, Version: vmAnyString(h, "status", "resources", "hypervisor", "hypervisor_full_name"), ConnectionState: "connected", PowerState: "poweredOn"}
			if ip := vmAnyString(h, "status", "resources", "hypervisor", "ip"); ip != "" {
				host.Addresses = []string{ip}
			}
			inventory.Hosts = append(inventory.Hosts, host)
			for i := range inventory.Clusters {
				if inventory.Clusters[i].Name == cluster {
					inventory.Clusters[i].Hosts++
					inventory.Clusters[i].CPUCores += host.Cores
					inventory.Clusters[i].MemoryBytes += host.MemoryBytes
				}
			}
		}
	} else {
		inventory.Warnings = append(inventory.Warnings, "The hosts could not be listed: "+err.Error())
	}
	vms, err := list("vm")
	if err != nil {
		return nil, err
	}
	networks := map[string]bool{}
	for _, v := range vms {
		resources := map[string]any{}
		if r, ok := v["status"].(map[string]any); ok {
			resources, _ = r["resources"].(map[string]any)
		}
		if resources == nil {
			if s, ok := v["spec"].(map[string]any); ok {
				resources, _ = s["resources"].(map[string]any)
			}
		}
		cluster := vmAnyString(v, "status", "cluster_reference", "name")
		vm := vmMachine{Name: vmAnyString(v, "status", "name"), ID: vmAnyString(v, "metadata", "uuid"), Datacenter: cluster, Cluster: cluster, Host: vmAnyString(resources, "host_reference", "name"), Source: vmSourceNutanix, Disks: []vmDisk{}, NICs: []vmNIC{}, Snapshots: []vmSnapshot{}, ConnectedMedia: []string{}, Passthrough: []string{}, GuestDisks: []vmGuestDisk{}}
		vm.InstanceUUID, vm.BIOSUUID = vm.ID, vm.ID
		if vmAnyString(resources, "power_state") == "ON" {
			vm.PowerState = "poweredOn"
		} else {
			vm.PowerState = "poweredOff"
		}
		sockets, per := vmAnyNumber(resources, "num_sockets"), vmAnyNumber(resources, "num_vcpus_per_socket")
		if per < 1 {
			per = 1
		}
		vm.CPUs, vm.CoresPerSocket = int(sockets*per), int(per)
		vm.MemoryMB = vmAnyNumber(resources, "memory_size_mib")
		vm.Firmware = "bios"
		switch vmAnyString(resources, "boot_config", "boot_type") {
		case "UEFI":
			vm.Firmware = "efi"
		case "SECURE_BOOT":
			vm.Firmware, vm.SecureBoot = "efi", true
		}
		vm.VTPM = vmAnyString(resources, "vtpm_config", "vtpm_enabled") == "true"
		guest := strings.ToLower(vmAnyString(resources, "guest_tools", "nutanix_guest_tools", "guest_os_version") + " " + vmAnyString(v, "spec", "description"))
		switch {
		case strings.Contains(guest, "windows"):
			vm.GuestID, vm.GuestOS = "windows9Server64Guest", "Microsoft Windows"
		case strings.Contains(guest, "linux"):
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("l26")
		default:
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("")
		}
		if state := vmAnyString(resources, "guest_tools", "nutanix_guest_tools", "state"); state != "" {
			vm.ToolsStatus, vm.ToolsRunning = "nutanix-guest-tools", state == "ENABLED"
		}
		for i, d := range vmAnyList(resources, "disk_list") {
			kind := vmAnyString(d, "device_properties", "device_type")
			bus := strings.ToLower(vmAnyString(d, "device_properties", "disk_address", "adapter_type"))
			if kind == "CDROM" {
				if ref := vmAnyString(d, "data_source_reference", "name"); ref != "" {
					vm.ConnectedMedia = append(vm.ConnectedMedia, ref)
				}
				continue
			}
			size := vmAnyNumber(d, "disk_size_bytes")
			if size == 0 {
				size = vmAnyNumber(d, "disk_size_mib") << 20
			}
			vm.Disks = append(vm.Disks, vmDisk{Label: fmt.Sprintf("%s.%d", vmNonEmpty(bus, "scsi"), vmAnyNumber(d, "device_properties", "disk_address", "device_index")), Controller: bus, Unit: i, CapacityBytes: size, Datastore: vmAnyString(d, "storage_config", "storage_container_reference", "name"), File: vmAnyString(d, "uuid"), Provisioning: "thin", Mode: "persistent", BootCandidate: len(vm.Disks) == 0})
		}
		for i, n := range vmAnyList(resources, "nic_list") {
			network := vmAnyString(n, "subnet_reference", "name")
			vlan := ""
			kvmNetworkFor(inventory, networks, network, "Nutanix subnet", network, vlan)
			nic := vmNIC{Label: fmt.Sprintf("NIC %d", i+1), AdapterType: strings.ToLower(vmNonEmpty(vmAnyString(n, "model"), "virtio")), Network: network, MAC: strings.ToLower(vmAnyString(n, "mac_address")), ManualMAC: true, Connected: vmAnyString(n, "is_connected") != "false" && vm.PowerState == "poweredOn", IPAddresses: []string{}}
			for _, ip := range vmAnyList(n, "ip_endpoint_list") {
				if address := vmAnyString(ip, "ip"); address != "" {
					nic.IPAddresses = append(nic.IPAddresses, address)
				}
			}
			if len(nic.IPAddresses) > 0 && vm.IPAddress == "" {
				vm.IPAddress = nic.IPAddresses[0]
			}
			vm.NICs = append(vm.NICs, nic)
		}
		if vm.ID == "" || vm.Name == "" {
			continue
		}
		inventory.VMs = append(inventory.VMs, vm)
	}
	kvmFinishInventory(inventory)
	return inventory, nil
}

// hyperCoreSourceInventory reads a HyperCore cluster's nodes and VMs.
func hyperCoreSourceInventory(ctx context.Context, client *vmHyperCore, server string, now time.Time) (*vmInventory, error) {
	version, _ := client.clusterVersion(ctx)
	var clusters []map[string]any
	client.http.do(ctx, http.MethodGet, "/Cluster", nil, nil, "", 0, &clusters)
	name := server
	if len(clusters) > 0 {
		name = vmNonEmpty(vmAnyString(clusters[0], "clusterName"), server)
	}
	inventory := &vmInventory{Schema: 1, Server: server, ServerType: kvmServerHyperCore, Product: strings.TrimSpace("Scale Computing HyperCore " + version), APIVersion: version, CollectedAt: now.UTC(), Datacenters: []string{name}, Clusters: []vmCluster{{Name: name, Datacenter: name}}, Warnings: []string{}}
	var nodes []map[string]any
	if err := client.http.do(ctx, http.MethodGet, "/Node", nil, nil, "", 0, &nodes); err != nil {
		inventory.Warnings = append(inventory.Warnings, "The nodes could not be listed: "+err.Error())
	}
	nodeNames := map[string]string{}
	for _, n := range nodes {
		ip := vmAnyString(n, "lanIP")
		host := vmHost{Name: vmNonEmpty(ip, vmAnyString(n, "uuid")), Datacenter: name, Cluster: name, Threads: int(vmAnyNumber(n, "numThreads")), Cores: int(vmAnyNumber(n, "numCores")), Sockets: int(vmAnyNumber(n, "numCPUs")), MemoryBytes: vmAnyNumber(n, "memSize"), Version: version, ConnectionState: "connected", PowerState: "poweredOn"}
		if ip != "" {
			host.Addresses = []string{ip}
		}
		nodeNames[vmAnyString(n, "uuid")] = host.Name
		inventory.Hosts = append(inventory.Hosts, host)
		inventory.Clusters[0].Hosts++
		inventory.Clusters[0].CPUCores += host.Cores
		inventory.Clusters[0].MemoryBytes += host.MemoryBytes
	}
	var domains []map[string]any
	if err := client.http.do(ctx, http.MethodGet, "/VirDomain", nil, nil, "", 0, &domains); err != nil {
		return nil, err
	}
	networks := map[string]bool{}
	for _, d := range domains {
		vm := vmMachine{Name: vmAnyString(d, "name"), ID: vmAnyString(d, "uuid"), Datacenter: name, Cluster: name, Host: nodeNames[vmAnyString(d, "nodeUUID")], Source: vmSourceHyperCore, Disks: []vmDisk{}, NICs: []vmNIC{}, Snapshots: []vmSnapshot{}, ConnectedMedia: []string{}, Passthrough: []string{}, GuestDisks: []vmGuestDisk{}}
		vm.InstanceUUID, vm.BIOSUUID = vm.ID, vm.ID
		if vmAnyString(d, "state") == "RUNNING" {
			vm.PowerState = "poweredOn"
		} else {
			vm.PowerState = "poweredOff"
		}
		vm.CPUs = int(vmAnyNumber(d, "numVCPU"))
		vm.MemoryMB = vmAnyNumber(d, "mem") >> 20
		machine := strings.ToLower(vmAnyString(d, "machineType"))
		vm.HardwareVersion = machine
		vm.Firmware = "bios"
		if strings.Contains(machine, "uefi") || strings.Contains(machine, "tpm") {
			vm.Firmware = "efi"
		}
		os := strings.ToLower(vmAnyString(d, "operatingSystem"))
		if strings.Contains(os, "windows") {
			vm.GuestID, vm.GuestOS = "windows9Server64Guest", "Microsoft Windows"
		} else {
			vm.GuestID, vm.GuestOS = kvmGuestFromOSType("l26")
		}
		if snaps := vmAnyList(d, "snapUUIDs"); len(snaps) > 0 {
			for i := range snaps {
				vm.Snapshots = append(vm.Snapshots, vmSnapshot{Name: fmt.Sprintf("Snapshot %d", i+1)})
			}
		}
		for i, b := range vmAnyList(d, "blockDevs") {
			kind := vmAnyString(b, "type")
			switch {
			case strings.Contains(kind, "CDROM"):
				if p := vmAnyString(b, "path"); p != "" {
					vm.ConnectedMedia = append(vm.ConnectedMedia, p)
				}
				continue
			case kind == "VTPM":
				vm.VTPM = true
				continue
			case kind == "NVRAM":
				vm.Firmware = "efi"
				continue
			}
			vm.Disks = append(vm.Disks, vmDisk{Label: fmt.Sprintf("%s %d", strings.ToLower(strings.TrimSuffix(kind, "_DISK")), vmAnyNumber(b, "slot")), Controller: strings.ToLower(kind), Unit: i, CapacityBytes: vmAnyNumber(b, "capacity"), File: vmAnyString(b, "uuid"), Datastore: name, Provisioning: "thin", Mode: "persistent", BootCandidate: len(vm.Disks) == 0})
			vm.UsedBytes += vmAnyNumber(b, "allocation")
		}
		for i, n := range vmAnyList(d, "netDevs") {
			vlan := strconv.FormatInt(vmAnyNumber(n, "vlan"), 10)
			network := "VLAN " + vlan
			kvmNetworkFor(inventory, networks, network, "HyperCore VLAN", name, vlan)
			nic := vmNIC{Label: fmt.Sprintf("NIC %d", i+1), AdapterType: strings.ToLower(vmAnyString(n, "type")), Network: network, MAC: strings.ToLower(vmAnyString(n, "macAddress")), ManualMAC: true, Connected: vmAnyString(n, "connected") == "true" && vm.PowerState == "poweredOn", IPAddresses: []string{}}
			for _, ip := range vmAnyList(n, "ipv4Addresses") {
				if s, ok := ip.(string); ok && s != "" {
					nic.IPAddresses = append(nic.IPAddresses, s)
				}
			}
			vm.NICs = append(vm.NICs, nic)
		}
		if vm.ID == "" {
			continue
		}
		inventory.VMs = append(inventory.VMs, vm)
	}
	kvmFinishInventory(inventory)
	return inventory, nil
}
