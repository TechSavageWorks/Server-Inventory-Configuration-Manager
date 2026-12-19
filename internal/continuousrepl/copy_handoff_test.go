package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"math"
	"testing"
)

type copyFixture struct {
	*supervisedFixture
	config   CopyConfig
	keys     [2]ed25519.PrivateKey
	register *RoleRegister
	history  *RoleHistory
	control  *CopyAuthority
	grant    CopyGrant
	sites    StoppedCopies
}

func newCopyFixture(t *testing.T) *copyFixture {
	t.Helper()
	return copyPair(t, nil)
}

func newStoppedCopies(t *testing.T, reg *RoleRegister) *copyFixture {
	t.Helper()
	x := &copyFixture{supervisedFixture: supervised(t, 5), register: reg}
	x.config = CopyConfig{Guard: x.owner, Original: x.first}
	var err error
	for i := range x.keys {
		x.config.Keys[i], x.keys[i], err = ed25519.GenerateKey(nil)
		requireOK(t, err)
		x.config.Dirs[i] = t.TempDir()
	}
	x.sites[0] = x.current
	p := filePairs(t, t.TempDir(), x.first, true)
	ids, data := x.first.Seeds()
	for i, id := range ids {
		receipt, e := p.d[i].InstallSeed(id, bytes.NewReader(data[i]))
		requireOK(t, e)
		requireOK(t, p.q[i].ConfirmSeed(receipt))
		requireOK(t, p.q[i].SetPaused(id, 1, true))
		requireOK(t, p.d[i].SetPaused(id, 1, true))
	}
	x.sites[1] = StoppedFiles{x.first, p.q, p.d, x.current.Validate}
	return x
}

func copyPair(t *testing.T, reg *RoleRegister) *copyFixture {
	t.Helper()
	x := newStoppedCopies(t, reg)
	var err error
	if reg == nil {
		x.control, x.grant, err = CreateCopyAuthority(x.config, x.sites)
	} else {
		x.control, x.grant, err = CreateRegisteredCopies(x.config, x.sites, *reg)
	}
	requireOK(t, err)
	keep(t, x.control)
	requireOK(t, x.control.Check(x.grant, x.sites))
	return x
}

func (x *copyFixture) reopen(t *testing.T) {
	t.Helper()
	requireOK(t, x.control.Close())
	x.reopenOwner(t)
	x.config.Guard = x.owner
	var err error
	if x.register == nil {
		x.control, err = OpenCopyAuthority(x.config)
	} else if x.history != nil {
		x.control, err = x.history.Open(x.config, *x.register)
	} else {
		x.control, err = OpenRegisteredCopies(x.config, *x.register)
	}
	requireOK(t, err)
	keep(t, x.control)
}

func (x *copyFixture) flip(t *testing.T) {
	t.Helper()
	prior := x.grant
	expected, err := prior.Switched()
	requireOK(t, err)
	wrong := ed25519.Sign(x.keys[expected.Site], prior.ReleaseBytes())
	_, err = x.control.Release(prior, x.sites, wrong)
	requireError(t, err, ErrWriterPin)
	release := ed25519.Sign(x.keys[prior.Site], prior.ReleaseBytes())
	proposal, err := x.control.Release(prior, x.sites, release)
	requireOK(t, err)
	if proposal != expected || proposal.Site == prior.Site || proposal.Head != prior.Head {
		t.Fatal("wrong proposal")
	}
	x.reopen(t) // Recover from just the retained evidence, not the reply.
	requireError(t, x.control.Check(prior, x.sites), ErrWriterPin)
	requireError(t, x.control.Check(expected, x.sites), ErrWriterPin)
	_, err = x.control.Release(prior, x.sites, release)
	requireError(t, err, ErrWriterPin)
	requireError(t, x.control.Accept(expected, x.sites, release), ErrWriterPin)
	wrong = ed25519.Sign(x.keys[prior.Site], expected.AcceptBytes())
	requireError(t, x.control.Accept(expected, x.sites, wrong), ErrWriterPin)
	accept := ed25519.Sign(x.keys[expected.Site], expected.AcceptBytes())
	bad := x.sites
	bad[expected.Site].Validate = func([]FixtureFile) error { return io.ErrUnexpectedEOF }
	requireError(t, x.control.Accept(expected, bad, accept), io.ErrUnexpectedEOF)
	requireOK(t, x.control.Accept(expected, x.sites, accept))
	x.reopen(t)
	requireError(t, x.control.Accept(expected, x.sites, accept), ErrWriterPin)
	requireError(t, x.control.Check(prior, x.sites), ErrWriterPin)
	requireOK(t, x.control.Check(expected, x.sites))
	x.grant = expected
}

func childCopies(t *testing.T, w supervisedChange) StoppedCopies {
	t.Helper()
	var result StoppedCopies
	for i := range result {
		p := filePairs(t, t.TempDir(), w.want, true)
		result[i] = StoppedFiles{w.want, p.q, p.d, matchFiles(w.stop.Files)}
	}
	return result
}

func (x *copyFixture) write(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	w := x.change(t)
	g, prior := x.grant, x.sites
	child := childCopies(t, w)
	n := x.grants
	observe := func(ctx context.Context, site uint8, got []FixtureFile, record func(FileChange) error) (FileStop, []byte, error) {
		if site != g.Site || site > 1 {
			t.Fatal("wrong writer", site)
		}
		requireOK(t, prior[site].Validate(got))
		got[0].Data[0] ^= 1 // The writer owns a private snapshot.
		requireError(t, x.control.Check(g, prior), ErrGuardBusy)
		requireError(t, x.control.Close(), ErrGuardBusy)
		return w.observe(ctx, record)
	}
	wrong := ed25519.Sign(x.keys[1-g.Site], g.WriteBytes(w.op))
	_, err := x.control.Capture(ctx, g, prior, w.op, wrong, observe)
	requireError(t, err, ErrWriterPin)
	permit := ed25519.Sign(x.keys[g.Site], g.WriteBytes(w.op))
	got, err := x.control.Capture(ctx, g, prior, w.op, permit, observe)
	requireOK(t, err)
	if got.pin != w.want.pin || n+1 != x.grants {
		t.Fatal("wrong signed child or grant count")
	}
	x.reopen(t)
	_, err = x.control.Capture(ctx, g, prior, w.op, permit, observe)
	requireError(t, err, ErrWriterPin)
	_, err = x.control.Release(g, prior, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
	requireError(t, err, ErrWriterPin)
	_, err = x.control.Confirm(g, child)
	requireError(t, err, ErrWriterPin)
	requireError(t, x.control.Stage(ctx, g, child, w.signature[:63]), ErrWriterPin)
	// Lose the first seed reply at the other site. Neither side is
	// sufficient and the authorized writer cannot run again.
	ids, images := got.Seeds()
	peer := child[1-g.Site]
	_, err = peer.Targets[0].InstallSeed(ids[0], bytes.NewReader(images[0]))
	requireOK(t, err)
	if x.control.Publish(g, child) == nil {
		t.Fatal("published partial transfer")
	}
	requireOK(t, x.control.Stage(ctx, g, child, w.signature))
	x.reopen(t)
	requireOK(t, x.control.Stage(ctx, g, child, w.signature))
	invalid := child
	invalid[1].Validate = func(f []FixtureFile) error { f[0].Data = bytes.Clone(f[0].Data); return nil }
	requireError(t, x.control.Publish(g, invalid), ErrReconcile)
	requireOK(t, x.control.Publish(g, child))
	x.reopen(t)
	requireError(t, x.control.Check(g, prior), ErrWriterPin)
	expected, err := g.Updated(w.want)
	requireOK(t, err)
	requireError(t, x.control.Check(expected, child), ErrWriterPin)
	_, err = x.control.Confirm(g, invalid)
	requireError(t, err, ErrReconcile)
	_, err = x.control.Confirm(g, child)
	requireOK(t, err)
	x.reopen(t)
	requireOK(t, x.control.Check(expected, child))
	requireError(t, x.control.Check(g, prior), ErrWriterPin)
	_, err = x.control.Confirm(g, child)
	requireError(t, err, ErrWriterPin)
	for _, old := range prior {
		requireOK(t, old.Set.group.Inspect(old.Sources, old.Targets, func(images [][]byte) error { return old.Validate(old.Set.views(images[1])) }))
		seedPairs{old.Sources, old.Targets}.close(t)
	}
	if n+1 != x.grants {
		t.Fatal("repeated writer interval")
	}
	x.grant, x.sites, x.current = expected, child, child[0]
}

func TestPlannedReturn(t *testing.T) {
	t.Parallel()
	x := newCopyFixture(t)
	first := x.grant
	x.flip(t)
	x.flip(t)
	// Same site, same data, later revision. Neither old signature works.
	if x.grant.Site != first.Site || x.grant.Head != first.Head || x.grant.Revision != 3 {
		t.Fatal("return changed data")
	}
	requireError(t, x.control.Check(first, x.sites), ErrWriterPin)
	_, err := x.control.Release(x.grant, x.sites, ed25519.Sign(x.keys[0], first.ReleaseBytes()))
	requireError(t, err, ErrWriterPin)
	x.write(t)
	x.flip(t)
	x.write(t)
	x.write(t)
	x.flip(t)
	x.write(t)
	if x.grants != 4 || x.grant.Site != 0 || x.grant.Revision != 9 {
		t.Fatal(x.grants, x.grant)
	}
	at := x.position(t, 3, 5)
	requireOK(t, x.control.Close())
	x.audit(t, at)
}

func TestPlannedRefusals(t *testing.T) {
	x := newCopyFixture(t)
	g, c := x.grant, x.sites
	_, err := OpenCopyAuthority(x.config)
	requireError(t, err, ErrWriterPin)
	cfg := x.config
	cfg.Keys[1] = cfg.Keys[0]
	_, _, err = CreateCopyAuthority(cfg, c)
	requireError(t, err, ErrCheckpoint)
	cfg = x.config
	cfg.Keys[0] = x.cfg.Pinned
	_, err = OpenCopyAuthority(cfg)
	requireError(t, err, ErrWriterPin)
	for _, bad := range []CopyGrant{{}, {g.Lineage, g.Head, 0, 0}, {g.Lineage, g.Head, 1, 2}, {g.Lineage, g.Head, math.MaxUint64, 0}} {
		_, err := bad.Switched()
		requireError(t, err, ErrCheckpoint)
		requireError(t, x.control.Check(bad, c), ErrWriterPin)
	}
	_, err = g.Updated(x.first)
	requireError(t, err, ErrWriterPin)
	release := ed25519.Sign(x.keys[0], g.ReleaseBytes())
	for _, bad := range []StoppedCopies{{}, {c[0], c[0]}, {c[1], c[1]}, {c[0], {Set: x.first}}} {
		_, err := x.control.Release(g, bad, release)
		requireError(t, err, ErrCheckpoint)
	}
	for i := range c {
		bad := c
		bad[i].Validate = func(f []FixtureFile) error { f[0].Data[0]++; return nil }
		_, err = x.control.Release(g, bad, release)
		requireError(t, err, ErrReconcile)
	}
	requireOK(t, x.control.Check(g, c))
	// A tail absent from the approved stop cannot be waived even if the
	// target still has the original bytes.
	id := c[1].Set.group.members[1].Tip.Stream
	q := c[1].Sources[1]
	requireOK(t, q.SetPaused(id, 2, false))
	produce(t, q, id.Boundary(), []byte{0, 0, 0, 0, 'a'})
	requireOK(t, q.SetPaused(id, 3, true))
	_, err = x.control.Release(g, c, release)
	if err == nil {
		t.Fatal("accepted unknown tail")
	}
	x.reopen(t)
	if x.control.Check(g, c) == nil {
		t.Fatal("reopen authorized unknown tail")
	}
}

func TestPlannedLostObservation(t *testing.T) {
	x := newCopyFixture(t)
	ctx := context.Background()
	w := x.change(t)
	g := x.grant
	permit := ed25519.Sign(x.keys[0], g.WriteBytes(w.op))
	calls := 0
	observer := func(ctx context.Context, site uint8, base []FixtureFile, record func(FileChange) error) (FileStop, []byte, error) {
		calls++
		stop, sig, err := w.observe(ctx, record)
		requireOK(t, err)
		return stop, sig, io.ErrUnexpectedEOF
	}
	_, err := x.control.Capture(ctx, g, x.sites, w.op, permit, observer)
	requireError(t, err, ErrReconcile)
	requireError(t, err, io.ErrUnexpectedEOF)
	x.reopen(t)
	_, err = x.control.Capture(ctx, g, x.sites, w.op, permit, observer)
	requireError(t, err, ErrWriterPin)
	requireError(t, x.control.Stage(ctx, g, childCopies(t, w), w.signature), ErrWriterPin)
	if calls != 1 || x.grants != 1 {
		t.Fatal(calls, x.grants)
	}
}
