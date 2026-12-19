package continuousrepl

import (
	"context"
	"errors"
	"time"
)

// DrainStats counts record payload bytes including the synthetic offset.
// It excludes serialization, transport overhead, filesystem allocation and
// OS cache traffic. Backlog counts input cursors lacking durable receipts.
type DrainStats struct {
	AttemptedBytes, ConfirmedBytes uint64
	ConfirmedRecords               uint64
	InitialBacklog, FinalBacklog   uint64
	Elapsed, Waiting               time.Duration
}

var ErrRate = errors.New("invalid replication payload rate")

// DrainPaced meters every attempt, including retries, at a positive logical
// byte rate. It deliberately grants no initial burst or credit across calls.
// Use Drain for unpaced delivery. Stats on an I/O failure may be incomplete.
func (b *BufferedSource) DrainPaced(ctx context.Context, bytesPerSecond int64, send Sender) (DrainStats, error) {
	return b.drainPaced(ctx, bytesPerSecond, send, waitPayload)
}

// DrainGroupsPaced charges the entire payload before each group attempt,
// including retransmissions. The rate applies to the bytes in the records,
// excluding framing and transport. A slow rate can hold a full group for
// a long time. Use a cancellable context to interrupt the wait. As with
// DrainGroups, use one delivery owner and one protocol throughout an epoch.
func (b *BufferedSource) DrainGroupsPaced(ctx context.Context, bytesPerSecond int64, send GroupSender) (DrainStats, error) {
	return b.drainGroupsPaced(ctx, bytesPerSecond, send, waitPayload)
}

func waitPayload(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (b *BufferedSource) backlog() (uint64, uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.check(b.state.ID); err != nil {
		return 0, 0, err
	}
	if b.state.Phase != Streaming {
		return 0, 0, ErrPhase
	}
	if b.input.state.Captured < b.state.Applied {
		return 0, 0, ErrReconcile
	}
	return b.input.state.Captured - b.state.Applied, b.state.PauseGeneration, nil
}

type paceCharge func(records, size int) error

func (b *BufferedSource) drainPaced(ctx context.Context, rate int64, send Sender, wait func(context.Context, time.Duration) error) (DrainStats, error) {
	return b.paceDelivery(ctx, rate, send != nil, wait, func(charge paceCharge) (uint64, error) {
		return b.Drain(ctx, func(ctx context.Context, r Record) ([]byte, error) {
			if err := charge(1, len(r.Payload)); err != nil {
				return nil, err
			}
			return send(ctx, r)
		})
	})
}

func (b *BufferedSource) drainGroupsPaced(ctx context.Context, rate int64, send GroupSender, wait func(context.Context, time.Duration) error) (DrainStats, error) {
	return b.paceDelivery(ctx, rate, send != nil, wait, func(charge paceCharge) (uint64, error) {
		return b.DrainGroups(ctx, func(ctx context.Context, group []Record) ([]byte, error) {
			size := 0
			for _, r := range group {
				size += len(r.Payload)
			}
			if err := charge(len(group), size); err != nil {
				return nil, err
			}
			return send(ctx, group)
		})
	})
}

func (b *BufferedSource) paceDelivery(ctx context.Context, rate int64, hasSender bool, wait func(context.Context, time.Duration) error, drain func(paceCharge) (uint64, error)) (stats DrainStats, err error) {
	if rate <= 0 {
		return stats, ErrRate
	}
	if !hasSender {
		return stats, ErrStream
	}
	start := time.Now()
	backlog, generation, err := b.backlog()
	if err != nil {
		return stats, err
	}
	stats.InitialBacklog = backlog
	var attemptedRecords, lastBytes uint64
	stats.ConfirmedRecords, err = drain(func(records, size int) error {
		// Both delivery paths bound the request to at most 4 MiB of
		// payload. Round up without adding rate-1 near MaxInt64.
		ns := int64(size) * int64(time.Second)
		delay := time.Duration(1 + (ns-1)/rate)
		begin := time.Now()
		e := wait(ctx, delay)
		stats.Waiting += time.Since(begin)
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		_, current, e := b.backlog()
		if e != nil {
			return e
		}
		if current != generation {
			return ErrPaused
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		attemptedRecords += uint64(records)
		lastBytes = uint64(size)
		stats.AttemptedBytes += lastBytes
		return nil
	})
	stats.ConfirmedBytes = stats.AttemptedBytes
	if attemptedRecords > stats.ConfirmedRecords {
		// Both protocols stop on the first error. An interrupted wait
		// issues no attempt. A lost receipt leaves exactly one request
		// unconfirmed, even when it covered multiple records.
		stats.ConfirmedBytes -= lastBytes
	}
	stats.Elapsed = time.Since(start)
	var e error
	stats.FinalBacklog, _, e = b.backlog()
	return stats, errors.Join(err, e)
}
