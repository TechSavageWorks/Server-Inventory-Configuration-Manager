package continuousrepl

import (
	"context"
	"math"
	"math/rand"
	"testing"
	"time"
)

func TestGroupTimingRecovery(t *testing.T) {
	// Resume with 72 records, including a fixed retry of eight. Four
	// more arrive immediately, then four every 125 ms through 23.875 s.
	const payload = 4100
	records := make([]TimedRecord, 840)
	for i := range records {
		records[i].PayloadBytes = payload
		if i >= 72 {
			records[i].Ready = time.Duration((i-72)/4) * 125 * time.Millisecond
		}
	}
	s := GroupSchedule{QueueBytes: 8 * (payload + frameHeader), RetryRecords: 8, Goal: 24 * time.Second}
	for _, tc := range []struct {
		rate, minimum             int64
		response, storage, finish time.Duration
	}{
		{143500, 143501, 0, 0, 24000000004},
		{196608, 160187, 20, 0, 23978414714},
		{196608, 220417, 20, 30, 24091829428},
		{262144, 220417, 50, 0, 23987561036},
		{524288, 0, 50, 80, 24067561036},
	} {
		s.Rate = tc.rate
		delay := GroupDelay{tc.response * time.Millisecond, tc.storage * time.Millisecond}
		got, err := s.Earliest(context.Background(), records, delay)
		requireOK(t, err)
		n := time.Duration(got.Groups)
		if got.Finish != tc.finish || got.Possible != (tc.minimum > 0) || got.MinimumRate != tc.minimum ||
			got.Response != n*delay.Response || got.Storage != n*delay.Storage ||
			got.Pacing+got.Response+got.Storage > got.Finish {
			t.Fatalf("rate %d, extra service %v: %+v", s.Rate, delay, got)
		}
	}
}

func TestGroupTimingFromSamples(t *testing.T) {
	ctx := context.Background()
	s := GroupSchedule{QueueBytes: 512, RetryRecords: 2, Rate: 100, Goal: 3 * time.Second}
	records := []TimedRecord{{0, 100}, {0, 50}, {time.Second, 200}, {time.Second, 50}}
	ms := time.Millisecond
	samples := []GroupSample{
		{2, 150, GroupDelay{250 * ms, 250 * ms}},
		{2, 250, GroupDelay{300 * ms, 200 * ms}},
	}
	for _, want := range []GroupTiming{
		{5 * time.Second, 4 * time.Second, 550 * ms, 450 * ms, 0, 2, true, 200},
		{5250 * ms, 4 * time.Second, 550 * ms, 700 * ms, 0, 2, true, 229},
	} {
		got, err := s.FromSamples(ctx, records, samples)
		requireOK(t, err)
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
		samples[1].Delay.Storage += 250 * ms
	}
	// No amount of unused time before the last arrival buys a faster
	// response. With exactly one second left, pacing still needs 1 ns.
	records[2].Ready, records[3].Ready = 5*time.Second, 5*time.Second
	s.Goal = 6 * time.Second
	late, err := s.FromSamples(ctx, records, samples)
	requireOK(t, err)
	if late.Possible || late.MinimumRate != 0 || late.Finish != 8500*ms {
		t.Fatal(late)
	}
	s.Goal++
	boundary, err := s.FromSamples(ctx, records, samples)
	requireOK(t, err)
	if !boundary.Possible || boundary.MinimumRate != 250_000_000_000 {
		t.Fatal(boundary)
	}
}

// Enumerate every partition forward. The small inputs keep the independent
// ceiling formula and the total safely within signed arithmetic.
func allPartitions(s GroupSchedule, records []TimedRecord, d GroupDelay, rate int64) time.Duration {
	best := time.Duration(math.MaxInt64)
	for cuts := 0; cuts < 1<<(len(records)-1); cuts++ {
		start, payload := 0, int64(0)
		var end time.Duration
		for j, r := range records {
			payload += r.PayloadBytes
			if j+1 < len(records) && cuts&(1<<j) == 0 {
				continue
			}
			n := j + 1 - start
			if n > MaxDeliveryGroup || payload+int64(n)*frameHeader > s.QueueBytes ||
				start == 0 && s.RetryRecords > 0 && n != s.RetryRecords {
				break
			}
			if end < r.Ready {
				end = r.Ready
			}
			end += time.Duration((payload*1e9+rate-1)/rate) + d.Storage + d.Response
			start, payload = j+1, 0
		}
		if start == len(records) && end < best {
			best = end
		}
	}
	return best
}

func TestGroupTimingPartitions(t *testing.T) {
	r := rand.New(rand.NewSource(909))
	for trial := 0; trial < 1024; trial++ {
		records := make([]TimedRecord, 1+r.Intn(9))
		s := GroupSchedule{QueueBytes: int64(80 + r.Intn(240)), Rate: 1 + r.Int63n(1e10)}
		var ready time.Duration
		for i := range records {
			if i > 1 {
				ready += time.Duration(r.Intn(4)) * 100
			}
			records[i] = TimedRecord{ready, int64(1 + r.Intn(40))}
		}
		if trial%2 == 0 {
			s.RetryRecords = 1
			if len(records) >= 2 && s.QueueBytes >= 152 && trial%4 == 0 {
				s.RetryRecords = 2
			}
		}
		delay := GroupDelay{time.Duration(r.Intn(10)), time.Duration(r.Intn(100))}
		want := allPartitions(s, records, delay, s.Rate)
		s.Goal = want + time.Duration(trial%3) - 1
		if s.Goal == 0 {
			s.Goal++
		}
		got, err := s.Earliest(context.Background(), records, delay)
		requireOK(t, err)
		if got.Finish != want || got.Possible != (got.MinimumRate > 0) ||
			got.Possible && (allPartitions(s, records, delay, got.MinimumRate) > s.Goal ||
				got.MinimumRate > 1 && allPartitions(s, records, delay, got.MinimumRate-1) <= s.Goal) ||
			!got.Possible && allPartitions(s, records, delay, 1e15) <= s.Goal {
			t.Fatalf("trial %d: %+v, %+v, %v, got %+v want %v", trial, s, records, delay, got, want)
		}
	}
}

func TestGroupTimingBoundaries(t *testing.T) {
	ctx := context.Background()
	s := GroupSchedule{QueueBytes: maxCapacity, Rate: math.MaxInt64, Goal: math.MaxInt64}
	empty, err := s.Earliest(ctx, nil, GroupDelay{})
	requireOK(t, err)
	if empty != (GroupTiming{Possible: true}) {
		t.Fatal(empty)
	}
	// A 65th record or one extra framed byte requires a second wait.
	items := make([]TimedRecord, MaxDeliveryGroup+1)
	for i := range items {
		items[i].PayloadBytes = 1
	}
	for _, records := range [][]TimedRecord{items, {{0, maxPayload - frameHeader}, {0, 1}}} {
		p, err := s.Earliest(ctx, records, GroupDelay{})
		requireOK(t, err)
		if p.Groups != 2 || p.Pacing != 2 || p.MinimumRate != 1 {
			t.Fatal(p)
		}
	}
	// Overflow on the two-group route must not discard a valid one.
	p, err := s.Earliest(ctx, items[:2], GroupDelay{Storage: math.MaxInt64 - 1})
	requireOK(t, err)
	if p.Groups != 1 || p.Finish != math.MaxInt64 || p.MinimumRate != 2e9 {
		t.Fatal(p)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.Earliest(canceled, items, GroupDelay{})
	requireError(t, err, context.Canceled)
	_, err = s.Earliest(ctx, make([]TimedRecord, MaxTimedRecords+1), GroupDelay{})
	requireError(t, err, ErrBudget)
	_, err = s.Earliest(ctx, []TimedRecord{{math.MaxInt64, 1}}, GroupDelay{})
	requireError(t, err, ErrBudget)
	for _, d := range []GroupDelay{{-1, 1}, {1, -1}, {math.MaxInt64, 1}} {
		_, err = s.Earliest(ctx, items, d)
		requireError(t, err, ErrBudget)
	}
	for _, records := range [][]TimedRecord{{{-1, 1}}, {{1, 1}, {0, 1}}} {
		_, err = s.Earliest(ctx, records, GroupDelay{})
		requireError(t, err, ErrSequence)
	}
	for _, size := range []int64{-1, 0, maxPayload + 1, math.MaxInt64} {
		_, err = s.Earliest(ctx, []TimedRecord{{0, size}}, GroupDelay{})
		requireError(t, err, ErrPayload)
	}
	s.RetryRecords = 2
	for _, samples := range [][]GroupSample{
		nil, {{Records: 1, PayloadBytes: 1}}, {{Records: 2, PayloadBytes: 3}},
		{{Records: 2, PayloadBytes: 2}}, {{Records: math.MaxInt, PayloadBytes: 1}},
	} {
		_, err = s.FromSamples(ctx, items, samples)
		requireError(t, err, ErrCheckpoint)
	}
	_, err = s.Earliest(ctx, []TimedRecord{{0, 1}, {1, 1}}, GroupDelay{})
	requireError(t, err, ErrSequence)
	s.QueueBytes = 2*frameHeader + 1
	_, err = s.Earliest(ctx, items, GroupDelay{})
	requireError(t, err, ErrFull)
	_, err = s.Earliest(ctx, []TimedRecord{{0, 40}, {0, 1}}, GroupDelay{})
	requireError(t, err, ErrFull)
	s.Rate = 0
	_, err = s.Earliest(ctx, items, GroupDelay{})
	requireError(t, err, ErrRate)
}

func TestGroupTimingOverflowAndIncompleteSamples(t *testing.T) {
	ctx := context.Background()
	w := GroupSchedule{QueueBytes: frameHeader + 1, Rate: math.MaxInt64, Goal: math.MaxInt64}
	records := []TimedRecord{{0, 1}, {0, 1}, {0, 1}}
	// No split is feasible. The last point cannot reuse a previous
	// search's finish or a wrapped duration from the prior prefix.
	out, err := w.Earliest(ctx, records, GroupDelay{Storage: math.MaxInt64 - 1})
	requireError(t, err, ErrBudget)
	if out != (GroupTiming{}) {
		t.Fatal(out)
	}
	_, err = w.FromSamples(ctx, records[:1], []GroupSample{{1, 1, GroupDelay{math.MaxInt64, 1}}})
	requireError(t, err, ErrBudget)
	_, err = w.FromSamples(ctx, records[:2], []GroupSample{{2, 2, GroupDelay{}}})
	requireError(t, err, ErrCheckpoint)
	w.RetryRecords = MaxDeliveryGroup + 1
	_, err = w.Earliest(ctx, records, GroupDelay{})
	requireError(t, err, ErrCheckpoint)
}

func TestGroupTimingFromDrain(t *testing.T) {
	ctx := context.Background()
	w := GroupSchedule{QueueBytes: 512, RetryRecords: 2, Rate: 200, Goal: 3 * time.Second}
	records := []TimedRecord{{0, 100}, {0, 50}, {0, 200}, {0, 50}}
	ms := time.Millisecond
	samples := []GroupSample{{2, 150, GroupDelay{250 * ms, 250 * ms}}, {2, 250, GroupDelay{300 * ms, 200 * ms}}}
	stats := DrainStats{InitialBacklog: 4, ConfirmedRecords: 4, AttemptedBytes: 400, ConfirmedBytes: 400,
		Waiting: 4100 * ms, Elapsed: 5500 * ms}
	got, err := w.FromDrain(ctx, records, samples, 100, stats)
	requireOK(t, err)
	// At 100 B/s the two groups took four seconds of ideal pacing.
	// Allow once for the extra 100 ms in waits and 400 ms outside them.
	if got.Overhead != 500*ms || got.Finish != 3500*ms || got.MinimumRate != 267 ||
		got.Pacing != 2*time.Second || got.Storage != 450*ms || got.Response != 550*ms {
		t.Fatal(got)
	}
	w.Rate = 100
	same, err := w.FromDrain(ctx, records, samples, 100, stats)
	requireOK(t, err)
	if same.Finish != stats.Elapsed {
		t.Fatal("sample did not reproduce itself", same)
	}
	w.Goal = 1500 * ms
	no, err := w.FromDrain(ctx, records, samples, 100, stats)
	requireOK(t, err)
	if no.Possible || no.MinimumRate != 0 {
		t.Fatal("pacing cannot eliminate local overhead")
	}
	for _, edit := range []func(*DrainStats){
		func(d *DrainStats) { d.InitialBacklog-- }, func(d *DrainStats) { d.ConfirmedRecords-- },
		func(d *DrainStats) { d.FinalBacklog++ }, func(d *DrainStats) { d.AttemptedBytes++ },
		func(d *DrainStats) { d.AttemptedBytes--; d.ConfirmedBytes-- },
		func(d *DrainStats) { d.Waiting = 4*time.Second - 1 },
		func(d *DrainStats) { d.Elapsed = d.Waiting + time.Second - 1 },
	} {
		bad := stats
		edit(&bad)
		p, err := w.FromDrain(ctx, records, samples, 100, bad)
		requireError(t, err, ErrCheckpoint)
		if p != (GroupTiming{}) {
			t.Fatal(p)
		}
	}
	records[3].Ready = 1
	_, err = w.FromDrain(ctx, records, samples, 100, stats)
	requireError(t, err, ErrCheckpoint)
	_, err = w.FromDrain(ctx, records, samples, 0, stats)
	requireError(t, err, ErrRate)
}
