package continuousrepl

import (
	"errors"
	"math"
)

// Position binds an absolute capture cursor to its complete ordered history.
// A capture owner persists this independently of the bounded source queue.
type Position struct {
	Stream Stream
	Cursor uint64
	Digest [32]byte
}

// Boundary is the position before the first change after a frozen snapshot.
func (id Stream) Boundary() Position {
	return Position{id, id.Seed.Cursor, id.genesis()}
}

func (p Position) advance(change []byte) (Position, Record, error) {
	if p.Cursor < p.Stream.Seed.Cursor || p.Cursor == math.MaxUint64 {
		return Position{}, Record{}, ErrSequence
	}
	if len(change) == 0 || len(change) > maxPayload {
		return Position{}, Record{}, ErrPayload
	}
	p.Cursor++
	r := Record{Stream: p.Stream, Sequence: p.Cursor - p.Stream.Seed.Cursor, Previous: p.Digest, Payload: change}
	r.Digest = r.checksum()
	p.Digest = r.Digest
	return p, r, nil
}

// Advance lets a synthetic producer chain a change before offering it to the
// source. Never replace an unread change or renumber a gap.
func (p Position) Advance(change []byte) (Position, error) {
	next, _, err := p.advance(change)
	return next, err
}

// CaptureLog supplies an independently durable, immutable view of the input.
// Head must report loss (including after restart) instead of returning a stale
// position. Change must retain every input after the last committed capture.
// Neither operation may call back into the source.
type CaptureLog interface {
	Head() (Position, error)
	Change(cursor uint64) ([]byte, error)
}

// OpenSource checks the retained input before exposing even a previously
// confirmed queue. The owner can drain a full ring before retrying CatchUp.
func OpenSource(dir string, id Stream, log CaptureLog) (*Source, error) {
	q, err := openSource(dir, id)
	if err != nil {
		return nil, err
	}
	if err := q.walk(log, false); err != nil {
		return nil, errors.Join(err, q.Close())
	}
	return q, nil
}

// CatchUp copies committed inputs in order, including during seed transfer.
// ErrFull leaves the first unqueued input in the log. Verify the entire suffix
// even on backpressure so a gap behind a full ring cannot be hidden.
func (q *Source) CatchUp(log CaptureLog) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.walk(log, true)
}

func (q *sourceQueue) walk(log CaptureLog, enqueue bool) error {
	s := q.state
	if err := q.check(s.ID); err != nil {
		return err
	}
	if log == nil {
		return q.reconcile(ErrSequence)
	}
	head, err := log.Head()
	if err != nil {
		return q.reconcile(err)
	}
	if err := s.ID.check(head.Stream); err != nil {
		return q.reconcile(err)
	}
	at := Position{s.ID, s.ID.Seed.Cursor + s.Captured, s.Tail}
	if head.Cursor < at.Cursor || (s.Pending != nil && head.Cursor == at.Cursor) ||
		(s.Deferred != nil && head.Cursor < s.Deferred.Cursor) {
		return q.reconcile(ErrSequence)
	}
	full := false
	for at.Cursor < head.Cursor {
		data, err := log.Change(at.Cursor + 1)
		if err != nil {
			return q.reconcile(err)
		}
		next, r, err := at.advance(data)
		if err != nil {
			return q.reconcile(err)
		}
		size := int64(frameHeader + len(data))
		if size > s.Capacity {
			return q.reconcile(ErrPayload)
		}
		if s.Pending != nil && r.Sequence == s.Captured+1 && *s.Pending != (intent{size, r.Digest}) {
			return q.reconcile(ErrPayload)
		}
		if s.Deferred != nil && next.Cursor == s.Deferred.Cursor && s.Deferred.Digest != next.Digest {
			return q.reconcile(ErrPayload)
		}
		if enqueue && !full {
			err = q.capture(r)
			if errors.Is(err, ErrFull) {
				full = true
			} else if err != nil {
				return err
			}
		}
		at = next
	}
	if at.Digest != head.Digest {
		return q.reconcile(ErrPayload)
	}
	// Keep a durable commitment to unqueued input, including after reopen.
	current := q.state
	if head.Cursor > current.ID.Seed.Cursor+current.Captured && (current.Deferred == nil || head.Cursor > current.Deferred.Cursor) {
		current.Deferred = &frontier{head.Cursor, head.Digest}
		if err := q.commit(current); err != nil {
			return err
		}
	}
	if full {
		return ErrFull
	}
	return nil
}
