package continuousrepl

import (
	"context"
	"testing"
	"time"
)

func TestGroupTimingHistory(t *testing.T) {
	ctx := context.Background()
	w := GroupSchedule{QueueBytes: 512, Rate: 4_000_000_000, Goal: 6}
	input := []TimedRecord{{0, 1}, {0, 1}, {0, 1}, {0, 1}}
	// One charge plus four ns of response, or four charges plus two ns
	// of local work. At 4 GB/s the split trace finishes last, but at the
	// threshold both finish together. One byte/s less misses on the first.
	whole := GroupObservation{
		Rate: 4_000_000_000,
		Stats: DrainStats{InitialBacklog: 4, ConfirmedRecords: 4, AttemptedBytes: 4,
			ConfirmedBytes: 4, Waiting: 1, Elapsed: 5},
		Samples: []GroupSample{{4, 4, GroupDelay{Response: 4}}},
	}
	part := GroupSample{Records: 1, PayloadBytes: 1}
	split := GroupObservation{
		Rate: 1_000_000_000,
		Stats: DrainStats{InitialBacklog: 4, ConfirmedRecords: 4, AttemptedBytes: 4,
			ConfirmedBytes: 4, Waiting: 4, Elapsed: 6},
		Samples: []GroupSample{part, part, part, part},
	}
	history := []GroupObservation{whole, split}
	for _, h := range [][]GroupObservation{history, {split, whole, split}} {
		got, err := w.FromHistory(ctx, input, h)
		requireOK(t, err)
		if got != (GroupTimingRange{Fastest: 5, Slowest: 6, Possible: true, MinimumRate: 2_000_000_000}) {
			t.Fatal(got)
		}
	}
	w.Rate = 2_000_000_000
	got, err := w.FromHistory(ctx, input, history)
	requireOK(t, err)
	if got.Fastest != 6 || got.Slowest != 6 || got.MinimumRate != w.Rate {
		t.Fatal(got)
	}
	w.Rate--
	got, err = w.FromHistory(ctx, input, history)
	requireOK(t, err)
	if got.Slowest != 7 || got.Fastest != 6 || !got.Possible {
		t.Fatal(got)
	}
	w.Goal = 5
	got, err = w.FromHistory(ctx, input, history)
	requireOK(t, err)
	if got.Possible || got.MinimumRate != 0 || got.Slowest != 7 || got.Fastest != 6 {
		t.Fatal("impossible trace lost", got)
	}
	// An impossible earlier observation must not mask a malformed one.
	bad := whole
	bad.Stats.FinalBacklog = 1
	got, err = w.FromHistory(ctx, input, []GroupObservation{split, bad})
	requireError(t, err, ErrCheckpoint)
	if got != (GroupTimingRange{}) {
		t.Fatal(got)
	}
}

func TestGroupTimingHistoryLimits(t *testing.T) {
	ctx := context.Background()
	s := GroupSchedule{QueueBytes: 512, RetryRecords: 1, Rate: 100, Goal: 2 * time.Second}
	input := []TimedRecord{{0, 100}}
	h := GroupObservation{
		Rate: 50,
		Stats: DrainStats{InitialBacklog: 1, ConfirmedRecords: 1, AttemptedBytes: 100,
			ConfirmedBytes: 100, Waiting: 2 * time.Second, Elapsed: 3 * time.Second},
		Samples: []GroupSample{{1, 100, GroupDelay{Storage: time.Second}}},
	}
	set := make([]GroupObservation, MaxGroupObservations+1)
	for i := range set {
		set[i] = h
	}
	got, err := s.FromHistory(ctx, input, set[:MaxGroupObservations])
	requireOK(t, err)
	if got.Fastest != s.Goal || got.Slowest != s.Goal || !got.Possible || got.MinimumRate != s.Rate {
		t.Fatal(got)
	}
	_, err = s.FromHistory(ctx, input, set)
	requireError(t, err, ErrBudget)
	_, err = s.FromHistory(ctx, input, nil)
	requireError(t, err, ErrCheckpoint)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.FromHistory(canceled, input, set[:1])
	requireError(t, err, context.Canceled)
	set[1].Rate = 0
	got, err = s.FromHistory(ctx, input, set[:2])
	requireError(t, err, ErrRate)
	if got != (GroupTimingRange{}) {
		t.Fatal("partial history escaped", got)
	}
}
