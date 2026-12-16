package continuousrepl

import (
	"context"
	"errors"
	"sync"
)

const retentionRole = "retained"

var ErrRetentionFull = errors.New("writer retention log full, keep the offered change")

// RetentionLog buffers immutable synthetic changes outside both source
// rings. A writer must wait for Append before releasing its own input.
// Keep the expected position independently. Never infer it from this file.
// Use a single log and capture owner per stream, in private directories.
type RetentionLog struct {
	log    *journal
	replay sync.Mutex
}

// RetentionBacklog includes every frame still occupying the writer log.
// After an interrupted handoff some may already be in durable capture.
// Released is a capture boundary, never a receipt from the target.
type RetentionBacklog struct {
	Released, Head Position
	Stored         RingBacklog
}

// CreateRetentionLog reserves frame capacity plus a checkpoint page. Use
// the writer's original verified seed, independently of seed delivery.
func CreateRetentionLog(dir string, id Stream, capacity int64) (*RetentionLog, error) {
	if capacity <= frameHeader || capacity > maxCapacity {
		return nil, ErrCheckpoint
	}
	j, err := openJournal(dir, id, retentionRole, capacity, true)
	if err != nil {
		return nil, err
	}
	if err = j.confirmSeed(); err != nil {
		return nil, errors.Join(err, j.Close())
	}
	return &RetentionLog{log: j}, nil
}

// OpenRetentionLog verifies the entire suffix against the independent
// writer's last confirmed position and, optionally, one immutable offer
// with an uncertain reply. Only that offer can complete a pending intent.
// After opening, retry Append with the same position and data before
// issuing further changes. If no intent reached disk, the writer still
// owns the offer and may need to free space by replaying earlier input.
// Never retry an open error with an older position.
func OpenRetentionLog(dir string, confirmed Position, offer []byte) (*RetentionLog, error) {
	through := confirmed
	if offer != nil {
		var err error
		through, err = confirmed.Advance(offer)
		if err != nil {
			return nil, err
		}
	}
	j, err := openJournal(dir, confirmed.Stream, retentionRole, 0, false)
	if err != nil {
		return nil, errors.Join(ErrReconcile, err)
	}
	log := &RetentionLog{log: j}
	s := j.state
	head := retentionHead(s)
	switch {
	case s.Phase != Streaming || s.PauseGeneration != 0:
		err = ErrPhase
	case s.Pending != nil:
		if head != confirmed || offer == nil || s.Pending.Digest != through.Digest ||
			s.Pending.Bytes != int64(frameHeader+len(offer)) {
			err = ErrSequence
		} else {
			_, err = log.Append(confirmed, offer)
		}
	case head != confirmed && head != through:
		err = ErrSequence
	}
	if err != nil {
		return nil, errors.Join(ErrReconcile, err, j.Close())
	}
	return log, nil
}

func retentionHead(s diskState) Position {
	return Position{s.ID, s.ID.Seed.Cursor + s.Captured, s.Tail}
}

func (r *RetentionLog) Close() error {
	r.replay.Lock()
	defer r.replay.Unlock()
	return r.log.Close()
}

// MarkLost durably blocks this log if the producer cannot wait or an
// immutable change disappears. On failure keep the independent loss
// indication and require a fresh epoch even if an old header survives.
func (r *RetentionLog) MarkLost(id Stream) error {
	r.replay.Lock()
	defer r.replay.Unlock()
	j := r.log
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.check(id); err != nil {
		return err
	}
	return j.reconcile(nil)
}

// Append commits one change or accepts an exact retry of the latest one.
// On ErrRetentionFull the writer retains the offered bytes and position.
// A producer that cannot do this must stop and report loss.
func (r *RetentionLog) Append(after Position, payload []byte) (Position, error) {
	j := r.log
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.streaming(after.Stream); err != nil {
		return Position{}, err
	}
	s := j.state
	if int64(len(payload)) > s.Capacity-frameHeader {
		return Position{}, ErrPayload
	}
	next, record, err := after.advance(payload)
	if err != nil {
		return Position{}, err
	}
	head := retentionHead(s)
	if s.Pending == nil && next == head {
		return next, nil
	}
	if after != head {
		return Position{}, ErrSequence
	}
	checkpoint, err := s.RecordCaptured(s.Epoch, record.Sequence)
	if err != nil {
		return Position{}, err
	}
	if err = j.append(record, checkpoint); err != nil {
		if errors.Is(err, ErrFull) {
			return Position{}, ErrRetentionFull
		}
		return Position{}, err
	}
	return next, nil
}

func (r *RetentionLog) Backlog() (RetentionBacklog, error) {
	j := r.log
	j.mu.Lock()
	defer j.mu.Unlock()
	s := j.state
	if err := j.streaming(s.ID); err != nil {
		return RetentionBacklog{}, err
	}
	stored, err := ringBacklog(s)
	if err != nil {
		return RetentionBacklog{}, err
	}
	released := Position{s.ID, s.ID.Seed.Cursor + s.Applied, s.Before}
	return RetentionBacklog{released, retentionHead(s), stored}, nil
}

// Replay transfers at most one bounded batch to durable capture. It may
// instead release a verified prefix already captured before interruption.
// The count is records released from this log. Zero with nil means empty
// at observation. Delivery, Pause and intake of more log records can proceed
// independently. On ErrInputFull drain the source before retrying.
// Never mix capture owners or other intake protocols on the same stream.
func (r *RetentionLog) Replay(ctx context.Context, b *BufferedSource) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	if !r.replay.TryLock() {
		return 0, ErrIntakeBusy
	}
	defer r.replay.Unlock()
	source, err := captureWindow(b)
	if err != nil {
		return 0, err
	}
	batch, err := r.stage(ctx, source)
	if err != nil {
		return 0, err
	}
	tip := source.Head
	if len(batch.sizes) > 0 {
		tip, err = b.CaptureRetained(ctx, source.Head, batch.through, batch.sizes, func(_ context.Context, cursor uint64) ([]byte, error) {
			return batch.payloads[cursor-source.Head.Cursor-1], nil
		})
		if err != nil {
			return 0, err
		}
	}
	return r.release(tip)
}

func captureWindow(b *BufferedSource) (SourceBacklog, error) {
	if b == nil || b.sourceQueue == nil || b.journal == nil || b.input == nil || b.fence == nil {
		return SourceBacklog{}, ErrCheckpoint
	}
	if !b.mu.TryLock() {
		return SourceBacklog{}, ErrIntakeBusy
	}
	defer b.mu.Unlock()
	s, err := b.backlogLocked()
	if err != nil {
		return SourceBacklog{}, err
	}
	if err := verifyWrite(b.fence.file, s.Head.Digest[:], 0); err != nil {
		return SourceBacklog{}, errors.Join(ErrReconcile, err)
	}
	return s, nil
}

type retainedBatch struct {
	sizes    []int
	payloads [][]byte
	through  Position
}

// Never nest the log and source locks. Append cannot overwrite a staged
// record until release has synced. CaptureRetained checks admission again.
func (r *RetentionLog) stage(ctx context.Context, src SourceBacklog) (retainedBatch, error) {
	j := r.log
	j.mu.Lock()
	defer j.mu.Unlock()
	var batch retainedBatch
	if err := j.streaming(src.Head.Stream); err != nil {
		return batch, err
	}
	s := j.state
	seq := src.Head.Cursor - s.ID.Seed.Cursor
	if seq < s.Applied || seq > s.Captured {
		return batch, errors.Join(ErrReconcile, ErrSequence)
	}
	// After an interrupted handoff release checks the exact overlap.
	if seq > s.Applied {
		return batch, nil
	}
	if src.Head.Digest != s.Before {
		return batch, errors.Join(ErrReconcile, ErrPayload)
	}
	if seq == s.Captured {
		return batch, nil
	}
	space := src.Capture.CapacityBytes - src.Capture.StoredBytes
	if space <= frameHeader {
		return batch, ErrInputFull
	}
	if space > maxPayload+frameHeader {
		space = maxPayload + frameHeader
	}
	end := s.Captured
	if end-seq > MaxCaptureBatch {
		end = seq + MaxCaptureBatch
	}
	_, _, err := j.scan(end, func(rec Record) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := int64(frameHeader + len(rec.Payload))
		if size > src.Capture.CapacityBytes || size > src.Delivery.CapacityBytes {
			return ErrPayload
		}
		if size > space {
			return ErrInputFull
		}
		space -= size
		batch.sizes = append(batch.sizes, len(rec.Payload))
		batch.payloads = append(batch.payloads, rec.Payload)
		batch.through = Position{s.ID, s.ID.Seed.Cursor + rec.Sequence, rec.Digest}
		return nil
	})
	if errors.Is(err, ErrInputFull) && len(batch.sizes) > 0 {
		err = nil
	}
	return batch, err
}

func (r *RetentionLog) release(tip Position) (uint64, error) {
	j := r.log
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.streaming(tip.Stream); err != nil {
		return 0, err
	}
	s := j.state
	seq := tip.Cursor - s.ID.Seed.Cursor
	if seq == s.Applied {
		return 0, nil
	}
	if seq < s.Applied || seq > s.Captured || seq-s.Applied > MaxCaptureBatch {
		return 0, errors.Join(ErrReconcile, ErrSequence)
	}
	last, n, err := j.prefix(seq)
	if err != nil {
		return 0, err
	}
	if last.Digest != tip.Digest {
		return 0, errors.Join(ErrReconcile, ErrPayload)
	}
	count := seq - s.Applied
	s.Applied = seq
	s.discard(n, last.Digest)
	if err := j.commit(s); err != nil {
		return 0, err
	}
	return count, nil
}
