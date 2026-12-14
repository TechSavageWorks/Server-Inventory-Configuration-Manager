package main

import (
	"fmt"
	"strings"
)

// Disks that come and go (rule 196). A server's disk list changes while a
// job runs: a USB drive is unplugged, a disk is detached, or after a restart
// Windows numbers its disks (Linux names them) differently. A round checks
// the job's disks against the agent's own list first and leaves out a disk
// that is not attached or whose number now belongs to a different disk,
// with a plain reason, instead of failing or copying the wrong disk into an
// existing copy. A cutover never leaves a disk out.

// replWindowsBusNames are STORAGE_BUS_TYPE values (winioctl.h).
var replWindowsBusNames = map[uint32]string{
	1: "SCSI", 2: "ATAPI", 3: "ATA", 4: "FireWire", 5: "SSA", 6: "Fibre Channel",
	7: "USB", 8: "RAID", 9: "iSCSI", 10: "SAS", 11: "SATA", 12: "SD", 13: "MMC",
	14: "Virtual", 15: "File-backed virtual", 16: "Storage Spaces", 17: "NVMe",
	18: "SCM", 19: "UFS",
}

// replWindowsBusName names a STORAGE_BUS_TYPE, "" when unknown.
func replWindowsBusName(code uint32) string { return replWindowsBusNames[code] }

// replRemovableBus reports whether a bus is one disks are unplugged from.
func replRemovableBus(bus string) bool {
	switch bus {
	case "USB", "FireWire", "SD", "MMC":
		return true
	}
	return false
}

// replDiskAbsence says why a job's disk is left out of a round.
type replDiskAbsence struct {
	Source string
	Reason string
}

// replSameDisk reports whether the listed disk is the one the job recorded.
// A serial number decides when both have one; otherwise the size does, so
// a disk that grew needs the job saved again (Refresh in the job editor).
func replSameDisk(want replDiskMap, have replDiskInfo, copied int64) (bool, string) {
	serial := strings.TrimSpace(want.Serial)
	if serial != "" && strings.TrimSpace(have.Serial) != "" {
		if !strings.EqualFold(serial, strings.TrimSpace(have.Serial)) {
			return false, fmt.Sprintf("serial number %s, the job's disk had %s", strings.TrimSpace(have.Serial), serial)
		}
		return true, ""
	}
	size := want.Size
	if size == 0 {
		size = copied
	}
	if size > 0 && have.Size != size {
		return false, fmt.Sprintf("%s, the job's disk was %s", vmFormatBytes(have.Size), vmFormatBytes(size))
	}
	return true, ""
}

// replDiskPresence checks the job's disks against the agent's list. copied
// holds each source's size from its last copy, for jobs saved before disks
// carried their size.
func replDiskPresence(disks []replDiskInfo, spec []replDiskMap, copied map[string]int64) []replDiskAbsence {
	listed := map[string]replDiskInfo{}
	for _, disk := range disks {
		listed[disk.ID] = disk
	}
	out := []replDiskAbsence{}
	for _, want := range spec {
		have, ok := listed[want.Source]
		if !ok {
			out = append(out, replDiskAbsence{Source: want.Source, Reason: fmt.Sprintf("Disk %s is not attached to this server now (unplugged or removed), so it was left out. Plug it in again, or open Change and save the job without it.", want.Source)})
			continue
		}
		if same, why := replSameDisk(want, have, copied[want.Source]); !same {
			out = append(out, replDiskAbsence{Source: want.Source, Reason: fmt.Sprintf("Disk %s is now a different disk (%s), so it was left out to keep its copy safe. Open Change, choose Refresh disks and save the job.", want.Source, why)})
		}
	}
	return out
}

// replFillDiskIdentity records each disk's size and serial number from the
// agent's list when a job is saved, and refuses a disk the list does not
// have, or whose number now belongs to a different disk. previous is the
// job as it was saved before (nil for a new job).
func replFillDiskIdentity(spec *replJobSpec, previous *replJobSpec, disks []replDiskInfo) error {
	listed := map[string]replDiskInfo{}
	for _, disk := range disks {
		listed[disk.ID] = disk
	}
	before := map[string]replDiskMap{}
	if previous != nil {
		for _, disk := range previous.Disks {
			before[disk.Source] = disk
		}
	}
	for i, disk := range spec.Disks {
		have, ok := listed[disk.Source]
		if !ok {
			return fmt.Errorf("disk %s is not attached to this server now; choose Refresh disks and save without it", disk.Source)
		}
		if disk.Size == 0 && disk.Serial == "" {
			if old, ok := before[disk.Source]; ok {
				disk.Size, disk.Serial = old.Size, old.Serial
			}
		}
		if disk.Size != 0 || disk.Serial != "" {
			if same, why := replSameDisk(disk, have, 0); !same {
				return fmt.Errorf("disk %s is now a different disk (%s); untick it, or choose Refresh disks to see the disks this server has now", disk.Source, why)
			}
		}
		disk.Size, disk.Serial = have.Size, strings.TrimSpace(have.Serial)
		spec.Disks[i] = disk
	}
	return nil
}

// replLinuxBus names how a Linux disk is attached from its sysfs device
// path (/sys/devices/...), "" when it cannot tell.
func replLinuxBus(path string) string {
	p := strings.ToLower(path)
	switch {
	case strings.Contains(p, "/usb"):
		return "USB"
	case strings.Contains(p, "/nvme"):
		return "NVMe"
	case strings.Contains(p, "/mmc"):
		return "MMC"
	case strings.Contains(p, "/session") && strings.Contains(p, "iscsi") || strings.Contains(p, "/host") && strings.Contains(p, "iscsi"):
		return "iSCSI"
	case strings.Contains(p, "/virtio"):
		return "Virtual"
	}
	return ""
}
