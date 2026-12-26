package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func vsVolumesFolder() string {
	return filepath.Join(os.Getenv("ProgramData"), "Server Inventory and Migration Manager", "Volumes")
}

var vsWindowsMounts = vsMountProbe{
	volume: func(path string) (string, error) {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return "", err
		}
		var volume [64]uint16
		if err = windows.GetVolumeNameForVolumeMountPoint(name, &volume[0], uint32(len(volume))); err != nil {
			return "", err
		}
		return windows.UTF16ToString(volume[:]), nil
	},
	fixed: func(volume string) bool {
		name, err := windows.UTF16PtrFromString(volume)
		return err == nil && windows.GetDriveType(name) == windows.DRIVE_FIXED
	},
	plain: vsCheckPlainPath,
}

// vsCheckCopiedPath refuses a link anywhere in a path of the copy. A drive
// mounted in the application's own folder is checked as a mounted drive, and
// its path from its top folder down.
func vsCheckCopiedPath(plan *vsPlan, path string) error {
	for _, p := range plan.Pairs {
		if p.System || p.Dest == "" {
			continue
		}
		rel, ok := vsInside(path, p.Dest)
		folder, own := vsOwnMount(p.Dest, vsVolumesFolder())
		if !ok || !own {
			continue
		}
		if err := vsGuardPair(p, os.Getenv("SystemDrive")); err != nil {
			return err
		}
		if rel == "" {
			return nil
		}
		return vsCheckPlainBelow(filepath.Join(folder, rel), folder)
	}
	return vsCheckPlainPath(path)
}

// vsCheckDest is the check the cutover's first step makes.
func vsCheckDest(p vsPair) error { return vsGuardPair(p, os.Getenv("SystemDrive")) }

// vsPassGuard is that check before a pass; a test without a second drive
// replaces it.
var vsPassGuard = vsCheckDest
