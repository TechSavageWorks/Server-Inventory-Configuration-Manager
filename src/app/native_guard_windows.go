//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A native window that ends the whole program while it opens would leave
// nobody a way into Settings. So a native build leaves a mark while its
// window opens. A mark still there at the next start means the last one did
// not get that far: the browser window opens that once, and says why.

const (
	nativeOpeningMark = "native-opening"
	// nativeOpeningSettle is how long the window has to stay open before
	// the mark goes: the first screen has loaded and drawn by then.
	nativeOpeningSettle = 8 * time.Second
	nativeStoppedNotice = "The Windows app stopped while it was opening last time, so this browser window opened instead. Your jobs and settings are the same here. The Windows app is tried again at the next start; to stay with this window, choose it in Settings, General, Open the application in."
)

// nativeOpening keeps the mark in the Runtime folder. A start with nothing
// to guard has an empty path.
type nativeOpening struct {
	path    string
	stopped bool // the last start left its mark
}

// newNativeOpening reads and clears the last start's mark. The updater
// watches its own first start and puts the old version back, and
// SIMM_NATIVE_WINDOW is an explicit choice, so neither is guarded.
func newNativeOpening(runtimeDir string, native bool, healthToken, env string) *nativeOpening {
	if !native || healthToken != "" || strings.TrimSpace(env) != "" {
		return &nativeOpening{}
	}
	g := &nativeOpening{path: filepath.Join(runtimeDir, nativeOpeningMark)}
	if _, err := os.Stat(g.path); err == nil {
		g.stopped = true
		g.clear()
	}
	return g
}

func (g *nativeOpening) begin() {
	if g.path != "" {
		_ = os.WriteFile(g.path, []byte(appVersion), 0o600)
	}
}

func (g *nativeOpening) clear() {
	if g.path != "" {
		_ = os.Remove(g.path)
	}
}
