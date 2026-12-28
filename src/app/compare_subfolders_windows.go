//go:build windows

package main

import (
	"os"
	"syscall"
)

func aclIsLink(fi os.FileInfo) bool {
	data, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return !ok || fi.Mode()&os.ModeSymlink != 0 || data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
