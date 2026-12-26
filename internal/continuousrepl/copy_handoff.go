package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"errors"
	"math"
)

// StoppedCopies contains two independent sets of index and content
// journals, in site order. Validate each against the same independently
// recorded application state. It must not update either private copy.
type StoppedCopies [2]StoppedFiles

// Keep both observations inside the supervisor's signed checks. Also
// bracket the callbacks with both sets of paused receipts and re-read
// both sets of open journals. Reject even aliases through copied handles.
func (c StoppedCopies) join(head [32]byte) (StoppedFiles, error) {
	seen := map[*journal]bool{}
	for i, p := range c {
		if p.Set.pin != head || head == [32]byte{} || p.Validate == nil || len(p.Sources) != 2 || len(p.Targets) != 2 {
			return StoppedFiles{}, ErrCheckpoint
		}
		c[i].Sources = append([]*BufferedSource(nil), p.Sources...)
		c[i].Targets = append([]*Target(nil), p.Targets...)
		for j, q := range p.Sources {
			d := p.Targets[j]
			if q == nil || q.sourceQueue == nil || d == nil {
				return StoppedFiles{}, ErrCheckpoint
			}
			for _, jrn := range []*journal{q.journal, q.input, q.fence, d.journal} {
				if jrn == nil || seen[jrn] {
					return StoppedFiles{}, ErrCheckpoint
				}
				seen[jrn] = true
			}
		}
	}
	first, other := c[0], c[1]
	set := other.Set
	check := first.Validate
	first.Validate = func(files []FixtureFile) error {
		if _, err := set.checkSeedPairs(other.Sources, other.Targets); err != nil {
			return err
		}
		return set.group.Inspect(other.Sources, other.Targets, func(images [][]byte) error {
			if err := check(files); err != nil {
				return err
			}
			original := set.views(images[1])
			views := append([]FixtureFile(nil), original...)
			if err := other.Validate(views); err != nil {
				return err
			}
			for i, f := range original {
				v := views[i]
				if v.ID != f.ID || v.Name != f.Name || len(v.Data) != len(f.Data) || len(f.Data) > 0 && &v.Data[0] != &f.Data[0] {
					return ErrReconcile
				}
			}
			_, err := set.checkSeedPairs(other.Sources, other.Targets)
			return err
		})
	}
	return first, nil
}

func (a *copyOwner) inspect(g CopyGrant, c StoppedCopies) (StoppedFiles, error) {
	both, err := c.join(g.Head)
	if err != nil {
		return StoppedFiles{}, err
	}
	return both, a.guard.Inspect(both)
}

// Check verifies an independently retained grant. Never infer a writer
// from either directory, the newest file or an earlier successful read.
func (a *CopyAuthority) Check(g CopyGrant, c StoppedCopies) error {
	if err := a.enter(g, copyReady, [16]byte{}); err != nil {
		return err
	}
	defer a.mu.Unlock()
	if _, err := a.inspect(g, c); err != nil {
		return err
	}
	return a.compare(g.word(copyReady, [16]byte{}), nil)
}

// Release revokes the departing writer before a different site can
// accept. On success neither site can write. Losing this reply cannot
// renew the old grant or give the proposing site permission to run.
func (a *CopyAuthority) Release(g CopyGrant, c StoppedCopies, signature []byte) (CopyGrant, error) {
	var zero CopyGrant
	if err := a.enter(g, copyReady, [16]byte{}); err != nil {
		return zero, err
	}
	defer a.mu.Unlock()
	proposal, err := g.Switched()
	if err != nil {
		return zero, err
	}
	if !ed25519.Verify(a.keys[g.Site], g.ReleaseBytes(), signature) {
		return zero, ErrWriterPin
	}
	if _, err = a.inspect(g, c); err != nil {
		return zero, err
	}
	blocked := proposal.word(copyReleased, [16]byte{})
	if err = a.compare(g.word(copyReady, [16]byte{}), &blocked); err != nil {
		return zero, err
	}
	return proposal, nil
}

// Accept requires the exact pending proposal, an independent acceptance
// from its destination and both complete replicas. A lost final reply
// requires a fresh Check of this proposal before any other action.
func (a *CopyAuthority) Accept(proposal CopyGrant, c StoppedCopies, signature []byte) error {
	if err := a.enter(proposal, copyReleased, [16]byte{}); err != nil {
		return err
	}
	defer a.mu.Unlock()
	if !ed25519.Verify(a.keys[proposal.Site], proposal.AcceptBytes(), signature) {
		return ErrWriterPin
	}
	if _, err := a.inspect(proposal, c); err != nil {
		return err
	}
	ready := proposal.word(copyReady, [16]byte{})
	return a.compare(proposal.word(copyReleased, [16]byte{}), &ready)
}

// CopyObserver receives a private snapshot of the selected site's exact
// stopped files. Use only this snapshot for the next writer. The same
// independent trace and stop requirements as FileObserver apply.
type CopyObserver func(ctx context.Context, site uint8, base []FixtureFile, record func(FileChange) error) (FileStop, []byte, error)

// Capture revokes both votes before one cooperative interval on the
// specified site. Only its trusted observer can run the writer. Keep the
// original grant, operation and both independent traces through Confirm.
// Never reissue the interval to resolve an ambiguous result.
func (a *CopyAuthority) Capture(ctx context.Context, g CopyGrant, c StoppedCopies, op [16]byte, permit []byte, observe CopyObserver) (FileSet, error) {
	var zero FileSet
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := a.enter(g, copyReady, [16]byte{}); err != nil {
		return zero, err
	}
	defer a.mu.Unlock()
	if a.roles != nil {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
	}
	if op == [16]byte{} || op == c[0].Set.anchor.Operation || observe == nil || g.Revision == math.MaxUint64 || c[0].Set.anchor.Cursor >= math.MaxUint64-1 {
		return zero, ErrCheckpoint
	}
	if !ed25519.Verify(a.keys[g.Site], g.WriteBytes(op), permit) {
		return zero, ErrWriterPin
	}
	var base []FixtureFile
	validate := c[g.Site].Validate
	if validate == nil {
		return zero, ErrCheckpoint
	}
	c[g.Site].Validate = func(files []FixtureFile) error {
		if err := validate(files); err != nil {
			return err
		}
		base = append([]FixtureFile(nil), files...)
		for i := range base {
			base[i].Data = make([]byte, len(files[i].Data))
			copy(base[i].Data, files[i].Data)
		}
		return nil
	}
	both, err := a.inspect(g, c)
	if err != nil {
		return zero, err
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	pending := g.word(copyWriting, op)
	if err = a.compareContext(ctx, g.word(copyReady, [16]byte{}), &pending); err != nil {
		return zero, err
	}
	set, err := a.guard.Capture(ctx, both, op, func(ctx context.Context, record func(FileChange) error) (FileStop, []byte, error) {
		if err := a.compare(pending, nil); err != nil {
			return FileStop{}, nil, err
		}
		if a.roles != nil {
			if err := ctx.Err(); err != nil {
				return FileStop{}, nil, err
			}
		}
		return observe(ctx, g.Site, base, record)
	})
	if a.roles != nil {
		// The registered reservation is consumed, even if cancellation
		// arrived while its independent acknowledgement was in flight.
		if err == nil {
			err = a.compare(pending, nil)
		}
		if err != nil {
			return zero, errors.Join(ErrReconcile, err)
		}
	}
	return set, err
}

// Updated derives the only possible grant for the independently signed
// child. It grants nothing by itself, including after a lost reply.
func (g CopyGrant) Updated(child FileSet) (CopyGrant, error) {
	if !g.valid() || g.Revision == math.MaxUint64 || child.pin == [32]byte{} || child.anchor.Parent != g.Head {
		return CopyGrant{}, ErrWriterPin
	}
	g.Head = child.pin
	g.Revision++
	return g, nil
}

func pendingCopies(g CopyGrant, c StoppedCopies) (StoppedFiles, error) {
	next, err := g.Updated(c[0].Set)
	if err != nil {
		return StoppedFiles{}, err
	}
	return c.join(next.Head)
}

// Stage transfers the independently prepared child into fresh journals
// at both sites. It can resume an interrupted installation but cannot
// turn an unacknowledged observation into a prepared boundary.
func (a *CopyAuthority) Stage(ctx context.Context, g CopyGrant, c StoppedCopies, signature []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	op := c[0].Set.anchor.Operation
	if err := a.enter(g, copyWriting, op); err != nil {
		return err
	}
	defer a.mu.Unlock()
	if a.roles != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	both, err := pendingCopies(g, c)
	if err != nil {
		return err
	}
	if err = a.guard.RecoverPrepared(both.Set, signature); err != nil {
		return err
	}
	for _, i := range []uint8{g.Site, 1 - g.Site} {
		if err = a.guard.Stage(ctx, both.Set, c[i].Sources, c[i].Targets); err != nil {
			return err
		}
	}
	return a.compare(g.word(copyWriting, op), nil)
}

// Publish checks both sites before advancing the application record.
// The role witnesses remain blocked until a separate confirmation.
func (a *CopyAuthority) Publish(g CopyGrant, c StoppedCopies) error {
	if err := a.enter(g, copyWriting, c[0].Set.anchor.Operation); err != nil {
		return err
	}
	defer a.mu.Unlock()
	both, err := pendingCopies(g, c)
	if err != nil {
		return err
	}
	if err := a.guard.Publish(both); err != nil || a.roles == nil {
		return err
	}
	return a.compare(g.word(copyWriting, c[0].Set.anchor.Operation), nil)
}

// Confirm completes only a freshly verified, already published child.
// A retained grant for the parent can never authorize another writer.
func (a *CopyAuthority) Confirm(g CopyGrant, c StoppedCopies) (CopyGrant, error) {
	var zero CopyGrant
	op := c[0].Set.anchor.Operation
	if err := a.enter(g, copyWriting, op); err != nil {
		return zero, err
	}
	defer a.mu.Unlock()
	next, err := g.Updated(c[0].Set)
	if err != nil {
		return zero, err
	}
	if _, err = a.inspect(next, c); err != nil {
		return zero, err
	}
	ready := next.word(copyReady, [16]byte{})
	if err = a.compare(g.word(copyWriting, op), &ready); err != nil {
		return zero, err
	}
	return next, nil
}
