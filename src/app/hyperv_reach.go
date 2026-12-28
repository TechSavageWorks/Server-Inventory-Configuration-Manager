package main

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"sort"
	"strings"
	"time"
)

// A Hyper-V VM's disks on another host are read over that host's
// administrative shares, so file sharing (TCP 445) has to answer there.
// Rule 500: this is checked before a plan is made and before each round, and
// says what to do instead of Windows' "The network path was not found".

// hypervReachHost is one old Hyper-V host, as Review shows it.
type hypervReachHost struct {
	Host  string   `json:"host"`
	VMs   []string `json:"vms"`
	Error string   `json:"error,omitempty"`
}

var (
	hypervDial445 = func(host string) error {
		connection, err := net.DialTimeout("tcp", net.JoinHostPort(host, "445"), 5*time.Second)
		if err == nil {
			connection.Close()
		}
		return err
	}
	hypervStatDisk = func(path string) error {
		_, err := os.Stat(path)
		return err
	}
)

// hypervReachError says why the host's disk files cannot be read, or "". A
// disk that is not found is no fault here: a checkpoint may have renamed it.
func hypervReachError(host, disk string) string {
	if why := hypervShareError(host, "read the VMs' disks"); why != "" {
		return why
	}
	if disk == "" {
		return ""
	}
	if err := hypervStatDisk(disk); errors.Is(err, fs.ErrPermission) {
		return host + " refused this Windows account access to the VMs' disks. Run this application with an account that is an administrator on " + host + ", then check again."
	}
	return ""
}

// hypervTargetError says why the copies cannot be written to the new host.
func hypervTargetError(host string) string { return hypervShareError(host, "write the copied disks") }

// hypervShareFault names the closed port instead of a refused connection's own words.
func hypervShareFault(host string, err error) error {
	if why := hypervTargetError(host); why != "" {
		return errors.New(why)
	}
	return err
}

func hypervShareError(host, use string) string {
	if err := hypervDial445(host); err != nil {
		var dns *net.DNSError
		if errors.As(err, &dns) {
			return "The name " + host + " was not found. Check the name and DNS on this computer, then check again."
		}
		return host + " does not answer on file sharing (TCP port 445), which the copy uses to " + use + ". On " + host + ", allow \"File and Printer Sharing (SMB-In)\" in Windows Firewall, and allow TCP 445 on any firewall between the two computers. Then check again."
	}
	return ""
}

// hypervSourceHostsWith checks each remote host of the chosen Hyper-V VMs once.
func hypervSourceHostsWith(inventory *vmInventory, vms []vmMachine, local func(string) bool) []hypervReachHost {
	byHost := map[string]*hypervReachHost{}
	disks := map[string]string{}
	for _, vm := range vms {
		if vm.Source != vmSourceHyperV {
			continue
		}
		host := hypervHostOf(inventory, vm)
		if host == "" || local(host) {
			continue
		}
		key, remote := strings.ToLower(host), false
		for _, disk := range vm.Disks {
			path := hypervReachablePath(disk.File, host, false)
			// A disk on a file server's own share is not read through the host.
			if !strings.HasPrefix(strings.ToLower(path), `\\`+key+`\`) {
				continue
			}
			remote = true
			if disks[key] == "" {
				disks[key] = path
			}
		}
		if !remote {
			continue
		}
		if byHost[key] == nil {
			byHost[key] = &hypervReachHost{Host: host}
		}
		byHost[key].VMs = append(byHost[key].VMs, vm.Name)
	}
	list := make([]hypervReachHost, 0, len(byHost))
	done := make(chan struct{}, len(byHost))
	for key, entry := range byHost {
		go func(entry *hypervReachHost, disk string) {
			entry.Error = hypervReachError(entry.Host, disk)
			done <- struct{}{}
		}(entry, disks[key])
	}
	for range byHost {
		<-done
	}
	for _, entry := range byHost {
		list = append(list, *entry)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Host < list[j].Host })
	return list
}
