package screens

import (
	"testing"
	"time"
)

func TestRateMeters(t *testing.T) {
	var m rateMeters
	at := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	read := func(n int64, after time.Duration) float64 {
		st := &JobsState{Rows: []JobRow{{Key: "job:a", Percent: 5, BytesRead: n}, {Key: "own", Percent: 5, BytesPerSecond: 7, BytesRead: n}, {Key: "idle", Percent: -1, BytesRead: n}}}
		m.fill(st, at.Add(after))
		if st.Rows[1].speed() != 7 || st.Rows[2].speed() != 0 {
			t.Fatalf("other rows: %v %v", st.Rows[1].speed(), st.Rows[2].speed())
		}
		return st.Rows[0].speed()
	}
	for i, c := range []struct {
		n     int64
		after time.Duration
		want  float64
	}{
		{1000, 0, 0},
		{2000, time.Second, 0},        // too soon to tell
		{5000, 4 * time.Second, 1000}, // 4000 bytes in 4 s
		{13000, 8 * time.Second, 0.7*1000 + 0.3*2000},
		{100, 12 * time.Second, 0}, // started over
	} {
		if v := read(c.n, c.after); v < c.want-0.01 || v > c.want+0.01 {
			t.Errorf("step %d: %v, want %v", i, v, c.want)
		}
	}
}
