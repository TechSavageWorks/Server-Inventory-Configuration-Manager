//go:build windows

package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Check the real COM interfaces on a disposable Windows runner. Reading
// writer metadata and status does not request a snapshot or freeze writers.
func TestMigrationPreflightDisposableWindows(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable hosted Windows runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	start := time.Now().UTC()
	facts := (replWindowsPlatform{}).migrationEvidence(ctx)
	if ctx.Err() != nil || facts.Checked.Before(start) || facts.Checked.After(time.Now().UTC()) {
		t.Fatalf("invalid evidence time or timeout: %v", ctx.Err())
	}
	if facts.WriterProblem != "" || len(facts.Writers) == 0 {
		t.Fatalf("Windows did not return its writers: %s", facts.WriterProblem)
	}
	identified := 0
	for _, w := range facts.Writers {
		if strings.TrimSpace(w.Name) == "" || w.Detail == "" || (w.Status != rdyPass && w.Status != rdyWarn && w.Status != rdyFail && w.Status != rdyUnknown) {
			t.Fatal("invalid Windows writer observation")
		}
		if w.Status != rdyUnknown && w.Name != "Unnamed writer" {
			identified++
		}
	}
	if identified == 0 {
		t.Fatal("no Windows writer had a usable name and status")
	}
	// Some Windows Server images ship without the BitLocker provider.
	// An unavailable provider must be explicit, never a successful check.
	if len(facts.Protection) == 0 && facts.ProtectionProblem == "" {
		t.Fatal("missing encryption inventory needs an explanation")
	}
	for _, p := range facts.Protection {
		if len(p.Drive) != 2 || p.Drive[1] != ':' || p.Detail == "" || (p.Status != rdyPass && p.Status != rdyWarn && p.Status != rdyUnknown) {
			t.Fatal("invalid Windows encryption observation")
		}
	}
	t.Logf("Windows returned %d named writer states and %d drive protection observations. Provider notice: %t", identified, len(facts.Protection), facts.ProtectionProblem != "")
}
