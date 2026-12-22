//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRestoreTaskTrustAndVerifiedSnapshot(t *testing.T) {
	checker := filepath.Join("..", "..", "scripts", "Test-RestoreTaskTrust.ps1")
	cmd := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", checker, "-FixtureDirectory", t.TempDir())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("scheduled task package verification failed: %v\n%s", err, output)
	}
}
