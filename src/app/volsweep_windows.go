package main

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func init() {
	// The agent's backup right reads files that only their owner may open.
	vsSweepOpen = func(path string) (*os.File, error) {
		vsEnableBackupRestorePrivileges()
		return vsOpenFinalRead(winLongPath(path))
	}
	vsSweepInUse = func(err error) bool {
		return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
	}
	vsSweepCreated = func(e fs.DirEntry) time.Time {
		info, err := e.Info()
		if err != nil {
			return time.Time{}
		}
		if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
			return time.Unix(0, d.CreationTime.Nanoseconds())
		}
		return time.Time{}
	}
}
