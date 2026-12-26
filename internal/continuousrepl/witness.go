package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// WriterWitness models a second, non-reverting store for one ordered
// writer group. Reserve before letting the cooperative writer run. Commit
// only its independently derived next boundary, after freezing it again
// and publishing the new primary pin. No abort can make an old pin current.
//
// The private file supplies exclusive access, sync and readback for tests.
// It cannot authenticate a writer or prevent rollback of the store itself.
// Keep it outside the rollback domain of both the primary pin and replicas.
type WriterWitness struct {
	store   *journal
	current witnessWord
}

// A transition compares the complete expected commitment. The pending
// commitment binds both the previous pin and a caller's unique operation ID.
// The second half detects torn words before a reopened store can be used.
type witnessWord [2 * sha256.Size]byte

func witnessCommitment(pin []byte, operation [16]byte) witnessWord {
	h := sha256.New()
	h.Write([]byte("continuousrepl/writer-witness/v1"))
	h.Write(pin)
	h.Write(operation[:]) // zero is reserved for the committed state
	var word witnessWord
	h.Sum(word[:0])
	sum := sha256.Sum256(word[:sha256.Size])
	copy(word[sha256.Size:], sum[:])
	return word
}

func (g FrozenGroup) frozenPin() ([]byte, error) {
	if len(g.members) < 2 || g.members[0].PauseGeneration%2 != 1 {
		return nil, ErrCheckpoint
	}
	for _, m := range g.members {
		seed := m.Tip.Stream.Seed
		if m.Tip.Cursor == seed.Cursor && (m.Tip != m.Tip.Stream.Boundary() || m.ImageDigest != seed.Digest) {
			return nil, ErrCheckpoint
		}
	}
	return g.WriterPin()
}

// CreateWriterWitness bootstraps a new epoch once from a trusted frozen
// writer. Never bootstrap from a recovery candidate or on an open error.
func CreateWriterWitness(dir string, initial FrozenGroup) (*WriterWitness, error) {
	pin, err := initial.frozenPin()
	if err != nil {
		return nil, err
	}
	word := witnessCommitment(pin, [16]byte{})
	return accessWitness(dir, &word)
}

// OpenWriterWitness never creates, repairs or rolls back a missing record.
func OpenWriterWitness(dir string) (*WriterWitness, error) {
	return accessWitness(dir, nil)
}

func accessWitness(dir string, initial *witnessWord) (*WriterWitness, error) {
	return accessWitnessFile(dir, "writer.witness", initial)
}

func accessWitnessFile(dir, name string, initial *witnessWord) (*WriterWitness, error) {
	f, err := openExclusive(filepath.Join(dir, name), initial != nil)
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err)
	}
	w := &WriterWitness{store: &journal{file: f}}
	if initial != nil {
		w.current = *initial
		err = w.store.writeAndSync(0, w.current[:], nil)
	} else {
		w.current, err = readWitness(f)
		if err == nil {
			err = f.Sync()
		}
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err, f.Close())
	}
	return w, nil
}

func readWitness(f io.ReaderAt) (witnessWord, error) {
	var word witnessWord
	var buf [len(word) + 1]byte
	n, err := f.ReadAt(buf[:], 0)
	if n != len(word) || err != io.EOF {
		return word, errors.Join(ErrWriterPin, err)
	}
	copy(word[:], buf[:])
	sum := sha256.Sum256(word[:sha256.Size])
	if !bytes.Equal(sum[:], word[sha256.Size:]) {
		return witnessWord{}, ErrWriterPin
	}
	return word, nil
}

func (w *WriterWitness) Close() error { return w.store.Close() }

// No external callback runs under the witness lock. Any uncertainty
// about storage invalidates this handle, even if a later read would match.
func (w *WriterWitness) compare(before witnessWord, after *witnessWord) error {
	if w == nil || w.store == nil {
		return ErrWriterPin
	}
	j := w.store
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == nil {
		return errors.Join(ErrWriterPin, os.ErrClosed)
	}
	if j.failed != nil {
		return errors.Join(ErrWriterPin, j.failed)
	}
	actual, err := readWitness(j.file)
	if err != nil || actual != w.current {
		j.failed = errors.Join(ErrWriterPin, err)
		return j.failed
	}
	if before != actual {
		return ErrWriterPin
	}
	if after == nil {
		return nil
	}
	if err := j.writeAndSync(0, after[:], nil); err != nil {
		return errors.Join(ErrWriterPin, err)
	}
	w.current = *after
	return nil
}

// Reserve permits one writer to leave the previous frozen boundary. Use
// a fresh nonzero ID, retained separately through restart. A lost response
// does not grant permission to start another writer.
func (w *WriterWitness) Reserve(previous FrozenGroup, operation [16]byte) error {
	if operation == [16]byte{} {
		return ErrCheckpoint
	}
	pin, err := previous.frozenPin()
	if err != nil {
		return err
	}
	pending := witnessCommitment(pin, operation)
	return w.compare(witnessCommitment(pin, [16]byte{}), &pending)
}

// Commit requires the original reservation and a later frozen observation
// of the same ordered streams. The writer must derive advances from its
// durable trace. Two different cursors alone cannot prove a common prefix.
func (w *WriterWitness) Commit(previous, next FrozenGroup, operation [16]byte) error {
	if operation == [16]byte{} || len(next.members) != len(previous.members) {
		return ErrCheckpoint
	}
	prior, err := previous.frozenPin()
	if err != nil {
		return err
	}
	pin, err := next.frozenPin()
	if err != nil {
		return err
	}
	for i, old := range previous.members {
		m := next.members[i]
		if err := old.Tip.Stream.check(m.Tip.Stream); err != nil {
			return err
		}
		if m.PauseGeneration <= old.PauseGeneration || m.Tip.Cursor < old.Tip.Cursor ||
			m.Tip.Cursor > old.Tip.Cursor && m.Tip.Digest == old.Tip.Digest ||
			m.Tip.Cursor == old.Tip.Cursor && (m.Tip.Digest != old.Tip.Digest || m.ImageDigest != old.ImageDigest) {
			return ErrSequence
		}
	}
	ready := witnessCommitment(pin, [16]byte{})
	return w.compare(witnessCommitment(prior, operation), &ready)
}

// ReadPin corroborates a fresh primary read for InspectCurrent. Call it
// on both sides of inspection. A pending witness never supplies a pin.
func (w *WriterWitness) ReadPin(primary func() ([]byte, error)) ([]byte, error) {
	if primary == nil {
		return nil, ErrWriterPin
	}
	pin, err := primary()
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.Join(ErrWriterPin, err)
	}
	pin = bytes.Clone(pin)
	if err := w.compare(witnessCommitment(pin, [16]byte{}), nil); err != nil {
		return nil, err
	}
	return pin, nil
}
