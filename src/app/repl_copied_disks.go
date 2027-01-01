package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Rule 693: Windows can leave the data disks of a new server offline (its
// policy for disks it hasn't seen before). The drives and the shares on them
// are then missing, and nothing says so. The agent in the moved server knows
// the disks of its job by their partition tables and brings those online.

// replAttachedDisk is a disk of this computer, online or not.
type replAttachedDisk struct {
	Number   int
	Identity string // as vmReadDiskIdentity writes it
	Size     int64
	Offline  bool
}

type replDiskOnliner interface {
	AttachedDisks() []replAttachedDisk
	DiskOnline(number int) error
}

// replCopiedOffline picks the offline disks that are a copy of one of the
// job's disks. A disk whose twin is attached too is left alone: bringing
// both online would make Windows change one of them.
func replCopiedOffline(want map[string]bool, disks []replAttachedDisk) (bring, twins []replAttachedDisk) {
	count := map[string]int{}
	for _, d := range disks {
		if id, ok := vmCleanDiskIdentity(d.Identity); ok {
			count[id]++
		}
	}
	for _, d := range disks {
		id, ok := vmCleanDiskIdentity(d.Identity)
		if !ok || !d.Offline || !want[id] {
			continue
		}
		if count[id] > 1 {
			twins = append(twins, d)
		} else {
			bring = append(bring, d)
		}
	}
	return bring, twins
}

// copiedDisksOnline runs once, at the first start of a server from a copy.
func (a *replAgent) copiedDisksOnline() {
	platform, ok := a.platform.(replDiskOnliner)
	if !ok || len(a.fromCopy) == 0 {
		return
	}
	want := map[string]bool{}
	var job *replJob
	a.mu.Lock()
	for _, id := range a.fromCopy {
		j := a.jobs[id]
		if j == nil {
			continue
		}
		for _, d := range j.status.Disks {
			if clean, ok := vmCleanDiskIdentity(d.Identity); ok {
				want[clean] = true
				job = j
			}
		}
	}
	a.mu.Unlock()
	if job == nil {
		return
	}
	bring, twins := replCopiedOffline(want, platform.AttachedDisks())
	var done, failed []string
	for _, d := range bring {
		name := fmt.Sprintf("disk %d (%s)", d.Number, vmFormatBytes(d.Size))
		err := platform.DiskOnline(d.Number)
		for try := 0; err != nil && try < 3; try++ {
			time.Sleep(a.diskWait)
			err = platform.DiskOnline(d.Number)
		}
		if err != nil {
			failed = append(failed, name+": "+err.Error())
		} else {
			done = append(done, name)
		}
	}
	for _, d := range twins {
		failed = append(failed, fmt.Sprintf("disk %d (%s): %s", d.Number, vmFormatBytes(d.Size), errCopiedDiskTwin))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(done) > 0 {
		a.logLocked(job, "Windows had left data disks of this server offline. They are online now: %s.", strings.Join(done, ", "))
	}
	if len(failed) > 0 {
		text := "Windows left data disks of this server offline, so their drives and file shares are missing: " + strings.Join(failed, "; ") + ". On this server, open Disk Management, right-click the disk and choose Online."
		a.alertLocked(job, "error", "disk-offline", text)
		a.saveLocked()
	}
}

var errCopiedDiskTwin = errors.New("another disk with the same identity is attached; remove that one first")
