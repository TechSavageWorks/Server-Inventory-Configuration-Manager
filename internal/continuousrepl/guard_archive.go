package continuousrepl

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"math"
)

// VerifyGuardArchive checks an immutable, offline copy of every segment
// through an exact independently retained cursor. Use a trusted private
// file set and the separately pinned public key. Stop the writer and
// finish any handoff before taking the copy. It refuses even a valid suffix
// beyond the supplied point.
//
// This is an evidence check only. It grants no authority to write,
// publish or roll. It cannot attest to the meaning of opaque state hashes,
// the freshness of the trusted cursor or changes after the copy was taken.
func VerifyGuardArchive(ctx context.Context, files fs.FS, key ed25519.PublicKey, exact GuardCursor) error {
	if files == nil || len(key) != ed25519.PublicKeySize || exact.Point.Digest == [32]byte{} ||
		exact.Point.Index == 0 || exact.Point.Index > maxGuardEntries || exact.Segment != 0 && exact.Point.Index < 2 {
		return ErrWriterPin
	}
	var parent archiveLink
	for segment := uint64(0); ; segment++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		last := segment == exact.Segment
		next, point, err := readArchiveSegment(ctx, files, key, segment, last, parent, nil)
		if err != nil {
			return fmt.Errorf("guard segment %d: %w", segment, errors.Join(ErrWriterPin, err))
		}
		if last {
			if point != exact.Point {
				return ErrWriterPin
			}
			// Even a restored unsealed head must not hide an adjacent child.
			if segment != math.MaxUint64 {
				if _, err := fs.Stat(files, guardPath("", segment+1)); !errors.Is(err, fs.ErrNotExist) {
					return errors.Join(ErrWriterPin, ErrReconcile, err)
				}
			}
			return ctx.Err()
		}
		parent = next
	}
}

// Only the last state and two commitments cross a file boundary. The
// parent's second signature cannot be checked until we read the child.
type archiveLink struct {
	bridge     []byte
	completion [ed25519.SignatureSize]byte
	state      [sha256.Size]byte
}

func readArchiveSegment(ctx context.Context, files fs.FS, key ed25519.PublicKey, segment uint64, last bool, parent archiveLink, observed hash.Hash) (next archiveLink, point GuardPoint, err error) {
	f, err := files.Open(guardPath("", segment))
	if err != nil {
		return next, point, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return next, point, err
	}
	size := info.Size()
	if !info.Mode().IsRegular() || size < guardEntry {
		return next, point, ErrReconcile
	}
	if !last {
		size -= guardSealSize
	}
	if size%guardEntry != 0 || size > maxGuardEntries*guardEntry || (segment != 0 || !last) && size < 2*guardEntry {
		return next, point, ErrReconcile
	}
	var src io.Reader = f
	if observed != nil {
		// Include the seals and the exact bytes used for verification.
		src = io.TeeReader(f, observed)
	}
	r := bufio.NewReaderSize(src, 32<<10)
	h := sha256.New()
	buffer := make([]byte, guardReadSize(uint64(size/guardEntry)))
	var block []byte
	var seed [2 * guardEntry]byte
	for offset := int64(0); offset < size; offset += guardEntry {
		if err = ctx.Err(); err != nil {
			return next, point, err
		}
		if len(block) == 0 {
			block = buffer[:guardReadSize(uint64((size-offset)/guardEntry))]
			if _, err = io.ReadFull(r, block); err != nil {
				return next, point, err
			}
			if err = ctx.Err(); err != nil {
				return next, point, err
			}
			if !verifyGuardBatch(key, block) {
				return next, point, ErrReconcile
			}
		}
		raw := block[:guardEntry]
		block = block[guardEntry:]
		if binary.BigEndian.Uint64(raw[:8]) != point.Index+1 || !bytes.Equal(raw[8:40], point.Digest[:]) {
			return next, point, ErrReconcile
		}
		point = GuardPoint{point.Index + 1, sha256.Sum256(raw[:])}
		h.Write(raw[:])
		copy(next.state[:], raw[40:guardBody])
		if segment != 0 {
			switch point.Index {
			case 1:
				if next.state != sha256.Sum256(parent.bridge) {
					return next, point, ErrReconcile
				}
				copy(seed[:guardEntry], raw[:])
			case 2:
				copy(seed[guardEntry:], raw[:])
				if next.state != parent.state || !ed25519.Verify(key, guardCommit(parent.bridge, seed[:]), parent.completion[:]) {
					return next, point, ErrReconcile
				}
			}
		}
	}
	if !last {
		var seal [guardSealSize]byte
		if _, err = io.ReadFull(r, seal[:]); err != nil {
			return next, point, err
		}
		next.bridge = guardBridge(segment+1, h)
		if !ed25519.Verify(key, next.bridge, seal[:ed25519.SignatureSize]) {
			return next, point, ErrReconcile
		}
		copy(next.completion[:], seal[ed25519.SignatureSize:])
	}
	if _, e := r.ReadByte(); e != io.EOF {
		return next, point, errors.Join(ErrReconcile, e)
	}
	return next, point, nil
}
