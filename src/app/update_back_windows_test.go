//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeptPreviousVersion(t *testing.T) {
	dir := t.TempDir()
	exe, kept, meta := filepath.Join(dir, "app.exe"), filepath.Join(dir, "previous.exe"), filepath.Join(dir, "previous.json")
	if err := os.WriteFile(kept, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := rollbackMetadata{Version: "3.2.10", OriginalPath: strings.ToUpper(exe), SHA256: strings.Repeat("a", 64)}
	write := func(m rollbackMetadata) {
		data, _ := json.Marshal(m)
		if err := os.WriteFile(meta, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(good)
	if m, ok := keptPreviousVersion(meta, kept, exe); !ok || m.Version != "3.2.10" {
		t.Fatalf("the kept version is not offered: %+v %v", m, ok)
	}
	for name, change := range map[string]func(*rollbackMetadata){
		"this version":         func(m *rollbackMetadata) { m.Version = appVersion },
		"a newer version":      func(m *rollbackMetadata) { m.Version = "99.0.0" },
		"no version":           func(m *rollbackMetadata) { m.Version = "" },
		"another program file": func(m *rollbackMetadata) { m.OriginalPath = filepath.Join(dir, "other.exe") },
		"no checksum":          func(m *rollbackMetadata) { m.SHA256 = "" },
	} {
		m := good
		change(&m)
		write(m)
		if _, ok := keptPreviousVersion(meta, kept, exe); ok {
			t.Errorf("offered with %s", name)
		}
	}
	write(good)
	_ = os.Remove(kept)
	if _, ok := keptPreviousVersion(meta, kept, exe); ok {
		t.Error("offered without its file")
	}
}

// Going back never starts a file that is not the one the updater kept, and a
// refusal leaves the application usable.
func TestGoBackRefusesAChangedFile(t *testing.T) {
	a := testApp(t)
	if err := a.goBackToPreviousVersion(false); err == nil || !strings.Contains(err.Error(), "No earlier version") {
		t.Fatalf("nothing kept: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.update.rollbackDir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(rollbackMetadata{Version: "3.2.10", OriginalPath: exe, SHA256: strings.Repeat("a", 64)})
	if err := os.WriteFile(a.update.rollbackMetaPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.update.rollbackPath, fixture(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if a.previousVersion() != "3.2.10" {
		t.Fatal("the kept version is not offered")
	}
	if err := a.goBackToPreviousVersion(false); err == nil || !strings.Contains(err.Error(), "3.2.10 can't be used") {
		t.Fatalf("a changed file: %v", err)
	}
	if existingFile(a.update.readyPath) != "" {
		t.Fatal("the changed file reached the install folder")
	}
	a.mu.Lock()
	installing := a.installing
	a.mu.Unlock()
	if installing {
		t.Fatal("still marked as installing")
	}
}

func TestPreviousVersionNote(t *testing.T) {
	if n := previousVersionNote("3.6.44"); !strings.Contains(n, "cutover") {
		t.Fatalf("3.6.44: %q", n)
	}
	for _, v := range []string{"", "3.6.52", "3.6.75"} {
		if n := previousVersionNote(v); n != "" {
			t.Fatalf("%s: %q", v, n)
		}
	}
}
