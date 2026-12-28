package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Rule 431: a script loaded ahead waits for its go, does the whole check
// after it, and never leaves anything when no step uses it.
func TestTheCheckLoadedAheadWaitsForItsGo(t *testing.T) {
	a := &application{powerShellPath: powershellPath()}
	a.update.appDataRoot = t.TempDir()
	image := filepath.Join(t.TempDir(), "no-such-copy.vhdx")
	key := bhAheadKey("Check", image, "", "")
	take := func() *bhAhead {
		a.boothere.mu.Lock()
		defer a.boothere.mu.Unlock()
		return a.boothere.ahead[key]
	}
	check := func(wantAhead bool) {
		t.Helper()
		a.boothere.mu.Lock()
		a.boothere.lines = nil
		a.boothere.mu.Unlock()
		began := time.Now()
		result, err := a.bhScript("Check", image, "", "", nil)
		if err != nil || result == nil || result.Facts == nil {
			t.Fatalf("%v %+v", err, result)
		}
		if !strings.Contains(strings.Join(result.Facts.Blocks, " "), "is not on this computer") {
			t.Fatalf("the check did not run: %+v", result.Facts.Blocks)
		}
		a.boothere.mu.Lock()
		lines := strings.Join(a.boothere.lines, "\n")
		a.boothere.mu.Unlock()
		if strings.Contains(lines, "before the script was needed") != wantAhead || strings.Contains(lines, bhReadyMark) {
			t.Fatalf("wanted ahead %v, got:\n%s", wantAhead, lines)
		}
		t.Logf("ahead %v: %.1f s\n%s", wantAhead, time.Since(began).Seconds(), lines)
	}
	empty := func() {
		t.Helper()
		left, err := os.ReadDir(filepath.Join(a.update.appDataRoot, "Runtime"))
		if err != nil || len(left) != 0 {
			t.Fatalf("%v, %d folders left", err, len(left))
		}
	}

	a.bhStartAhead("Check", image, "", "", false)
	h := take()
	if h == nil {
		t.Fatal("nothing was loaded ahead")
	}
	select {
	case <-h.ready:
	case <-h.ended:
		t.Fatalf("it ended without its go: %v", h.waitErr)
	case <-time.After(bhAheadWait):
		t.Fatal("it never became ready")
	}
	if _, err := os.Stat(filepath.Join(h.directory, "Result.json")); !os.IsNotExist(err) {
		t.Fatal("it checked before its go")
	}
	// Rule 441: it loads when the services stop, long before it is needed.
	h.started = time.Now().Add(-10 * bhAheadWait)
	check(true)
	check(false) // handed over once
	empty()

	// Not used: it ends by itself when its input closes.
	a.bhStartAhead("Check", image, "", "", false)
	h = take()
	<-h.ready
	a.bhDropAhead()
	select {
	case <-h.ended:
	default:
		t.Fatal("it still runs")
	}
	if h.waitErr != nil {
		t.Fatalf("it had to be ended: %v", h.waitErr)
	}
	empty()

	// Ended early: the step starts the script itself.
	a.bhStartAhead("Check", image, "", "", false)
	h = take()
	<-h.ready
	_ = h.command.Process.Kill()
	<-h.ended
	check(false)
	empty()
}
