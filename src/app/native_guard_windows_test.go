//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeWindowThatStoppedOpensTheBrowserOnce(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, nativeOpeningMark)
	exists := func() bool { _, err := os.Stat(mark); return err == nil }

	first := newNativeOpening(dir, true, "", "")
	if first.stopped {
		t.Fatal("a first start has nothing to say")
	}
	first.begin()
	if !exists() {
		t.Fatal("no mark while the window opens")
	}
	// The program ended here.
	if second := newNativeOpening(dir, true, "", ""); !second.stopped || exists() {
		t.Fatal("the stop is not noticed, or its mark stays")
	}
	third := newNativeOpening(dir, true, "", "")
	if third.stopped {
		t.Fatal("the native window is not tried again")
	}
	third.begin()
	third.clear()
	if newNativeOpening(dir, true, "", "").stopped {
		t.Fatal("a window that opened counts as stopped")
	}
	// The updater's first start, an explicit choice and a build without the
	// native interface are not guarded.
	for _, g := range []*nativeOpening{newNativeOpening(dir, true, "token", ""), newNativeOpening(dir, true, "", "1"), newNativeOpening(dir, false, "", "")} {
		g.begin()
		if exists() || g.stopped {
			t.Fatal("guarded a start that has its own check")
		}
	}
}
