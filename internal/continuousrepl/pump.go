package continuousrepl

import (
	"context"
	"errors"
	"io"
)

// Sender exchanges one record over an already authenticated, pinned channel.
// A transport error never advances the local receipt. The caller owns retry,
// reconnection and backoff.
type Sender func(context.Context, Record) ([]byte, error)

// Drain delivers through the head observed on entry. One owner calls Drain or
// manually delivers records, never both at once. Concurrent capture is allowed.
// No journal lock is held across network I/O. A Pause invalidates this drain
// even if Resume arrives before the reply. A fresh drain retries that record.
func (b *BufferedSource) Drain(ctx context.Context, send Sender) (uint64, error) {
	if send == nil {
		return 0, ErrStream
	}
	tip, err := b.InputHead()
	if err != nil {
		return 0, err
	}
	p, err := b.Progress()
	if err != nil {
		return 0, err
	}
	if p.Paused {
		return 0, ErrPaused
	}
	if p.Phase != Streaming {
		return 0, ErrPhase
	}
	var count uint64
	for cursor := p.AppliedCursor; cursor < tip.Cursor; cursor++ {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		r, err := b.nextForDrain(p.PauseGeneration)
		if errors.Is(err, io.EOF) {
			if err = b.CatchUp(); err != nil && !errors.Is(err, ErrFull) {
				return count, err
			}
			r, err = b.nextForDrain(p.PauseGeneration)
		}
		if err != nil {
			return count, err
		}
		if r.Stream != tip.Stream || r.Stream.Seed.Cursor+r.Sequence != cursor+1 {
			return count, ErrSequence
		}
		raw, err := send(ctx, r)
		if err != nil {
			return count, err
		}
		if err = ctx.Err(); err != nil {
			return count, err
		}
		proof, err := r.VerifyReply(raw)
		if err != nil {
			return count, err
		}
		if err = b.confirmRecord(proof, p.PauseGeneration); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// Check the generation under the same lock as the read or durable
// acknowledgment. A separate Progress call would race with SetPaused.
func (b *BufferedSource) nextForDrain(generation uint64) (Record, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.PauseGeneration != generation {
		return Record{}, ErrPaused
	}
	return b.nextLocked()
}

func (b *BufferedSource) confirmRecord(a Receipt, generation uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.PauseGeneration != generation {
		return ErrPaused
	}
	return b.acknowledgeLocked(a)
}

// FixtureImage independently checks and reconstructs the synthetic target.
// No filesystem restore or promotion is performed.
func (t *Target) FixtureImage() ([]byte, Position, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.check(t.state.ID); err != nil {
		return nil, Position{}, err
	}
	if t.state.Phase != Streaming || t.state.Pending != nil {
		return nil, Position{}, ErrPhase
	}
	image, err := syntheticImage(nil, t)
	if err != nil {
		return nil, Position{}, err
	}
	return image, Position{t.state.ID, t.state.ID.Seed.Cursor + t.state.Applied, t.state.Tail}, nil
}
