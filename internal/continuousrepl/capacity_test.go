package continuousrepl

import (
	"context"
	"errors"
	"io"
	"math"
	"testing"
	"time"
)

func TestRecoveryPlanJournals(t *testing.T) {
	const frame = frameHeader + 5
	dir, id, q, d := groupPair(t, 2*frame, 8192)
	r := retainedLog(t, dir, id, 3*frame)
	p := id.Boundary()
	for i := 1; i <= 7; i++ {
		p = retainChange(t, r, p, retainedPayload(i))
		if i == 2 || i == 4 {
			releaseCount(t, r, q, 2)
		}
		if i == 2 {
			_, err := q.DrainGroups(context.Background(), func(ctx context.Context, g []Record) ([]byte, error) {
				_, err := groupPost(d)(ctx, g)
				requireOK(t, err)
				return nil, io.ErrUnexpectedEOF
			})
			requireError(t, err, io.ErrUnexpectedEOF)
		}
	}
	requireOK(t, q.SetPaused(id, 1, true))
	w := RecoveryWorkload{BurstRecords: 2, BurstBytes: 10, Interval: 500 * time.Millisecond,
		Outage: 1250 * time.Millisecond, Goal: 2 * time.Second, RetryBytes: 10, Rate: 50}
	got, err := r.PlanRecovery(q, w)
	requireOK(t, err)
	want := RecoveryPlan{
		ResumeRecords: 13, ResumeBytes: 65, RetentionBytes: 17 * frame, RetentionShortfall: 14 * frame, HistoryBytes: 21 * frame,
		IncomingRate: 20, RequiredRate: 58, CanCatchUp: true, FirstEmpty: 2500 * time.Millisecond, TailIfStopped: 300 * time.Millisecond,
	}
	if got != want {
		t.Fatalf("%+v, want %+v", got, want)
	}
	w.Rate = got.RequiredRate
	fast, err := r.PlanRecovery(q, w)
	requireOK(t, err)
	if !fast.CanCatchUp || fast.TailIfStopped != 0 || fast.FirstEmpty > w.Goal {
		t.Fatal(fast)
	}
	w.Rate--
	slow, err := r.PlanRecovery(q, w)
	requireOK(t, err)
	if slow.TailIfStopped == 0 {
		t.Fatal("underestimated minimum rate")
	}

	// Model the exit after capture and before log release. Reporting two
	// copies as two changes or treating the writer log as empty is unsafe.
	tip, err := q.InputHead()
	requireOK(t, err)
	produce(t, q, tip, retainedPayload(5))
	_, err = r.PlanRecovery(q, w)
	requireError(t, err, ErrSequence)
	releaseCount(t, r, q, 1)
	corrected, err := r.PlanRecovery(q, w)
	requireOK(t, err)
	if corrected.ResumeRecords != 13 || corrected.HistoryBytes != want.HistoryBytes || corrected.RetentionBytes != 16*frame {
		t.Fatal(corrected)
	}
	q.mu.Lock()
	_, err = r.PlanRecovery(q, w)
	q.mu.Unlock()
	requireError(t, err, ErrIntakeBusy)
	requireOK(t, r.Close())
	_, err = r.PlanRecovery(q, w)
	if err == nil {
		t.Fatal("used a closed log")
	}
}

type signalHeadRead struct {
	journalFile
	observed chan struct{}
}

func (f *signalHeadRead) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.journalFile.ReadAt(p, off)
	if f.observed != nil {
		close(f.observed)
		f.observed = nil
	}
	return n, err
}

// Pause and Resume leave the head, counts and paused flag unchanged.
// A plan spanning both operations must still reject the older observation.
func TestRecoveryPlanGenerationChange(t *testing.T) {
	dir, id, q, _ := groupPair(t, 8192, 8192)
	r := retainedLog(t, dir, id, 8192)
	first := retainChange(t, r, id.Boundary(), retainedPayload(1))
	releaseCount(t, r, q, 1)
	tip := retainChange(t, r, first, retainedPayload(2))
	w := RecoveryWorkload{Interval: time.Second, Goal: time.Second, Rate: 1000}
	before, err := r.PlanRecovery(q, w)
	requireOK(t, err)

	// Hold the writer sample until both generation changes have completed.
	// The first fence read takes place under the source lock.
	observed := make(chan struct{})
	q.fence.file = &signalHeadRead{q.fence.file, observed}
	changed := make(chan error, 1)
	r.log.mu.Lock()
	// Bound the lock hold even if the planner starts nesting its locks.
	timeout := time.AfterFunc(15*time.Second, r.log.mu.Unlock)
	go func() {
		defer func() {
			if timeout.Stop() {
				r.log.mu.Unlock()
			}
		}()
		select {
		case <-observed:
		case <-time.After(15 * time.Second):
			changed <- errors.New("source observation did not start")
			return
		}
		e := q.SetPaused(id, 1, true)
		if e == nil {
			e = q.SetPaused(id, 2, false)
		}
		changed <- e
	}()
	mixed, err := r.PlanRecovery(q, w)
	requireOK(t, <-changed)
	requireError(t, err, ErrBacklogBusy)
	if mixed != (RecoveryPlan{}) {
		t.Fatal("returned an estimate across Pause generations")
	}
	checkRetention(t, r, first, tip, 5, 8192)
	after, err := r.PlanRecovery(q, w)
	requireOK(t, err)
	if after != before || after.ResumeRecords != 2 || after.ResumeBytes != 10 || after.RetentionShortfall != 0 {
		t.Fatal(before, after)
	}
}

func TestRecoveryPlanMeasuredDemand(t *testing.T) {
	const payload = 4100
	const frame = payload + frameHeader
	ring := func(n int64) RingBacklog {
		return RingBacklog{uint64(n), n * payload, n * frame, n * frame}
	}
	src := SourceBacklog{Delivery: ring(8), Capture: ring(64)}
	w := RecoveryWorkload{BurstRecords: 4, BurstBytes: 4 * payload, Interval: 125 * time.Millisecond, Goal: 24 * time.Second}
	for _, rate := range []int64{64 << 10, 128 << 10, 131200, 192 << 10} {
		w.Rate = rate
		plan, err := planRecovery(src, RingBacklog{CapacityBytes: 408 * frame}, w)
		requireOK(t, err)
		if plan.IncomingRate != 131200 || plan.RequiredRate != 143500 ||
			plan.ResumeRecords != 72 || plan.ResumeBytes != 72*payload ||
			plan.RetentionBytes != 768*frame || plan.RetentionShortfall != 360*frame ||
			plan.HistoryBytes != 840*frame || plan.CanCatchUp != (rate > 131200) {
			t.Fatal(plan)
		}
		// All 840 payloads are owed even when the producer has to wait.
		if plan.CanCatchUp {
			if plan.FirstEmpty <= 0 || plan.FirstEmpty >= w.Goal || plan.TailIfStopped != 0 {
				t.Fatal(plan)
			}
		} else {
			tail := time.Duration((840*payload*int64(time.Second)+rate-1)/rate) - w.Goal
			if plan.FirstEmpty != 0 || plan.TailIfStopped != tail {
				t.Fatal(plan)
			}
		}
		t.Logf("rate %d B/s, plan %+v", rate, plan)
	}
}

// An independent simulation services each interval separately. Work is
// expressed in bytes times nanoseconds so no per-step rounding can drift.
// Unused service in one period cannot pay for a later burst.
func TestRecoveryPlanSimulation(t *testing.T) {
	const unit = int64(time.Second)
	trials := 0
	for _, period := range []time.Duration{125 * time.Millisecond, 333 * time.Millisecond, time.Second} {
		for _, goal := range []time.Duration{time.Millisecond, period, period + time.Nanosecond, 2*period + period/3, 5 * period} {
			for _, pending := range []int64{0, 3, 7} {
				for _, bytes := range []int64{0, 1, 9} {
					for _, rate := range []int64{1, 3, 8, 9, 10, 27, 72, 73, 500} {
						w := RecoveryWorkload{BurstBytes: bytes, Interval: period, Goal: goal, Rate: rate}
						if bytes > 0 {
							w.BurstRecords = 1
						}
						src := SourceBacklog{}
						if pending != 0 {
							src.Delivery = RingBacklog{1, pending, pending + frameHeader, 8192}
						}
						plan, err := planRecovery(src, RingBacklog{}, w)
						requireOK(t, err)
						tail := func(speed int64) int64 {
							work := pending * unit
							for elapsed := time.Duration(0); elapsed < goal; elapsed += period {
								span := period
								if elapsed+span > goal {
									span = goal - elapsed
								}
								work += bytes*unit - speed*int64(span)
								if work < 0 {
									work = 0
								}
							}
							return work
						}
						residual := tail(rate)
						if int64(plan.TailIfStopped) != (residual+rate-1)/rate ||
							tail(plan.RequiredRate) != 0 || plan.RequiredRate > 0 && tail(plan.RequiredRate-1) == 0 {
							t.Fatalf("wrong bandwidth at %+v with %d pending: %+v", w, pending, plan)
						}
						work := pending * unit
						first := time.Duration(-1)
						for i := 0; i < 128; i++ {
							work += bytes * unit
							if work <= int64(period)*rate {
								first = time.Duration(i)*period + time.Duration((work+rate-1)/rate)
								break
							}
							work -= int64(period) * rate
						}
						if plan.CanCatchUp != (first >= 0) || first >= 0 && plan.FirstEmpty != first {
							t.Fatalf("wrong first empty at %+v with %d pending: %+v, want %s", w, pending, plan, first)
						}
						trials++
					}
				}
			}
		}
	}
	t.Logf("%d burst and deadline comparisons", trials)
}

func TestRecoveryPlanBoundaries(t *testing.T) {
	base := RecoveryWorkload{Rate: 1, Interval: time.Second, Goal: time.Second}
	for _, tc := range []struct {
		alter func(*RecoveryWorkload)
		want  error
	}{
		{func(w *RecoveryWorkload) { w.Rate = 0 }, ErrRate},
		{func(w *RecoveryWorkload) { w.Goal = 0 }, ErrCheckpoint},
		{func(w *RecoveryWorkload) { w.Interval = -1 }, ErrCheckpoint},
		{func(w *RecoveryWorkload) { w.Outage = -1 }, ErrCheckpoint},
		{func(w *RecoveryWorkload) { w.RetryBytes = -1 }, ErrCheckpoint},
		{func(w *RecoveryWorkload) { w.RetryBytes = 1 }, ErrPayload},
		{func(w *RecoveryWorkload) { w.BurstRecords = -1 }, ErrPayload},
		{func(w *RecoveryWorkload) { w.BurstRecords = 2; w.BurstBytes = 1 }, ErrPayload},
		{func(w *RecoveryWorkload) { w.BurstRecords = 1; w.BurstBytes = maxPayload + 1 }, ErrPayload},
		{func(w *RecoveryWorkload) { w.BurstBytes = 1 }, ErrPayload},
		{func(w *RecoveryWorkload) { w.BurstRecords = math.MaxInt64; w.BurstBytes = math.MaxInt64 }, ErrBudget},
		{func(w *RecoveryWorkload) {
			w.BurstRecords = 1
			w.BurstBytes = 1
			w.Interval = 1
			w.Goal = math.MaxInt64
		}, ErrBudget},
		{func(w *RecoveryWorkload) { w.BurstRecords = 10000; w.BurstBytes = 1 << 34; w.Goal = 1 }, ErrBudget},
	} {
		w := base
		tc.alter(&w)
		plan, err := planRecovery(SourceBacklog{}, RingBacklog{}, w)
		if !errors.Is(err, tc.want) || plan != (RecoveryPlan{}) {
			t.Fatalf("invalid input %+v gave %+v, %v", w, plan, err)
		}
	}
	src := SourceBacklog{Head: Position{Cursor: math.MaxUint64}, Capture: RingBacklog{1, 1, frameHeader + 1, 8192}}
	base.Rate = math.MaxInt64
	plan, err := planRecovery(src, RingBacklog{}, base)
	requireOK(t, err)
	if !plan.CanCatchUp || plan.FirstEmpty != time.Nanosecond {
		t.Fatal(plan)
	}
	base.BurstRecords, base.BurstBytes = 1, 1
	_, err = planRecovery(src, RingBacklog{}, base)
	requireError(t, err, ErrSequence)
	base.Rate = 2
	src.Head.Cursor--
	src.Capture = RingBacklog{1, 2, frameHeader + 2, 8192}
	_, err = planRecovery(src, RingBacklog{}, base)
	requireError(t, err, ErrSequence)
}

func TestRecoveryRateFromSample(t *testing.T) {
	// 1,000 bytes at 500 B/s with half a second of extra work.
	// The remaining time at a goal of 800 B/s is 0.75 seconds per kB.
	sample := DrainStats{InitialBacklog: 10, ConfirmedRecords: 10, AttemptedBytes: 1000, ConfirmedBytes: 1000, Waiting: 2 * time.Second, Elapsed: 2500 * time.Millisecond}
	p := RecoveryPlan{RequiredRate: 800}
	rate, err := p.RateFromSample(500, sample)
	requireOK(t, err)
	if rate != 1334 {
		t.Fatal(rate)
	}
	_, err = p.RateFromSample(0, sample)
	requireError(t, err, ErrRate)
	for _, alter := range []func(*DrainStats){
		func(s *DrainStats) { s.InitialBacklog++ },
		func(s *DrainStats) { s.FinalBacklog++ },
		func(s *DrainStats) { s.AttemptedBytes++ },
		func(s *DrainStats) { s.Waiting-- },
		func(s *DrainStats) { s.Waiting = s.Elapsed + 1 },
		func(s *DrainStats) { s.ConfirmedRecords = 0; s.InitialBacklog = 0 },
		func(s *DrainStats) { s.AttemptedBytes = math.MaxUint64; s.ConfirmedBytes = math.MaxUint64 },
	} {
		bad := sample
		alter(&bad)
		_, err = p.RateFromSample(500, bad)
		requireError(t, err, ErrCheckpoint)
	}
	p.RequiredRate = 2000
	_, err = p.RateFromSample(500, sample)
	requireError(t, err, ErrBudget)
	sample.Elapsed = sample.Waiting
	p.RequiredRate = math.MaxInt64
	rate, err = p.RateFromSample(500, sample)
	requireOK(t, err)
	if rate != p.RequiredRate {
		t.Fatal(rate)
	}
}
