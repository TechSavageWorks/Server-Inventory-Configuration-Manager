//go:build !windows
// +build !windows

package main

import "errors"

func vssInspectLocal() (*vssAuditReport, error) {
	return nil, errors.New("Volume Shadow Copy inspection requires Windows")
}

func vssSetDiffAreaCapLocal(volume string, maxBytes int64) error {
	return errors.New("shadow storage changes require Windows")
}
