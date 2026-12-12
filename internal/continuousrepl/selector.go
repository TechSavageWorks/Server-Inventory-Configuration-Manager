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
	Original, Active                  Stream
	OriginalLimits, ReplacementLimits SlotLimits
	Budget                            int64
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
	wrap           func(journalFile) journalFile
	rename         func(string, string) error
	flush          func(string) error
	mkdir          func(string, os.FileMode) error
	openAllocation func(string, bool) (*os.File, error)
	wrapAllocation func(string, journalFile) journalFile
}

// CreateSelector starts with a seeded buffered pair in original and a
// logical byte ceiling for this private root. Filesystem allocation units,
// snapshots held by the caller and actual free space are outside this limit.
func CreateSelector(dir string, original Stream, budget int64) (*EpochSelector, error) {
	if err := original.validate(); err != nil {
		return nil, err
	}
	if budget <= 0 {
		return nil, ErrBudget
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	if len(entries) != 1 || entries[0].Name() != OriginalSlot || !entries[0].IsDir() {
		return nil, ErrCheckpoint
	}
	q, t, err := openPair(filepath.Join(dir, OriginalSlot), original)
	if err != nil {
		return nil, err
	}
	c := selection{Original: original, Active: original, OriginalLimits: limitsOf(q, t), Budget: budget}
	if err = c.checkBudget(nil); err != nil {
		return nil, errors.Join(err, q.Close(), t.Close())
	}
	s, err := lockSelector(dir, true)
	if err != nil {
		return nil, errors.Join(err, q.Close(), t.Close())
	}
	s.choice = c
	err = s.recordAllocation(allocationPlan{}, idle)
	if err == nil {
		err = s.publish(c)
	}
	if err = errors.Join(err, q.Close(), t.Close()); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

func lockSelector(dir string, create bool) (*EpochSelector, error) {
	lock, err := openExclusive(filepath.Join(dir, "selector.lock"), create)
	if err != nil {
		return nil, err
	}
	return &EpochSelector{
		dir: dir, lock: lock, mkdir: os.Mkdir, openAllocation: openExclusive,
		rename: os.Rename, flush: syncDirectory,
	}, nil
}

// OpenSelector never guesses an active epoch or budget from directory contents.
func OpenSelector(dir string, original Stream) (*EpochSelector, error) {
	if err := original.validate(); err != nil {
		return nil, err
	}
	s, err := lockSelector(dir, false)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			s.Close()
		}
	}()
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
	q, t, err := s.open()
	if err != nil {
		return nil, err
	}
	if err = syncDirectory(dir); err == nil {
		err = s.confirm(record)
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
	q, t, err := s.open()
	if err != nil {
		return Stream{}, nil, nil, err
	}
	return s.choice.Active, q, t, nil
}

func (s *EpochSelector) open() (*BufferedSource, *Target, error) {
	c := s.choice
	q, t, err := openPair(filepath.Join(s.dir, c.slot()), c.Active)
	if err != nil {
		return nil, nil, err
	}
	want := c.OriginalLimits
	if c.slot() == ReplacementSlot {
		want = c.ReplacementLimits
	}
	if limitsOf(q, t) != want {
		return nil, nil, errors.Join(ErrReconcile, ErrCheckpoint, q.Close(), t.Close())
	}
	return q, t, nil
}

// A slot is private to a single pair. Do not open redirected paths or
// admit additional files whose space is not included in the reservation.
func openSlot(dir string, id Stream) (*BufferedSource, *Target, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, ErrCheckpoint
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	if len(files) != 4 {
		return nil, nil, ErrCheckpoint
	}
	for _, f := range files {
		if !f.Type().IsRegular() {
			return nil, nil, ErrCheckpoint
		}
	}
	q, err := OpenBufferedSource(dir, id)
	if err != nil {
		return nil, nil, err
	}
	t, err := OpenTarget(dir, id)
	if err != nil {
		return nil, nil, errors.Join(err, q.Close())
	}
	return q, t, nil
}

func openPair(dir string, id Stream) (*BufferedSource, *Target, error) {
	q, t, err := openSlot(dir, id)
	if err != nil {
		return nil, nil, err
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

func (s *EpochSelector) openOriginal(next Stream) (*BufferedSource, *Target, error) {
	q, t, err := s.open()
	if err != nil {
		return nil, nil, err
	}
	switch {
	case q.state.Paused || t.state.Paused:
		err = ErrPaused
	case q.state.Pending != nil || t.state.Pending != nil:
		err = ErrPhase
	case next.Seed.Cursor != q.head().Cursor:
		err = ErrSequence
	default:
		return q, t, nil
	}
	return nil, nil, errors.Join(err, q.Close(), t.Close())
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
		q, t, e := s.open()
		if e != nil {
			return e
		}
		return errors.Join(q.Close(), t.Close())
	}
	q, t, err := s.openOriginal(next)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close(), t.Close()) }()
	fresh, dst, err := openPair(filepath.Join(s.dir, ReplacementSlot), next)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, fresh.Close(), dst.Close()) }()
	if err = checkFresh(fresh, dst); err != nil {
		return err
	}
	// Recheck the actual capacities even for a separately prepared pair.
	candidate := s.choice
	candidate.Active = next
	candidate.ReplacementLimits = limitsOf(fresh, dst)
	if err = candidate.checkBudget(&candidate.ReplacementLimits); err != nil {
		return err
	}
	if err = s.checkAllocated(next, candidate.ReplacementLimits); err != nil {
		return err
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
	if c.slot() == OriginalSlot {
		if c.ReplacementLimits != (SlotLimits{}) {
			return selection{}, ErrCheckpoint
		}
		return c, c.checkBudget(nil)
	}
	return c, c.checkBudget(&c.ReplacementLimits)
}

// Only a fully flushed and read-back file may replace the selected record.
// An interrupted temporary file is never considered during recovery.
func (s *EpochSelector) publish(c selection) error {
	body, err := json.Marshal(c)
	if err != nil || len(body)+sha256.Size > headerSize {
		return ErrCheckpoint
	}
	digest := sha256.Sum256(body)
	if err = s.replaceMetadata(s.path(), append(digest[:], body...)); err != nil {
		return err
	}
	got, err := readSelection(s.path())
	if err != nil || got != c {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

func (s *EpochSelector) replaceMetadata(path string, data []byte) error {
	// One reserved scratch page. An exit before rename cannot accumulate
	// more pages on repeated retries. Never reuse the former file's handle.
	name := filepath.Join(s.dir, "selection.tmp")
	if info, e := os.Lstat(name); e == nil {
		if !info.Mode().IsRegular() || info.Size() > headerSize {
			return ErrCheckpoint
		}
		if err := os.Remove(name); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	f, err := openExclusive(name, true)
	if err != nil {
		return err
	}
	defer os.Remove(name)
	var file journalFile = f
	if s.wrap != nil {
		file = s.wrap(file)
	}
	j := journal{file: file}
	if err = errors.Join(j.writeAndSync(0, data, nil), file.Close()); err != nil {
		return err
	}
	if err = s.rename(name, path); err != nil {
		return err
	}
	return s.flush(s.dir)
}
