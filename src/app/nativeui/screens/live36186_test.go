package screens

import (
	"strings"
	"testing"
	"time"
)

// The next round of a job with a failed drive is that drive's next try
// (rule 712), and a pass the old server was silent in is repeated after a
// minute (rule 713).
func TestTheNextRoundOfAFailedDrive(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	j := RpJob{Spec: RpSpec{FilesOnly: true}}
	j.Status.State = "idle"
	pl := &VSPlan{Agent: "a1", Job: "j1", Pairs: []VSPair{
		{Letter: "D", Dest: "E:", State: "failed", RetryAt: "2027-01-02T12:02:00.5Z", LastPass: "2027-01-02T11:59:00Z"},
		{Letter: "F", Dest: "G:", State: "done", FileSystem: "NTFS", LastPass: "2027-01-02T11:59:30Z"},
	}}
	look := func() (string, string) {
		j.files = rpPlanDrives(pl, "idle", now)
		return rpNextRound(j, false, now), rpNextWhy(j, false)
	}
	if next, why := look(); next != FmtWhen("2027-01-02T12:02:00Z", now, false) || why != "D: the last copy failed and is tried again then." {
		t.Errorf("%q %q", next, why)
	}
	pl.Pairs[0].RetryAt = "2027-01-02T11:58:00Z"
	if next, why := look(); next != "Within seconds" || why != "" {
		t.Errorf("a time that passed: %q %q", next, why)
	}
	pl.Pairs[1].Failed, pl.Pairs[1].Silenced = 2, true
	if next, why := look(); next != FmtWhen("2027-01-02T12:00:30Z", now, false) || !strings.HasSuffix(why, "again a minute later.") {
		t.Errorf("silenced: %q %q", next, why)
	}
	pl.Pairs[1].Silenced = false
	if _, why := look(); !strings.HasSuffix(why, "again 15 minutes later.") {
		t.Error(why)
	}
	if it := PairItem(pl.Pairs[0], "", pl, "BIRCH", now); it.Last != "No copy has finished yet" || !strings.HasSuffix(it.Sub, it.Last) {
		t.Errorf("%q %q", it.Last, it.Sub)
	}
}
