package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// A stopped, signed writer observation and two independent journal pairs.
// Keep the writer's own bytes separate from both sets of target bytes.
type switchedStock struct {
	index     cr.FileSet
	signature []byte
	export    []cr.FixtureFile
	last      int
	sites     [2][]member
}

func (s *switchedStock) allocate(t *testing.T) {
	t.Helper()
	ids, _ := s.index.Seeds()
	for i := range s.sites {
		s.sites[i] = stockPairs(t, ids)
	}
}

func (s *switchedStock) reopen(t *testing.T, key ed25519.PublicKey) {
	t.Helper()
	index, err := cr.RestoreFiles(key, s.index.Anchor(), s.export, s.signature)
	check(t, err)
	s.index = index
	for _, pairs := range s.sites {
		for j := range pairs {
			pairs[j].reopen(t)
		}
	}
}

func sameStock(want, got []cr.FixtureFile) error {
	if len(want) != len(got) {
		return cr.ErrReconcile
	}
	for i, f := range want {
		if f.ID != got[i].ID || f.Name != got[i].Name || !bytes.Equal(f.Data, got[i].Data) {
			return cr.ErrReconcile
		}
	}
	return nil
}

func (s *switchedStock) copies(t *testing.T, rows int) cr.StoppedCopies {
	t.Helper()
	var c cr.StoppedCopies
	for i, pairs := range s.sites {
		_, q, d := freeze(t, pairs)
		c[i] = cr.StoppedFiles{Set: s.index, Sources: q, Targets: d, Validate: func(files []cr.FixtureFile) error {
			if err := sameStock(s.export, files); err != nil {
				return err
			}
			// Recover a separate copy without shared memory, inspect the
			// complete transaction list and balances, then commit one more
			// movement and test duplicate rejection on that disposable copy.
			return stockRecovery(t, files, rows, s.last, 512)
		}}
	}
	return c
}

type stockSwitch struct {
	*stockGuard
	rows       int
	supervisor cr.GuardConfig
	cfg        cr.CopyConfig
	siteKeys   [2]ed25519.PrivateKey
	control    *cr.CopyAuthority
	register   *stockRegister
	grant      cr.CopyGrant
	current    *switchedStock
	grants     [2]int
	reopens    int
}

func startStockSwitch(t *testing.T, rows int) *stockSwitch {
	t.Helper()
	return prepareStockSwitch(t, rows, nil)
}

func prepareStockSwitch(t *testing.T, rows int, reg *stockRegister) *stockSwitch {
	t.Helper()
	x := &stockSwitch{stockGuard: newStockGuard(t), rows: rows, register: reg}
	root := t.TempDir()
	export, files := stockImages(t, root, sqlite(t, stockScript, root, fmt.Sprintf("init-%d", rows)), nil, 0)
	first, err := cr.FreezeFiles("switched-stock", operation(1), cr.FileStop{Cursor: 1, Files: files})
	check(t, err)
	x.current = &switchedStock{index: first, signature: ed25519.Sign(x.key, first.SigningBytes()), export: export}
	x.enroll(t, first, x.current.signature)
	x.current.allocate(t)
	c := x.current.copies(t, rows)
	for _, p := range c {
		check(t, x.g.Stage(context.Background(), first, p.Sources, p.Targets))
	}
	check(t, x.g.Publish(first, c[0].Sources, c[0].Targets, c[0].Validate))
	at, err := x.log.Point()
	check(t, err)
	check(t, x.log.Close())
	x.log = nil
	x.supervisor = cr.GuardConfig{LogDir: x.remote, CursorDir: t.TempDir(), Signer: x.logKey, Pinned: x.logPub, Local: x.a}
	x.cfg.Original = first
	x.cfg.Guard, err = cr.CreateGuardSupervisor(x.supervisor, cr.GuardCursor{Point: at})
	check(t, err)
	t.Cleanup(func() {
		if x.control != nil {
			x.control.Close()
		}
		if x.cfg.Guard != nil {
			x.cfg.Guard.Close()
		}
	})
	for i := range x.siteKeys {
		x.cfg.Dirs[i] = t.TempDir()
		x.cfg.Keys[i], x.siteKeys[i], err = ed25519.GenerateKey(nil)
		check(t, err)
	}
	if reg == nil {
		x.control, x.grant, err = cr.CreateCopyAuthority(x.cfg, c)
	} else {
		x.control, x.grant, err = cr.CreateRegisteredCopies(x.cfg, c, reg.roles)
	}
	check(t, err)
	return x
}

func (x *stockSwitch) restart(t *testing.T, data *switchedStock) {
	t.Helper()
	check(t, x.control.Close())
	check(t, x.cfg.Guard.Close())
	check(t, x.a.Close())
	data.reopen(t, x.pub)
	var err error
	x.a, err = cr.OpenFileAuthority(x.local, x.pub)
	check(t, err)
	x.supervisor.Local = x.a
	x.cfg.Guard, err = cr.OpenGuardSupervisor(x.supervisor)
	check(t, err)
	if x.register == nil {
		x.control, err = cr.OpenCopyAuthority(x.cfg)
	} else {
		x.control, err = cr.OpenRegisteredCopies(x.cfg, x.register.roles)
	}
	check(t, err)
	x.reopens++
}

func (x *stockSwitch) handoff(t *testing.T) {
	t.Helper()
	g := x.grant
	proposal, err := g.Switched()
	check(t, err)
	release := ed25519.Sign(x.siteKeys[g.Site], g.ReleaseBytes())
	x.acknowledgement(t, func() error {
		_, e := x.control.Release(g, x.current.copies(t, x.rows), release)
		return e
	})
	// Drop both replies. Recover from independently derived proposals.
	x.restart(t, x.current)
	c := x.current.copies(t, x.rows)
	for _, candidate := range []cr.CopyGrant{g, proposal} {
		if err = x.control.Check(candidate, c); !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("authorized during transfer", err)
		}
	}
	accept := ed25519.Sign(x.siteKeys[proposal.Site], proposal.AcceptBytes())
	x.acknowledgement(t, func() error { return x.control.Accept(proposal, c, accept) })
	x.restart(t, x.current)
	c = x.current.copies(t, x.rows)
	if err = x.control.Check(g, c); !errors.Is(err, cr.ErrWriterPin) {
		t.Fatal("former site authorized", err)
	}
	check(t, x.control.Check(proposal, c))
	x.grant = proposal
	t.Logf("handoff revision=%d site=%d movements=%d head=%x", proposal.Revision, proposal.Site, x.current.last, proposal.Head)
}

func (x *stockSwitch) advance(t *testing.T, action string, moves int) {
	t.Helper()
	ctx := context.Background()
	prior, g := x.current, x.grant
	next := &switchedStock{last: prior.last + moves}
	op := operation(g.Revision + 1)
	permit := ed25519.Sign(x.siteKeys[g.Site], g.WriteBytes(op))
	if moves > 0 {
		action = fmt.Sprintf("write-%d-%d", prior.last, next.last)
	}
	writer := func(ctx context.Context, site uint8, base []cr.FixtureFile, record func(cr.FileChange) error) (cr.FileStop, []byte, error) {
		if site != g.Site {
			t.Fatal("wrong writer", site)
		}
		x.grants[site]++
		check(t, sameStock(prior.export, base))
		root := t.TempDir()
		for i, f := range base {
			if i >= len(stockNames) || f.Name != stockNames[i] {
				t.Fatal("unrecognized member")
			}
			check(t, os.WriteFile(filepath.Join(root, stockNames[i]), f.Data, 0600))
		}
		// Start only from the authorized copy including its exact WAL. For
		// every write the SQLite subprocess exits inside a further transaction.
		raw := sqlite(t, stockScript, root, action)
		anchor := prior.index.Anchor()
		export, observed := stockImages(t, root, raw, base, anchor.LastID)
		next.export = export
		// The stopped writer signs its own ordered inventory refresh. Feed
		// the provider from the second reading, independently of that export.
		history := stockChanges(anchor.Cursor, prior.export, export)
		stop := cr.FileStop{Cursor: anchor.Cursor + uint64(len(history)), Files: export}
		var e error
		next.index, e = prior.index.Replace(ctx, op, history, stop)
		check(t, e)
		next.signature = ed25519.Sign(x.key, next.index.SigningBytes())
		provider := stockChanges(anchor.Cursor, base, observed)
		for _, change := range provider {
			check(t, record(change))
		}
		return cr.FileStop{Cursor: anchor.Cursor + uint64(len(provider)), Files: observed}, next.signature, nil
	}
	got, err := x.control.Capture(ctx, g, prior.copies(t, x.rows), op, permit, writer)
	check(t, err)
	if !bytes.Equal(got.SigningBytes(), next.index.SigningBytes()) {
		t.Fatal("changed writer boundary")
	}
	if moves > 0 && (len(next.export) != 2 || len(next.export[1].Data) == 0) {
		t.Fatal("missing committed WAL")
	}
	if action == "truncate" && (len(next.export) != 2 || len(next.export[1].Data) != 0) {
		t.Fatal("WAL not truncated")
	}
	if action == "close" && len(next.export) != 1 {
		t.Fatal("WAL not retired")
	}
	if len(prior.export) == 1 && len(next.export) == 2 && next.export[1].ID <= prior.index.Anchor().LastID {
		t.Fatal("reused a retired WAL")
	}
	check(t, stockRecovery(t, next.export, x.rows, next.last, 512))
	if moves > 0 && len(prior.export) == 2 {
		stale := []cr.FixtureFile{next.export[0], prior.export[1]}
		if _, e := cr.RestoreFiles(x.pub, next.index.Anchor(), stale, next.signature); !errors.Is(e, cr.ErrWriterPin) {
			t.Fatal("accepted stale WAL", e)
		}
	}
	next.allocate(t)
	ids, images := next.index.Seeds()
	// Interrupt the peer transfer before activation, alternating a short
	// body with a committed target whose seed reply is lost.
	loseReply := (x.grants[0]+x.grants[1])%2 == 0
	interruptStock(t, ids, images, next.sites[1-g.Site], loseReply)
	x.restart(t, next)
	c := next.copies(t, x.rows)
	if _, e := x.control.Release(g, prior.copies(t, x.rows), ed25519.Sign(x.siteKeys[g.Site], g.ReleaseBytes())); !errors.Is(e, cr.ErrWriterPin) {
		t.Fatal("handed off unconfirmed tail", e)
	}
	if _, e := x.control.Confirm(g, c); !errors.Is(e, cr.ErrWriterPin) {
		t.Fatal("confirmed partial pair", e)
	}
	check(t, x.control.Stage(ctx, g, c, next.signature))
	expected, err := g.Updated(got)
	check(t, err)
	if x.register != nil {
		// Interrupt again after both seeds but before publication.
		x.restart(t, next)
		c = next.copies(t, x.rows)
		if err = x.control.Check(expected, c); !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("released a staged child", err)
		}
		check(t, x.control.Stage(ctx, g, c, next.signature))
	}
	check(t, x.control.Publish(g, c))
	x.restart(t, next)
	c = next.copies(t, x.rows)
	var confirmed cr.CopyGrant
	x.acknowledgement(t, func() error {
		var e error
		confirmed, e = x.control.Confirm(g, c)
		return e
	})
	if x.register == nil {
		if expected != confirmed {
			t.Fatal("changed site or revision")
		}
	} else {
		if confirmed != (cr.CopyGrant{}) {
			t.Fatal("released a grant despite lost reply")
		}
		x.restart(t, next)
		c = next.copies(t, x.rows)
		if _, e := x.control.Confirm(g, c); !errors.Is(e, cr.ErrWriterPin) {
			t.Fatal("replayed confirmation", e)
		}
	}
	check(t, x.control.Check(expected, c))
	x.grant = expected
	for _, pairs := range prior.sites {
		for _, m := range pairs {
			check(t, m.source.Close())
			check(t, m.target.Close())
		}
	}
	x.current = next
	t.Logf("synchronized site=%d action=%s movements=%d revision=%d members=%d lost_seed_reply=%t head=%x", g.Site, action, next.last, x.grant.Revision, len(next.export), loseReply, x.grant.Head)
}

func TestSQLitePlannedFailback(t *testing.T) {
	if raw := os.Getenv("SIMM_ENDURANCE_MINUTES"); raw != "" {
		runStockClock(t, raw)
		return
	}
	rows := 256
	if raw := os.Getenv("SIMM_SWITCH_ROWS"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n != 2048 && n != 8192 {
			t.Fatal("expected 2048 or 8192 stock rows")
		}
		rows = n
	}
	exerciseStockSwitch(t, rows, 16, 1)
}

func exerciseStockSwitch(t *testing.T, rows, batch, cycles int) {
	t.Helper()
	x := startStockSwitch(t, rows)
	for i := 1; i <= cycles; i++ {
		original := x.grant
		x.advance(t, "", batch) // continue from the preceding committed home copy
		x.handoff(t)
		if x.grant.Site != 1 {
			t.Fatal("writer did not move")
		}
		x.advance(t, "", batch)
		x.advance(t, "truncate", 0)
		x.advance(t, "close", 0)
		x.advance(t, "", batch)
		committed := x.grant.Head
		x.handoff(t)
		if x.grant.Site != 0 || x.grant.Head != committed {
			t.Fatal("return changed application state")
		}
		x.advance(t, "", batch)
		x.restart(t, x.current)
		c := x.current.copies(t, rows)
		check(t, x.control.Check(x.grant, c))
		if err := x.control.Check(original, c); !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("stale primary", err)
		}
		if x.grants != [2]int{2 * i, 4 * i} || x.reopens != 17*i || x.current.last != 4*batch*i || x.grant.Revision != uint64(8*i+1) {
			t.Fatal(x.grants, x.reopens, x.grant)
		}
		at, err := x.cfg.Guard.Cursor()
		check(t, err)
		if at.Segment != 0 || at.Point.Index != uint64(2+18*i) {
			t.Fatal("changed signed history", at)
		}
	}
	at, err := x.cfg.Guard.Cursor()
	check(t, err)
	check(t, x.control.Close())
	check(t, x.cfg.Guard.Close())
	check(t, cr.VerifyGuardArchive(context.Background(), os.DirFS(x.remote), x.logPub, at))
	t.Logf("sqlite rows=%d movements=%d home_intervals=%d peer_intervals=%d reopens=%d entries=%d final=%x", rows, x.current.last, x.grants[0], x.grants[1], x.reopens, at.Point.Index, x.grant.Head)
}
