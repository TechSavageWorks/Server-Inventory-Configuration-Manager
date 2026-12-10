//go:build windows

package main

import (
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// The agent's shadow copy of one drive for reading files in use (rule
// 208): one volume, non-persistent, auto-release, copy type, released by
// Close; never deleted by hand (rule 35).
func init() {
	replSnapOpener = func(drive string) (string, func(), error) {
		mount, err := windows.UTF16PtrFromString(drive + `:\`)
		if err != nil {
			return "", nil, err
		}
		buffer := make([]uint16, 64)
		if err := windows.GetVolumeNameForVolumeMountPoint(mount, &buffer[0], uint32(len(buffer))); err != nil {
			return "", nil, fmt.Errorf("drive %s: is not a volume of this server: %w", drive, err)
		}
		volume := windows.UTF16ToString(buffer)
		set, err := vssCreateSnapshotSet([]string{volume})
		if err != nil {
			return "", nil, fmt.Errorf("could not take a shadow copy of %s: %w", drive+":", err)
		}
		device := set.Devices[volume]
		if device == "" {
			set.Close()
			if reason := set.Failed[volume]; reason != nil {
				return "", nil, fmt.Errorf("could not take a shadow copy of %s: %w", drive+":", reason)
			}
			return "", nil, fmt.Errorf("could not take a shadow copy of %s", drive+":")
		}
		if !strings.HasPrefix(device, `\\?\`) {
			device = `\\?\GLOBALROOT` + device
		}
		return device, func() { set.Close() }, nil
	}
}
