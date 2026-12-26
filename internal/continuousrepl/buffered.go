package continuousrepl

import (
	"errors"
	"math"
	"path/filepath"
	"sync"
)

// ErrInputFull means the producer has not been called. Drain the queue and
// retry the same input. A live writer that cannot wait would require a reseed.
var ErrInputFull = errors.New("replication input log full")

// BufferedSource owns a second, independently bounded ring for a synchronous
// synthetic producer. All journal operations use the delivery queue mutex.
// The capture ring's Applied field means handed to the durable source queue,
// never applied at the target. Only the delivery queue exports Progress.
type BufferedSource struct {
	*sourceQueue
	input   *journal
	fence   *journal
	staging sync.Mutex // one active retained batch per source
}

// CreateBufferedSource reserves both rings in a private test directory.
// Neither input nor queue capacity includes its checkpoint page.
func CreateBufferedSource(dir string, id Stream, capacity, inputCapacity int64) (*BufferedSource, error) {
	if capacity <= frameHeader || capacity > maxCapacity || inputCapacity <= frameHeader || inputCapacity > maxCapacity {
		return nil, ErrCheckpoint
	}
	return bufferedSource(dir, id, capacity, inputCapacity, true)
}

// OpenBufferedSource requires the original queue, input and independent
// commitment to the producer's head. It never creates missing state.
func OpenBufferedSource(dir string, id Stream) (*BufferedSource, error) {
	return bufferedSource(dir, id, 0, 0, false)
}

func bufferedSource(dir string, id Stream, capacity, inputCapacity int64, create bool) (*BufferedSource, error) {
	q, err := openJournal(dir, id, bufferedRole, capacity, create)
	if err != nil {
		return nil, err
	}
	in, err := openJournal(dir, id, inputRole, inputCapacity, create)
	if err != nil {
		return nil, errors.Join(err, q.Close())
	}
	f, err := openExclusive(filepath.Join(dir, "capture.head"), create)
	if err != nil {
		return nil, errors.Join(err, in.Close(), q.Close())
	}
	b := &BufferedSource{sourceQueue: &sourceQueue{q}, input: in, fence: &journal{file: f}}
	tail := in.state.Tail
	if create {
		err = b.fence.writeAndSync(0, tail[:], nil)
		if err == nil {
			err = syncDirectory(dir)
		}
	} else {
		// Each chain digest already binds stream, seed, sequence and payload.
		// A zero or mismatched head cannot justify continuing this epoch.
		info, statErr := f.Stat()
		switch {
		case statErr != nil:
			err = statErr
		case info.Size() != int64(len(tail)), tail == [32]byte{}, in.state.Pending != nil:
			err = ErrReconcile
		default:
			err = verifyWrite(f, tail[:], 0)
		}
		if err == nil {
			err = f.Sync()
		}
		if err == nil {
			err = b.transfer(false)
		}
	}
	if err != nil {
		return nil, errors.Join(err, b.Close())
	}
	return b, nil
}

func (b *BufferedSource) Close() error {
	// Closing the queue under its lock first excludes any new intake.
	return errors.Join(b.journal.Close(), b.input.Close(), b.fence.Close())
}

// InputHead returns the last committed producer position, which may be ahead
// of both the delivery queue and the receiver.
func (b *BufferedSource) InputHead() (Position, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.check(b.state.ID); err != nil {
		return Position{}, err
	}
	return b.head(), nil
}

func (b *BufferedSource) head() Position {
	s := b.input.state
	return Position{s.ID, s.ID.Seed.Cursor + s.Captured, s.Tail}
}

// Capture admits one change only after reserving enough room and durably
// invalidating the previous head. read must produce exactly size bytes or
// signal loss, and must not call back into b. No input may be consumed before
// read runs. This is a synthetic contract, not a Windows capture provider.
func (b *BufferedSource) Capture(after Position, size int, read func() ([]byte, error)) (Position, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.check(after.Stream); err != nil {
		return Position{}, err
	}
	if after != b.head() || after.Cursor == math.MaxUint64 {
		return Position{}, ErrSequence
	}
	in := b.input
	if read == nil || size < 1 || size > maxPayload {
		return Position{}, ErrPayload
	}
	frameBytes := int64(size + frameHeader)
	if frameBytes > b.state.Capacity || frameBytes > in.state.Capacity {
		return Position{}, ErrPayload
	}
	if frameBytes > in.state.Capacity-in.state.Used {
		return Position{}, ErrInputFull
	}
	// Even a panic, abrupt exit or failed first loss-marker write must
	// leave no usable stale position. Only a complete append can rearm it.
	var uncertain [32]byte
	if err := b.fence.writeAndSync(0, uncertain[:], nil); err != nil {
		b.failed = err
		return Position{}, err
	}
	b.failed = ErrReconcile
	data, err := read()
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
	c, err := in.state.RecordCaptured(after.Stream.Epoch, r.Sequence)
	if err != nil {
		return Position{}, in.reconcile(err)
	}
	if err := in.append(r, c); err != nil {
		return Position{}, errors.Join(ErrReconcile, err)
	}
	if err := b.fence.writeAndSync(0, next.Digest[:], nil); err != nil {
		return Position{}, errors.Join(ErrReconcile, err)
	}
	b.failed = nil
	return next, nil
}

// CatchUp makes the committed input available for ordered delivery. On
// ErrFull, the remainder stays in the input log, even while paused.
func (b *BufferedSource) CatchUp() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.transfer(true)
}

func (b *BufferedSource) transfer(enqueue bool) error {
	if err := b.check(b.state.ID); err != nil {
		return err
	}
	if err := b.input.check(b.state.ID); err != nil {
		return err
	}
	// A crash may leave both rings holding the same prefix. Verify the
	// boundary before reading the suffix or releasing any input.
	view := &inputView{b.head(), &journal{file: b.input.file, state: b.input.state}}
	if err := view.skipTo(b.state); err != nil {
		return b.reconcile(err)
	}
	remaining := view.reader.state
	queued := b.state.Used
	err := b.walk(view, enqueue)
	if err != nil && err != ErrFull {
		return err
	}
	if b.input.state.Applied != b.state.Captured {
		// Both rings use identical frames. While locked, the queue only
		// grows by committed appends. Its byte delta excludes any suffix
		// verified behind a full queue, without another read of the prefix.
		n := b.state.Used - queued
		if n < 0 || n > remaining.Used || b.state.Captured > view.reader.state.Applied {
			return b.reconcile(ErrCheckpoint)
		}
		remaining.discard(n, b.state.Tail)
		remaining.Applied = b.state.Captured
		if e := b.input.commit(remaining); e != nil {
			b.failed = e
			return e
		}
	}
	return err
}

// inputView advances a private read cursor, so a full walk is linear and
// uses one bounded frame at a time, even when a frame wraps the ring.
type inputView struct {
	tip    Position
	reader *journal
}

func (v *inputView) Head() (Position, error) { return v.tip, nil }

func (v *inputView) skipTo(q diskState) error {
	s := &v.reader.state
	if q.Captured < s.Applied || q.Captured > s.Captured {
		return ErrSequence
	}
	if q.Captured != s.Applied {
		r, n, err := v.reader.prefix(q.Captured)
		if err != nil {
			return err
		}
		s.discard(n, r.Digest)
		s.Applied = q.Captured
	}
	if s.Before != q.Tail {
		return ErrPayload
	}
	return nil
}

func (v *inputView) Change(cursor uint64) ([]byte, error) {
	s := &v.reader.state
	if s.Applied >= s.Captured || cursor != s.ID.Seed.Cursor+s.Applied+1 {
		return nil, ErrSequence
	}
	r, n, err := v.reader.prefix(s.Applied + 1)
	if err != nil {
		return nil, err
	}
	s.discard(n, r.Digest)
	s.Applied++
	return r.Payload, nil
}
