//go:build !windows

package main

import "os"

func vmReadRecordFile(path string) ([]byte, error) { return os.ReadFile(path) }

func vmRecordReplaceRetryable(err error) bool { return os.IsPermission(err) }

func vmClearReadOnly(path string) {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0200 == 0 {
		_ = os.Chmod(path, info.Mode().Perm()|0200)
	}
}
