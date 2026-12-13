package continuousrepl

import (
	"errors"
	"math"
)

// MaxCaptureBatch is the maximum number of records admitted at once.
// It cannot impose a time limit on a stalled producer.
const MaxCaptureBatch = 64

// CaptureBatch reserves space for the whole group before read(0). It calls
// read once per size in index order, copying each result before the next
// call. The writer must wait for admission, must not call back into b, and
// must stop on any error. Callers may reuse the read buffer. Pausing delivery
// does not stop intake. A larger group can delay a concurrent Pause.
//
// The group must fit in the input ring. Its encoded size, including all
// headers, is limited to the size of one maximum-size frame. Each individual
// frame must fit the delivery queue.
// Publication is all or nothing. Delivery, cursors and receipts remain per
// record. As with Capture, an interrupted read requires a new baseline.
func (b *BufferedSource) CaptureBatch(after Position, sizes []int, read func(int) ([]byte, error)) (Position, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.check(after.Stream); err != nil {
		return Position{}, err
	}
	if after != b.head() || uint64(len(sizes)) > math.MaxUint64-after.Cursor {
		return Position{}, ErrSequence
	}
	if read == nil || len(sizes) == 0 || len(sizes) > MaxCaptureBatch {
		return Position{}, ErrPayload
	}
	in := b.input
	if err := in.check(after.Stream); err != nil {
		return Position{}, err
	}
	s := in.state
	if s.Role != inputRole || s.Phase != Streaming || s.Pending != nil {
		return Position{}, ErrCheckpoint
	}
	// A callback may share the caller's sizes slice. Keep admission immutable.
	var limits [MaxCaptureBatch]int
	count := copy(limits[:], sizes)
	var total int64
	for _, n := range limits[:count] {
		if n < 1 || n > maxPayload || int64(frameHeader+n) > b.state.Capacity {
			return Position{}, ErrPayload
		}
		total += int64(frameHeader + n)
	}
	if total > maxPayload+frameHeader || total > s.Capacity {
		return Position{}, ErrPayload
	}
	if total > s.Capacity-s.Used {
		return Position{}, ErrInputFull
	}

	frames := make([]byte, 0, total)
	// The independent zero head is the durable intent for all input frames.
	// Even if every byte lands, a crash before rearming must refuse reopen.
	var uncertain [32]byte
	if err := b.fence.writeAndSync(0, uncertain[:], nil); err != nil {
		b.failed = err
		return Position{}, err
	}
	b.failed = ErrReconcile
	for i, size := range limits[:count] {
		data, err := read(i)
		if err == nil && len(data) != size {
			err = ErrPayload
		}
		if err != nil {
			return Position{}, in.reconcile(err)
		}
		next, r, err := after.advance(data)
		if err != nil {
			return Position{}, in.reconcile(err)
		}
		s.Checkpoint, err = s.RecordCaptured(s.ID.Epoch, r.Sequence)
		if err != nil {
			return Position{}, in.reconcile(err)
		}
		frames = append(frames, r.frame()...)
		after = next
	}

	// Write only unused space. Retained input stays untouched, even when
	// the final frame or its header crosses the end of the ring.
	pos := (s.Start + s.Used) % s.Capacity
	first := total
	if first > s.Capacity-pos {
		first = s.Capacity - pos
	}
	if err := in.writeAndSync(s.dataOffset()+pos, frames[:first], frames[first:]); err != nil {
		return Position{}, errors.Join(ErrReconcile, err)
	}
	s.Used += total
	s.Tail = after.Digest
	if err := in.commit(s); err != nil {
		return Position{}, errors.Join(ErrReconcile, err)
	}
	if err := b.fence.writeAndSync(0, after.Digest[:], nil); err != nil {
		return Position{}, errors.Join(ErrReconcile, err)
	}
	b.failed = nil
	return after, nil
}
