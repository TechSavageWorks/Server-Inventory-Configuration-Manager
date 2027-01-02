package screens

import (
	"strings"
	"testing"
)

// A cutover copies the changes first while the old VM runs, and a copy that a
// failed sync left incomplete says so (3.6.151).
func TestSyncFirstAndNoWholeCopy(t *testing.T) {
	st := LiveStep(JobRow{Seeded: true, Live: map[string]any{"phase": "sync", "cutover": true, "percent": 40.0, "bytesPerSecond": 1048576.0, "secondsLeft": 60.0}})
	if st.Text != "Cutting over: copying the changes first 40%" || st.Short != "Syncing first" || st.Busy || st.Own || len(st.Bits) != 3 || st.Bits[0] != "The old VM is not touched yet" {
		t.Fatalf("%+v", st)
	}
	j := NewJobs(&fakeAPI{})
	b, _ := j.usableBadge(JobRow{Kind: "plan", NoWholeCopy: true}).(*usablePill)
	if b == nil || b.Text != "No complete copy at the moment" || b.OnClick != nil || !strings.Contains(b.Tooltip, "The next sync that finishes") {
		t.Fatalf("%+v", b)
	}
	b, _ = j.usableBadge(JobRow{Kind: "plan", NoWholeCopy: true, UsableAt: "2026-12-30T09:00:00Z"}).(*usablePill)
	if b == nil || !strings.HasPrefix(b.Text, "Usable copy from") || j.usableBadge(JobRow{Kind: "plan"}) != nil {
		t.Fatalf("%+v", b)
	}
}
