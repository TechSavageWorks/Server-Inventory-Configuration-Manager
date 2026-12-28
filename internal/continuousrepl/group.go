package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"math"
)

// A group carries the ordinary, individually chained records. One
// cumulative receipt confirms the entire group. A failed exchange leaves
// the original boundaries in the delivery ring for an identical retry.
const MaxDeliveryGroup = 64

// GroupSender runs outside the journal mutex. As with Drain, a single
// delivery owner must use one protocol throughout an epoch. Do not mix
// group delivery with CatchUp, Next, Acknowledge or single-record Drain.
type GroupSender func(context.Context, []Record) ([]byte, error)

// DrainGroups delivers at most the head seen on entry. Capture may
// continue while the peer is busy. A changed Pause generation requires a
// fresh exchange, even if a subsequent Resume already reached this end.
func (b *BufferedSource) DrainGroups(ctx context.Context, send GroupSender) (uint64, error) {
	if send == nil {
		return 0, ErrStream
	}
	tip, err := b.InputHead()
	if err != nil {
		return 0, err
	}
	start, err := b.Progress()
	if err != nil {
		return 0, err
	}
	if start.Paused {
		return 0, ErrPaused
	}
	if start.Phase != Streaming {
		return 0, ErrPhase
	}
	var count uint64
	for cursor := start.AppliedCursor; cursor < tip.Cursor; {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		group, err := b.deliveryGroup(tip, cursor, start.PauseGeneration)
		if err != nil {
			return count, err
		}
		// The callback receives copies. Do not allow it to change the
		// expected proof, number or identity of records in this request.
		last := group[len(group)-1].receipt()
		expected, err := last.MarshalBinary()
		if err != nil {
			return count, err
		}
		raw, err := send(ctx, group)
		if err != nil {
			return count, err
		}
		if err = ctx.Err(); err != nil {
			return count, err
		}
		if !bytes.Equal(raw, expected) {
			return count, ErrPayload
		}
		if err = b.confirmGroup(last, start.PauseGeneration); err != nil {
			return count, err
		}
		cursor += uint64(len(group))
		count += uint64(len(group))
	}
	return count, nil
}

func (b *BufferedSource) confirmGroup(a Receipt, generation uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.streaming(a.Stream); err != nil {
		return err
	}
	if b.state.PauseGeneration != generation {
		return ErrPaused
	}
	if b.state.Captured != a.Sequence || b.state.Applied >= a.Sequence {
		return ErrSequence
	}
	return b.acknowledgeLocked(a)
}

func (b *BufferedSource) deliveryGroup(tip Position, cursor, generation uint64) ([]Record, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.streaming(tip.Stream); err != nil {
		return nil, err
	}
	s := b.state
	if s.PauseGeneration != generation {
		return nil, ErrPaused
	}
	if s.Pending != nil {
		return nil, ErrPhase
	}
	if s.Applied+s.ID.Seed.Cursor != cursor || cursor >= tip.Cursor {
		return nil, ErrSequence
	}
	if s.Applied == s.Captured {
		if err := b.fillGroup(tip.Cursor - s.ID.Seed.Cursor); err != nil {
			return nil, err
		}
		s = b.state
	}
	// An unacknowledged group must not grow on retry when the producer
	// appends records or the pair is reopened with a larger input head.
	n := s.Captured - s.Applied
	if n == 0 || n > MaxDeliveryGroup || n > tip.Cursor-cursor || s.Used > frameHeader+maxPayload {
		return nil, ErrSequence
	}
	out := make([]Record, 0, n)
	_, _, err := b.scan(s.Captured, func(r Record) error { out = append(out, r); return nil })
	if err != nil {
		return nil, err
	}
	if cursor+n == tip.Cursor && s.Tail != tip.Digest {
		return nil, b.reconcile(ErrPayload)
	}
	return out, nil
}

// transfer(false) verifies the entire retained suffix and persists its
// frontier before any frame is copied. This is the durable intent for an
// empty queue. A failed copy cannot overwrite unacknowledged data. Reopen
// validates the frontier or rejects the epoch. Input space becomes free
// only after publishing and checking the exact group in the delivery ring.
func (b *BufferedSource) fillGroup(through uint64) error {
	if err := b.transfer(false); err != nil {
		return err
	}
	s := b.state
	in := b.input.state
	if s.Applied != s.Captured || s.Used != 0 || s.Captured != in.Applied ||
		s.Deferred == nil || s.Deferred.Cursor != in.Captured+s.ID.Seed.Cursor || s.Deferred.Digest != in.Tail ||
		through <= in.Applied || through > in.Captured {
		return b.reconcile(ErrSequence)
	}
	if through-in.Applied > MaxDeliveryGroup {
		through = in.Applied + MaxDeliveryGroup
	}
	limit := s.Capacity
	if limit > maxPayload+frameHeader {
		limit = maxPayload + frameHeader
	}
	var frames []byte
	_, _, err := b.input.scan(through, func(r Record) error {
		if int64(len(frames)+frameHeader+len(r.Payload)) > limit {
			return ErrFull
		}
		if r.Previous != s.Tail {
			return ErrPayload
		}
		next, err := s.RecordCaptured(s.ID.Epoch, r.Sequence)
		if err != nil {
			return err
		}
		frames = append(frames, r.frame()...)
		s.Checkpoint, s.Tail = next, r.Digest
		return nil
	})
	if err != nil && !errors.Is(err, ErrFull) {
		return b.reconcile(err)
	}
	if len(frames) == 0 {
		return b.reconcile(ErrPayload)
	}
	s.Used = int64(len(frames))
	first := s.Used
	if first > s.Capacity-s.Start {
		first = s.Capacity - s.Start
	}
	if err := b.writeAndSync(s.dataOffset()+s.Start, frames[:first], frames[first:]); err != nil {
		return err
	}
	if s.Captured == in.Captured {
		if s.Tail != in.Tail {
			return b.reconcile(ErrPayload)
		}
		s.Deferred = nil
	}
	if err := b.commit(s); err != nil {
		return err
	}
	in.discard(s.Used, s.Tail)
	in.Applied = s.Captured
	if err := b.input.commit(in); err != nil {
		b.failed = err
		return err
	}
	return nil
}

// ApplyGroup accepts one contiguous group or an entirely committed
// duplicate. Never append the tail of an overlapping request. The stored
// intent binds both the total encoded size and the cumulative digest.
// The existing on-disk header and frame formats remain unchanged.
func (t *Target) ApplyGroup(records []Record) (Receipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.state
	if err := t.streaming(s.ID); err != nil {
		return Receipt{}, err
	}
	if len(records) == 0 || len(records) > MaxDeliveryGroup {
		return Receipt{}, ErrPayload
	}
	var size int64
	for i, r := range records {
		if err := s.ID.check(r.Stream); err != nil {
			return Receipt{}, err
		}
		if r.Sequence == 0 || r.Sequence > math.MaxUint64-s.ID.Seed.Cursor {
			return Receipt{}, ErrSequence
		}
		if !r.valid() {
			return Receipt{}, ErrPayload
		}
		if i > 0 && (r.Sequence != records[i-1].Sequence+1 || r.Previous != records[i-1].Digest) {
			return Receipt{}, ErrSequence
		}
		size += int64(frameHeader + len(r.Payload))
		if size > frameHeader+maxPayload {
			return Receipt{}, ErrPayload
		}
	}
	first, last := records[0], records[len(records)-1]
	if first.Sequence <= s.Applied {
		if last.Sequence > s.Applied {
			return Receipt{}, ErrSequence
		}
		for _, r := range records {
			if _, err := t.duplicate(r); err != nil {
				return Receipt{}, err
			}
		}
		return last.receipt(), nil
	}
	if first.Sequence != s.Applied+1 {
		return Receipt{}, ErrSequence
	}
	if first.Previous != s.Tail {
		return Receipt{}, t.reconcile(ErrPayload)
	}
	wanted := intent{size, last.Digest}
	if s.Pending != nil && *s.Pending != wanted {
		return Receipt{}, t.reconcile(ErrPayload)
	}
	if size > s.Capacity-s.Used {
		return Receipt{}, ErrTargetFull
	}
	next := s.Checkpoint
	frames := make([]byte, 0, size)
	for _, r := range records {
		var err error
		next, err = next.RecordCaptured(s.ID.Epoch, r.Sequence)
		if err != nil {
			return Receipt{}, err
		}
		frames = append(frames, r.frame()...)
	}
	next, err := next.Acknowledge(s.ID.Epoch, last.Sequence)
	if err != nil {
		return Receipt{}, err
	}
	if s.Pending == nil {
		s.Pending = &wanted
		if err = t.commit(s); err != nil {
			return Receipt{}, err
		}
	}
	offset := s.dataOffset() + s.Used
	if err = t.writeAndSync(offset, frames, nil); err != nil {
		return Receipt{}, err
	}
	s.Checkpoint = next
	s.Pending = nil
	s.Used += size
	s.Tail = last.Digest
	if err = t.commit(s); err != nil {
		return Receipt{}, err
	}
	for _, r := range records {
		t.recent.remember(r, offset)
		offset += int64(frameHeader + len(r.Payload))
	}
	return last.receipt(), nil
}
