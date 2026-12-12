//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An installer that is not signed by Microsoft is never run.
func TestWebViewInstallerRefusesAFileNotSignedByMicrosoft(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "MicrosoftEdgeWebview2Setup.exe")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a := &application{}
	a.update.logsDir = t.TempDir()
	a.update.updateLogPath = filepath.Join(a.update.logsDir, "update.log")
	err = runWebViewInstaller(a, path)
	if err == nil {
		t.Fatal("an unsigned installer was run")
	}
	if !strings.Contains(err.Error(), "signature") && !strings.Contains(err.Error(), "not by Microsoft") {
		t.Fatalf("unexpected refusal: %v", err)
	}
}
