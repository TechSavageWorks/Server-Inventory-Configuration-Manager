package continuousrepl

import (
	"math/big"
	"time"
)

// RecoveryWorkload describes one measured burst repeated every Interval.
// Include the synthetic offsets in BurstBytes. Assume a full burst at the
// start of each interval, even a partial one. Restart that schedule at
// Resume to cover the worst phase. Goal is measured from Resume. Reserve
// RetryBytes of extra payload work at Resume, with no extra stored copies.
// Rate applies only to this stream, in payload bytes per second.
type RecoveryWorkload struct {
	BurstRecords, BurstBytes int64
	Interval, Outage, Goal   time.Duration
	RetryBytes, Rate         int64
}

// RecoveryPlan estimates one stream. The storage budgets are frame bytes
// including headers. RetentionBytes allows no capture credit through Goal.
// HistoryBytes starts after the last confirmed prefix. Allow separately
// for that prefix, seed, metadata, fixed rings and additional epochs.
//
// Times assume uninterrupted payload service, without scheduling, sync,
// encoding or network overhead. Rates round up to whole bytes per second.
// FirstEmpty is meaningful only with CanCatchUp. TailIfStopped assumes
// the last offer occurs before Goal and the writer then stops.
type RecoveryPlan struct {
	ResumeRecords, ResumeBytes                       int64
	RetentionBytes, RetentionShortfall, HistoryBytes int64
	IncomingRate, RequiredRate                       int64
	CanCatchUp                                       bool
	FirstEmpty, TailIfStopped                        time.Duration
}

// PlanRecovery brackets a writer log sample with source observations.
// During an interrupted release the same change can occupy both journals.
// Refuse overlap instead of counting it twice. Finish Replay first.
// This estimate never authorizes release, delivery or recovery.
func (r *RetentionLog) PlanRecovery(b *BufferedSource, w RecoveryWorkload) (RecoveryPlan, error) {
	first, err := captureWindow(b)
	if err != nil {
		return RecoveryPlan{}, err
	}
	log, err := r.Backlog()
	if err != nil {
		return RecoveryPlan{}, err
	}
	last, err := captureWindow(b)
	if err != nil {
		return RecoveryPlan{}, err
	}
	if first != last {
		return RecoveryPlan{}, ErrBacklogBusy
	}
	if err := first.Head.Stream.check(log.Head.Stream); err != nil {
		return RecoveryPlan{}, err
	}
	if first.Head != log.Released {
		return RecoveryPlan{}, ErrSequence
	}
	return planRecovery(first, log.Stored, w)
}

// Exact arithmetic keeps nanosecond deadlines and products near the
// cursor limit from wrapping. All operands of ceilRatio are nonnegative.
func ceilRatio(n, d *big.Int) *big.Int {
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(n, d, rem)
	if rem.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

func planRecovery(src SourceBacklog, stored RingBacklog, w RecoveryWorkload) (RecoveryPlan, error) {
	if w.Rate <= 0 {
		return RecoveryPlan{}, ErrRate
	}
	if w.Outage < 0 || w.Interval <= 0 || w.Goal <= 0 || w.RetryBytes < 0 {
		return RecoveryPlan{}, ErrCheckpoint
	}
	n, p := w.BurstRecords, w.BurstBytes
	if n < 0 || p < n || n == 0 && p != 0 || n > 0 && (p-1)/n >= maxPayload {
		return RecoveryPlan{}, ErrPayload
	}

	// Use new receivers for every operation. Neither the sample nor the
	// independent overflow checks below may be changed by an intermediate.
	num := big.NewInt
	add := func(a, b *big.Int) *big.Int { return new(big.Int).Add(a, b) }
	mul := func(a, b *big.Int) *big.Int { return new(big.Int).Mul(a, b) }
	sub := func(a, b *big.Int) *big.Int { return new(big.Int).Sub(a, b) }
	second, interval, goal := num(int64(time.Second)), num(int64(w.Interval)), num(int64(w.Goal))
	rate, burst := num(w.Rate), num(p)
	down := ceilRatio(num(int64(w.Outage)), interval)
	live := ceilRatio(goal, interval)
	frames := add(burst, mul(num(n), num(frameHeader)))
	reserve := add(num(stored.StoredBytes), mul(add(down, live), frames))
	history := add(reserve, num(src.Capture.StoredBytes+src.Delivery.StoredBytes))
	records := add(num(int64(src.Records()+stored.Records)), mul(down, num(n)))
	payload := add(num(src.PayloadBytes()+stored.PayloadBytes), mul(down, burst))
	initial := add(payload, num(w.RetryBytes))
	if payload.Sign() == 0 && w.RetryBytes > 0 {
		return RecoveryPlan{}, ErrPayload
	}
	total := add(initial, mul(live, burst))
	demand := mul(burst, second)
	incoming := ceilRatio(demand, interval)

	// A uniform stream of equal bursts has two limiting cases. All work
	// must fit the whole window, and the last burst must fit the fraction
	// left after its arrival. Earlier suffixes have at least as much time
	// per burst as the last one.
	lastWindow := sub(goal, mul(sub(live, num(1)), interval))
	required := ceilRatio(mul(total, second), goal)
	if late := ceilRatio(demand, lastWindow); late.Cmp(required) > 0 {
		required = late
	}
	tail := sub(ceilRatio(mul(total, second), rate), goal)
	if late := sub(ceilRatio(demand, rate), lastWindow); late.Cmp(tail) > 0 {
		tail = late
	}
	if tail.Sign() < 0 {
		tail = num(0)
	}

	// The first k intervals that can absorb the initial backlog satisfy
	// k*(rate*interval - burst*second) >= initial*second.
	spare := sub(mul(rate, interval), demand)
	can := spare.Sign() > 0 || spare.Sign() == 0 && initial.Sign() == 0
	first := num(0)
	if can {
		intervals := num(1)
		if initial.Sign() > 0 {
			intervals = ceilRatio(mul(initial, second), spare)
		}
		first = ceilRatio(mul(add(initial, mul(intervals, burst)), second), rate)
		if intervals.Cmp(live) > 0 {
			live = intervals
		}
	}
	for _, v := range []*big.Int{reserve, history, records, payload, incoming, required, tail, first} {
		if !v.IsInt64() {
			return RecoveryPlan{}, ErrBudget
		}
	}
	// Count the initial writer log once. Admitted records are already
	// included in the source cursor. A finite catch-up may exceed Goal.
	head := add(new(big.Int).SetUint64(src.Head.Cursor), new(big.Int).SetUint64(stored.Records))
	end := add(head, mul(add(down, live), num(n)))
	if !end.IsUint64() {
		return RecoveryPlan{}, ErrSequence
	}
	shortage := reserve.Int64() - stored.CapacityBytes
	if shortage < 0 {
		shortage = 0
	}
	return RecoveryPlan{
		ResumeRecords: records.Int64(), ResumeBytes: payload.Int64(),
		RetentionBytes: reserve.Int64(), RetentionShortfall: shortage, HistoryBytes: history.Int64(),
		IncomingRate: incoming.Int64(), RequiredRate: required.Int64(),
		CanCatchUp: can, FirstEmpty: time.Duration(first.Int64()), TailIfStopped: time.Duration(tail.Int64()),
	}, nil
}

// RateFromSample estimates a pacing limit for RequiredRate from a complete
// uninterrupted drain of a fixed backlog at sampleRate. Use representative
// record sizes and group boundaries. Assume the elapsed cost per byte in
// excess of ideal pacing stays constant, including scheduling delays.
// Recheck under load before relying on the estimate. It changes no rate.
func (p RecoveryPlan) RateFromSample(sampleRate int64, s DrainStats) (int64, error) {
	if sampleRate <= 0 || p.RequiredRate < 0 {
		return 0, ErrRate
	}
	if s.ConfirmedRecords == 0 || s.InitialBacklog != s.ConfirmedRecords || s.FinalBacklog != 0 ||
		s.AttemptedBytes != s.ConfirmedBytes || s.ConfirmedBytes < s.ConfirmedRecords ||
		(s.ConfirmedBytes-1)/s.ConfirmedRecords >= maxPayload ||
		s.Waiting <= 0 || s.Waiting > s.Elapsed {
		return 0, ErrCheckpoint
	}

	// For B bytes measured over E seconds at limit L, the extra time
	// per byte is E/B - 1/L. Only the time left at the requested service
	// rate can be spent pacing. Keep seconds scaled to nanoseconds.
	limit, need := big.NewInt(sampleRate), big.NewInt(p.RequiredRate)
	scaled := new(big.Int).SetUint64(s.ConfirmedBytes)
	scaled.Mul(scaled, big.NewInt(int64(time.Second)))
	if new(big.Int).Mul(limit, big.NewInt(int64(s.Waiting))).Cmp(scaled) < 0 {
		return 0, ErrCheckpoint
	}
	extra := new(big.Int).Mul(limit, big.NewInt(int64(s.Elapsed)))
	extra.Sub(extra, scaled)
	budget := new(big.Int).Mul(scaled, limit)
	left := new(big.Int).Sub(budget, extra.Mul(extra, need))
	if left.Sign() <= 0 {
		return 0, ErrBudget
	}
	result := ceilRatio(budget.Mul(budget, need), left)
	if !result.IsInt64() {
		return 0, ErrBudget
	}
	return result.Int64(), nil
}
