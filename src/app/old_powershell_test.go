package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The app and the servers it works on can run Windows Server 2012 (PowerShell
// 3.0) and 2012 R2 (4.0). What only PowerShell 5 has fails there while it
// runs, so nothing uses it except a script that says so in its first lines,
// and the rehearsal lab's own clients (rule 609).
func TestScriptsRunInTheOldestPowerShell(t *testing.T) {
	newer := regexp.MustCompile(`(?i)\]::new\(|\bCompress-Archive -|\bExpand-Archive -|\bNew-TemporaryFile\b|\bGet-ItemPropertyValue\b|-NoNewline\b|\bNew-Guid\b|\busing namespace\b`)
	needs := regexp.MustCompile(`(?mi)^#requires -version 5`)
	files, err := filepath.Glob("*")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		ext := filepath.Ext(name)
		if ext != ".go" && ext != ".ps1" || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "repl_trip_") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		text := string(raw)
		if ext == ".ps1" && needs.MatchString(text) {
			continue
		}
		// The collector asks first whether the command exists.
		if name == "Export-ServerInventory.ps1" {
			text = strings.NewReplacer("Get-Command Compress-Archive -", "", "Compress-Archive -Path (Join-Path $packagePath", "").Replace(text)
		}
		for _, line := range strings.Split(text, "\n") {
			if found := newer.FindString(line); found != "" {
				t.Errorf("%s uses %s, which Windows Server 2012 doesn't have: %s", name, found, strings.TrimSpace(line))
			}
		}
	}
	if checked < 100 {
		t.Fatalf("only %d files read", checked)
	}
}
