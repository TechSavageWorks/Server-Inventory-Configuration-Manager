package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"
)

// MeasuredSender returns the ordinary cumulative receipt and the time
// spent in receiver storage inside this call. Count unknown time as
// response latency. The sender must honor cancellation and must return
// before this owner can serve another stream.
type MeasuredSender func(context.Context, []Record) (receipt []byte, storage time.Duration, err error)

// AdaptiveStep describes one group. Index is -1 if none was selected.
// RetriedBytes counts a repeated attempt known to this owner, including
// after reopening the underlying journals. A new owner cannot infer an
// attempted send from a held group alone. A failed wait sends zero bytes.
type AdaptiveStep struct {
	Index                                        int
	Rate, NextRate                               int64
	AttemptedBytes, RetriedBytes, ConfirmedBytes int64
	ConfirmedRecords                             uint64
	Waiting                                      time.Duration
	Delay                                        GroupDelay
}

// AdaptiveGroups owns serial grouped delivery for a fixed set of streams.
// Do not mix delivery owners or protocols within the epoch. Calls are
// bounded to one group to allow an explicit error, cancellation and
// overload policy in the caller. It never releases a retained writer log,
// resumes a stream, or changes a setting outside this owner.
type AdaptiveGroups struct{ *adaptiveOwner }

type attemptedGroup struct {
	last  Receipt
	count int
}

type adaptiveOwner struct {
	mu      sync.Mutex
	ids     []Stream
	limits  AdaptiveLimits
	states  []feedback
	pending []attemptedGroup
	next    int
	meter   groupMeter
	now     func() time.Time
	wait    func(context.Context, time.Duration) error
}

// NewAdaptiveGroups uses one logical link. Each ready stream gets one
// attempt per rotation regardless of failure or group size. Empty and
// paused streams use no turns. Fairness is per group. Byte shares vary
// by group size. Restart at the ceiling with no saved pacing credit.
func NewAdaptiveGroups(ids []Stream, p AdaptiveLimits) (*AdaptiveGroups, error) {
	if !p.valid() {
		return nil, ErrRate
	}
	if len(ids) == 0 || len(ids) > 64 {
		return nil, ErrCheckpoint
	}
	seen := make(map[string]bool, len(ids))
	o := &adaptiveOwner{
		ids: append([]Stream(nil), ids...), limits: p,
		states: make([]feedback, len(ids)), pending: make([]attemptedGroup, len(ids)),
		now: time.Now, wait: waitPayload,
	}
	for i, id := range o.ids {
		if err := id.validate(); err != nil {
			return nil, err
		}
		if seen[id.Volume] || id.Job != ids[0].Job {
			return nil, ErrStream
		}
		if id.Epoch != ids[0].Epoch {
			return nil, ErrEpoch
		}
		seen[id.Volume] = true
		o.states[i].rate = p.Maximum
	}
	return &AdaptiveGroups{o}, nil
}

// Step uses the supplied handles in registration order. After an error
// retain the original journals and resolve the cause before retrying.
// Sample only one candidate at a time so a busy capture owner cannot
// hold up the other streams. With no eligible candidate return
// ErrBacklogBusy for any unavailable sample or ErrPaused for a pause.
// An empty step is never an atomic snapshot or a recovery point.
func (a *AdaptiveGroups) Step(ctx context.Context, sources []*BufferedSource, send MeasuredSender) (out AdaptiveStep, err error) {
	out.Index = -1
	if a == nil || a.adaptiveOwner == nil {
		return out, ErrCheckpoint
	}
	if !a.mu.TryLock() {
		return out, ErrBacklogBusy
	}
	defer a.mu.Unlock()
	if send == nil {
		return out, ErrStream
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	start := a.now()
	if len(sources) != len(a.ids) {
		return out, ErrCheckpoint
	}
	paused, busy := false, false
	for n := range a.ids {
		i := (a.next + n) % len(a.ids)
		sample, e := TryBacklogs(a.ids[i:i+1], sources[i:i+1])
		if errors.Is(e, ErrBacklogBusy) {
			busy = true
			continue
		}
		if e != nil {
			return out, e
		}
		s := sample[0]
		if s.Paused {
			paused = true
			continue
		}
		if s.Records() == 0 {
			if a.pending[i].count != 0 {
				return out, ErrReconcile
			}
			continue
		}
		a.next = (i + 1) % len(a.ids)
		return a.transfer(ctx, start, i, s, sources[i], send)
	}
	a.meter = groupMeter{}
	if busy {
		return out, ErrBacklogBusy
	}
	if paused {
		return out, ErrPaused
	}
	return out, nil
}

func (a *adaptiveOwner) transfer(ctx context.Context, start time.Time, i int, s SourceBacklog, b *BufferedSource, send MeasuredSender) (AdaptiveStep, error) {
	state := &a.states[i]
	out := AdaptiveStep{Index: i, Rate: state.rate, NextRate: state.rate}
	if s.Records() > s.Head.Cursor {
		return out, ErrReconcile
	}
	group, err := b.deliveryGroup(s.Head, s.Head.Cursor-s.Records(), s.PauseGeneration)
	if err != nil {
		return out, err
	}
	// Bind the original boundary and size before calling foreign code.
	last := group[len(group)-1].receipt()
	attempt := attemptedGroup{last, len(group)}
	retry := a.pending[i].count != 0
	if retry && a.pending[i] != attempt {
		return out, ErrReconcile
	}
	expected, err := last.MarshalBinary()
	if err != nil {
		return out, err
	}
	var size int64
	for _, r := range group {
		size += int64(len(r.Payload))
	}
	begin := a.now()
	delay := a.meter.charge(size, state.rate, begin.Sub(start))
	if delay > 0 {
		err = a.wait(ctx, delay)
		out.Waiting = a.now().Sub(begin)
		if err != nil {
			return out, err
		}
		if out.Waiting < delay {
			return out, ErrRate
		}
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	records, generation, err := b.backlog()
	if err != nil {
		return out, err
	}
	if generation != s.PauseGeneration {
		return out, ErrPaused
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if retry {
		out.RetriedBytes = size
	}
	out.AttemptedBytes = size
	a.pending[i] = attempt
	sent := a.now()
	raw, receiver, err := send(ctx, group)
	roundTrip := a.now().Sub(sent)
	if receiver < 0 || receiver > roundTrip {
		receiver = 0
		err = errors.Join(ErrCheckpoint, err)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && !bytes.Equal(raw, expected) {
		err = ErrPayload
	}
	if err == nil {
		err = b.confirmGroup(last, s.PauseGeneration)
	}
	queued := records > uint64(len(group))
	if err == nil {
		out.ConfirmedRecords = uint64(len(group))
		out.ConfirmedBytes = size
		a.pending[i] = attemptedGroup{}
		// Capture may refill a single group while its receipt is in
		// flight. Sample that demand after confirmation. A busy or
		// changed source earns no increase from this optional sample
		// and cannot undo the already durable receipt.
		if !queued && state.rate < a.limits.Maximum {
			fresh, e := TryBacklogs(a.ids[i:i+1], []*BufferedSource{b})
			queued = e == nil && !fresh[0].Paused && fresh[0].PauseGeneration == generation && fresh[0].Records() > 0
		}
	}
	end := a.now()
	a.meter = groupMeter{active: true, service: end.Sub(sent)}
	out.Delay.Response = roundTrip - receiver
	out.Delay.Storage = end.Sub(start) - out.Waiting - out.Delay.Response
	state.observe(a.limits, out.Delay, err != nil, queued)
	out.NextRate = state.rate
	return out, err
}
