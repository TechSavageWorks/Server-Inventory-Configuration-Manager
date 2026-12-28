package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"math"
	"sync"
)

// ErrGuardBusy indicates a concurrent supervisor call. Wait for that
// owner to finish and check the current state before deciding what to do.
var ErrGuardBusy = errors.New("guard supervisor busy")

// GuardConfig belongs to one trusted supervisor for one lineage. Keep
// CursorDir separate from all logs, local evidence and replicas. Supply
// the trusted signer and pinned public key independently of those files.
type GuardConfig struct {
	LogDir, CursorDir string
	Signer            ed25519.PrivateKey
	Pinned            ed25519.PublicKey
	Local             *FileAuthority
}

// GuardSupervisor owns the active log and independent cursor. The caller
// owns the local witness and paused pairs. Never mix another access path
// into this lineage. Keep the writer stopped outside the Capture callback.
type GuardSupervisor struct{ *guardOwner }

type guardOwner struct {
	config GuardConfig
	cursor *journal
	floor  guardFloor
	log    *GuardLog
	busy   sync.Mutex
	limit  uint64
}

// StoppedFiles describes a complete small synthetic file set. Validate
// must compare the application contents with separate writer evidence.
// Never use a metadata-only index check for a chunked application.
type StoppedFiles struct {
	Set      FileSet
	Sources  []*BufferedSource
	Targets  []*Target
	Validate func([]FixtureFile) error
}

// CreateGuardSupervisor enrolls an independently known exact current point
// once, after closing the manually initialized log. Never enroll from a
// recovery candidate or create a new cursor to resolve an open failure.
func CreateGuardSupervisor(config GuardConfig, first GuardCursor) (*GuardSupervisor, error) {
	if first.Point.Index < 2 {
		return nil, ErrWriterPin
	}
	return openSupervisor(config, &first)
}

// OpenGuardSupervisor requires the same independently protected cursor.
// An ambiguous signed advance blocks reopening. A recorded handoff intent
// only allows Capture to finish that exact switch after a fresh inspection.
func OpenGuardSupervisor(config GuardConfig) (*GuardSupervisor, error) {
	return openSupervisor(config, nil)
}

func openSupervisor(cfg GuardConfig, first *GuardCursor) (*GuardSupervisor, error) {
	if cfg.Local == nil || cfg.Local.witness == nil || !validWriterKey(cfg.Pinned) ||
		len(cfg.Signer) != ed25519.PrivateKeySize || !bytes.Equal(cfg.Signer, ed25519.NewKeyFromSeed(cfg.Signer.Seed())) ||
		!bytes.Equal(cfg.Pinned, cfg.Signer.Public().(ed25519.PublicKey)) || bytes.Equal(cfg.Pinned, cfg.Local.key[:]) {
		return nil, ErrWriterPin
	}
	cfg.Pinned = bytes.Clone(cfg.Pinned)
	cfg.Signer = bytes.Clone(cfg.Signer)
	s := &guardOwner{config: cfg, limit: maxGuardEntries}
	var err error
	if first != nil {
		err = s.attach(*first)
	}
	if err == nil {
		err = s.load(first)
	}
	if err == nil && first == nil && s.floor.switching == [32]byte{} {
		err = s.attach(s.floor.at)
	}
	if err != nil {
		return nil, errors.Join(ErrWriterPin, err, s.close())
	}
	return &GuardSupervisor{s}, nil
}

func (s *guardOwner) attach(at GuardCursor) error {
	g, err := OpenGuardSegment(s.config.LogDir, s.config.Signer, at)
	if err != nil {
		return err
	}
	if g.point != at.Point {
		return errors.Join(ErrReconcile, g.Close())
	}
	s.log = g
	return nil
}

func (s *guardOwner) close() error {
	var err error
	if s.log != nil {
		err = s.log.Close()
		s.log = nil
	}
	if s.cursor != nil {
		err = errors.Join(err, s.cursor.Close())
	}
	return err
}

func (s *GuardSupervisor) Close() error {
	if s == nil || s.guardOwner == nil {
		return ErrCheckpoint
	}
	if !s.busy.TryLock() {
		return ErrGuardBusy
	}
	defer s.busy.Unlock()
	return s.close()
}

func (s *GuardSupervisor) enter() error {
	if s == nil || s.guardOwner == nil {
		return ErrCheckpoint
	}
	if !s.busy.TryLock() {
		return ErrGuardBusy
	}
	if err := s.checkFloor(); err != nil {
		s.busy.Unlock()
		return err
	}
	return nil
}

// Cursor reports the acknowledged active point. A switch in progress or
// a signed suffix without its independent acknowledgement is not current.
func (s *GuardSupervisor) Cursor() (GuardCursor, error) {
	if err := s.enter(); err != nil {
		return GuardCursor{}, err
	}
	defer s.busy.Unlock()
	if err := s.active(); err != nil {
		return GuardCursor{}, err
	}
	return s.floor.at, nil
}

func (s *guardOwner) active() error {
	if s.log == nil || s.floor.switching != [32]byte{} {
		return ErrReconcile
	}
	got, err := s.log.Point()
	if err != nil || got != s.floor.at.Point {
		return errors.Join(ErrReconcile, err)
	}
	return nil
}

func (s *guardOwner) guard() (*GuardedFiles, error) {
	if err := s.active(); err != nil {
		return nil, err
	}
	g, err := GuardFiles(s.config.Local, s.log, s.config.Pinned)
	if err != nil {
		return nil, err
	}
	// Confirm the independent update before the local witness is changed
	// or a writer can run. A failed or lost acknowledgement never grants
	// a second interval, even when the new record actually reached disk.
	g.exchange = func(q guardRequest) ([]byte, error) {
		if err := s.checkFloor(); err != nil {
			return nil, err
		}
		reply, err := s.log.confirm(q)
		if err != nil {
			return nil, err
		}
		p, err := s.log.Point()
		if err != nil {
			return nil, err
		}
		if p != s.floor.at.Point {
			if q.after == [32]byte{} || p.Index != s.floor.at.Point.Index+1 {
				return nil, ErrReconcile
			}
			next := guardFloor{at: GuardCursor{s.floor.at.Segment, p}}
			if err := s.save(next); err != nil {
				return nil, err
			}
		}
		return reply, nil
	}
	return g, nil
}

// Capture opens exactly one cooperative three-entry interval. Only the
// observing, prepared and published transitions consume signed entries.
// Roll first if even the last of these would not fit. A lost reply to a
// writer transition must never be treated as a new permission to write.
func (s *GuardSupervisor) Capture(ctx context.Context, current StoppedFiles, operation [16]byte, observe FileObserver) (FileSet, error) {
	if err := ctx.Err(); err != nil {
		return FileSet{}, err
	}
	set := current.Set
	if observe == nil || operation == [16]byte{} || operation == set.anchor.Operation || set.pin == [32]byte{} ||
		set.anchor.Cursor >= math.MaxUint64-1 || current.Validate == nil || len(current.Sources) != 2 || len(current.Targets) != 2 {
		return FileSet{}, ErrCheckpoint
	}
	if err := s.enter(); err != nil {
		return FileSet{}, err
	}
	defer s.busy.Unlock()
	current.Sources = append([]*BufferedSource(nil), current.Sources...)
	current.Targets = append([]*Target(nil), current.Targets...)
	if s.limit < 5 || s.limit > maxGuardEntries {
		return FileSet{}, ErrBudget
	}
	intent := sha256.Sum256(append(set.pin[:], operation[:]...))
	if s.floor.switching != [32]byte{} {
		if s.floor.switching != intent {
			return FileSet{}, ErrWriterPin
		}
		// The parent may already be sealed. Require the same exact
		// local observation. RollGuardLog authenticates the pinned
		// signed prefix before writing or accepting the successor.
		if err := s.config.Local.Inspect(set, current.Sources, current.Targets, current.Validate); err != nil {
			return FileSet{}, err
		}
		if err := s.finishSwitch(ctx, set); err != nil {
			return FileSet{}, err
		}
	}
	g, err := s.inspected(current)
	if err != nil {
		return FileSet{}, err
	}
	if s.floor.at.Point.Index > s.limit-3 {
		if err := ctx.Err(); err != nil {
			return FileSet{}, err
		}
		if s.floor.at.Segment == math.MaxUint64 {
			return FileSet{}, ErrBudget
		}
		if err := s.save(guardFloor{at: s.floor.at, switching: intent}); err != nil {
			return FileSet{}, err
		}
		if err := s.finishSwitch(ctx, set); err != nil {
			return FileSet{}, err
		}
		g, err = s.inspected(current)
		if err != nil {
			return FileSet{}, err
		}
	}
	return g.CaptureFiles(ctx, set, operation, observe)
}

func (s *guardOwner) finishSwitch(ctx context.Context, current FileSet) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.checkFloor(); err != nil {
		return err
	}
	if s.log != nil {
		err := s.log.Close()
		s.log = nil
		if err != nil {
			return err
		}
	}
	next, err := RollGuardLog(s.config.LogDir, s.config.Signer, s.floor.at, s.config.Local, current)
	if err != nil {
		return err
	}
	if err = s.save(guardFloor{at: next}); err != nil {
		return err
	}
	return s.attach(next)
}

func (s *guardOwner) inspected(current StoppedFiles) (*GuardedFiles, error) {
	g, err := s.guard()
	if err != nil {
		return nil, err
	}
	if err := g.Inspect(current.Set, current.Sources, current.Targets, current.Validate); err != nil {
		return nil, err
	}
	return g, nil
}

// Inspect verifies both records, paused journals and application evidence
// without granting a writer or switching segments.
func (s *GuardSupervisor) Inspect(current StoppedFiles) error {
	if err := s.enter(); err != nil {
		return err
	}
	defer s.busy.Unlock()
	_, err := s.inspected(current)
	return err
}

// RecoverPrepared completes only the local half of an independently
// acknowledged preparation. It cannot resolve an observation or grant
// a writer. Supply the original stopped set and its writer signature.
func (s *GuardSupervisor) RecoverPrepared(next FileSet, signature []byte) error {
	if err := s.enter(); err != nil {
		return err
	}
	defer s.busy.Unlock()
	g, err := s.guard()
	if err != nil {
		return err
	}
	if err := g.check(next, filePrepared); err != nil {
		return err
	}
	return g.Prepare(next, signature)
}

// Stage resumes only the prepared set in its own private pair.
func (s *GuardSupervisor) Stage(ctx context.Context, next FileSet, q []*BufferedSource, t []*Target) error {
	if err := s.enter(); err != nil {
		return err
	}
	defer s.busy.Unlock()
	g, err := s.guard()
	if err != nil {
		return err
	}
	return g.Stage(ctx, next, q, t)
}

// Publish records the exact stopped replacement. If a reply is uncertain,
// reopen and inspect the proposed set before deciding how to reconcile.
func (s *GuardSupervisor) Publish(next StoppedFiles) error {
	if err := s.enter(); err != nil {
		return err
	}
	defer s.busy.Unlock()
	g, err := s.guard()
	if err != nil {
		return err
	}
	return g.Publish(next.Set, next.Sources, next.Targets, next.Validate)
}
