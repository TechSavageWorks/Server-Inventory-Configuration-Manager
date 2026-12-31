package main

import (
	"testing"
	"time"
)

// Rule 684: one fast or slow second does not move the time left much, and a
// lasting change of speed is followed.
func TestTransferRateIsSmoothed(t *testing.T) {
	var m replTransferMeter
	now := time.Unix(10000, 0)
	p := vmCopyProgress{PlannedRead: 1 << 40}
	m.sample(p, now, false)
	step := func(rate int64) int64 {
		now = now.Add(time.Second)
		p.BytesRead += rate
		p.BytesSent += rate
		return m.sample(p, now, false).ReadRate
	}
	for i := 0; i < 60; i++ {
		// A 4 MB block every fourth second: 1 MB/s.
		rate := int64(0)
		if i%4 == 0 {
			rate = 4_000_000
		}
		step(rate)
	}
	for i := 0; i < 8; i++ {
		rate := int64(0)
		if i%4 == 0 {
			rate = 4_000_000
		}
		if got := step(rate); got < 800_000 || got > 1_400_000 {
			t.Fatalf("rate = %d, want about 1 MB/s", got)
		}
	}
	got := int64(0)
	for i := 0; i < 120; i++ {
		got = step(10_000_000)
	}
	if got < 9_500_000 {
		t.Fatalf("rate = %d after two minutes at 10 MB/s", got)
	}
}
