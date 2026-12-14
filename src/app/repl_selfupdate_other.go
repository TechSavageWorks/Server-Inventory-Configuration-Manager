//go:build !windows

package main

import "errors"

func replSelfUpdateSupportedPlatform() bool {
	return false
}

func replVerifyAgentCandidatePlatform(selfPath, stagedPath, targetVersion string) error {
	return errors.New("direct agent updates are only supported on Windows")
}

func replApplyAgentSelfUpdatePlatform(selfPath, stagedPath string, requestStop func()) error {
	return errors.New("direct agent updates are only supported on Windows")
}
