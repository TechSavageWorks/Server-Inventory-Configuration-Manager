package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

// GuardCursor is the independent supervisor's minimum for a series. Keep
// both fields together outside the log and replicas. Segment zero is the
// original file.guard. Never discover a cursor by enumerating files.
type GuardCursor struct {
	Segment uint64
	Point   GuardPoint
}

func guardPath(dir string, segment uint64) string {
	name := "file.guard"
	if segment != 0 {
		name += "." + strconv.FormatUint(segment, 10)
	}
	return filepath.Join(dir, name)
}

// Two signatures take less than a single normal entry. Even the first
// byte of a handoff permanently fences the original single-log opener.
// Preparation commits to the entire old prefix and the next number.
// Completion also covers the exact two starting records of the child.
const guardSealSize = 2 * ed25519.SignatureSize

func guardBridge(segment uint64, prefix hash.Hash) []byte {
	b := binary.BigEndian.AppendUint64([]byte("continuousrepl/guard-prepare/v1"), segment)
	return prefix.Sum(b)
}

func guardCommit(bridge, seed []byte) []byte {
	sum := sha256.Sum256(seed)
	b := append([]byte("continuousrepl/guard-commit/v1"), bridge...)
	return append(b, sum[:]...)
}

// Check the immediate predecessor on every open. Its signed hash covers
// the entire archived segment. Earlier archives remain evidence, not a
// fallback source of authority. The independent cursor pins the lineage.
func verifyGuardParent(dir string, segment uint64, key ed25519.PublicKey, child io.ReaderAt) (err error) {
	if segment == 0 {
		return nil
	}
	parent, err := openExclusive(guardPath(dir, segment-1), false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.Close()) }()
	info, err := parent.Stat()
	if err != nil {
		return err
	}
	size := info.Size() - guardSealSize
	if size < 2*guardEntry || size > maxGuardEntries*guardEntry || size%guardEntry != 0 {
		return ErrReconcile
	}
	prefix := sha256.New()
	if _, err = io.CopyN(prefix, parent, size); err != nil {
		return err
	}
	var seal [guardSealSize]byte
	if err = chunkRead(parent, seal[:], size); err != nil {
		return err
	}
	var seed [2 * guardEntry]byte
	if err = chunkRead(child, seed[:], 0); err != nil {
		return err
	}
	bridge := guardBridge(segment, prefix)
	if !ed25519.Verify(key, bridge, seal[:ed25519.SignatureSize]) ||
		!ed25519.Verify(key, guardCommit(bridge, seed[:]), seal[ed25519.SignatureSize:]) {
		return ErrReconcile
	}
	if err = checkSeedLength(parent, info.Size()); err != nil {
		return err
	}
	return parent.Sync()
}

// OpenGuardSegment returns only the requested active log. A signed
// suffix in the same segment is allowed for a lost confirmation. A
// prepared or committed handoff requires explicit resolution with
// RollGuardLog. Never fall back to an older segment on an open error.
func OpenGuardSegment(dir string, key ed25519.PrivateKey, minimum GuardCursor) (*GuardLog, error) {
	return openGuardSegment(dir, key, minimum, false)
}

// During offline handoff only, replay exactly the independently pinned
// prefix. The caller must check the entire remaining tail before writing.
type guardPrefix struct {
	journalFile
	section *io.SectionReader
}

func (p guardPrefix) ReadAt(b []byte, off int64) (int, error) {
	return p.section.ReadAt(b, off)
}

func openGuardSegment(dir string, key ed25519.PrivateKey, at GuardCursor, rolling bool) (*GuardLog, error) {
	p := at.Point
	if p.Index == 0 || p.Index > maxGuardEntries || p.Digest == [32]byte{} ||
		(at.Segment != 0 || rolling) && p.Index < 2 ||
		len(key) != ed25519.PrivateKeySize || !bytes.Equal(key, ed25519.NewKeyFromSeed(key.Seed())) {
		return nil, ErrWriterPin
	}
	f, err := openExclusive(guardPath(dir, at.Segment), false)
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err)
	}
	g := &GuardLog{store: &journal{file: f}, key: bytes.Clone(key), history: sha256.New()}
	if rolling {
		g.store.file = guardPrefix{f, io.NewSectionReader(f, 0, int64(p.Index)*guardEntry)}
	}
	if err = g.replay(p); err == nil {
		err = g.check()
	}
	if err == nil {
		err = verifyGuardParent(dir, at.Segment, g.key.Public().(ed25519.PublicKey), f)
	}
	if err == nil && !rolling && at.Segment != math.MaxUint64 {
		err = guardAbsent(guardPath(dir, at.Segment+1))
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err, f.Close())
	}
	return g, nil
}

func guardAbsent(path string) error {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return errors.Join(ErrReconcile, err)
}

// RollGuardLog is an offline operation for one trusted supervisor with a
// stopped writer and a freshly inspected current set. Retain at independently
// before closing the log. Persist the returned cursor before reopening or
// authorizing any new work. No validation or writer runs during the switch.
//
// A lost reply can repeat exactly this handoff with the same at and state
// until the child advances. Never truncate, replace or silently repair a
// damaged file. Preserve every segment and both cursors for reconciliation.
func RollGuardLog(dir string, key ed25519.PrivateKey, at GuardCursor, local *FileAuthority, current FileSet) (GuardCursor, error) {
	if at.Segment == math.MaxUint64 || local == nil || local.witness == nil || current.pin == [32]byte{} {
		return GuardCursor{}, ErrWriterPin
	}
	g, err := openGuardSegment(dir, key, at, true)
	if err != nil {
		return GuardCursor{}, err
	}
	word := local.word(fileCurrent, current.pin, [16]byte{})
	if g.state != guardState(current.anchor.Job, word) || bytes.Equal(local.key[:], g.key.Public().(ed25519.PublicKey)) {
		return GuardCursor{}, errors.Join(ErrWriterPin, g.Close())
	}
	if err = local.witness.compare(word, nil); err != nil {
		return GuardCursor{}, errors.Join(ErrWriterPin, err, g.Close())
	}
	next, err := sealGuard(dir, at.Segment+1, g)
	if err = errors.Join(err, g.Close()); err != nil {
		return GuardCursor{}, errors.Join(ErrWriterPin, err)
	}
	return next, nil
}

// Compute the exact signed child before either file changes. The writer
// register also commits the digest independently before local preparation.
func guardSuccessor(number uint64, g *GuardLog) (seed, seal []byte, next GuardCursor) {
	bridge := guardBridge(number, g.history)
	// The first entry binds the parent. The second carries the current
	// state. As for segment zero this leaves exactly 10,922 complete
	// three-entry writer intervals, including their final publication.
	first := signedGuardEntry(g.key, GuardPoint{}, sha256.Sum256(bridge))
	last := signedGuardEntry(g.key, GuardPoint{1, sha256.Sum256(first[:])}, g.state)
	seed = append(first[:], last[:]...)
	seal = append(ed25519.Sign(g.key, bridge), ed25519.Sign(g.key, guardCommit(bridge, seed))...)
	return seed, seal, GuardCursor{number, GuardPoint{2, sha256.Sum256(last[:])}}
}

func sealGuard(dir string, number uint64, g *GuardLog) (GuardCursor, error) {
	seed, seal, next := guardSuccessor(number, g)
	prefix, ok := g.store.file.(guardPrefix)
	if !ok {
		return GuardCursor{}, ErrWriterPin
	}
	parent := &journal{file: prefix.journalFile}
	offset := int64(g.point.Index) * guardEntry
	size, err := guardTail(parent.file, offset, seal)
	if err != nil {
		return GuardCursor{}, err
	}
	path := guardPath(dir, number)
	if size == 0 {
		if err = guardAbsent(path); err != nil {
			return GuardCursor{}, err
		}
		if err = parent.writeAndSync(offset, seal[:ed25519.SignatureSize], nil); err != nil {
			return GuardCursor{}, err
		}
		size = ed25519.SignatureSize
	}
	if err = checkGuardTail(g, parent.file, offset, seal, size); err != nil {
		return GuardCursor{}, err
	}
	// A missing child is only creatable after preparation and before
	// commit. Once committed even a missing empty successor is fatal.
	child, err := openGuardChild(dir, path, seed, size == ed25519.SignatureSize)
	if err != nil {
		return GuardCursor{}, err
	}
	if size != len(seal) {
		err = checkGuardTail(g, parent.file, offset, seal, size)
		if err == nil {
			err = parent.writeAndSync(offset+int64(size), seal[size:], nil)
		}
	}
	if err == nil {
		err = checkGuardTail(g, parent.file, offset, seal, len(seal))
	}
	if err = errors.Join(err, checkGuardChild(child, seed), child.Close()); err != nil {
		return GuardCursor{}, err
	}
	return next, nil
}

func guardTail(f io.ReaderAt, offset int64, seal []byte) (int, error) {
	var buf [guardSealSize + 1]byte
	n, err := f.ReadAt(buf[:], offset)
	if err != io.EOF || n != 0 && n != ed25519.SignatureSize && n != len(seal) || !bytes.Equal(buf[:n], seal[:n]) {
		return 0, errors.Join(ErrReconcile, err)
	}
	// An earlier current record may be followed by a reservation whose
	// reply was lost. A single false EOF at offset must never let the
	// preparation overwrite that suffix. Probe across the observed end
	// independently before treating any of the three lengths as exact.
	if err := checkSeedLength(f, offset+int64(n)); err != nil {
		return 0, err
	}
	return n, nil
}

func checkGuardTail(g *GuardLog, f io.ReaderAt, offset int64, seal []byte, size int) error {
	if err := g.check(); err != nil {
		return err
	}
	n, err := guardTail(f, offset, seal)
	if err != nil || n != size {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

func openGuardChild(dir, path string, seed []byte, prepared bool) (*os.File, error) {
	f, err := openExclusive(path, false)
	if prepared && errors.Is(err, os.ErrNotExist) {
		f, err = openExclusive(path, true)
		if err == nil {
			err = writeAt(f, seed, 0)
		}
	}
	if f == nil {
		return nil, err
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		err = checkGuardChild(f, seed)
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func checkGuardChild(f io.ReaderAt, seed []byte) error {
	var b [2*guardEntry + 1]byte
	n, err := f.ReadAt(b[:], 0)
	if n != len(seed) || err != io.EOF || !bytes.Equal(b[:n], seed) {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}
