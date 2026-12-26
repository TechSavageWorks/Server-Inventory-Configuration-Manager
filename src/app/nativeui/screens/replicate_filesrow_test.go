package screens

import (
	"testing"
	"time"
)

// A job whose drives are all copied as files has its row's recovery point
// and next round from its drive plan, not from the disk rounds it hasn't.
func TestFilesOnlyRowReadsTheDrivePlan(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	j := RpJob{RPOSeconds: 480}
	j.Spec.FilesOnly = true
	j.Status.State, j.Status.RecoveryPoint, j.Status.NextRun = "idle", "2026-12-26T11:52:00Z", "2026-12-26T12:05:00Z"
	j.files = &rpDrives{plan: &VSPlan{Every: 5}, state: "idle", oldestSec: -1}
	row := func(recovery, next string) {
		t.Helper()
		if got, _, _ := rpRecoveryCell(j); got != recovery {
			t.Errorf("recovery point %q, want %q", got, recovery)
		}
		if got := rpNextRound(j, false, now); got != next {
			t.Errorf("next round %q, want %q", got, next)
		}
	}
	row("None yet", "Every 5 min")
	j.files.seeded, j.files.oldestPass, j.files.oldestSec = true, "2026-12-26T11:57:00Z", 180
	j.files.state = "syncing"
	row("3 minutes old", "Now")
	j.files.plan.Paused = true
	row("3 minutes old", "On hold")
	j.files.plan, j.files.state = &VSPlan{}, "idle"
	row("3 minutes old", "When you choose")
	j.Status.State = "paused"
	row("3 minutes old", "On resume")
}
