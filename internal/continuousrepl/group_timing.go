package continuousrepl

import (
	"context"
	"math"
	"time"
)

// TimedRecord describes one payload in delivery order. Ready is measured
// from Resume. Include synthetic offsets in PayloadBytes, without framing.
type TimedRecord struct {
	Ready        time.Duration
	PayloadBytes int64
}

// GroupDelay models serial service in addition to the pacing wait. Count
// response latency and storage work in disjoint intervals. Exclude waiting
// for input. Do not count the receiver's storage time twice.
type GroupDelay struct {
	Response, Storage time.Duration
}

func (d GroupDelay) valid() bool {
	return d.Response >= 0 && d.Storage >= 0 && d.Response <= math.MaxInt64-d.Storage
}

// GroupSample records the boundaries and extra service time of one group.
// Supply one complete representative trace, including the fixed retry once.
type GroupSample struct {
	Records      int
	PayloadBytes int64
	Delay        GroupDelay
}

// GroupSchedule describes one finite ordered workload. QueueBytes is the
// delivery ring capacity including frame headers. RetryRecords fixes the
// exact first group if a previous receipt was lost before Resume. Rate is
// payload bytes per second. Goal is measured from Resume.
type GroupSchedule struct {
	QueueBytes   int64
	RetryRecords int
	Rate         int64
	Goal         time.Duration
}

// GroupTiming reports the modeled finish at Rate. Any time outside Pacing,
// Response, Storage and Overhead is waiting for input. Possible means some
// positive rate meets Goal under these assumptions. MinimumRate is the smallest such
// whole rate, zero for no work or an impossible goal. No settings change.
type GroupTiming struct {
	Finish, Pacing, Response, Storage, Overhead time.Duration
	Groups                                      int
	Possible                                    bool
	MinimumRate                                 int64
}

// MaxTimedRecords bounds both the input and the scheduling search.
const MaxTimedRecords = 4096

// Earliest chooses the best legal grouping with knowledge of all future
// arrivals and one constant delay per group. With lower bounds on service
// cost this is an optimistic limit. The live drain cannot see future input
// and may have to send smaller groups. Never promise a deadline from this.
func (s GroupSchedule) Earliest(ctx context.Context, records []TimedRecord, delay GroupDelay) (GroupTiming, error) {
	return s.estimate(ctx, records, delay, nil)
}

// FromSamples recalculates timing and the rate threshold for the supplied
// groups, holding their measured costs and boundaries fixed across rates.
// Refresh the samples when the workload or service changes. A different
// rate can change real grouping, contention and latency.
func (s GroupSchedule) FromSamples(ctx context.Context, records []TimedRecord, samples []GroupSample) (GroupTiming, error) {
	if len(records) > 0 && len(samples) == 0 {
		return GroupTiming{}, ErrCheckpoint
	}
	return s.estimate(ctx, records, GroupDelay{}, samples)
}

// FromDrain also accounts for observed timer overshoot, source journals
// and other local work. Use a completed, uninterrupted DrainGroupsPaced
// with a fixed backlog, no new arrivals and a sample for each group in
// order. Response and Storage must exclude the pacing wait. Assume the
// remaining overhead stays constant for this workload. Allow separately
// for variation between runs. Never apply this estimate automatically.
func (s GroupSchedule) FromDrain(ctx context.Context, records []TimedRecord, samples []GroupSample, sampleRate int64, stats DrainStats) (GroupTiming, error) {
	if err := ctx.Err(); err != nil {
		return GroupTiming{}, err
	}
	if sampleRate <= 0 {
		return GroupTiming{}, ErrRate
	}
	if len(records) == 0 || len(samples) == 0 || stats.InitialBacklog != uint64(len(records)) ||
		stats.ConfirmedRecords != stats.InitialBacklog || stats.FinalBacklog != 0 ||
		stats.AttemptedBytes != stats.ConfirmedBytes || stats.Waiting <= 0 || stats.Waiting > stats.Elapsed {
		return GroupTiming{}, ErrCheckpoint
	}
	path, err := s.points(records, GroupDelay{}, samples)
	if err != nil {
		return GroupTiming{}, err
	}
	last := path[len(path)-1]
	if last.ready != 0 || stats.ConfirmedBytes != uint64(last.bytes) {
		return GroupTiming{}, ErrCheckpoint
	}
	// Subtract from disjoint measured intervals, rejecting overlapping
	// costs and a wait shorter than the sum of rounded group charges.
	slip, local := stats.Waiting, stats.Elapsed-stats.Waiting
	for i, p := range path[1:] {
		wait := groupWait(p.bytes-path[i].bytes, sampleRate)
		service := p.delay.Response + p.delay.Storage
		if wait > slip || service > local {
			return GroupTiming{}, ErrCheckpoint
		}
		slip -= wait
		local -= service
	}
	// All work is available at zero. The position of this extra time
	// cannot affect grouping or the completion time.
	path[0].finish = slip + local
	return s.timeGroups(ctx, path)
}

// A point is a permitted group end. The possible preceding ends form a
// contiguous range [first, i). A fixed group has exactly one predecessor.
type groupPoint struct {
	first    int
	bytes    int64 // cumulative payload
	ready    time.Duration
	delay    GroupDelay
	finish   time.Duration
	previous int
}

func (s GroupSchedule) points(records []TimedRecord, cost GroupDelay, samples []GroupSample) ([]groupPoint, error) {
	if s.Rate <= 0 {
		return nil, ErrRate
	}
	if s.QueueBytes <= frameHeader || s.QueueBytes > maxCapacity || s.Goal <= 0 ||
		s.RetryRecords < 0 || s.RetryRecords > MaxDeliveryGroup || s.RetryRecords > len(records) ||
		len(samples) > len(records) {
		return nil, ErrCheckpoint
	}
	if len(records) > MaxTimedRecords || !cost.valid() {
		return nil, ErrBudget
	}
	if s.RetryRecords > 0 && records[s.RetryRecords-1].Ready != 0 {
		return nil, ErrSequence
	}
	limit := s.QueueBytes
	if limit > maxPayload+frameHeader {
		limit = maxPayload + frameHeader
	}
	// At most MaxTimedRecords * maxPayload bytes. Check each frame
	// independently before adding it to the cumulative payload.
	prefix := make([]int64, len(records)+1)
	for i, r := range records {
		if r.Ready < 0 || i > 0 && r.Ready < records[i-1].Ready {
			return nil, ErrSequence
		}
		if r.PayloadBytes <= 0 || r.PayloadBytes > maxPayload {
			return nil, ErrPayload
		}
		if r.PayloadBytes > limit-frameHeader {
			return nil, ErrFull
		}
		prefix[i+1] = prefix[i] + r.PayloadBytes
	}
	fits := func(i, j int) bool {
		return j-i <= MaxDeliveryGroup && prefix[j]-prefix[i]+int64(j-i)*frameHeader <= limit
	}
	path := make([]groupPoint, 1, len(prefix))
	add := func(first, end int, d GroupDelay) {
		path = append(path, groupPoint{first: first, bytes: prefix[end], ready: records[end-1].Ready, delay: d})
	}
	if len(samples) > 0 {
		i := 0
		for k, sample := range samples {
			n := sample.Records
			if n < 1 || n > len(records)-i || k == 0 && s.RetryRecords > 0 && n != s.RetryRecords ||
				!fits(i, i+n) || prefix[i+n]-prefix[i] != sample.PayloadBytes {
				return nil, ErrCheckpoint
			}
			if !sample.Delay.valid() {
				return nil, ErrBudget
			}
			i += n
			add(k, i, sample.Delay)
		}
		if i != len(records) {
			return nil, ErrCheckpoint
		}
		return path, nil
	}
	// Collapse the initial retry into one mandatory step. No later group
	// can split it or include more records in that same attempt.
	first, base := 0, 0
	if n := s.RetryRecords; n > 0 {
		if !fits(0, n) {
			return nil, ErrFull
		}
		add(0, n, cost)
		first, base = n, n-1
	}
	for end := s.RetryRecords + 1; end <= len(records); end++ {
		for !fits(first, end) {
			first++
		}
		add(first-base, end, cost)
	}
	return path, nil
}

// Every candidate group fits the protocol's payload bound. The product
// fits in int64. Round each charge up just as DrainGroupsPaced does.
func groupWait(size, rate int64) time.Duration {
	return time.Duration(1 + (size*int64(time.Second)-1)/rate)
}

// For a final group (j,i], start once both the previous prefix and the
// last arrival are ready. An earlier prefix finish can never hurt a later
// group. Ignore overflowing alternatives, which cannot beat a finite one.
func finishGroups(ctx context.Context, path []groupPoint, rate int64) (time.Duration, error) {
	for i := 1; i < len(path); i++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		p := &path[i]
		p.finish = -1
		delay := p.delay.Response + p.delay.Storage
		for j := p.first; j < i; j++ {
			start := path[j].finish
			if start < 0 {
				continue
			}
			if start < p.ready {
				start = p.ready
			}
			wait := groupWait(p.bytes-path[j].bytes, rate)
			if start > math.MaxInt64-delay-wait {
				continue
			}
			end := start + wait + delay
			if p.finish < 0 || end < p.finish {
				p.finish, p.previous = end, j
			}
		}
	}
	return path[len(path)-1].finish, ctx.Err()
}

func (s GroupSchedule) estimate(ctx context.Context, records []TimedRecord, cost GroupDelay, samples []GroupSample) (GroupTiming, error) {
	if err := ctx.Err(); err != nil {
		return GroupTiming{}, err
	}
	path, err := s.points(records, cost, samples)
	if err != nil {
		return GroupTiming{}, err
	}
	return s.timeGroups(ctx, path)
}

func (s GroupSchedule) timeGroups(ctx context.Context, path []groupPoint) (GroupTiming, error) {
	if len(path) == 1 {
		return GroupTiming{Possible: true}, nil
	}
	end, err := finishGroups(ctx, path, s.Rate)
	if err != nil {
		return GroupTiming{}, err
	}
	if end < 0 {
		return GroupTiming{}, ErrBudget
	}
	out := GroupTiming{Finish: end, Overhead: path[0].finish}
	for i := len(path) - 1; i > 0; {
		p := path[i]
		out.Pacing += groupWait(p.bytes-path[p.previous].bytes, s.Rate)
		out.Response += p.delay.Response
		out.Storage += p.delay.Storage
		out.Groups++
		i = p.previous
	}
	// At this upper bound even the largest group takes one nanosecond
	// of pacing. No higher rate can help. Feasibility is monotone even
	// when the best grouping changes at different rates.
	lo, hi := int64(0), int64(maxPayload)*int64(time.Second)
	end, err = finishGroups(ctx, path, hi)
	if err != nil {
		return GroupTiming{}, err
	}
	if end < 0 || end > s.Goal {
		return out, nil
	}
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		end, err = finishGroups(ctx, path, mid)
		if err != nil {
			return GroupTiming{}, err
		}
		if end >= 0 && end <= s.Goal {
			hi = mid
		} else {
			lo = mid
		}
	}
	out.MinimumRate, out.Possible = hi, true
	return out, nil
}
