//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the GUI executable built alongside app.test.exe by Windows CI.
// An empty profile has no application endpoint or open migration plan.
func TestRecoveryMeasureExecutable(t *testing.T) {
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Skip("requires the disposable Windows CI build")
	}
	self, err := os.Executable()
	returnOK(t, err)
	exe := filepath.Join(filepath.Dir(self), "Server-Inventory-Configuration-Manager.exe")
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	e := loadFixture()
	for _, code := range []int{cliExitOK, cliExitVerifyFail} {
		cmd := exec.CommandContext(ctx, exe, "--cli", "recovery-measure")
		cmd.Stdin = strings.NewReader(returnJSON(e))
		raw, err := cmd.Output()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code {
			t.Fatalf("expected exit %d for offline measurement, got %v", code, err)
		}
		var result struct {
			Report loadReport `json:"report"`
		}
		returnOK(t, json.Unmarshal(raw, &result))
		r := result.Report
		if r.Kind != "simulation" || (r.Downtime != nil) != (code == cliExitOK) {
			t.Fatal("missing or invented client downtime")
		}
		e.First = nil
		e.Recovered = e.Recovered[:len(e.Recovered)-1]
	}
}
