package continuousrepl

import (
	"bytes"
	"context"
	"errors"
)

// ErrIntakeBusy means another reader is staging retained input or the
// journal is busy. Back off and retry the same range. No bytes were
// published, but the retained input may already have been read.
var ErrIntakeBusy = errors.New("replication intake busy")

// CaptureRetained copies a bounded batch from a separate, durable,
// immutable writer log. The owner must retain every change until durable
// capture, including across restart, and supply the independent position
// through the last record. Loss of that log requires reconciliation. Never
// use this path to trigger a write or read destructive or live input.
//
// read must honor ctx and return the record at the absolute cursor. It
// can reuse its buffer on the next call. No journal lock is held during
// read. Use one intake owner. Delivery, Pause and Close can proceed while
// input is staged. As with CaptureBatch, Pause does not stop intake.
//
// Cancellation before the final admission leaves the old head intact.
// Once publication starts the normal fence and syncs must finish. Check
// the returned position before releasing the writer's retained records.
func (b *BufferedSource) CaptureRetained(ctx context.Context, after, through Position, sizes []int, read func(context.Context, uint64) ([]byte, error)) (Position, error) {
	if err := ctx.Err(); err != nil {
		return Position{}, err
	}
	if !b.staging.TryLock() {
		return Position{}, ErrIntakeBusy
	}
	defer b.staging.Unlock()
	if !b.mu.TryLock() {
		return Position{}, ErrIntakeBusy
	}
	_, err := b.checkBatchLocked(after, sizes, read != nil)
	b.mu.Unlock()
	if err != nil {
		return Position{}, err
	}
	if err := after.Stream.check(through.Stream); err != nil {
		return Position{}, err
	}
	if through.Cursor != after.Cursor+uint64(len(sizes)) || through.Digest == [32]byte{} {
		return Position{}, ErrSequence
	}

	var limits [MaxCaptureBatch]int
	count := copy(limits[:], sizes)
	var data [MaxCaptureBatch][]byte
	tip := after
	for i, n := range limits[:count] {
		if err := ctx.Err(); err != nil {
			return Position{}, err
		}
		p, err := read(ctx, tip.Cursor+1)
		if err != nil {
			return Position{}, err
		}
		if err := ctx.Err(); err != nil {
			return Position{}, err
		}
		if len(p) != n {
			return Position{}, ErrPayload
		}
		data[i] = bytes.Clone(p)
		tip, err = tip.Advance(data[i])
		if err != nil {
			return Position{}, err
		}
	}
	if tip != through {
		return Position{}, ErrSequence
	}
	if !b.mu.TryLock() {
		return Position{}, ErrIntakeBusy
	}
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Position{}, err
	}
	// Delivery may have moved the ring, or another operation invalidated
	// the source. Recheck the original boundary and use the current offsets.
	return b.captureBatchLocked(after, limits[:count], func(i int) ([]byte, error) {
		return data[i], nil
	})
}
