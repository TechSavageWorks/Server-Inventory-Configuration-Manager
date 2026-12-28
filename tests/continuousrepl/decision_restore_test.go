package continuousrepl_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"os"
	"testing"

	cr "serverinventory/internal/continuousrepl"
)

// Copy only closed synthetic files. Preserve each original and keep
// the independent owner out of every application and vote snapshot.
type stockStopImage struct {
	data                      switchedStock
	grant                     cr.CopyGrant
	local, log, cursor, roles string
	votes                     [2]string
	point                     cr.GuardPoint
}

func closeStockPairs(t *testing.T, s *switchedStock) {
	t.Helper()
	for _, site := range s.sites {
		for _, m := range site {
			check(t, m.source.Close())
			check(t, m.target.Close())
		}
	}
}

func (x *stockSwitch) saveStockImage(t *testing.T) stockStopImage {
	t.Helper()
	x.closeRoles(t)
	check(t, x.a.Close())
	closeStockPairs(t, x.current)
	v := stockStopImage{
		data: *x.current, grant: x.grant, point: x.register.at,
		local: stockSnapshot(t, x.local), log: stockSnapshot(t, x.remote),
		cursor: stockSnapshot(t, x.supervisor.CursorDir), roles: stockSnapshot(t, x.register.roles.LogDir),
	}
	for i, site := range x.current.sites {
		v.votes[i] = stockSnapshot(t, x.cfg.Dirs[i])
		v.data.sites[i] = append([]member(nil), site...)
		for j, m := range site {
			v.data.sites[i][j].directory = stockSnapshot(t, m.directory)
		}
	}
	x.restart(t, x.current)
	return v
}

// First verify that both historical ledgers really are consistent with
// their own supervisor. A simultaneous rollback of the third directory
// is an explicit negative control. Never run a writer in that control.
func (v *stockStopImage) checkHistorical(t *testing.T, x *stockSwitch, allOld bool) {
	t.Helper()
	reg, cfg, sup := x.register.roles, x.cfg, x.supervisor
	reg.LogDir, cfg.Dirs = v.roles, v.votes
	sup.LogDir, sup.CursorDir = v.log, v.cursor
	var e error
	sup.Local, e = cr.OpenFileAuthority(v.local, x.pub)
	check(t, e)
	defer sup.Local.Close()
	cfg.Guard, e = cr.OpenGuardSupervisor(sup)
	check(t, e)
	defer cfg.Guard.Close()
	copies := v.data.copies(t, x.rows)
	for _, site := range copies {
		check(t, cfg.Guard.Inspect(site))
	}
	at, e := reg.Current()
	check(t, e)
	if (at == v.point) != allOld {
		t.Fatal("wrong independent restore boundary")
	}
	a, e := x.register.open(cfg, reg)
	if !allOld {
		if a != nil || !errors.Is(e, cr.ErrWriterPin) {
			t.Fatal("earlier restored pair opened", e)
		}
		return
	}
	check(t, e)
	check(t, a.Check(v.grant, copies))
	check(t, a.Close())
}

// Present a real signed permit, count actual observer calls, and require
// the same refusal from inspection and capture.
func (x *stockSwitch) refuseStockWriter(t *testing.T, c cr.StoppedCopies, want error) {
	t.Helper()
	g := x.grant
	before := x.grants
	if e := x.control.Check(g, c); !errors.Is(e, want) {
		t.Fatal("unexpected inspection", e)
	}
	op := operation(g.Revision + 1)
	permit := ed25519.Sign(x.siteKeys[g.Site], g.WriteBytes(op))
	_, e := x.control.Capture(context.Background(), g, c, op, permit,
		func(_ context.Context, site uint8, _ []cr.FixtureFile, _ func(cr.FileChange) error) (cr.FileStop, []byte, error) {
			x.grants[site]++
			return cr.FileStop{}, nil, cr.ErrReconcile
		})
	if !errors.Is(e, want) || x.grants != before {
		t.Fatal("unauthorized application call", e, x.grants)
	}
}

func requireStockEmpty(t *testing.T, dir string) {
	t.Helper()
	files, e := os.ReadDir(dir)
	check(t, e)
	if len(files) != 0 {
		t.Fatal("recreated missing evidence")
	}
}

func (x *stockSwitch) checkSiteLoss(t *testing.T, prior, current stockStopImage, mask int) {
	t.Helper()
	r := x.register
	for _, lost := range []bool{false, true} {
		stale := prior.data.copies(t, x.rows)
		c := x.current.copies(t, x.rows)
		for i, site := range x.current.sites {
			if mask&(1<<i) == 0 {
				continue
			}
			c[i] = stale[i]
			if lost {
				dir := t.TempDir()
				for _, m := range site {
					id := m.witness.Tip.Stream
					if q, e := cr.OpenBufferedSource(dir, id); q != nil || !errors.Is(e, os.ErrNotExist) {
						t.Fatal("invented source", e)
					}
					if d, e := cr.OpenTarget(dir, id); d != nil || !errors.Is(e, os.ErrNotExist) {
						t.Fatal("invented target", e)
					}
				}
				requireStockEmpty(t, dir)
				c[i] = cr.StoppedFiles{}
			}
		}
		x.refuseStockWriter(t, c, cr.ErrCheckpoint)
		check(t, x.control.Close())
		cfg := x.cfg
		for i := range cfg.Dirs {
			if mask&(1<<i) == 0 {
				continue
			}
			cfg.Dirs[i] = prior.votes[i]
			if lost {
				cfg.Dirs[i] = t.TempDir()
			}
		}
		if a, e := r.open(cfg, r.roles); a != nil || !errors.Is(e, cr.ErrWriterPin) && !errors.Is(e, os.ErrNotExist) {
			t.Fatal("accepted earlier or missing vote", e)
		}
		if lost {
			for i, dir := range cfg.Dirs {
				if mask&(1<<i) != 0 {
					requireStockEmpty(t, dir)
				}
			}
		}
		var e error
		x.control, e = r.open(x.cfg, r.roles)
		check(t, e)
	}
	// Recover the affected site or sites from complete current backups.
	// New directories and handles prevent an old open handle from passing.
	x.closeRoles(t)
	closeStockPairs(t, x.current)
	for i, site := range current.data.sites {
		if mask&(1<<i) == 0 {
			continue
		}
		x.cfg.Dirs[i] = stockSnapshot(t, current.votes[i])
		for j, m := range site {
			x.current.sites[i][j].directory = stockSnapshot(t, m.directory)
		}
	}
	x.current.reopen(t, x.pub)
	x.reopenRoles(t)
	check(t, x.control.Check(current.grant, x.current.copies(t, x.rows)))
	at, e := r.roles.Current()
	check(t, e)
	if at != current.point || x.grants != [2]int{1, 1} {
		t.Fatal("restore consumed decision or ran writer")
	}
	t.Logf("stock restore mask=%d stale=2 missing=2 recovered=1 decisions=%d new_calls=0", mask, at.Index)
}

func TestSQLiteDecisionRestore(t *testing.T) {
	p := newStockHolder(t)
	r := p.register
	x := prepareStockSwitch(t, 256, r)
	r.history = &cr.RoleHistory{Intervals: 2}
	x.closeRoles(t)
	x.reopenRoles(t)
	x.verifyRegisteredStop(t, 0, 0)
	x.advance(t, "", 16)
	x.verifyRegisteredStop(t, 0, 16)
	prior := x.saveStockImage(t)
	p.stop(t, 0)
	oldHolder := stockSnapshot(t, p.boot.Dir)
	p.start(t, false)
	x.handoff(t)
	x.verifyRegisteredStop(t, 1, 16)
	x.advance(t, "", 16)
	x.verifyRegisteredStop(t, 1, 32)
	current := x.saveStockImage(t)
	if prior.point.Index != 3 || current.point.Index != 8 || r.bridges != 1 {
		t.Fatal("wrong snapshots")
	}
	prior.data.reopen(t, x.pub)
	defer closeStockPairs(t, &prior.data)
	prior.checkHistorical(t, x, false)

	p.stop(t, 0)
	c := x.current.copies(t, x.rows)
	x.refuseStockWriter(t, c, cr.ErrWriterPin)
	check(t, x.control.Close())
	if a, e := r.open(x.cfg, r.roles); a != nil || !errors.Is(e, io.ErrClosedPipe) {
		t.Fatal("missing decision owner accepted", e)
	}
	live := p.boot.Dir
	p.boot.Dir = t.TempDir()
	p.start(t, true)
	requireStockEmpty(t, p.boot.Dir)
	p.boot.Dir = oldHolder
	p.start(t, false)
	prior.checkHistorical(t, x, true)
	p.stop(t, 0)
	p.boot.Dir = live
	p.start(t, false)
	prior.checkHistorical(t, x, false)
	var e error
	x.control, e = r.open(x.cfg, r.roles)
	check(t, e)
	for mask := 1; mask <= 3; mask++ {
		x.checkSiteLoss(t, prior, current, mask)
	}
	x.verifyRegisteredStop(t, 1, 32)
	x.handoff(t)
	x.verifyRegisteredStop(t, 0, 32)
	x.advance(t, "", 16)
	x.verifyRegisteredStop(t, 0, 48)
	if x.grants != [2]int{2, 1} || r.at.Index != 13 || r.bridges != 2 || r.lost != 9 {
		t.Fatal("incorrect recovered SQLite writer history")
	}
	x.closeRoles(t)
	check(t, r.history.Verify(context.Background(), os.DirFS(r.roles.LogDir), r.roles.Pinned, r.at))
	p.verify(t)
	t.Logf("stock recovered calls=3 moves=48 wrong_calls=0 reverted_all=old_grant control_calls=0 final=%x", stockDigest(256, 48, 512))
}
