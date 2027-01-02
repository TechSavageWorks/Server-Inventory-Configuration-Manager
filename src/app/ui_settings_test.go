package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUISettingsDefaultToATickBoxAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if got := loadUISettings(dir); got.ConfirmStyle != confirmTick {
		t.Fatalf("missing file: got %q, want tick", got.ConfirmStyle)
	}
	for _, style := range confirmStyles {
		if err := saveUISettings(dir, uiSettings{ConfirmStyle: style}); err != nil {
			t.Fatalf("save %s: %v", style, err)
		}
		if got := loadUISettings(dir); got.ConfirmStyle != style || got.Schema != 1 {
			t.Fatalf("round trip %s: got %+v", style, got)
		}
	}
	if err := saveUISettings(dir, uiSettings{ConfirmStyle: "skip"}); err == nil {
		t.Fatal("an unknown style was saved")
	}
	if got := loadUISettings(dir); got.ConfirmStyle != confirmTyped {
		t.Fatalf("a refused save changed the file: %q", got.ConfirmStyle)
	}
	s := uiSettings{ConfirmStyle: " Prompt "}
	if err := validateUISettings(&s); err != nil || s.ConfirmStyle != confirmPrompt {
		t.Fatalf("normalise: %v %q", err, s.ConfirmStyle)
	}
	for _, bad := range []string{`{"schema":2,"confirmStyle":"none"}`, `{"schema":1,"confirmStyle":"whatever"}`, `not json`} {
		if err := os.WriteFile(filepath.Join(dir, "interface.json"), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadUISettings(dir); got.ConfirmStyle != confirmTick {
			t.Fatalf("%s: got %q, want the default", bad, got.ConfirmStyle)
		}
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, "interface-*.tmp"))
	if len(leftovers) != 0 {
		t.Fatalf("temporary files left: %v", leftovers)
	}
}

func TestUISettingsKeepTheAppearance(t *testing.T) {
	dir := t.TempDir()
	if got := loadUISettings(dir); got.Theme != themeSystem {
		t.Fatalf("missing file: theme %q, want follow Windows", got.Theme)
	}
	for _, theme := range []string{themeSystem, themeLight, themeDark} {
		if err := saveUISettings(dir, uiSettings{ConfirmStyle: confirmTick, Theme: theme}); err != nil {
			t.Fatalf("save %q: %v", theme, err)
		}
		if got := loadUISettings(dir); got.Theme != theme {
			t.Fatalf("round trip %q: got %q", theme, got.Theme)
		}
	}
	s := uiSettings{Theme: " Dark "}
	if err := validateUISettings(&s); err != nil || s.Theme != themeDark {
		t.Fatalf("normalise: %v %q", err, s.Theme)
	}
	if err := validateUISettings(&uiSettings{Theme: "blue"}); err == nil {
		t.Fatal("an unknown appearance was accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "interface.json"), []byte(`{"schema":1,"confirmStyle":"prompt","timeFormat":"24"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadUISettings(dir); got.ConfirmStyle != confirmPrompt || got.Theme != themeSystem {
		t.Fatalf("a file written before the setting: %+v", got)
	}
}

func TestUISettingsKeepTheAnimationsChoice(t *testing.T) {
	dir := t.TempDir()
	if got := loadUISettings(dir); got.Motion != motionAuto {
		t.Fatalf("missing file: motion %q, want automatic", got.Motion)
	}
	for _, motion := range []string{motionAuto, motionOn, motionOff} {
		if err := saveUISettings(dir, uiSettings{ConfirmStyle: confirmTick, Motion: motion}); err != nil {
			t.Fatalf("save %q: %v", motion, err)
		}
		if got := loadUISettings(dir); got.Motion != motion {
			t.Fatalf("round trip %q: got %q", motion, got.Motion)
		}
	}
	s := uiSettings{Motion: " Off "}
	if err := validateUISettings(&s); err != nil || s.Motion != motionOff {
		t.Fatalf("normalize: %v %q", err, s.Motion)
	}
	if err := validateUISettings(&uiSettings{Motion: "fast"}); err == nil {
		t.Fatal("an unknown animations choice was accepted")
	}
}

func TestMotionVerdictLeavesAnimationsOffOnSlowerComputers(t *testing.T) {
	fast := motionMachine{Processors: 8, MemoryMB: 16384}
	if got := motionVerdict(fast); got.Low {
		t.Fatalf("a capable desktop was called slow: %+v", got)
	}
	if got := motionVerdict(motionMachine{}); got.Low {
		t.Fatalf("unknown hardware turned animations off: %+v", got)
	}
	for name, m := range map[string]motionMachine{
		"remote desktop":  {RemoteSession: true, Processors: 8, MemoryMB: 16384},
		"server core":     {ServerCore: true, Processors: 8, MemoryMB: 16384},
		"windows setting": {AnimationsOff: true, Processors: 8, MemoryMB: 16384},
		"two processors":  {Processors: 2, MemoryMB: 16384},
		"little memory":   {Processors: 8, MemoryMB: 3072},
	} {
		got := motionVerdict(m)
		if !got.Low || got.Reason == "" {
			t.Fatalf("%s: got %+v, want off with a reason", name, got)
		}
	}
}

// The interface choice of a native build is kept, and anything else refused.
func TestUISettingsKeepTheWindowChoice(t *testing.T) {
	dir := t.TempDir()
	s := defaultUISettings()
	s.Window = " Browser "
	if err := saveUISettings(dir, s); err != nil {
		t.Fatal(err)
	}
	if got := loadUISettings(dir).Window; got != windowBrowser {
		t.Fatalf("window %q", got)
	}
	if err := validateUISettings(&uiSettings{Window: "edge"}); err == nil {
		t.Fatal("an unknown interface was accepted")
	}
}
