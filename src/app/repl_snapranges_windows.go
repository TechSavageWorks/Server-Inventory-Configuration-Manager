package main

import (
	"encoding/binary"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func init() {
	replSnapAllocation = replWindowsAllocation
}

func replWindowsAllocation(file *os.File, info os.FileInfo) *replSparseMap {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || info.Size() < replSnapChunk || attr.FileAttributes&windows.FILE_ATTRIBUTE_SPARSE_FILE == 0 {
		return nil
	}
	// A fragmented file can exceed the fixed budget. In that case the
	// partial map (ERROR_MORE_DATA) must never be treated as complete.
	var request [16]byte
	binary.LittleEndian.PutUint64(request[8:], uint64(info.Size()))
	result := make([]byte, 64<<10)
	var n uint32
	err := windows.DeviceIoControl(windows.Handle(file.Fd()), windows.FSCTL_QUERY_ALLOCATED_RANGES,
		&request[0], uint32(len(request)), &result[0], uint32(len(result)), &n, nil)
	if err != nil || n > uint32(len(result)) {
		return nil
	}
	return replCheckedAllocation(file, info.Size(), result[:n])
}
