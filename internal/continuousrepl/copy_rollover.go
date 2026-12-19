package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
)

// RoleHistory opts an already registered pair into signed continuation.
// Pin Intervals with the original configuration. Zero uses the maximum
// 16,383 complete handoffs or writer intervals per segment. Never change
// it or switch back to the single-file owner. Enroll with
// CreateRegisteredCopies as usual, close it, then use Open throughout.
//
// The independent GuardPoint is a global decision number and the digest
// of the exact signed entry. A roll consumes one decision. Its two local
// seed entries bind the previous signed prefix and carry the same ready
// grant. No release, acceptance or writer permission occurs in a roll.
// Retain every segment. This journal is separate from the application
// supervisor's log and cursor.
type RoleHistory struct {
	Intervals uint64
}

func (h RoleHistory) width() (uint64, error) {
	n := h.Intervals
	if n == 0 {
		n = (maxGuardEntries - 1) / 2
	}
	if n > (maxGuardEntries-1)/2 {
		return 0, ErrBudget
	}
	return 2*n + 1, nil
}

// The first file starts with enrollment, all others with a two-entry
// bridge. Their contribution to the global count is identical.
func (h RoleHistory) locate(at GuardPoint) (GuardCursor, error) {
	width, err := h.width()
	if err != nil {
		return GuardCursor{}, err
	}
	if at.Index == 0 || at.Digest == [32]byte{} {
		return GuardCursor{}, ErrWriterPin
	}
	n := (at.Index - 1) / width
	at.Index -= n * width
	if n != 0 {
		at.Index++
	}
	return GuardCursor{n, at}, nil
}

type roleSegment struct {
	dir           string
	number, width uint64
	archived      [32]byte
	sealed        []byte
	image         roleImage
	records       [4]roleRecord
}

// An open handle may survive a rename. A byte-identical replacement
// does not carry the original file lock. Retain identities from the
// four locked handles, including the active file behind a prefix view.
// These checks still require private, cooperatively managed directories.
type roleRecord struct {
	name   string
	opened os.FileInfo
}

func (s *roleSegment) bind(a *copyOwner, g *GuardLog) error {
	active := g.store.file
	if p, ok := active.(guardPrefix); ok {
		active = p.journalFile
	}
	files := [4]journalFile{active, a.witnesses[0].store.file, a.witnesses[1].store.file, a.floor.store.file}
	for i, raw := range files {
		f, ok := raw.(*os.File)
		if !ok {
			return ErrWriterPin
		}
		info, err := f.Stat()
		if err != nil {
			return err
		}
		s.records[i] = roleRecord{f.Name(), info}
	}
	return nil
}

func (s *roleSegment) checkNames() error {
	for _, r := range s.records {
		got, err := os.Stat(r.name)
		if err != nil || !os.SameFile(r.opened, got) {
			return errors.Join(ErrWriterPin, ErrReconcile, err)
		}
	}
	return nil
}

func (r *registeredRoles) point() GuardPoint {
	at := r.log.point
	if s := r.segment; s != nil && s.number != 0 {
		at.Index += s.number*s.width - 1
	}
	return at
}

// Open checks the entire signed history and the fresh decision, including
// an exact file length. Never select a file from a directory listing.
// Check the expected grant against both stopped copies before use.
func (h RoleHistory) Open(cfg CopyConfig, reg RoleRegister) (*CopyAuthority, error) {
	a, err := configCopies(cfg, &reg)
	if err != nil {
		return nil, err
	}
	if err = a.open(cfg.Dirs, nil, nil); err != nil {
		return nil, err
	}
	at, err := reg.Current()
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err, a.close())
	}
	a.roles, err = h.attach(a, reg, at, false)
	if err == nil {
		err = a.compare(a.witnesses[0].current, nil)
	}
	if err != nil {
		return nil, errors.Join(err, a.close())
	}
	return &CopyAuthority{a}, nil
}

// Verify checks an immutable offline archive against an independent point.
// It requires only the pinned public key and never grants writer access.
func (h RoleHistory) Verify(ctx context.Context, files fs.FS, key ed25519.PublicKey, exact GuardPoint) error {
	at, err := h.locate(exact)
	if err != nil {
		return err
	}
	if err = VerifyGuardArchive(ctx, files, key, at); err != nil {
		return err
	}
	width, _ := h.width()
	for n := uint64(0); n < at.Segment; n++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		info, e := fs.Stat(files, guardPath("", n))
		if e != nil || info.Size() != roleArchiveSize(n, width) {
			return errors.Join(ErrWriterPin, e)
		}
	}
	return ctx.Err()
}

func roleArchiveSize(n, width uint64) int64 {
	if n != 0 {
		width++
	}
	return int64(width)*guardEntry + guardSealSize
}

// Capture the sealed files before verifying their signatures, then
// compare them again after replay and on every use. Above the per-owner
// byte limit use the original streaming SHA-256 check for the rest.
func (s *roleSegment) archives(capture bool) error {
	if s.number == 0 {
		return nil
	}
	if capture && s.sealed == nil {
		if n := s.imageSize(); n > 0 {
			s.sealed = make([]byte, n)
		}
	}
	h := sha256.New()
	remaining := s.sealed
	for n := uint64(0); n < s.number; n++ {
		f, err := os.Open(guardPath(s.dir, n))
		if err != nil {
			return err
		}
		size := roleArchiveSize(n, s.width)
		if len(remaining) == 0 {
			// Keep one streaming digest for all uncached files,
			// reusing one scratch block across files and checks.
			if len(s.image.work) < roleReadBlock+1 {
				s.image.work = make([]byte, roleReadBlock+1)
			}
			var copied int64
			copied, err = io.CopyBuffer(h, io.LimitReader(f, size), s.image.work[:roleReadBlock])
			if err == nil && copied != size {
				err = io.EOF
			}
		} else {
			if int64(len(remaining)) < size {
				return errors.Join(ErrReconcile, f.Close())
			}
			part := remaining[:size]
			if capture {
				_, err = io.ReadFull(f, part)
			} else {
				err = s.image.match(f, part)
			}
			remaining = remaining[size:]
		}
		if err = errors.Join(err, checkSeedLength(f, size), f.Close()); err != nil {
			return err
		}
	}
	if len(remaining) != 0 {
		return ErrReconcile
	}
	var sum [32]byte
	h.Sum(sum[:0])
	if capture {
		s.archived = sum
	} else if sum != s.archived {
		return ErrReconcile
	}
	return nil
}

func (s *roleSegment) check() error {
	if err := s.archives(false); err != nil {
		return errors.Join(ErrWriterPin, ErrReconcile, err)
	}
	return s.checkNames()
}

// The files seen by signature verification must match the bytes from
// the first read, even if those bytes reappear at the final reread.
// This extra digest is needed only once per open.
func (s *roleSegment) replay(files fs.FS, key ed25519.PublicKey) (archiveLink, error) {
	var parent archiveLink
	observed := sha256.New()
	remaining := len(s.sealed)
	for n := uint64(0); n < s.number; n++ {
		var err error
		parent, _, err = readArchiveSegment(context.Background(), files, key, n, false, parent, observed)
		if err != nil {
			return archiveLink{}, err
		}
		if remaining > 0 {
			remaining -= int(roleArchiveSize(n, s.width))
			if remaining == 0 {
				// Match the exact cached prefix, seals included. The remaining
				// verified bytes must match the separate streaming digest.
				want := sha256.Sum256(s.sealed)
				if !bytes.Equal(observed.Sum(nil), want[:]) {
					return archiveLink{}, ErrReconcile
				}
				observed.Reset()
			}
		}
	}
	if remaining != 0 || !bytes.Equal(observed.Sum(nil), s.archived[:]) {
		return archiveLink{}, ErrReconcile
	}
	return parent, nil
}

// The active file is locked exclusively. Verify every preceding signature
// and carry forward the last bridge into the two signed active entries.
// The guard reader separately verifies the active chain and its exact tip.
func (s *roleSegment) verify(g *GuardLog) error {
	var err error
	s.retainPrefix()
	if err = s.archives(true); err != nil {
		return err
	}
	if s.number == 0 {
		return s.checkNames()
	}
	key := g.key.Public().(ed25519.PublicKey)
	parent, err := s.replay(os.DirFS(s.dir), key)
	if err != nil {
		return err
	}
	var seed [2 * guardEntry]byte
	if err = chunkRead(g.store.file, seed[:], 0); err != nil {
		return err
	}
	start := sha256.Sum256(parent.bridge)
	if !bytes.Equal(seed[40:guardBody], start[:]) ||
		!bytes.Equal(seed[guardEntry+40:guardEntry+guardBody], parent.state[:]) ||
		!ed25519.Verify(key, guardCommit(parent.bridge, seed[:]), parent.completion[:]) {
		return ErrWriterPin
	}
	return s.check()
}

func (h RoleHistory) attach(a *copyOwner, reg RoleRegister, exact GuardPoint, rolling bool) (*registeredRoles, error) {
	at, err := h.locate(exact)
	if err != nil {
		return nil, err
	}
	width, _ := h.width()
	s := &roleSegment{dir: reg.LogDir, number: at.Segment, width: width}
	g, err := openGuardSegment(reg.LogDir, reg.Signer, at, rolling)
	if err != nil {
		return nil, err
	}
	if g.point != at.Point {
		return nil, errors.Join(ErrWriterPin, g.Close())
	}
	g.role = &s.image
	if err = s.bind(a, g); err != nil {
		return nil, errors.Join(ErrWriterPin, err, g.Close())
	}
	if err = s.verify(g); err != nil {
		return nil, errors.Join(ErrWriterPin, err, g.Close())
	}
	return &registeredRoles{log: g, limit: reg.limit, current: reg.Current, advance: reg.Advance, segment: s}, nil
}

// Roll consumes the exact final ready point after inspection of the
// stopped pair. Retain prior independently before closing the owner.
// First replace it with the deterministic successor at the third party.
// Only the winning comparison may start writing a local seal. An error
// can mean the decision committed. Never infer a decision from a seal,
// re-enroll or repeat an uncertain comparison. Use Resume for that exact
// successor, then Open and Check. No writer runs during continuation.
func (h RoleHistory) Roll(cfg CopyConfig, reg RoleRegister, g CopyGrant, c StoppedCopies, prior GuardPoint) error {
	return h.continueRole(cfg, reg, g, c, prior, false, sealGuard)
}

// Resume finishes only the exact independently committed bridge. A
// complete child can be checked again until its first transition. A
// partial seal, damaged seed or missing committed child is never repaired.
// This method cannot compare-and-replace, change a grant or run a writer.
func (h RoleHistory) Resume(cfg CopyConfig, reg RoleRegister, g CopyGrant, c StoppedCopies, prior GuardPoint) error {
	return h.continueRole(cfg, reg, g, c, prior, true, sealGuard)
}

type roleSeal func(string, uint64, *GuardLog) (GuardCursor, error)

func (h RoleHistory) continueRole(cfg CopyConfig, reg RoleRegister, g CopyGrant, c StoppedCopies, prior GuardPoint, resume bool, seal roleSeal) (err error) {
	width, err := h.width()
	if err != nil {
		return err
	}
	if !g.valid() || prior.Index == 0 || prior.Index%width != 0 || prior.Index == math.MaxUint64 {
		return ErrWriterPin
	}
	a, err := configCopies(cfg, &reg)
	if err != nil {
		return err
	}
	if err = a.open(cfg.Dirs, nil, nil); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, a.close()) }()
	if g.Lineage != a.lineage {
		return ErrWriterPin
	}
	current, err := reg.Current()
	if err != nil || !resume && current != prior || resume && current.Index != prior.Index+1 {
		return errors.Join(ErrWriterPin, err)
	}
	a.roles, err = h.attach(a, reg, prior, true)
	if err != nil {
		return err
	}
	log := a.roles.log
	vote := g.word(copyReady, [16]byte{})
	if err = a.checkLocal(vote); err != nil || log.state != roleState(vote) {
		return errors.Join(ErrWriterPin, err)
	}
	number := a.roles.segment.number + 1
	_, proof, child := guardSuccessor(number, log)
	next := GuardPoint{prior.Index + 1, child.Point.Digest}
	if resume && current != next {
		return ErrWriterPin
	}
	if _, err = a.inspect(g, c); err != nil {
		return err
	}
	checkParent := func() error {
		if e := a.checkLocal(vote); e != nil {
			return e
		}
		if e := log.check(); e != nil {
			return e
		}
		if e := a.roles.segment.check(); e != nil {
			return e
		}
		return guardAbsent(guardPath(reg.LogDir, number+1))
	}
	if err = checkParent(); err != nil {
		return err
	}
	if !resume {
		// A prefix view alone could conceal a later unacknowledged entry.
		raw := log.store.file.(guardPrefix).journalFile
		n, e := guardTail(raw, int64(log.point.Index)*guardEntry, proof)
		if e != nil || n != 0 {
			return errors.Join(ErrWriterPin, ErrReconcile, e)
		}
		if err = guardAbsent(guardPath(reg.LogDir, number)); err != nil {
			return err
		}
		if reg.limit != 0 && prior.Index >= reg.limit {
			return ErrBudget
		}
		if err = reg.Advance(prior, next); err != nil {
			return errors.Join(ErrReconcile, err)
		}
	}
	if err = a.roles.checkDecision(next); err != nil {
		return err
	}
	// A decision can take an arbitrary time. The local files checked
	// before the comparison might no longer be present when it returns.
	if err = checkParent(); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	actual, err := seal(reg.LogDir, number, log)
	if err != nil || actual != child {
		return errors.Join(ErrReconcile, err)
	}
	if err = a.roles.checkDecision(next); err != nil {
		return err
	}
	// Keep the local votes locked. Release the prefix view so the
	// ordinary signed reader can reopen by name, including on Windows.
	// Check every predecessor and the exact child after the last wait.
	if err = a.roles.close(); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	a.roles, err = h.attach(a, reg, next, false)
	if err != nil {
		return errors.Join(ErrReconcile, err)
	}
	if a.roles.log.state != roleState(vote) {
		return errors.Join(ErrReconcile, ErrWriterPin)
	}
	if err = a.checkLocal(vote); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

func (r *registeredRoles) checkDecision(want GuardPoint) error {
	p, err := r.current()
	if err != nil || p != want {
		return errors.Join(ErrWriterPin, ErrReconcile, err)
	}
	return nil
}
