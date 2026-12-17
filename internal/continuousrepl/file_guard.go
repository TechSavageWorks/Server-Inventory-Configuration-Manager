package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

// GuardedFiles requires a fresh independent confirmation in addition to
// every local authority check. Give one supervisor exclusive access to the
// local pairs and use only this guarded path for the entire lineage.
// Neither handle is owned by this wrapper. Close and reopen both after
// uncertain storage or a lost confirmation. Keep the writer stopped.
type GuardedFiles struct {
	local    *FileAuthority
	key      [ed25519.PublicKeySize]byte
	exchange func(guardRequest) ([]byte, error)
}

func GuardFiles(local *FileAuthority, log *GuardLog, pinned ed25519.PublicKey) (*GuardedFiles, error) {
	if local == nil || local.witness == nil || log == nil || log.store == nil || !validWriterKey(pinned) ||
		bytes.Equal(pinned, local.key[:]) || !bytes.Equal(pinned, log.key.Public().(ed25519.PublicKey)) {
		return nil, ErrWriterPin
	}
	g := &GuardedFiles{local: local, exchange: log.confirm}
	copy(g.key[:], pinned)
	return g, nil
}

func guardState(job string, word witnessWord) [32]byte {
	b := append([]byte("continuousrepl/guard-state/v1"), word[:]...)
	return sha256.Sum256(append(b, job...))
}

// Each affirmative reply binds a fresh challenge and the entire request.
// A valid earlier signature is insufficient even for the same operation.
func (g *GuardedFiles) confirm(job string, before, after witnessWord, repeat bool) error {
	q := guardRequest{before: guardState(job, before), repeat: repeat}
	if after != (witnessWord{}) {
		q.after = guardState(job, after)
	}
	if _, err := rand.Read(q.nonce[:]); err != nil {
		return errors.Join(ErrWriterPin, err)
	}
	reply, err := g.exchange(q)
	if err != nil || !ed25519.Verify(g.key[:], q.message(), reply) {
		return errors.Join(ErrWriterPin, err)
	}
	return nil
}

func (g *GuardedFiles) check(s FileSet, phase filePhase) error {
	if g == nil || g.local == nil || s.pin == [32]byte{} {
		return ErrCheckpoint
	}
	return g.confirm(s.anchor.Job, g.local.word(phase, s.pin, [16]byte{}), witnessWord{}, false)
}

// Reserve invalidates the external state first. Only a successful return
// authorizes the cooperative writer once. If either reply is lost, never
// treat a retry as permission. Preserve both records for reconciliation.
func (g *GuardedFiles) Reserve(previous FileSet, operation [16]byte) error {
	if g == nil || g.local == nil || previous.pin == [32]byte{} || operation == [16]byte{} || operation == previous.anchor.Operation {
		return ErrCheckpoint
	}
	a := g.local
	current := a.word(fileCurrent, previous.pin, [16]byte{})
	if err := a.witness.compare(current, nil); err != nil {
		return err
	}
	if err := g.confirm(previous.anchor.Job, current, a.word(fileReserved, previous.pin, operation), false); err != nil {
		return err
	}
	return a.Reserve(previous, operation)
}

// Prepare binds exactly one signed successor in the independent log.
// A retry can only finish preparing that same successor locally.
func (g *GuardedFiles) Prepare(next FileSet, signature []byte) error {
	if g == nil || g.local == nil || next.anchor.Parent == [32]byte{} || !next.signed(g.local.key[:], signature) {
		return ErrWriterPin
	}
	a := g.local
	reserved := a.word(fileReserved, next.anchor.Parent, next.anchor.Operation)
	prepared := a.word(filePrepared, next.pin, [16]byte{})
	if err := a.witness.compare(reserved, nil); err != nil {
		if e := a.witness.compare(prepared, nil); e != nil {
			return errors.Join(err, e)
		}
	}
	if err := g.confirm(next.anchor.Job, reserved, prepared, true); err != nil {
		return err
	}
	return a.Prepare(next, signature)
}

// Stage never grants authority to use either newly seeded stream.
func (g *GuardedFiles) Stage(ctx context.Context, s FileSet, q []*BufferedSource, d []*Target) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.check(s, filePrepared); err != nil {
		return err
	}
	if err := g.local.Stage(ctx, s, q, d); err != nil {
		return err
	}
	return g.check(s, filePrepared)
}

// Publish commits locally first. A crash between the two commits still
// blocks inspection. On retry, revalidate the already committed local pair
// before advancing the log. A lost final reply requires a fresh Inspect.
func (g *GuardedFiles) Publish(s FileSet, q []*BufferedSource, d []*Target, validate func([]FixtureFile) error) error {
	if err := g.check(s, filePrepared); err != nil {
		return err
	}
	a := g.local
	prepared := a.word(filePrepared, s.pin, [16]byte{})
	current := a.word(fileCurrent, s.pin, [16]byte{})
	if err := a.witness.compare(current, nil); err == nil {
		if err := a.Inspect(s, q, d, validate); err != nil {
			return err
		}
	} else if err := a.Publish(s, q, d, validate); err != nil {
		return err
	}
	return g.confirm(s.anchor.Job, prepared, current, false)
}

// Inspect requires both current records around validation. The callback
// works on private copies and must not expose them, even on success.
// A concurrent reservation invalidates the result.
func (g *GuardedFiles) Inspect(s FileSet, q []*BufferedSource, d []*Target, validate func([]FixtureFile) error) error {
	if err := g.check(s, fileCurrent); err != nil {
		return err
	}
	if err := g.local.Inspect(s, q, d, validate); err != nil {
		return err
	}
	return g.check(s, fileCurrent)
}
