//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"strings"
)

// CopySpace reads the free space where the cutover of a plan's VM writes:
// the folder of its copies and, when it is on another volume, the folder of
// the new VM's own files. On another host it reads through the
// administrative share the copies are written to.
func (t *mbHostTarget) CopySpace(ctx context.Context, plan *mbPlan, vm *mbVM) ([]mbSpace, error) {
	_, m, err := t.machine(plan, vm)
	if err != nil {
		return nil, err
	}
	m, _ = mbSized(m, vm.Size)
	memory := int64(m.MemoryMB)
	// Kept from the old host: 2 turns the VM off and 4 shuts it down, and
	// neither keeps a file of the memory's size.
	if m.Kept != nil && (m.Kept.StopAction == 2 || m.Kept.StopAction == 4) {
		memory = 0
	}
	copies, files, reachCopies, reachFiles, on := "", plan.Settings.VMFolder, "", "", ""
	system, reachSystem := "", ""
	if mbRemote(plan) {
		hv, err := t.remoteHV(plan)
		if err != nil {
			return nil, err
		}
		node, copyLocal, vmLocal, copyAdmin, err := t.remotePlace(plan, vm, hv.info, false)
		if err != nil {
			return nil, err
		}
		closeIPC, err := replConnectIPCShared(node, hv.user, hv.password)
		if err != nil {
			return nil, err
		}
		defer closeIPC()
		if vmLocal == "" {
			vmLocal = hv.info.VMPath
		}
		copies, files, reachCopies, on = copyLocal, vmLocal, copyAdmin, " on "+node
		if files != "" {
			reachFiles, _ = hvRemoteReadPath(node, files)
		}
		if system = mbSystemRoot(hv.info.SystemDrive); system != "" {
			reachSystem, _ = hvRemoteReadPath(node, system)
		}
	} else {
		copies = t.copyFolder(plan, vm)
		if files == "" {
			// Without a folder of its own the VM's files, and the file of its
			// memory, go to the host's default folder.
			_, _, files = vmHostDefaultFolders()
		}
		reachCopies, reachFiles = copies, files
		system = mbSystemRoot(os.Getenv("SystemDrive"))
		reachSystem = system
	}
	free, total, ok := vmFreeSpace(reachCopies)
	if !ok {
		return nil, errors.New("the free space of " + copies + on + " could not be read")
	}
	first := mbSpace{Where: copies + on, Free: free, Total: total, Copies: true}
	if files == "" {
		files = "the default folder of new VMs"
	}
	// The system drive counts too when none of the VM's folders is on it.
	last := []mbSpace{}
	if system != "" && !mbSameVolume(system, copies) && !mbSameVolume(system, files) {
		sysFree, sysTotal, ok := vmFreeSpace(reachSystem)
		last = append(last, mbSpace{Where: system + on, Free: sysFree, Total: sysTotal, System: true, Unread: reachSystem == "" || !ok})
	}
	if reachFiles == "" {
		return append([]mbSpace{first, {Where: files + on, MemoryMB: memory, Unread: true}}, last...), nil
	}
	vmFree, vmTotal, ok := vmFreeSpace(reachFiles)
	if !ok {
		return append([]mbSpace{first, {Where: files + on, MemoryMB: memory, Unread: true}}, last...), nil
	}
	if mbSameVolume(copies, files) && vmTotal == total {
		first.MemoryMB = memory
		return append([]mbSpace{first}, last...), nil
	}
	return append([]mbSpace{first, {Where: files + on, Free: vmFree, Total: vmTotal, MemoryMB: memory}}, last...), nil
}

// mbSystemRoot is a system drive as a folder, C:\, or "".
func mbSystemRoot(drive string) string {
	drive = strings.TrimRight(strings.TrimSpace(drive), `\`)
	if len(drive) != 2 || drive[1] != ':' {
		return ""
	}
	return strings.ToUpper(drive) + `\`
}

// mbSameVolume compares the drive and, on a cluster, the shared volume.
func mbSameVolume(a, b string) bool {
	root := func(path string) string {
		parts := strings.Split(strings.ToLower(hvCleanWinPath(path)), `\`)
		if len(parts) > 2 && parts[1] == "clusterstorage" {
			return strings.Join(parts[:3], `\`)
		}
		return parts[0]
	}
	return root(a) == root(b)
}
