package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
)

// Registered writers repeatedly revalidate the same signed prefix. Keep
// its exact bytes only for the life of the locked owner. Never persist a
// view or reuse it on reopen. The first read must pass the original hash
// check. Further bytes come only from signed, synced appends. Every use
// still reads the whole file, including an exact end probe.
type roleImage struct {
	active []byte
	digest [sha256.Size]byte
	work   []byte
}

const (
	roleReadBlock    = 128 << 10
	roleActiveLimit  = maxGuardEntries * guardEntry
	roleArchiveLimit = 2 * (roleActiveLimit + guardSealSize)
)

// Grow only on append and bound capacity even at the last transition.
func (m *roleImage) extend(raw []byte, limit int) error {
	if len(raw) == 0 || limit < len(m.active) || len(raw) > limit-len(m.active) {
		return ErrBudget
	}
	n := len(m.active) + len(raw)
	if n > cap(m.active) {
		capacity := 2 * n
		if capacity > limit {
			capacity = limit
		}
		b := make([]byte, len(m.active), capacity)
		copy(b, m.active)
		m.active = b
	}
	m.active = append(m.active, raw...)
	return nil
}

// A short read, surplus byte or unexpected read error retires the
// owner just as a failed hash check does. Use one bounded scratch block
// for both active and sealed records. The copy owner serializes access.
func (m *roleImage) match(f io.ReaderAt, want []byte) error {
	size := len(want)
	if size == 0 {
		return ErrReconcile
	}
	if size > roleReadBlock {
		size = roleReadBlock
	}
	if len(m.work) < size+1 {
		capacity := 2 * size
		if capacity > roleReadBlock {
			capacity = roleReadBlock
		}
		m.work = make([]byte, capacity+1)
	}
	for pos := 0; pos < len(want); {
		count := len(want) - pos
		var end error
		if count > size {
			count = size
		} else {
			end = io.EOF
		}
		buf := m.work[:count]
		if end != nil {
			buf = m.work[:count+1]
		}
		n, err := f.ReadAt(buf, int64(pos))
		if n != count || err != end || !bytes.Equal(buf[:count], want[pos:pos+count]) {
			return errors.Join(ErrReconcile, err)
		}
		pos += count
	}
	return nil
}

func (g *GuardLog) compareRole(size int64) error {
	m := g.role
	var sum [sha256.Size]byte
	g.history.Sum(sum[:0])
	if int64(len(m.active)) != size || sum != m.digest {
		g.store.failed = errors.Join(ErrWriterPin, ErrReconcile)
	} else if err := m.match(g.store.file, m.active); err != nil {
		g.store.failed = errors.Join(ErrWriterPin, err)
	}
	return g.store.failed
}

// Retain only whole files. In a long history keep the prefix that
// already fits, so crossing the budget adds one streamed file without
// putting all the preceding files back on the streaming path.
func (s *roleSegment) fit() uint64 {
	first, rest := roleArchiveSize(0, s.width), roleArchiveSize(1, s.width)
	return 1 + uint64((roleArchiveLimit-first)/rest)
}

func (s *roleSegment) retainPrefix() {
	if count := s.fit(); s.number > count {
		prefix := roleSegment{number: count, width: s.width}
		s.sealed = make([]byte, prefix.imageSize())
	}
}

// Include every seal. Check the count before multiplying, even if a
// supplied independent ordinal is near the end of the uint64 range.
func (s *roleSegment) imageSize() int {
	if s.number == 0 {
		return 0
	}
	first := roleArchiveSize(0, s.width)
	rest := roleArchiveSize(1, s.width)
	if s.number > s.fit() {
		return 0
	}
	return int(first + int64(s.number-1)*rest)
}

func (r *registeredRoles) close() error {
	err := r.log.Close()
	r.log.role = nil
	if r.segment != nil {
		r.segment.image = roleImage{}
		r.segment.sealed = nil
	}
	return err
}
