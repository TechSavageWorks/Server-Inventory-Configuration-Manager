package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// One explicit switch between two private fixture directories. Neither
// directory is deleted or promoted to a production volume.
const (
	OriginalSlot    = "original"
	ReplacementSlot = "replacement"
	maxFixtureImage = 8 << 20
)

type selection struct {
	Original Stream
	Active   Stream
}

func (s selection) slot() string {
	if s.Active == s.Original {
		return OriginalSlot
	}
	return ReplacementSlot
}

// EpochSelector serializes choice and open. Use OpenActive for every pair.
// Closing both returned handles is required before switching. The fixtures
// must live on one filesystem supporting atomic same-directory replacement.
type EpochSelector struct {
	mu     sync.Mutex
	dir    string
	lock   journalFile
	choice selection
	failed error
	// File operations are replaceable in tests to inject interrupted I/O.
	wrap   func(journalFile) journalFile
	rename func(string, string) error
	flush  func(string) error
}

// CreateSelector starts with an existing, seeded buffered pair in original.
func CreateSelector(dir string, original Stream) (*EpochSelector, error) {
	return selector(dir, original, true)
}

// OpenSelector never guesses an active epoch from directory contents.
func OpenSelector(dir string, original Stream) (*EpochSelector, error) {
	return selector(dir, original, false)
}

func selector(dir string, original Stream, create bool) (*EpochSelector, error) {
	if err := original.validate(); err != nil {
		return nil, err
	}
	lock, err := openExclusive(filepath.Join(dir, "selector.lock"), create)
	if err != nil {
		return nil, err
	}
	s := &EpochSelector{dir: dir, lock: lock, choice: selection{original, original}, rename: os.Rename, flush: syncDirectory}
	ok := false
	defer func() {
		if !ok {
			lock.Close()
		}
	}()
	if create {
		if _, err = os.Lstat(s.path()); !errors.Is(err, os.ErrNotExist) {
			if err == nil {
				err = os.ErrExist
			}
			return nil, err
		}
	} else {
		record, err := readSelection(s.path())
		if err != nil {
			return nil, errors.Join(ErrReconcile, err)
		}
		if err = original.check(record.Original); err != nil {
			return nil, err
		}
		if record.Active != original {
			if err = original.replacement(record.Active); err != nil {
				return nil, errors.Join(ErrReconcile, err)
			}
		}
		s.choice = record
	}
	q, t, err := s.open(s.choice)
	if err != nil {
		return nil, err
	}
	if create {
		err = s.publish(s.choice)
	} else {
		err = syncDirectory(dir)
		if err == nil {
			err = s.confirm(s.choice)
		}
	}
	if err = errors.Join(err, q.Close(), t.Close()); err != nil {
		return nil, err
	}
	ok = true
	return s, nil
}

func (id Stream) replacement(next Stream) error {
	if err := next.validate(); err != nil {
		return err
	}
	if id.Epoch == next.Epoch {
		return ErrEpoch
	}
	if id.Job != next.Job || id.Volume != next.Volume {
		return ErrStream
	}
	if id.Seed.Cursor > next.Seed.Cursor || id.Seed.Bytes != next.Seed.Bytes || id.Seed.Bytes > maxFixtureImage {
		return ErrSeed
	}
	return nil
}

func (s *EpochSelector) path() string { return filepath.Join(s.dir, "active.crs") }

func (s *EpochSelector) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

func (s *EpochSelector) check() error {
	if s.lock == nil {
		return os.ErrClosed
	}
	if s.failed != nil {
		return s.failed
	}
	current, err := readSelection(s.path())
	if err != nil || current != s.choice {
		s.failed = errors.Join(ErrReconcile, err)
	}
	return s.failed
}

// OpenActive returns only the selected, verified pair. A damaged selected
// pair must never fall back to an older image.
func (s *EpochSelector) OpenActive() (Stream, *BufferedSource, *Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return Stream{}, nil, nil, err
	}
	q, t, err := s.open(s.choice)
	if err != nil {
		return Stream{}, nil, nil, err
	}
	return s.choice.Active, q, t, nil
}

func (s *EpochSelector) open(c selection) (*BufferedSource, *Target, error) {
	dir := filepath.Join(s.dir, c.slot())
	q, err := OpenBufferedSource(dir, c.Active)
	if err != nil {
		return nil, nil, err
	}
	t, err := OpenTarget(dir, c.Active)
	if err != nil {
		return nil, nil, errors.Join(err, q.Close())
	}
	if q.state.Phase != Streaming || t.state.Phase != Streaming {
		err = ErrPhase
	} else if err = matchPrefix(q, t); err != nil {
		err = errors.Join(ErrReconcile, err)
	}
	if err != nil {
		return nil, nil, errors.Join(err, q.Close(), t.Close())
	}
	return q, t, nil
}

// A lost acknowledgment can leave the target ahead of the queue head.
// Require its exact committed prefix, not just compatible counters.
func matchPrefix(q *BufferedSource, t *Target) error {
	pos := t.state.Applied
	if pos < q.state.Applied || pos > q.state.Captured {
		return ErrSequence
	}
	digest := q.state.Before
	if pos > q.state.Applied {
		r, _, err := q.prefix(pos)
		if err != nil {
			return err
		}
		digest = r.Digest
	}
	if digest != t.state.Tail {
		return ErrPayload
	}
	return nil
}

// Switch selects a separately staged pair only after verifying the entire
// synthetic image, including the queue and input-only suffix. Retry the same
// request after reopening if publication returned an uncertain result.
func (s *EpochSelector) Switch(next Stream) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.check(); err != nil {
		return err
	}
	if err = s.choice.Original.replacement(next); err != nil {
		return err
	}
	if s.choice.slot() == ReplacementSlot {
		if err = s.choice.Active.check(next); err != nil {
			return err
		}
		q, t, e := s.open(s.choice)
		if e != nil {
			return e
		}
		return errors.Join(q.Close(), t.Close())
	}
	q, t, err := s.open(s.choice)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close(), t.Close()) }()
	if q.state.Paused || t.state.Paused {
		return ErrPaused
	}
	if q.state.Pending != nil || t.state.Pending != nil {
		return ErrPhase
	}
	if next.Seed.Cursor != q.head().Cursor {
		return ErrSequence
	}
	candidate := selection{s.choice.Original, next}
	fresh, dst, err := s.open(candidate)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fresh.Close(), dst.Close()) }()
	if fresh.state.Paused || dst.state.Paused {
		return ErrPaused
	}
	if fresh.input.state.Captured != 0 || fresh.state.Captured != 0 || dst.state.Captured != 0 || dst.state.Pending != nil {
		return ErrPhase
	}
	if err = verifyReplacement(q, t, next.Seed); err != nil {
		return err
	}
	if err = s.publish(candidate); err != nil {
		s.failed = err
		return err
	}
	if err = s.confirm(candidate); err != nil {
		s.failed = err
		return err
	}
	s.choice = candidate
	return nil
}

// Keep a second commitment in the exclusive lock after publication. An
// interrupted rename may leave either complete selection. Once a switch
// succeeds, restoring the old selection alone must never roll back delivery.
func (s *EpochSelector) confirm(c selection) error {
	var buf [sha256.Size + 1]byte
	n, err := s.lock.ReadAt(buf[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if c.slot() == OriginalSlot {
		if n != 0 {
			return ErrReconcile
		}
		return nil
	}
	digest := c.Active.genesis()
	if n == 0 {
		// Restart between rename and confirmation, or first confirmation.
		j := journal{file: s.lock}
		return j.writeAndSync(0, digest[:], nil)
	}
	if !bytes.Equal(buf[:n], digest[:]) {
		return ErrReconcile
	}
	return s.lock.Sync()
}

// Only the synthetic fixture format is supported: big-endian uint32 byte
// offset followed by replacement bytes. Each input frame is visited once.
func verifyReplacement(q *BufferedSource, t *Target, want Seed) error {
	image := make([]byte, want.Bytes)
	if _, err := t.file.ReadAt(image, headerSize); err != nil {
		return err
	}
	for _, j := range []*journal{t.journal, q.journal, q.input} {
		_, _, err := j.scan(j.state.Captured, func(r Record) error {
			if j == q.journal && r.Sequence <= t.state.Applied {
				return nil
			}
			if len(r.Payload) <= 4 {
				return ErrPayload
			}
			off := int64(binary.BigEndian.Uint32(r.Payload))
			if off+int64(len(r.Payload)-4) > want.Bytes {
				return ErrPayload
			}
			copy(image[off:], r.Payload[4:])
			return nil
		})
		if err != nil {
			return err
		}
	}
	if sha256.Sum256(image) != want.Digest {
		return ErrSeed
	}
	return nil
}

func readSelection(path string) (selection, error) {
	f, err := os.Open(path)
	if err != nil {
		return selection{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, headerSize+1))
	if err != nil {
		return selection{}, err
	}
	if len(raw) <= sha256.Size || len(raw) > headerSize {
		return selection{}, ErrCheckpoint
	}
	digest := sha256.Sum256(raw[sha256.Size:])
	var c selection
	if !bytes.Equal(raw[:sha256.Size], digest[:]) || json.Unmarshal(raw[sha256.Size:], &c) != nil {
		return selection{}, ErrCheckpoint
	}
	return c, nil
}

// Only a fully flushed and read-back file may replace the selected record.
// An interrupted temporary file is never considered during recovery.
func (s *EpochSelector) publish(c selection) error {
	body, err := json.Marshal(c)
	if err != nil || len(body)+sha256.Size > headerSize {
		return ErrCheckpoint
	}
	digest := sha256.Sum256(body)
	f, err := os.CreateTemp(s.dir, "selection-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	var file journalFile = f
	if s.wrap != nil {
		file = s.wrap(file)
	}
	j := journal{file: file}
	if err = errors.Join(j.writeAndSync(0, append(digest[:], body...), nil), file.Close()); err != nil {
		return err
	}
	if err = s.rename(name, s.path()); err != nil {
		return err
	}
	if err = s.flush(s.dir); err != nil {
		return err
	}
	got, err := readSelection(s.path())
	if err != nil || got != c {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}
