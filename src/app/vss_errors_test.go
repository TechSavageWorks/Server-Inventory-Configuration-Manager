package main

import (
	"strings"
	"testing"
)

// When the Windows service behind shadow copies stopped, Windows starts it
// again for the next request (rule 491).
func TestAShadowCopyIsAskedForAgainWhenTheServiceStopped(t *testing.T) {
	for code, want := range map[uint32]int{0x800706BE: 1, 0x800706BA: 1, vssErrSetInProgress: 3, 0x8004231F: 0, 0x80070005: 0} {
		if got := vssRetries(code); got != want {
			t.Errorf("0x%08X is tried again %d times, want %d", code, got, want)
		}
	}
	if text := (vssError{step: "taking the shadow copy", code: 0x800706BE}).Error(); !strings.Contains(text, "stopped unexpectedly (0x800706BE)") {
		t.Error(text)
	}
}
