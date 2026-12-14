//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// vmRecordLongPath turns a long absolute path into Windows' extended-length
// form, as os functions do, so a record in a deep folder still opens where
// the 260-character limit applies.
func vmRecordLongPath(path string) string {
	if len(path) < 248 || strings.HasPrefix(path, `\\?\`) {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if strings.HasPrefix(abs, `\\`) {
		return `\\?\UNC\` + abs[2:]
	}
	return `\\?\` + abs
}

// vmReadRecordFile reads a copy record while letting its writer replace it.
// Go's os.ReadFile opens files without FILE_SHARE_DELETE, and on Windows a
// rename over a file opened that way fails with "Access is denied". Lists
// that read every copy record (All jobs and servers, Start VMs from copies,
// alerts) did that every few seconds beside a running round, so the
// receiver could not save its record (PCRODBROCNEW, 2026-12-09).
func vmReadRecordFile(path string) ([]byte, error) {
	name, err := syscall.UTF16PtrFromString(vmRecordLongPath(path))
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) || errors.Is(err, syscall.ERROR_PATH_NOT_FOUND) {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	return io.ReadAll(file)
}

// vmRecordReplaceRetryable says whether a failed replace is worth trying
// again: something else (security software, a backup agent, an older
// reader) has the file open for a moment.
func vmRecordReplaceRetryable(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, syscall.Errno(32)) || // ERROR_SHARING_VIOLATION
		errors.Is(err, syscall.Errno(33)) // ERROR_LOCK_VIOLATION
}

// vmClearReadOnly takes the read-only attribute off a record so it can be
// replaced.
func vmClearReadOnly(path string) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	attributes, err := syscall.GetFileAttributes(name)
	if err != nil || attributes&syscall.FILE_ATTRIBUTE_READONLY == 0 {
		return
	}
	_ = syscall.SetFileAttributes(name, attributes&^syscall.FILE_ATTRIBUTE_READONLY)
}
