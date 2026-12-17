package continuousrepl

import (
	"bytes"
	"context"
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
// still revive an older role at an unchanged application head in the
// original model. Use CreateRegisteredCopies for independent retention.
type CopyAuthority struct{ *copyOwner }
type copyOwner struct {
	mu        sync.Mutex
	guard     *GuardSupervisor
	lineage   [32]byte
	keys      [2]ed25519.PublicKey
	witnesses [2]*WriterWitness
	floor     *WriterWitness
	roles     *registeredRoles
}

const (
	copyReady byte = iota + 1
	copyReleased
	copyWriting
)

func (g CopyGrant) word(phase byte, op [16]byte) witnessWord {
	return witnessCommitment(g.message(phase, op), [16]byte{})
}

func configCopies(cfg CopyConfig, reg *RoleRegister) (*copyOwner, error) {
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
	if reg != nil {
		if err := reg.bind(a, cfg.Dirs); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *copyOwner) initialGrant(first FileSet) CopyGrant {
	return CopyGrant{Lineage: a.lineage, Head: first.pin, Revision: 1}
}

// CreateCopyAuthority enrolls once after both original copies are
// published and verified. Never bootstrap from open or enrollment failure.
func CreateCopyAuthority(cfg CopyConfig, copies StoppedCopies) (*CopyAuthority, CopyGrant, error) {
	return createCopies(cfg, copies, nil)
}

func createCopies(cfg CopyConfig, copies StoppedCopies, reg *RoleRegister) (*CopyAuthority, CopyGrant, error) {
	a, err := configCopies(cfg, reg)
	if err != nil {
		return nil, CopyGrant{}, err
	}
	initial := a.initialGrant(cfg.Original)
	both, err := copies.join(initial.Head)
	if err != nil {
		return nil, CopyGrant{}, err
	}
	if err = a.guard.Inspect(both); err != nil {
		return nil, CopyGrant{}, err
	}
	if reg != nil {
		// Refuse re-enrollment or an unavailable tip before touching
		// even the first vote. Advance still has to win atomically.
		at, e := reg.Current()
		if e != nil || at != (GuardPoint{}) {
			return nil, CopyGrant{}, errors.Join(ErrWriterPin, e)
		}
	}
	word := initial.word(copyReady, [16]byte{})
	if err = a.open(cfg.Dirs, &word, reg); err != nil {
		return nil, CopyGrant{}, err
	}
	return &CopyAuthority{a}, initial, nil
}

// OpenCopyAuthority requires both votes and the independent role
// record. Never infer or recreate a missing record from the votes.
// Check a retained grant against the exact stopped copies next.
func OpenCopyAuthority(cfg CopyConfig) (*CopyAuthority, error) {
	return openCopies(cfg, nil)
}

func openCopies(cfg CopyConfig, reg *RoleRegister) (*CopyAuthority, error) {
	a, err := configCopies(cfg, reg)
	if err != nil {
		return nil, err
	}
	if err = a.open(cfg.Dirs, nil, reg); err != nil {
		return nil, err
	}
	return &CopyAuthority{a}, nil
}

func (a *copyOwner) open(dirs [2]string, initial *witnessWord, reg *RoleRegister) error {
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
	if reg != nil {
		if err := a.checkLocal(a.witnesses[0].current); err != nil {
			return errors.Join(err, a.close())
		}
		a.roles, err = reg.attach(initial)
		if err != nil {
			return errors.Join(err, a.close())
		}
	}
	if err := a.compare(a.witnesses[0].current, nil); err != nil {
		return errors.Join(err, a.close())
	}
	return nil
}

func (a *copyOwner) close() error {
	var err error
	if a.roles != nil {
		err = a.roles.log.Close()
	}
	if a.floor != nil {
		err = errors.Join(err, a.floor.Close())
	}
	for _, w := range a.witnesses {
		if w != nil {
			err = errors.Join(err, w.Close())
		}
	}
	return err
}

// Close releases the role records and optional role log. The caller
// owns the journals, independent tip, supervisor and local authority.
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

func (a *copyOwner) checkLocal(vote witnessWord) error {
	for _, w := range a.witnesses {
		if err := checkRoleRecord(w, vote); err != nil {
			return err
		}
	}
	return checkRoleRecord(a.floor, a.floorWord(vote))
}

// Check all three synced records before and after a transition. In the
// registered lineage also bind them to the exact independent role tip.
// Never choose a majority or repair a disagreement on open.
func (a *copyOwner) compare(before witnessWord, after *witnessWord) error {
	return a.compareContext(context.Background(), before, after)
}

func (a *copyOwner) compareContext(ctx context.Context, before witnessWord, after *witnessWord) error {
	if a.roles != nil {
		if err := a.roles.check(before); err != nil {
			return err
		}
		if after != nil {
			if err := a.roles.room(); err != nil {
				return err
			}
		}
	}
	if err := a.checkLocal(before); err != nil || after == nil {
		return err
	}
	// A fresh Current call may have blocked. Check once more before the
	// first irreversible change, then finish the whole transition.
	if a.roles != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	for _, w := range a.witnesses {
		if err := w.compare(before, after); err != nil {
			return errors.Join(ErrReconcile, err)
		}
	}
	next := a.floorWord(*after)
	if err := a.floor.compare(a.floorWord(before), &next); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	if a.roles != nil {
		if err := a.checkLocal(*after); err != nil {
			return errors.Join(ErrReconcile, err)
		}
		if err := a.roles.commit(*after); err != nil {
			return err
		}
		if err := a.compare(*after, nil); err != nil {
			return errors.Join(ErrReconcile, err)
		}
		return nil
	}
	return a.checkLocal(*after)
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
