//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"testing"
)

// This opt-in diagnostic invokes only the read-only operator test.
func TestTripProfileWithDiscovery(t *testing.T) {
	if os.Getenv("SIMM_TEST_ISOLATED_REVIEW") == "" {
		t.Skip("isolated operator profile only")
	}
	var k struct {
		Discovery struct{ User, Password string }
	}
	b, e := io.ReadAll(io.LimitReader(os.Stdin, 16385))
	defer func() {
		for i := range b {
			b[i] = 0
		}
	}()
	if e != nil || len(b) > 16384 || json.Unmarshal(b, &k) != nil {
		t.Fatal("use authorized operator input")
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	if e = tripSignIn(k.Discovery.User, k.Discovery.Password, exe, []string{"-test.v", "-test.timeout=8m", "-test.run=^TestTripOperatorProfile$"}, bytes.NewReader(b), os.Stdout, os.Stderr); e != nil {
		t.Fatal(e)
	}
}

// Test binaries use the same fixed read-only child entry point as the GUI.
func init() {
	if os.Getenv("SIMM_TEST_ISOLATED_REVIEW") != "" && len(os.Args) == 2 && os.Args[1] == "--isolated-client-read" {
		os.Exit(runTripReader())
	}
}
