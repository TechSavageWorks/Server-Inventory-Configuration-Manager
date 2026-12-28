//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func openDiskDependency(path string) (*os.File, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if !vmLocalBackingName(strings.TrimPrefix(abs, "/")) {
		return nil, errors.New("invalid disk dependency path")
	}
	dir, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { unix.Close(dir) }()
	parts := strings.Split(abs[1:], "/")
	for i, part := range parts {
		last := i == len(parts)-1
		flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
		if !last {
			flags |= unix.O_DIRECTORY
		}
		fd, err := unix.Openat(dir, part, flags, 0)
		if err != nil {
			return nil, &os.PathError{Op: "open disk dependency", Path: path, Err: err}
		}
		if last {
			var info unix.Stat_t
			if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 {
				unix.Close(fd)
				if err != nil {
					return nil, err
				}
				return nil, errors.New("a disk dependency must be a regular file without links")
			}
			return os.NewFile(uintptr(fd), abs), nil
		}
		unix.Close(dir)
		dir = fd
	}
	return nil, errors.New("missing disk dependency")
}
