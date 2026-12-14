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

func (b *BufferedSource) drainPaced(ctx context.Context, rate int64, send Sender, wait func(context.Context, time.Duration) error) (stats DrainStats, err error) {
	if rate <= 0 {
		return stats, ErrRate
	}
	if send == nil {
		return stats, ErrStream
	}
	start := time.Now()
	backlog, generation, err := b.backlog()
	if err != nil {
		return stats, err
	}
	stats.InitialBacklog = backlog
	var attempts, last uint64
	stats.ConfirmedRecords, err = b.Drain(ctx, func(ctx context.Context, r Record) ([]byte, error) {
		// Payload length is at most 4 MiB. Round up without adding
		// rate-1, which could overflow when rate approaches MaxInt64.
		ns := int64(len(r.Payload)) * int64(time.Second)
		delay := time.Duration(1 + (ns-1)/rate)
		begin := time.Now()
		e := wait(ctx, delay)
		stats.Waiting += time.Since(begin)
		if e != nil {
			return nil, e
		}
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		_, current, e := b.backlog()
		if e != nil {
			return nil, e
		}
		if current != generation {
			return nil, ErrPaused
		}
		attempts++
		last = uint64(len(r.Payload))
		stats.AttemptedBytes += last
		return send(ctx, r)
	})
	stats.ConfirmedBytes = stats.AttemptedBytes
	if attempts > stats.ConfirmedRecords {
		// Drain stops at the first failure. A cancelled wait issued no
		// attempt, while a lost reply leaves exactly one unconfirmed send.
		stats.ConfirmedBytes -= last
	}
	stats.Elapsed = time.Since(start)
	var e error
	stats.FinalBacklog, _, e = b.backlog()
	return stats, errors.Join(err, e)
}
