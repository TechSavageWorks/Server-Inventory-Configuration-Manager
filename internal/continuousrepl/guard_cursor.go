package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// The separate, trusted cursor store models an independent acknowledgement.
// It detects incomplete writes and mismatched histories, not rollback of the
// trusted store itself. An intent binds a stopped set and operation to one switch.
// No writer may run from an intent, even after an apparently clean reopen.
type guardFloor struct {
	at        GuardCursor
	switching [32]byte
}

const guardFloorSize = 8 + ed25519.PublicKeySize + 16 + 3*sha256.Size

func (v guardFloor) encode(key ed25519.PublicKey) [guardFloorSize]byte {
	var b [guardFloorSize]byte
	copy(b[:8], "SIMMGC01")
	copy(b[8:40], key)
	binary.BigEndian.PutUint64(b[40:48], v.at.Segment)
	binary.BigEndian.PutUint64(b[48:56], v.at.Point.Index)
	copy(b[56:88], v.at.Point.Digest[:])
	copy(b[88:120], v.switching[:])
	digest := sha256.Sum256(b[:120])
	copy(b[120:], digest[:])
	return b
}

func readGuardFloor(r io.ReaderAt, key ed25519.PublicKey) (guardFloor, error) {
	var b [guardFloorSize + 1]byte
	n, err := r.ReadAt(b[:], 0)
	if n != guardFloorSize || err != io.EOF {
		return guardFloor{}, errors.Join(ErrWriterPin, err)
	}
	if err := checkSeedLength(r, guardFloorSize); err != nil {
		return guardFloor{}, errors.Join(ErrWriterPin, err)
	}
	var v guardFloor
	v.at.Segment = binary.BigEndian.Uint64(b[40:48])
	v.at.Point.Index = binary.BigEndian.Uint64(b[48:56])
	copy(v.at.Point.Digest[:], b[56:88])
	copy(v.switching[:], b[88:120])
	want := v.encode(key)
	if v.at.Point.Index < 2 || v.at.Point.Index > maxGuardEntries || v.at.Point.Digest == [32]byte{} || !bytes.Equal(want[:], b[:n]) {
		return guardFloor{}, ErrWriterPin
	}
	return v, nil
}

// The owner holds its gate for every exchange. No journal lock spans a
// signature, a cursor write or a call to application code.
func (s *guardOwner) checkFloor() error {
	if s.cursor.file == nil {
		return os.ErrClosed
	}
	if s.cursor.failed != nil {
		return s.cursor.failed
	}
	got, err := readGuardFloor(s.cursor.file, s.config.Pinned)
	if err != nil || got != s.floor {
		s.cursor.failed = errors.Join(ErrWriterPin, err)
		return s.cursor.failed
	}
	return nil
}

func (s *guardOwner) save(next guardFloor) error {
	if err := s.checkFloor(); err != nil {
		return err
	}
	raw := next.encode(s.config.Pinned)
	if err := s.cursor.writeAndSync(0, raw[:], nil); err != nil {
		return errors.Join(ErrWriterPin, err)
	}
	s.floor = next
	return s.checkFloor()
}

// Never create the store on recovery. Refuse different directory names
// referring to the same place. Actual independent retention is a caller
// obligation that cannot be established by comparing directory identities.
func (s *guardOwner) load(first *GuardCursor) (err error) {
	cfg := s.config
	dir, e := os.Stat(cfg.CursorDir)
	if e != nil {
		return e
	}
	log, e := os.Stat(cfg.LogDir)
	if e != nil {
		return e
	}
	if !dir.IsDir() || !log.IsDir() || os.SameFile(dir, log) {
		return ErrCheckpoint
	}
	f, e := openExclusive(filepath.Join(cfg.CursorDir, "guard.cursor"), first != nil)
	if e != nil {
		return e
	}
	s.cursor = &journal{file: f}
	if first != nil {
		s.floor = guardFloor{at: *first}
		raw := s.floor.encode(cfg.Pinned)
		err = s.cursor.writeAndSync(0, raw[:], nil)
	} else {
		s.floor, err = readGuardFloor(f, cfg.Pinned)
		if err == nil {
			err = f.Sync()
		}
	}
	if err != nil {
		return err
	}
	if err = syncDirectory(cfg.CursorDir); err != nil {
		return err
	}
	return s.checkFloor()
}
