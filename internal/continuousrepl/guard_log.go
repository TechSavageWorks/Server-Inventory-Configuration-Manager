package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
)

// GuardPoint is the minimum signed log prefix the supervisor will accept.
// Retain the latest observed point independently of the log and all local
// recovery files. Never derive it from the directory being reopened.
type GuardPoint struct {
	Index  uint64
	Digest [32]byte
}

// GuardLog models one independently administered, non-reverting register
// for a single lineage. Only its owner holds the separate signing key.
// This private-file model can detect rollback of the local authority and
// replicas. No file can protect against simultaneous rollback of the log,
// the independent minimum and every other source of freshness.
type GuardLog struct {
	store   *journal
	key     ed25519.PrivateKey
	point   GuardPoint
	state   [32]byte
	history hash.Hash
	role    *roleImage // Only the optional registered copy owner retains a verified view.
}

// Entries store the one-based index, previous entry hash, new commitment
// and signature. A full log needs reconciliation, never prefix deletion.
const (
	guardBody       = 8 + 2*sha256.Size
	guardEntry      = guardBody + ed25519.SignatureSize
	maxGuardEntries = 1 << 15
)

func guardEntryMessage(body []byte) []byte {
	return append([]byte("continuousrepl/guard-entry/v1"), body...)
}

// CreateGuardLog enrolls a trusted, newly prepared root exactly once.
// Use a separate private directory and signing key per lineage. Keep the
// public key pinned separately. Obtain Point before authorizing work.
func CreateGuardLog(dir string, key ed25519.PrivateKey, a *FileAuthority, root FileSet) (*GuardLog, error) {
	if a == nil || root.pin == [32]byte{} || root.anchor.Parent != [32]byte{} ||
		len(key) != ed25519.PrivateKeySize || bytes.Equal(key.Public().(ed25519.PublicKey), a.key[:]) {
		return nil, ErrWriterPin
	}
	prepared := a.word(filePrepared, root.pin, [16]byte{})
	if err := a.witness.compare(prepared, nil); err != nil {
		return nil, err
	}
	return accessGuard(dir, key, GuardPoint{}, guardState(root.anchor.Job, prepared))
}

// OpenGuardLog requires an independently retained prefix. Check the entire
// chain, including any valid advances after a lost confirmation. A partial
// tail is never ignored or repaired automatically.
func OpenGuardLog(dir string, key ed25519.PrivateKey, minimum GuardPoint) (*GuardLog, error) {
	if minimum.Index == 0 || minimum.Index > maxGuardEntries || minimum.Digest == [32]byte{} {
		return nil, ErrWriterPin
	}
	return accessGuard(dir, key, minimum, [32]byte{})
}

func accessGuard(dir string, key ed25519.PrivateKey, floor GuardPoint, initial [32]byte) (*GuardLog, error) {
	if len(key) != ed25519.PrivateKeySize || !bytes.Equal(key, ed25519.NewKeyFromSeed(key.Seed())) {
		return nil, ErrWriterPin
	}
	create := initial != [32]byte{}
	f, err := openExclusive(filepath.Join(dir, "file.guard"), create)
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err)
	}
	g := &GuardLog{store: &journal{file: f}, key: bytes.Clone(key), history: sha256.New()}
	if create {
		err = g.append(initial)
	} else {
		err = g.replay(floor)
		if err == nil {
			err = g.check()
		}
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
	return g, nil
}

func (g *GuardLog) replay(floor GuardPoint) error {
	pub := g.key.Public().(ed25519.PublicKey)
	size := guardReadSize(floor.Index)
	if size == 0 {
		size = guardEntry
	}
	buffer := make([]byte, size)
	for {
		want := guardEntry
		if g.point.Index < floor.Index {
			want = guardReadSize(floor.Index - g.point.Index)
		}
		block := buffer[:want]
		n, err := g.store.file.ReadAt(block, int64(g.point.Index)*guardEntry)
		if n == 0 && err == io.EOF {
			if g.point.Index < floor.Index {
				return ErrWriterPin
			}
			return nil
		}
		if n != len(block) || err != nil || g.point.Index >= maxGuardEntries || !verifyGuardBatch(pub, block) {
			return errors.Join(ErrWriterPin, err)
		}
		for len(block) > 0 {
			raw := block[:guardEntry]
			if binary.BigEndian.Uint64(raw[:8]) != g.point.Index+1 || !bytes.Equal(raw[8:40], g.point.Digest[:]) {
				return ErrWriterPin
			}
			g.point = GuardPoint{g.point.Index + 1, sha256.Sum256(raw)}
			if g.point.Index == floor.Index && g.point != floor {
				return ErrWriterPin
			}
			g.history.Write(raw)
			copy(g.state[:], raw[40:guardBody])
			block = block[guardEntry:]
		}
	}
}

func (g *GuardLog) Close() error { return g.store.Close() }

// The store lock protects revalidation and each state change. Any uncertain
// I/O retires the open handle until an independent reopen.
func (g *GuardLog) check() error {
	j := g.store
	if j.file == nil {
		return errors.Join(ErrWriterPin, os.ErrClosed)
	}
	if j.failed != nil {
		return errors.Join(ErrWriterPin, j.failed)
	}
	size := int64(g.point.Index) * guardEntry
	if g.role != nil && len(g.role.active) != 0 {
		return g.compareRole(size)
	}
	// A valid tail commits to a particular prefix, not the current bytes
	// at those offsets. Hash every byte before retaining any registered
	// writer image. Other users keep only the hash. Probe the exact end
	// independently of earlier blocks, which must all be complete.
	h := sha256.New()
	var captured []byte
	if g.role != nil {
		if size <= 0 || size > roleActiveLimit {
			j.failed = errors.Join(ErrWriterPin, ErrReconcile)
			return j.failed
		}
		captured = make([]byte, 0, int(size))
	}
	var block [32<<10 + 1]byte
	for pos := int64(0); pos < size; {
		want := size - pos
		var expect error = io.EOF
		if want > int64(len(block)-1) {
			want = int64(len(block) - 1)
			expect = nil
		}
		end := want
		if expect == io.EOF {
			end++
		}
		n, err := j.file.ReadAt(block[:end], pos)
		if int64(n) != want || err != expect {
			j.failed = errors.Join(ErrWriterPin, ErrReconcile, err)
			return j.failed
		}
		h.Write(block[:n])
		if g.role != nil {
			captured = append(captured, block[:n]...)
		}
		pos += want
	}
	sum := h.Sum(nil)
	if !bytes.Equal(g.history.Sum(nil), sum) {
		j.failed = errors.Join(ErrWriterPin, ErrReconcile)
	} else if g.role != nil {
		g.role.active = captured
		copy(g.role.digest[:], sum)
	}
	return j.failed
}

func signedGuardEntry(key ed25519.PrivateKey, prev GuardPoint, state [32]byte) [guardEntry]byte {
	var raw [guardEntry]byte
	binary.BigEndian.PutUint64(raw[:8], prev.Index+1)
	copy(raw[8:40], prev.Digest[:])
	copy(raw[40:guardBody], state[:])
	copy(raw[guardBody:], ed25519.Sign(key, guardEntryMessage(raw[:guardBody])))
	return raw
}

func (g *GuardLog) append(state [32]byte) error {
	if g.point.Index >= maxGuardEntries {
		return ErrBudget
	}
	raw := signedGuardEntry(g.key, g.point, state)
	if err := g.store.writeAndSync(int64(g.point.Index)*guardEntry, raw[:], nil); err != nil {
		return errors.Join(ErrWriterPin, err)
	}
	g.point = GuardPoint{g.point.Index + 1, sha256.Sum256(raw[:])}
	g.history.Write(raw[:])
	g.state = state
	if g.role != nil && len(g.role.active) != 0 {
		if err := g.role.extend(raw[:], roleActiveLimit); err != nil {
			g.store.failed = errors.Join(ErrWriterPin, ErrReconcile, err)
			return g.store.failed
		}
		g.history.Sum(g.role.digest[:0])
	}
	return g.check()
}

// Point is for the trusted log owner, never for a replica choosing its
// own minimum. It cannot grant permission to read or publish a file set.
func (g *GuardLog) Point() (GuardPoint, error) {
	if g == nil || g.store == nil {
		return GuardPoint{}, ErrWriterPin
	}
	g.store.mu.Lock()
	defer g.store.mu.Unlock()
	if err := g.check(); err != nil {
		return GuardPoint{}, err
	}
	return g.point, nil
}

// Only the trusted supervisor constructs transitions. There is no listener
// or API accepting arbitrary compare-and-swap requests from replicas.
type guardRequest struct {
	before, after, nonce [32]byte
	repeat               bool
}

func (r guardRequest) message() []byte {
	b := append([]byte("continuousrepl/guard-reply/v1"), r.nonce[:]...)
	b = append(b, r.before[:]...)
	b = append(b, r.after[:]...)
	if r.repeat {
		return append(b, 1)
	}
	return append(b, 0)
}

func (g *GuardLog) confirm(r guardRequest) ([]byte, error) {
	g.store.mu.Lock()
	defer g.store.mu.Unlock()
	if err := g.check(); err != nil {
		return nil, err
	}
	if g.state == r.before {
		if r.after != [32]byte{} {
			if err := g.append(r.after); err != nil {
				return nil, err
			}
		}
	} else if !r.repeat || g.state != r.after {
		return nil, ErrWriterPin
	}
	return ed25519.Sign(g.key, r.message()), nil
}
