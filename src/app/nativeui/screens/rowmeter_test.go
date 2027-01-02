package screens

import (
	"strings"
	"testing"
	"time"
)

// A running job's row says the same percentage, speed and time left as the
// card of the disk it copies: both take what the agent measured.
func TestTheRowMeasuresAsTheCard(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	d := DiskStatus{Source: "0", Size: 40 << 30, Chunks: 10, Done: 1, Transfer: &DiskTransfer{Planned: 40 << 30, Remaining: 20 << 30, Confirmed: 18 << 30, SampledAt: now.Add(-5 * time.Second).Format(time.RFC3339), RateKnown: true, ReadRate: 100 << 20, SendRate: 30 << 20}}
	var j RpJob
	j.Spec.ID = "j1"
	j.Status.State, j.Status.Disks = "syncing", []DiskStatus{d}
	p, it := rpProgressOf(j, &RateMeter{}, now), DiskItemAt(d, j.Status.JobStatus, "j1", &RateMeter{}, now, false)
	if p.Word != "Disk 0 · Copying" || p.Pct != 50 || p.Pct != it.Pct || strings.Join(p.Keep, "|") != "50%|100 MB/s|"+it.Eta {
		t.Errorf("%+v against %q %d", p, it.Eta, it.Pct)
	}
	if p.Line != "Disk 0 · Copying · 50% · 20.0 GB to check · 100 MB/s read · 30.0 MB/s sent · "+it.Eta {
		t.Error(p.Line)
	}
	j.offline, j.Status.Disks[0].Transfer.Checkpoint = true, 1<<30
	if p = rpProgressOf(j, nil, now); p.Word != "Disk 0 · Offline" || len(p.Keep) != 1 {
		t.Errorf("offline: %+v", p)
	}
	j.Status.Disks[0].Transfer, j.offline = nil, false
	if p = rpProgressOf(j, nil, now); p.Word != "Initial copy" {
		t.Errorf("an older agent: %+v", p)
	}
}
