package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"sync"
)

// Unlike a plain reservation, an unfinished observation cannot be resumed
// by supplying only a signed replacement. No history is known to be intact
// until the capture stream and the writer agree at the same stop.
const fileObserving filePhase = 4

// FileObserver runs one bounded cooperative writer interval. Submit the
// provider's events to record in order. After stopping the writer, drain
// and join the provider, then return its exact stopped inventory plus the
// independent writer's signature. Report any loss or uncertain stop as
// an error, even if the inventory looks right. Do not retain record.
//
// The writer must sign its own FileSet.Replace result from its separate
// trace and inventory. Never derive its signature from the provider's data.
type FileObserver func(ctx context.Context, record func(FileChange) error) (FileStop, []byte, error)

// CaptureFiles grants one writer interval and prepares the matching set.
// The log is marked before the writer can run. Any gap, callback failure,
// cancellation or crash before agreement leaves the log blocked, including
// after restart. Reconcile against a fresh trusted baseline. Never retry
// the writer to settle an unknown result. A lost final confirmation may
// permit Prepare of exactly the independently verified signed successor.
//
// Stage and Publish remain separate. Keep both traces and the stopped
// writer evidence until those checks succeed. This verifies supplied
// evidence only. It cannot detect a loss shared by both inputs.
func (g *GuardedFiles) CaptureFiles(ctx context.Context, previous FileSet, operation [16]byte, observe FileObserver) (FileSet, error) {
	if err := ctx.Err(); err != nil {
		return FileSet{}, err
	}
	if g == nil || g.local == nil || previous.pin == [32]byte{} || operation == [16]byte{} ||
		operation == previous.anchor.Operation || previous.anchor.Cursor >= math.MaxUint64-1 || observe == nil {
		return FileSet{}, ErrCheckpoint
	}
	a := g.local
	current := a.word(fileCurrent, previous.pin, [16]byte{})
	if err := a.witness.compare(current, nil); err != nil {
		return FileSet{}, err
	}
	pending := a.word(fileObserving, previous.pin, operation)
	job := previous.anchor.Job
	if err := g.confirm(job, current, pending, false); err != nil {
		return FileSet{}, err
	}
	if err := a.Reserve(previous, operation); err != nil {
		return FileSet{}, errors.Join(ErrReconcile, err)
	}
	if err := ctx.Err(); err != nil {
		return FileSet{}, errors.Join(ErrReconcile, err)
	}

	batch := fileObservations{ctx: ctx, cursor: previous.anchor.Cursor, remaining: 2 * maxFixtureImage}
	stop, signature, err := observe(ctx, batch.record)
	changes, loss := batch.finish()
	if err != nil || loss != nil || ctx.Err() != nil {
		return FileSet{}, errors.Join(ErrReconcile, err, loss, ctx.Err())
	}
	next, err := previous.Replace(ctx, operation, changes, stop)
	if err != nil {
		return FileSet{}, errors.Join(ErrReconcile, err)
	}
	if !next.signed(a.key[:], signature) {
		return FileSet{}, errors.Join(ErrReconcile, ErrWriterPin)
	}
	reserved := a.word(fileReserved, previous.pin, operation)
	if err := a.witness.compare(reserved, nil); err != nil {
		return FileSet{}, errors.Join(ErrReconcile, err)
	}
	if err := ctx.Err(); err != nil {
		return FileSet{}, errors.Join(ErrReconcile, err)
	}
	// Complete both commits once the first starts. A failed reply never
	// grants an additional capture interval.
	prepared := a.word(filePrepared, next.pin, [16]byte{})
	if err := g.confirm(job, pending, prepared, false); err != nil {
		return FileSet{}, err
	}
	if err := a.Prepare(next, signature); err != nil {
		return FileSet{}, err
	}
	return next, nil
}

// Copy bounded inputs at admission so a provider can reuse its buffer.
// Replace enforces the tighter live size, growth and identity rules at the
// stop. Latch the first failure even if the provider ignores the result.
type fileObservations struct {
	mu        sync.Mutex
	ctx       context.Context
	cursor    uint64
	remaining int
	changes   []FileChange
	loss      error
	closed    bool
}

func (b *fileObservations) record(c FileChange) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrPhase
	}
	if b.loss != nil {
		return b.loss
	}
	switch {
	case b.ctx.Err() != nil:
		b.loss = b.ctx.Err()
	case c.Cursor != b.cursor+1 || c.Cursor == math.MaxUint64:
		b.loss = ErrSequence
	case len(b.changes) >= maxSetChanges || len(c.Data) > b.remaining:
		b.loss = ErrBudget
	case !validFileLabel(c.Name) || c.ID == 0 || c.Offset < 0 || c.Offset > maxFixtureImage ||
		c.Action < CreateFile || c.Action > DeleteFile || (c.Action == WriteFile) != (len(c.Data) > 0) ||
		len(c.Data) > maxPayload:
		b.loss = ErrPayload
	default:
		c.Name = strings.Clone(c.Name)
		c.Data = bytes.Clone(c.Data)
		b.changes = append(b.changes, c)
		b.remaining -= len(c.Data)
		b.cursor = c.Cursor
		return nil
	}
	b.loss = errors.Join(ErrReconcile, b.loss)
	return b.loss
}

func (b *fileObservations) finish() ([]FileChange, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	changes := b.changes
	b.changes = nil
	return changes, b.loss
}
