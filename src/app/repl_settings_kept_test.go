package main

import (
	"strings"
	"testing"
	"time"
)

// An older agent drops fields it does not know without an error; the
// console names them instead of reporting a clean save.
func TestSaveNamesTheSettingsAnOlderAgentDropped(t *testing.T) {
	at := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	sent := replJobSpec{Name: "APP01", IntervalMinutes: 15, Compress: true, CompressLevel: "best", StopServices: []string{"W3SVC", "MSSQLSERVER"},
		ShutdownAfterCutover: true, FullReadAtCutover: true, Space: &replSpace{ReservePercent: 10, ReserveGB: 20}, CutoverAt: &at,
		Throttle: vmThrottleSchedule{LimitMbps: 200}, Receiver: replReceiverLink{Alternates: []string{"192.0.2.11:44380"}}}
	if got := replSettingsNotKept(sent, sent); len(got) != 0 {
		t.Fatalf("an agent that kept everything: %v", got)
	}
	// Tidied values are not drops.
	tidied := sent
	tidied.RPOMinutes, tidied.StopServices = 15, []string{"W3SVC", "MSSQLSERVER"}
	if got := replSettingsNotKept(sent, tidied); len(got) != 0 {
		t.Fatalf("tidied values: %v", got)
	}
	old := replJobSpec{Name: "APP01", IntervalMinutes: 15, Compress: true, StopServices: []string{"W3SVC"}}
	got := strings.Join(replSettingsNotKept(sent, old), "; ")
	for _, want := range []string{"compression level", "services to stop", "shutting the server down", "every used block", "free space", "scheduled cutover", "bandwidth", "other addresses"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "interval") || strings.Contains(got, "compression,") {
		t.Fatalf("kept settings named: %q", got)
	}
	if text := replNotKeptText([]string{"the compression level"}, "3.5.40"); !strings.Contains(text, "version 3.5.40") || !strings.Contains(text, "update the agent") {
		t.Fatalf("text: %q", text)
	}
	if replNotKeptText(nil, "3.5.40") != "" {
		t.Fatal("nothing dropped, nothing said")
	}
}
