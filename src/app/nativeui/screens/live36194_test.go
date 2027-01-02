package screens

import (
	"testing"
	"time"
)

// Adding a disk clears the recovery point; one copied before says so (rule 724).
func TestADiskCopiedBeforeSaysSo(t *testing.T) {
	old, added := DiskStatus{Source: "0", Chunks: 40, Done: 40}, DiskStatus{Source: "1"}
	st := JobStatus{State: "idle", Rounds: 3, Disks: []DiskStatus{old, added}}
	last := func(d DiskStatus) string { return DiskItemAt(d, st, "j1", nil, time.Now(), false).Last }
	if s := last(old); s != "Copied before; the next round checks it" {
		t.Error(s)
	}
	if s := last(added); s != "Not copied yet" {
		t.Error(s)
	}
	old.Done = 12
	if s := last(old); s != "Not copied yet" {
		t.Error("half a copy:", s)
	}
}
