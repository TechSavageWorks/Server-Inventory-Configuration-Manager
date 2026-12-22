//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// replSelfUpdateRestart is set to 1 once a verified direct update has been
// swapped into place so replAgentService.Execute returns a service-specific
// non-zero code after a clean shutdown, letting Windows Service Control Manager
// restart the service into the new executable without spawning any child
// process.
var replSelfUpdateRestart int32

func replSelfUpdateSupportedPlatform() bool {
	inService, err := svc.IsWindowsService()
	return err == nil && inService
}

// replVerifyAgentCandidatePlatform validates a staged direct-update executable
// on Windows: full PE32+/identity/version-resource check plus Authenticode
// verification matching the running agent's publisher whenever the running
// agent is signed.
func replVerifyAgentCandidatePlatform(selfPath, stagedPath, targetVersion string) error {
	if err := validateDownloadedExecutable(stagedPath, targetVersion); err != nil {
		return err
	}
	selfData, err := os.ReadFile(selfPath)
	if err != nil {
		return fmt.Errorf("could not read the running agent for signature check: %w", err)
	}
	layout, err := parsePELayout(selfData)
	if err != nil {
		return fmt.Errorf("could not inspect the running agent: %w", err)
	}
	if layout.certOffset == 0 || layout.certSize < 8 {
		// Unsigned development/CI build: PE, version resource, identity marker,
		// and SHA-256 checks above have already passed.
		return nil
	}
	selfSigner, err := vddkFileSigner(selfPath)
	if err != nil {
		return fmt.Errorf("the running agent's Authenticode signature could not be verified: %w", err)
	}
	candSigner, err := vddkFileSigner(stagedPath)
	if err != nil {
		return fmt.Errorf("the update executable does not carry a valid Authenticode signature: %w", err)
	}
	return replSameAuthenticodeSigner(selfSigner, candSigner)
}

// replApplyAgentSelfUpdatePlatform prepares a 2-second SCM recovery restart,
// atomically swaps stagedPath into selfPath (rolling back on error), and
// schedules graceful service shutdown so SCM starts the updated binary with
// zero child processes spawned.
func replApplyAgentSelfUpdatePlatform(selfPath, stagedPath string, requestStop func()) error {
	manager, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("could not open Service Control Manager: %w", err)
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(replServiceName)
	if err != nil {
		return fmt.Errorf("could not open service %s: %w", replServiceName, err)
	}
	defer service.Close()

	actions := make([]mgr.RecoveryAction, 0, len(replSelfUpdateRestartDelays))
	for _, delay := range replSelfUpdateRestartDelays {
		actions = append(actions, mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: delay})
	}
	if err := service.SetRecoveryActions(actions, 24*60*60); err != nil {
		return fmt.Errorf("could not configure service restart: %w", err)
	}
	if err := service.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		replSetRecovery(service)
		return fmt.Errorf("could not enable non-crash service restart: %w", err)
	}

	oldPath := selfPath + ".old"
	_ = os.Remove(oldPath)
	var renameErr error
	for attempt := 0; attempt < 25; attempt++ {
		if renameErr = os.Rename(selfPath, oldPath); renameErr == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if renameErr != nil {
		replSetRecovery(service)
		return fmt.Errorf("could not move the running agent aside: %w", renameErr)
	}
	for attempt := 0; attempt < 25; attempt++ {
		if renameErr = os.Rename(stagedPath, selfPath); renameErr == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if renameErr != nil {
		// Roll back so the existing binary stays at the service path.
		_ = os.Rename(oldPath, selfPath)
		replSetRecovery(service)
		return fmt.Errorf("could not move the verified update into place: %w", renameErr)
	}
	atomic.StoreInt32(&replSelfUpdateRestart, 1)
	if requestStop != nil {
		time.AfterFunc(300*time.Millisecond, requestStop)
	}
	return nil
}

// replCleanupAfterSelfUpdate removes any previous .old executable or stale
// staged update files left in the agent's program folder and restores the
// standard service recovery schedule after a direct update restart.
func replCleanupAfterSelfUpdate() {
	if selfPath, err := os.Executable(); err == nil && selfPath != "" {
		_ = os.Remove(selfPath + ".old")
		dir := filepath.Dir(selfPath)
		prefix := filepath.Base(selfPath) + ".update-"
		if entries, err := os.ReadDir(dir); err == nil {
			cutoff := time.Now().Add(-5 * time.Minute)
			for _, entry := range entries {
				name := entry.Name()
				if entry.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".tmp") {
					continue
				}
				if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
					_ = os.Remove(filepath.Join(dir, name))
				}
			}
		}
	}
	manager, err := mgr.Connect()
	if err != nil {
		return
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(replServiceName)
	if err != nil {
		return
	}
	defer service.Close()
	replSetRecovery(service)
}
