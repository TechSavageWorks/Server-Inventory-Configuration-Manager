package continuousrepl_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// One serial test owner retains the authoritative tip outside all
// restored files. Discard the reply only after replacing the exact tip.
type stockRegister struct {
	roles cr.RoleRegister
	at    cr.GuardPoint
	drop  bool
	lost  int
}

func newStockRegister(t *testing.T) *stockRegister {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	check(t, err)
	r := new(stockRegister)
	r.roles = cr.RoleRegister{
		LogDir: t.TempDir(), Signer: key, Pinned: pub,
		Current: func() (cr.GuardPoint, error) { return r.at, nil },
		Advance: func(old, next cr.GuardPoint) error {
			if old != r.at || next.Index != r.at.Index+1 || next.Digest == [32]byte{} || next.Digest == old.Digest {
				return cr.ErrWriterPin
			}
			r.at = next
			if r.drop {
				r.drop = false
				r.lost++
				return io.ErrUnexpectedEOF
			}
			return nil
		},
	}
	return r
}

func (x *stockSwitch) acknowledgement(t *testing.T, call func() error) {
	t.Helper()
	r := x.register
	if r == nil {
		check(t, call())
		return
	}
	before := r.at
	r.drop = true
	err := call()
	if !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(err, cr.ErrReconcile) || r.drop || r.at.Index != before.Index+1 {
		t.Fatal("missing lost role reply", err, before, r.at)
	}
}

type stockRestore struct {
	grant       cr.CopyGrant
	votes       [2]string
	cursor, log string
}

// Copy only this fixture's closed role and cursor directories. Never
// overwrite a current record while testing a historical combination.
func stockSnapshot(t *testing.T, from string) string {
	t.Helper()
	dst := t.TempDir()
	files, err := os.ReadDir(from)
	check(t, err)
	if len(files) == 0 {
		t.Fatal("empty role directory")
	}
	for _, item := range files {
		if !item.Type().IsRegular() {
			t.Fatal("unexpected role fixture entry")
		}
		b, e := os.ReadFile(filepath.Join(from, item.Name()))
		check(t, e)
		check(t, os.WriteFile(filepath.Join(dst, item.Name()), b, 0600))
	}
	return dst
}

func (x *stockSwitch) closeRoles(t *testing.T) {
	t.Helper()
	check(t, x.control.Close())
	check(t, x.cfg.Guard.Close())
}

func (x *stockSwitch) reopenRoles(t *testing.T) {
	t.Helper()
	var err error
	x.cfg.Guard, err = cr.OpenGuardSupervisor(x.supervisor)
	check(t, err)
	x.control, err = cr.OpenRegisteredCopies(x.cfg, x.register.roles)
	check(t, err)
}

func (x *stockSwitch) saveRoles(t *testing.T) stockRestore {
	t.Helper()
	x.closeRoles(t)
	v := stockRestore{grant: x.grant, cursor: stockSnapshot(t, x.supervisor.CursorDir), log: stockSnapshot(t, x.register.roles.LogDir)}
	for i, dir := range x.cfg.Dirs {
		v.votes[i] = stockSnapshot(t, dir)
	}
	x.reopenRoles(t)
	return v
}

func (x *stockSwitch) refuseRestoredRoles(t *testing.T, v stockRestore) {
	t.Helper()
	if v.grant.Head != x.grant.Head || v.grant.Revision >= x.grant.Revision {
		t.Fatal("not the same stopped application")
	}
	x.closeRoles(t)
	g := x.supervisor
	g.CursorDir = v.cursor
	cfg := x.cfg
	cfg.Dirs = v.votes
	var err error
	cfg.Guard, err = cr.OpenGuardSupervisor(g)
	check(t, err)
	// The data authority really does still agree with this older stop.
	check(t, cfg.Guard.Inspect(x.current.copies(t, x.rows)[0]))
	r := x.register.roles
	r.LogDir = v.log
	if a, e := cr.OpenRegisteredCopies(cfg, r); a != nil || !errors.Is(e, cr.ErrWriterPin) {
		t.Fatal("accepted old writer", e)
	}
	check(t, cfg.Guard.Close())
	x.reopenRoles(t)
	c := x.current.copies(t, x.rows)
	check(t, x.control.Check(x.grant, c))
	if err = x.control.Check(v.grant, c); !errors.Is(err, cr.ErrWriterPin) {
		t.Fatal("stale grant", err)
	}
}

// Verify recovered application contents on both sides, independently of
// role or file commitments. The stock script checks SQLite integrity and
// foreign keys, commits one more movement on a private copy and reopens it.
// Go reconstructs all balances, markers and ordered movements by number.
func (x *stockSwitch) verifyRegisteredStop(t *testing.T, site uint8, last int) {
	t.Helper()
	start := time.Now()
	g := x.grant
	if g.Site != site || x.current.last != last || x.register.at.Index != 2*g.Revision-1 {
		t.Fatal("wrong site, transaction or independent point", g, last, x.register.at)
	}
	c := x.current.copies(t, x.rows)
	var seen [2]bool
	for i := range c {
		i, verify := i, c[i].Validate
		c[i].Validate = func(files []cr.FixtureFile) error {
			if seen[i] {
				return cr.ErrReconcile
			}
			seen[i] = true
			return verify(files)
		}
	}
	check(t, x.control.Check(g, c))
	if seen != [2]bool{true, true} {
		t.Fatal("missed a stopped copy", seen)
	}
	wal := uint64(0)
	size := -1
	if files := x.current.export; len(files) == 2 {
		wal = files[1].ID
		size = len(files[1].Data)
	}
	t.Logf("registered stop rows=%d revision=%d site=%d moves=%d role_entries=%d wal_id=%d wal_bytes=%d digest=%x next=%x check_ns=%d",
		x.rows, g.Revision, site, last, x.register.at.Index, wal, size, stockDigest(x.rows, last, 512), stockDigest(x.rows, last+1, 512), time.Since(start).Nanoseconds())
}

// Finish each history by losing the reservation reply itself. The
// application must remain exactly at its last acknowledged point. Recovery
// cannot start either writer or grant the same operation again.
func (x *stockSwitch) consumeLastPermit(t *testing.T) {
	t.Helper()
	g := x.grant
	op := operation(g.Revision + 1)
	permit := ed25519.Sign(x.siteKeys[g.Site], g.WriteBytes(op))
	run := func() error {
		_, e := x.control.Capture(context.Background(), g, x.current.copies(t, x.rows), op, permit,
			func(context.Context, uint8, []cr.FixtureFile, func(cr.FileChange) error) (cr.FileStop, []byte, error) {
				t.Fatal("granted after losing a reservation")
				return cr.FileStop{}, nil, nil
			})
		return e
	}
	before, err := x.cfg.Guard.Cursor()
	check(t, err)
	x.acknowledgement(t, run)
	x.restart(t, x.current)
	if e := run(); !errors.Is(e, cr.ErrWriterPin) {
		t.Fatal("reissued a writer grant", e)
	}
	c := x.current.copies(t, x.rows)
	if _, e := x.control.Release(g, c, ed25519.Sign(x.siteKeys[g.Site], g.ReleaseBytes())); !errors.Is(e, cr.ErrWriterPin) {
		t.Fatal("released a consumed role", e)
	}
	after, err := x.cfg.Guard.Cursor()
	check(t, err)
	if after != before {
		t.Fatal("changed data after losing a reservation")
	}
	for _, site := range c {
		check(t, x.cfg.Guard.Inspect(site))
	}
}

func registeredStockHistory(t *testing.T, rows, batch int) {
	t.Helper()
	r := newStockRegister(t)
	x := prepareStockSwitch(t, rows, r)
	x.verifyRegisteredStop(t, 0, 0)
	x.advance(t, "", batch)
	x.verifyRegisteredStop(t, 0, batch)
	first := x.current
	home := x.saveRoles(t)
	x.handoff(t)
	x.verifyRegisteredStop(t, 1, batch)
	peer := x.saveRoles(t)
	x.handoff(t)
	x.verifyRegisteredStop(t, 0, batch)
	x.refuseRestoredRoles(t, home)
	x.refuseRestoredRoles(t, peer)
	x.handoff(t)
	x.verifyRegisteredStop(t, 1, batch)
	x.advance(t, "", batch)
	x.verifyRegisteredStop(t, 1, 2*batch)

	// An earlier complete copy passes integrity and balance checks. Its
	// ordered movement digest must fail against the later commitment.
	check(t, stockRecovery(t, first.export, rows, batch, 512))
	if err := stockRecovery(t, first.export, rows, 2*batch, 512); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("an old consistent ledger passed the later stop", err)
	}
	if !bytes.Equal(first.export[0].Data, x.current.export[0].Data) {
		t.Fatal("expected an unchanged database with different WAL histories")
	}
	x.advance(t, "truncate", 0)
	x.verifyRegisteredStop(t, 1, 2*batch)
	x.advance(t, "close", 0)
	x.verifyRegisteredStop(t, 1, 2*batch)
	x.advance(t, "", batch)
	x.verifyRegisteredStop(t, 1, 3*batch)
	priorID := first.export[1].ID
	edited := append([]cr.FixtureFile(nil), x.current.export...)
	if edited[1].ID <= priorID {
		t.Fatal("reused an old WAL identity")
	}
	edited[1].ID = priorID
	if _, err := cr.RestoreFiles(x.pub, x.current.index.Anchor(), edited, x.current.signature); err == nil {
		t.Fatal("accepted the former log identity")
	}
	x.handoff(t)
	x.verifyRegisteredStop(t, 0, 3*batch)
	x.advance(t, "", batch)
	x.verifyRegisteredStop(t, 0, 4*batch)
	x.consumeLastPermit(t)
	at, err := x.cfg.Guard.Cursor()
	check(t, err)
	if x.grants != [2]int{2, 4} || x.reopens != 33 || x.grant.Revision != 11 || r.lost != 15 || r.at.Index != 22 || at.Segment != 0 || at.Point.Index != 20 {
		t.Fatal("incomplete history", x.grants, x.reopens, x.grant, r.lost, r.at, at)
	}
	x.closeRoles(t)
	ctx := context.Background()
	check(t, cr.VerifyGuardArchive(ctx, os.DirFS(x.remote), x.logPub, at))
	check(t, cr.VerifyGuardArchive(ctx, os.DirFS(r.roles.LogDir), r.roles.Pinned, cr.GuardCursor{Point: r.at}))
	t.Logf("registered history rows=%d batch=%d movements=%d switches=4 grants=%d reopens=%d restored_refusals=2 lost_replies=%d role_entries=%d application_entries=%d final=%x",
		rows, batch, x.current.last, x.grants[0]+x.grants[1], x.reopens, r.lost, r.at.Index, at.Point.Index, stockDigest(rows, x.current.last, 512))
}

func TestSQLiteRegisteredFailback(t *testing.T) {
	var duration time.Duration
	rows, batch := 256, 16
	switch os.Getenv("SIMM_REGISTERED_STOCK") {
	case "":
	case "scale":
		rows, batch = 8192, 64
	case "1m":
		duration = time.Minute
	case "60m":
		duration = time.Hour
	case "120m":
		duration = 2 * time.Hour
	default:
		t.Fatal("expected SIMM_REGISTERED_STOCK unset, scale, 1m, 60m or 120m")
	}
	start := time.Now()
	var chain [32]byte
	var moves int
	var peak uint64
	for n := 1; ; n++ {
		if duration != 0 {
			i := (n - 1) % 4
			rows, batch = []int{256, 1024, 2048, 8192}[i], []int{16, 32, 48, 64}[i]
		}
		began := time.Now()
		complete := false
		if !t.Run(fmt.Sprintf("history-%05d", n), func(t *testing.T) {
			registeredStockHistory(t, rows, batch)
			complete = true
		}) {
			t.FailNow()
		}
		if !complete {
			if duration == 0 {
				t.Skip("requires the SQLite fixture")
			}
			t.Fatal("incomplete sustained SQLite fixture")
		}
		moves += 4 * batch
		chain = sha256.Sum256(append(chain[:], stockDigest(rows, 4*batch, 512)...))
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		if mem.HeapAlloc > peak {
			peak = mem.HeapAlloc
		}
		elapsed := time.Since(start)
		t.Logf("registered stock count=%d moves=%d elapsed_ns=%d history_ns=%d heap_sample_max=%d heap_now=%d chain=%x", n, moves, elapsed.Nanoseconds(), time.Since(began).Nanoseconds(), peak, mem.HeapAlloc, chain)
		if elapsed >= duration {
			return
		}
	}
}
