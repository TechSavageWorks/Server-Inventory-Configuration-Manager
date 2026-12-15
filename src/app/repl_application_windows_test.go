package main

import (
	"os/exec"
	"strings"
	"testing"
)

// Parse only. A runner must never connect to a share or SQL endpoint.
func TestApplicationProviderSyntax(t *testing.T) {
	cmd := exec.Command(powershellPath(), "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop'; [void][scriptblock]::Create([Console]::In.ReadToEnd())`)
	cmd.Stdin = strings.NewReader(applicationScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("application script syntax: %v %s", err, out)
	}
}
