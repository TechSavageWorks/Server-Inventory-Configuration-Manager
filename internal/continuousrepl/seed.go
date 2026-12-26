package continuousrepl

import (
	"crypto/sha256"
	"errors"
	"io"
	"math"
)

var ErrSeed = errors.New("replication baseline does not match the capture boundary")

// Seed identifies an immutable snapshot and the last change already included
// in it. The next absolute capture cursor maps to stream sequence one.
type Seed struct {
	Cursor uint64
	Bytes  int64
	Digest [sha256.Size]byte
}

// MeasureSeed reads a frozen synthetic snapshot. The capture owner must take
// the snapshot and cursor together, and retain all subsequent changes.
func MeasureSeed(cursor uint64, snapshot io.Reader) (Seed, error) {
	if cursor == math.MaxUint64 || snapshot == nil {
		return Seed{}, ErrSeed
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(snapshot, maxCapacity+1))
	if err != nil {
		return Seed{}, err
	}
	if n > maxCapacity {
		return Seed{}, ErrSeed
	}
	s := Seed{Cursor: cursor, Bytes: n}
	h.Sum(s.Digest[:0])
	return s, nil
}

func (s Seed) valid() bool {
	return s.Cursor != math.MaxUint64 && s.Bytes >= 0 && s.Bytes <= maxCapacity &&
		s.Digest != [sha256.Size]byte{} && (s.Bytes != 0 || s.Digest == sha256.Sum256(nil))
}

// SeedReceipt is issued only after target flush, independent readback and
// checkpoint commit. The future transport must authenticate the receiver.
type SeedReceipt struct{ id Stream }

// InstallSeed copies into the reserved region of a synthetic target journal.
// An interrupted copy can restart at byte zero while the target is seeding.
// Only the target lock is held, so the source can queue concurrent changes.
func (t *Target) InstallSeed(id Stream, snapshot io.Reader) (SeedReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.check(id); err != nil {
		return SeedReceipt{}, err
	}
	if t.state.Paused {
		return SeedReceipt{}, ErrPaused
	}
	if t.state.Phase != Seeding {
		return SeedReceipt{}, ErrPhase
	}
	if snapshot == nil {
		return SeedReceipt{}, ErrSeed
	}
	// Never write past the seed, even if the input has unexpected trailing data.
	in := &io.LimitedReader{R: snapshot, N: id.Seed.Bytes}
	n, err := io.Copy(io.NewOffsetWriter(t.file, headerSize), in)
	if err != nil {
		t.failed = err
		return SeedReceipt{}, err
	}
	if n != id.Seed.Bytes {
		return SeedReceipt{}, io.ErrUnexpectedEOF
	}
	var extra [1]byte
	if _, err = io.ReadFull(snapshot, extra[:]); err != io.EOF {
		if err == nil {
			err = ErrSeed
		}
		return SeedReceipt{}, err
	}
	if err = t.file.Sync(); err != nil {
		t.failed = err
		return SeedReceipt{}, err
	}
	if err = t.verifySeed(); err != nil {
		return SeedReceipt{}, t.reconcile(err)
	}
	if err = t.confirmSeed(); err != nil {
		return SeedReceipt{}, err
	}
	return SeedReceipt{id}, nil
}

// A duplicate confirmation may follow a lost reply or a process restart.
func (t *Target) SeedReceipt() (SeedReceipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.streaming(t.state.ID); err != nil {
		return SeedReceipt{}, err
	}
	if err := t.verifySeed(); err != nil {
		return SeedReceipt{}, t.reconcile(err)
	}
	return SeedReceipt{t.state.ID}, nil
}

func (j *journal) verifySeed() error {
	want := j.state.ID.Seed
	got, err := MeasureSeed(want.Cursor, io.NewSectionReader(j.file, headerSize, want.Bytes))
	if err != nil {
		return errors.Join(ErrReconcile, err)
	}
	if got != want {
		return errors.Join(ErrReconcile, ErrSeed)
	}
	return nil
}

// ConfirmSeed opens delivery for this exact snapshot and cursor only.
func (q *sourceQueue) ConfirmSeed(receipt SeedReceipt) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.check(receipt.id); err != nil {
		if errors.Is(err, ErrSeed) {
			return q.reconcile(err)
		}
		return err
	}
	if q.state.Paused {
		return ErrPaused
	}
	if q.state.Phase == Streaming {
		return nil
	}
	return q.confirmSeed()
}

func (j *journal) confirmSeed() error {
	s := j.state
	c, err := s.Checkpoint.ConfirmSeed(s.Epoch)
	if err != nil {
		return err
	}
	s.Checkpoint = c
	return j.commit(s)
}
