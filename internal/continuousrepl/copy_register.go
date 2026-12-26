package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"math"
	"os"
)

// RoleRegister models a trusted owner outside the rollback domain of
// the copies, both votes, the supervisor and its application log.
// Use a separate directory and key pair for the signed role history.
// Current and Advance address one independently retained tip for this
// lineage, shared even by owners reopening different historical copies.
//
// Current must return a fresh, authenticated value. Zero means never
// enrolled. Advance must atomically replace the exact old point with the
// next one, durably, once. Even a repeat to the same point must fail.
// A timeout is ambiguous. Do not retry an advance or reset the tip.
// These callbacks run without journal locks. They must not change any
// local files. This cooperative model provides no live writer fencing.
type RoleRegister struct {
	LogDir  string
	Signer  ed25519.PrivateKey
	Pinned  ed25519.PublicKey
	Current func() (GuardPoint, error)
	Advance func(old, next GuardPoint) error
	limit   uint64       // Maximum decision index for a bounded holder. Zero leaves the original register unchanged.
	holder  *DecisionPin // Only for a separately provisioned decision owner.
}

// InitialGrant derives the one enrollment proposal from the original
// trusted configuration before creation. It reads no role history and
// grants no authority. After a lost enrollment reply, open the registered
// pair and Check this proposal against the independently known originals.
// Never call Create again to recover a missing or uncertain reply.
func (r RoleRegister) InitialGrant(cfg CopyConfig) (CopyGrant, error) {
	a, err := configCopies(cfg, &r)
	if err != nil {
		return CopyGrant{}, err
	}
	return a.initialGrant(cfg.Original), nil
}

// CreateRegisteredCopies enrolls a new, independently known stopped
// pair once. The registered lineage cannot use OpenCopyAuthority.
// Never create a new register to recover an existing pair.
func CreateRegisteredCopies(cfg CopyConfig, copies StoppedCopies, reg RoleRegister) (*CopyAuthority, CopyGrant, error) {
	return createCopies(cfg, copies, &reg)
}

// OpenRegisteredCopies requires the exact independently retained tip,
// three matching local records and the original pinned configuration.
// A signed suffix without its acknowledgement blocks reopen. Do not
// select a winner from the local files or discard a partial transition.
func OpenRegisteredCopies(cfg CopyConfig, reg RoleRegister) (*CopyAuthority, error) {
	return openCopies(cfg, &reg)
}

func (r *RoleRegister) bind(a *copyOwner, dirs [2]string) error {
	if r.Current == nil || r.Advance == nil {
		return ErrCheckpoint
	}
	if !validWriterKey(r.Pinned) || len(r.Signer) != ed25519.PrivateKeySize ||
		!bytes.Equal(r.Pinned, r.Signer.Public().(ed25519.PublicKey)) ||
		!bytes.Equal(r.Signer, ed25519.NewKeyFromSeed(r.Signer.Seed())) {
		return ErrWriterPin
	}
	g := a.guard.config
	for _, key := range []ed25519.PublicKey{g.Pinned, g.Local.key[:], a.keys[0], a.keys[1]} {
		if bytes.Equal(key, r.Pinned) || r.holder != nil && (bytes.Equal(key, r.holder.Holder[:]) || bytes.Equal(key, r.holder.Client[:])) {
			return ErrWriterPin
		}
	}
	dir, err := os.Stat(r.LogDir)
	if err != nil {
		return err
	}
	for _, path := range []string{dirs[0], dirs[1], g.LogDir, g.CursorDir} {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !dir.IsDir() || os.SameFile(info, dir) {
			return ErrCheckpoint
		}
	}
	r.Signer = bytes.Clone(r.Signer)
	b := append([]byte("continuousrepl/registered-copies/v1"), a.lineage[:]...)
	a.lineage = sha256.Sum256(append(b, r.Pinned...))
	// A second enrollment with the same role signer is a distinct
	// lineage. Bind the original signed marker to both votes and the
	// floor, leaving the original register format unchanged.
	if p := r.holder; p != nil {
		if !p.valid() || !bytes.Equal(p.Role[:], r.Pinned) {
			return ErrWriterPin
		}
		id := append([]byte("continuousrepl/independent-copies/v1"), a.lineage[:]...)
		a.lineage = sha256.Sum256(append(id, p.First[:]...))
	}
	return nil
}

// The copy owner serializes all access to its private log. The external
// compare-and-swap serializes competing owners with separate local files.
type registeredRoles struct {
	log     *GuardLog
	current func() (GuardPoint, error)
	advance func(GuardPoint, GuardPoint) error
	segment *roleSegment
	limit   uint64
}

func roleState(vote witnessWord) [32]byte {
	return sha256.Sum256(append([]byte("continuousrepl/registered-role/v1"), vote[:]...))
}

func (r RoleRegister) attach(initial *witnessWord) (*registeredRoles, error) {
	at, err := r.Current()
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err)
	}
	var log *GuardLog
	if initial == nil {
		log, err = OpenGuardLog(r.LogDir, r.Signer, at)
	} else {
		if at != (GuardPoint{}) {
			return nil, ErrWriterPin
		}
		log, err = accessGuard(r.LogDir, r.Signer, at, roleState(*initial))
		if err == nil {
			if err = r.Advance(at, log.point); err != nil {
				return nil, errors.Join(ErrReconcile, err, log.Close())
			}
		}
	}
	if err != nil {
		return nil, err
	}
	log.role = new(roleImage)
	return &registeredRoles{log: log, limit: r.limit, current: r.Current, advance: r.Advance}, nil
}

// A minimum prefix alone cannot distinguish a signed but unacknowledged
// branch. Require an exact match, including the digest at the same index.
func (r *registeredRoles) check(vote witnessWord) error {
	at, err := r.current()
	g := r.log
	if err != nil || at != r.point() || g.state != roleState(vote) {
		return errors.Join(ErrWriterPin, err)
	}
	if err := g.check(); err != nil {
		return err
	}
	return r.checkEnd()
}

func (r *registeredRoles) checkEnd() error {
	g := r.log
	if s := r.segment; s != nil {
		if err := errors.Join(s.check(), guardAbsent(guardPath(s.dir, s.number+1))); err != nil {
			g.store.failed = errors.Join(ErrWriterPin, ErrReconcile, err)
			return g.store.failed
		}
	}
	if err := checkSeedLength(g.store.file, int64(g.point.Index)*guardEntry); err != nil {
		g.store.failed = errors.Join(ErrWriterPin, err)
		return g.store.failed
	}
	return nil
}

// Each release or writer reservation needs its own entry and one more
// for acceptance or confirmation. Stop before consuming the first slot
// if both will not fit. A full history is retained for reconciliation.
func (r *registeredRoles) room() error {
	i := r.log.point.Index
	limit := uint64(maxGuardEntries)
	if s := r.segment; s != nil {
		limit = s.width
		if s.number != 0 {
			i-- // The bridge itself is not a transition.
		}
	}
	need := 1 + i%2
	last := r.limit
	if last == 0 {
		last = math.MaxUint64
	}
	if i > limit-need || last < need || r.point().Index > last-need {
		return ErrBudget
	}
	return nil
}

// Advance only after the three local records and this history entry
// have all synced and passed readback. Never turn a lost reply or a
// competing commit into permission to run the observer.
func (r *registeredRoles) commit(vote witnessWord) error {
	before := r.point()
	if err := r.log.append(roleState(vote)); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	if err := r.checkEnd(); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	if err := r.advance(before, r.point()); err != nil {
		// A lost reply can leave a fully current tip. Require a fresh
		// reopen even then, without reissuing this transition.
		r.log.store.failed = errors.Join(ErrWriterPin, ErrReconcile, err)
		return r.log.store.failed
	}
	return nil
}
