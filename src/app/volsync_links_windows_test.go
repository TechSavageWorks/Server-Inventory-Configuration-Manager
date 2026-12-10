//go:build windows

package main

import "testing"

// TestRobocopyCopiesLinksOnThisComputer runs the real link test: Windows
// Server 2016 and later ship a robocopy with /SJ and /SL, so the files
// method must never be blocked by it there (PCRODBROCNEW-TA, 2026-12-09).
func TestRobocopyCopiesLinksOnThisComputer(t *testing.T) {
	ok, why := vsProbeRobocopyLinks()
	if !ok {
		t.Fatalf("robocopy link test said no: %s", why)
	}
}
