package screens

import (
	"strings"
	"testing"
	"time"
)

// The red box of a server that is off says why its cutover stopped.
func TestDownBoxSaysWhyItStopped(t *testing.T) {
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	j := &Jobs{Now: func() time.Time { return now }}
	reason := rowDownWhy("The cutover failed after the old VM was shut down: there is not enough free space in C:\\VMs on HV02: 1.2 GB is free. Free some space there.")
	d := &PlanDown{State: "off", Stopped: "2026-12-30T00:40:00Z"}
	if got := hbTexts(j.downBox(d, "p1", "Plan", "v1", "APP01", true, reason)); !strings.Contains(got, "Why it stopped: There is not enough free space in C:\\VMs on HV02: 1.2 GB is free.") || strings.Contains(got, "Free some") {
		t.Error(got)
	}
	for _, d := range []*PlanDown{{State: "off", New: "runs"}, {State: "off", New: "unknown"}, {State: "off", Interrupted: true}} {
		if got := hbTexts(j.downBox(d, "p1", "Plan", "v1", "APP01", true, reason)); strings.Contains(got, "Why it stopped") {
			t.Error(got)
		}
	}
	if rowDownWhy("The last round failed: no route.") != "" || downCause(strings.Repeat("a", 260)) != "" || downCause("No answer.") != "No answer" {
		t.Error("cause")
	}
}
