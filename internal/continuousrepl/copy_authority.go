package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"sync"
)

// CopyGrant is evidence for a planned handoff between two private
// synthetic copies. A grant on its own never permits writes. Only the
// cooperative writer inside Capture may change application data.
type CopyGrant struct {
	Lineage, Head [32]byte
	Revision      uint64
	Site          uint8 // 0 or 1
}

func (g CopyGrant) message(kind byte, op [16]byte) []byte {
	b := append([]byte("continuousrepl/copy-grant/v1"), kind, g.Site)
	b = binary.BigEndian.AppendUint64(b, g.Revision)
	b = append(b, g.Lineage[:]...)
	b = append(b, g.Head[:]...)
	return append(b, op[:]...)
}

// ReleaseBytes is signed by the departing site over its exact current
// grant. The only destination is the other site at the next revision.
func (g CopyGrant) ReleaseBytes() []byte { return g.message('R', [16]byte{}) }

// AcceptBytes is signed by the destination over the proposed new grant
// after revocation. Retain this evidence before asking for acceptance.
func (g CopyGrant) AcceptBytes() []byte { return g.message('A', [16]byte{}) }

// WriteBytes binds one current site and application to a fresh operation.
// The independent application writer still signs the full stopped result.
func (g CopyGrant) WriteBytes(op [16]byte) []byte { return g.message('W', op) }

// Switched derives the exact proposal for a lost handoff reply. It
// neither checks the witnesses nor makes this proposal current.
func (g CopyGrant) Switched() (CopyGrant, error) {
	if !g.valid() || g.Revision == math.MaxUint64 {
		return CopyGrant{}, ErrCheckpoint
	}
	g.Revision++
	g.Site ^= 1
	return g, nil
}

func (g CopyGrant) valid() bool {
	return g.Lineage != [32]byte{} && g.Head != [32]byte{} && g.Revision > 0 && g.Site < 2
}

// CopyConfig belongs to one trusted supervisor and one enrolled lineage.
// Retain the original signed set, guard configuration and distinct site
// public keys independently. Each witness directory is a separate
// protected store outside both replicas and all other authorities.
// The supervisor's cursor directory must retain copy.floor outside
// the rollback domain of those two stores, including across handoffs.
type CopyConfig struct {
	Guard    *GuardSupervisor
	Original FileSet
	Dirs     [2]string
	Keys     [2]ed25519.PublicKey
}

// CopyAuthority models cooperative exclusion, not distributed fencing.
// Use only this owner after enrollment. Do not use the underlying guard
// separately. Keep both applications stopped outside Capture. There is
// no quorum or takeover path. Disagreement blocks both sites permanently.
// Reverting both votes AND the independent role record together can
// still revive an older role at an unchanged application head.
type CopyAuthority struct{ *copyOwner }
type copyOwner struct {
	mu        sync.Mutex
	guard     *GuardSupervisor
	lineage   [32]byte
	keys      [2]ed25519.PublicKey
	witnesses [2]*WriterWitness
	floor     *WriterWitness
}

const (
	copyReady byte = iota + 1
	copyReleased
	copyWriting
)

func (g CopyGrant) word(phase byte, op [16]byte) witnessWord {
	return witnessCommitment(g.message(phase, op), [16]byte{})
}

func configCopies(cfg CopyConfig) (*copyOwner, error) {
	s := cfg.Guard
	if s == nil || s.guardOwner == nil || cfg.Original.pin == [32]byte{} || cfg.Original.anchor.Parent != [32]byte{} ||
		cfg.Dirs[0] == "" || cfg.Dirs[1] == "" || cfg.Dirs[0] == cfg.Dirs[1] || bytes.Equal(cfg.Keys[0], cfg.Keys[1]) {
		return nil, ErrCheckpoint
	}
	// Distinct path strings do not imply distinct directories.
	var dirs []os.FileInfo
	for _, dir := range []string{s.config.LogDir, s.config.CursorDir, cfg.Dirs[0], cfg.Dirs[1]} {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, ErrCheckpoint
		}
		for _, prior := range dirs {
			if os.SameFile(info, prior) {
				return nil, ErrCheckpoint
			}
		}
		dirs = append(dirs, info)
	}
	a := &copyOwner{guard: s}
	h := sha256.New()
	h.Write([]byte("continuousrepl/copy-lineage/v1"))
	h.Write(cfg.Original.pin[:])
	h.Write(s.config.Local.key[:])
	h.Write(s.config.Pinned)
	for i, k := range cfg.Keys {
		if !validWriterKey(k) || bytes.Equal(k, s.config.Pinned) || bytes.Equal(k, s.config.Local.key[:]) {
			return nil, ErrWriterPin
		}
		a.keys[i] = bytes.Clone(k)
		h.Write(a.keys[i])
	}
	h.Sum(a.lineage[:0])
	return a, nil
}

// CreateCopyAuthority enrolls once after both original copies are
// published and verified. Never bootstrap from open or enrollment failure.
func CreateCopyAuthority(cfg CopyConfig, copies StoppedCopies) (*CopyAuthority, CopyGrant, error) {
	a, err := configCopies(cfg)
	if err != nil {
		return nil, CopyGrant{}, err
	}
	initial := CopyGrant{Lineage: a.lineage, Head: cfg.Original.pin, Revision: 1}
	both, err := copies.join(initial.Head)
	if err != nil {
		return nil, CopyGrant{}, err
	}
	if err = a.guard.Inspect(both); err != nil {
		return nil, CopyGrant{}, err
	}
	word := initial.word(copyReady, [16]byte{})
	if err = a.open(cfg.Dirs, &word); err != nil {
		return nil, CopyGrant{}, err
	}
	return &CopyAuthority{a}, initial, nil
}

// OpenCopyAuthority requires both votes and the independent role
// record. Never infer or recreate a missing record from the votes.
// Check a retained grant against the exact stopped copies next.
func OpenCopyAuthority(cfg CopyConfig) (*CopyAuthority, error) {
	a, err := configCopies(cfg)
	if err != nil {
		return nil, err
	}
	if err = a.open(cfg.Dirs, nil); err != nil {
		return nil, err
	}
	return &CopyAuthority{a}, nil
}

func (a *copyOwner) open(dirs [2]string, initial *witnessWord) error {
	for i, dir := range dirs {
		w, err := accessWitness(dir, initial)
		if err != nil {
			return errors.Join(err, a.close())
		}
		a.witnesses[i] = w
	}
	var first *witnessWord
	if initial != nil {
		v := a.floorWord(*initial)
		first = &v
	}
	floor, err := accessWitnessFile(a.guard.config.CursorDir, "copy.floor", first)
	if err != nil {
		return errors.Join(err, a.close())
	}
	a.floor = floor
	if err := a.compare(a.witnesses[0].current, nil); err != nil {
		return errors.Join(err, a.close())
	}
	return nil
}

func (a *copyOwner) close() error {
	var err error
	if a.floor != nil {
		err = a.floor.Close()
	}
	for _, w := range a.witnesses {
		if w != nil {
			err = errors.Join(err, w.Close())
		}
	}
	return err
}

// Close releases the three role records. The caller owns the journals,
// the supervisor and its local authority.
func (a *CopyAuthority) Close() error {
	if a == nil || a.copyOwner == nil {
		return ErrCheckpoint
	}
	if !a.mu.TryLock() {
		return ErrGuardBusy
	}
	defer a.mu.Unlock()
	return a.close()
}

// A release and acceptance can leave the supervisor's data cursor
// untouched. Remember the exact role independently. The vote commits
// to the grant (lineage, file pin, revision and site), phase and operation.
// Bind the configured lineage again so open also rejects changed keys.
func (a *copyOwner) floorWord(vote witnessWord) witnessWord {
	b := append([]byte("continuousrepl/copy-floor/v1"), a.lineage[:]...)
	return witnessCommitment(append(b, vote[:]...), [16]byte{})
}

func checkRoleRecord(w *WriterWitness, want witnessWord) error {
	if err := w.compare(want, nil); err != nil {
		return err
	}
	// The role owner exclusively holds these handles. Probe the
	// end separately so one early EOF cannot hide trailing bytes.
	if err := checkSeedLength(w.store.file, int64(len(want))); err != nil {
		w.store.failed = errors.Join(ErrWriterPin, err)
		return w.store.failed
	}
	return nil
}

// Commit the independent record last. No transition is usable before
// all three synced records agree on readback. Never choose a majority
// or attempt repair after an interrupted update.
func (a *copyOwner) compare(before witnessWord, after *witnessWord) error {
	for _, w := range a.witnesses {
		if err := checkRoleRecord(w, before); err != nil {
			return err
		}
	}
	prior := a.floorWord(before)
	if err := checkRoleRecord(a.floor, prior); err != nil || after == nil {
		return err
	}
	for _, w := range a.witnesses {
		if err := w.compare(before, after); err != nil {
			return errors.Join(ErrReconcile, err)
		}
	}
	next := a.floorWord(*after)
	if err := a.floor.compare(prior, &next); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	return a.compare(*after, nil)
}

func (a *CopyAuthority) enter(g CopyGrant, phase byte, op [16]byte) error {
	if a == nil || a.copyOwner == nil || !g.valid() || g.Lineage != a.lineage {
		return ErrWriterPin
	}
	if !a.mu.TryLock() {
		return ErrGuardBusy
	}
	if err := a.compare(g.word(phase, op), nil); err != nil {
		a.mu.Unlock()
		return err
	}
	return nil
}
