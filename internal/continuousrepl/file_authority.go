package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
)

// SigningBytes returns the message for a separate, trusted cooperative
// writer to sign after deriving the complete FileSet from its own evidence.
// A signature attests to that set. Only an independent current commitment
// can distinguish it from a previously signed but obsolete set.
func (s FileSet) SigningBytes() []byte {
	if s.pin == [32]byte{} {
		return nil
	}
	return append([]byte("continuousrepl/authorize-file-set/v1"), s.pin[:]...)
}

func validWriterKey(key ed25519.PublicKey) bool {
	return len(key) == ed25519.PublicKeySize && !bytes.Equal(key, make([]byte, ed25519.PublicKeySize))
}

func (s FileSet) signed(key ed25519.PublicKey, signature []byte) bool {
	return s.pin != [32]byte{} && validWriterKey(key) && ed25519.Verify(key, s.SigningBytes(), signature)
}

// RestoreFiles reconstructs the writer boundary from separately retained
// evidence and a pinned public key. It grants no authority to use a replica.
// Always check the current commitment and both pairs of journals as well.
func RestoreFiles(key ed25519.PublicKey, anchor FileAnchor, files []FixtureFile, signature []byte) (FileSet, error) {
	s, err := buildFileSet(anchor, files)
	if err != nil {
		return FileSet{}, err
	}
	if !s.signed(key, signature) {
		return FileSet{}, ErrWriterPin
	}
	return s, nil
}

// FileAuthority serializes whole-set replacement in the synthetic fixture.
// The exclusive witness file must be independently protected against
// rollback. It only models that requirement. Keep a separate directory for
// each lineage, outside both journal pairs and the writer's evidence.
// Supply a trusted Ed25519 public key independently on every open.
type FileAuthority struct {
	key     [ed25519.PublicKeySize]byte
	witness *WriterWitness
}

// Use the existing synced compare-and-replace word with a distinct domain.
// A reservation binds the old set and operation. Preparation binds the exact
// signed successor. Only the current state can authorize an inspection.
type filePhase byte

const (
	fileReserved filePhase = iota + 1
	filePrepared
	fileCurrent
)

func (a *FileAuthority) word(phase filePhase, pin [sha256.Size]byte, op [16]byte) witnessWord {
	b := append([]byte("continuousrepl/file-authority/v1"), byte(phase))
	b = append(b, a.key[:]...)
	b = append(b, pin[:]...)
	return witnessCommitment(b, op)
}

// CreateFileAuthority bootstraps the first signed, stopped writer once.
// The initial set is prepared only. Publish it before using it. Never
// recreate a missing witness to settle an interrupted replacement.
func CreateFileAuthority(dir string, key ed25519.PublicKey, first FileSet, signature []byte) (*FileAuthority, error) {
	if first.anchor.Parent != [32]byte{} || !first.signed(key, signature) {
		return nil, ErrWriterPin
	}
	a := &FileAuthority{}
	copy(a.key[:], key)
	initial := a.word(filePrepared, first.pin, [16]byte{})
	w, err := accessWitness(dir, &initial)
	if err != nil {
		return nil, err
	}
	a.witness = w
	return a, nil
}

// OpenFileAuthority checks the word's storage integrity. Matching the key
// and the phase requires an operation against a specific file set.
func OpenFileAuthority(dir string, key ed25519.PublicKey) (*FileAuthority, error) {
	if !validWriterKey(key) {
		return nil, ErrWriterPin
	}
	w, err := OpenWriterWitness(dir)
	if err != nil {
		return nil, err
	}
	a := &FileAuthority{witness: w}
	copy(a.key[:], key)
	return a, nil
}

func (a *FileAuthority) Close() error { return a.witness.Close() }

// Reserve invalidates the old set before the writer may run. Persist the
// fresh operation ID independently first. A lost response never allows a
// second writer. No abort or fallback can restore the previous set.
func (a *FileAuthority) Reserve(previous FileSet, operation [16]byte) error {
	if a == nil || previous.pin == [32]byte{} || operation == [16]byte{} || operation == previous.anchor.Operation {
		return ErrCheckpoint
	}
	reserved := a.word(fileReserved, previous.pin, operation)
	return a.witness.compare(a.word(fileCurrent, previous.pin, [16]byte{}), &reserved)
}

// Prepare fixes the only permitted successor for this reservation before
// staging. A retry can repeat the same signed boundary, never a different
// one. Keep the writer stopped through publication and inspection.
func (a *FileAuthority) Prepare(next FileSet, signature []byte) error {
	if a == nil || next.anchor.Parent == [32]byte{} || !next.signed(a.key[:], signature) {
		return ErrWriterPin
	}
	prepared := a.word(filePrepared, next.pin, [16]byte{})
	if err := a.witness.compare(prepared, nil); err == nil {
		return nil
	}
	reserved := a.word(fileReserved, next.anchor.Parent, next.anchor.Operation)
	return a.witness.compare(reserved, &prepared)
}

// Publish switches both seeds together only after verifying their paused
// sources, target contents, receipts and application invariant. If the
// outcome is uncertain, reopen and Inspect the exact proposed set. Only a
// still-prepared commitment can repeat this publication.
func (a *FileAuthority) Publish(s FileSet, sources []*BufferedSource, targets []*Target, validate func([]FixtureFile) error) error {
	return a.checkSet(filePrepared, s, sources, targets, validate)
}

// Inspect rechecks freshness around a read-only application validation on
// temporary copies. Never use an earlier result to select files after a
// restart. The result covers this observation only, never promotion.
func (a *FileAuthority) Inspect(s FileSet, sources []*BufferedSource, targets []*Target, validate func([]FixtureFile) error) error {
	return a.checkSet(fileCurrent, s, sources, targets, validate)
}

func (a *FileAuthority) checkSet(phase filePhase, s FileSet, sources []*BufferedSource, targets []*Target, validate func([]FixtureFile) error) error {
	if a == nil || s.pin == [32]byte{} || validate == nil {
		return ErrCheckpoint
	}
	w := a.witness
	before := a.word(phase, s.pin, [16]byte{})
	current := a.word(fileCurrent, s.pin, [16]byte{})
	if err := w.compare(before, nil); err != nil {
		return err
	}
	if len(sources) != 2 || len(targets) != 2 {
		return ErrCheckpoint
	}
	sources = append([]*BufferedSource(nil), sources...)
	targets = append([]*Target(nil), targets...)
	// FrozenGroup brackets the application check with receipt checks.
	// Also reread the same open files on both sides of the callback.
	if _, err := s.checkSeedPairs(sources, targets); err != nil {
		return err
	}
	err := s.group.Inspect(sources, targets, func(images [][]byte) error {
		original := s.views(images[1])
		views := append([]FixtureFile(nil), original...)
		if err := validate(views); err != nil {
			return err
		}
		for i, f := range original {
			v := views[i]
			if f.Name != v.Name || f.ID != v.ID || len(f.Data) != len(v.Data) ||
				len(f.Data) > 0 && &f.Data[0] != &v.Data[0] {
				return ErrReconcile
			}
		}
		_, err := s.checkSeedPairs(sources, targets)
		return err
	})
	if err != nil {
		return err
	}
	if phase == fileCurrent {
		return w.compare(before, nil)
	}
	return w.compare(before, &current)
}
