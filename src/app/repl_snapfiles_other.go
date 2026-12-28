//go:build !windows

package main

import "os"

func vsEnableBackupRestorePrivileges() {}

func vsOpenSnapDestFile(dest string) (*os.File, error) {
	file, err := os.OpenFile(dest, os.O_RDWR|os.O_CREATE, 0666)
	if err != nil && os.IsPermission(err) {
		_ = os.Chmod(dest, 0666)
		file, err = os.OpenFile(dest, os.O_RDWR|os.O_CREATE, 0666)
	}
	return file, err
}
