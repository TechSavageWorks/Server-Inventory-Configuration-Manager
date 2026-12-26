package continuousrepl

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"math"
	"os"
	"testing"
	"time"
)

func rollingPair(t *testing.T, r *RoleRegister, h RoleHistory) *copyFixture {
	t.Helper()
	x := copyPair(t, r)
	x.history = &h
	x.reopen(t)
	return x
}

func checkRoleFull(t *testing.T, x *copyFixture, prior GuardPoint) {
	t.Helper()
	requireOK(t, x.control.Check(x.grant, x.sites))
	g := x.grant
	_, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
	requireError(t, err, ErrBudget)
	n, calls := x.grants, 0
	requireError(t, captureCopy(x, x.change(t), &calls), ErrBudget)
	if calls != 0 || x.grants != n || rolePoint(t, x.register, prior.Index) != prior {
		t.Fatal("consumed the last entry")
	}
	requireOK(t, x.control.Close())
	requireOK(t, x.history.Verify(context.Background(), os.DirFS(x.register.LogDir), x.register.Pinned, prior))
}

func TestRoleHistory(t *testing.T) {
	parallelFileTrial(t)
	r := newRegister(t)
	h := RoleHistory{Intervals: 1}
	x := rollingPair(t, r, h)
	pos := x.position(t, 0, 2)
	first := x.grant
	for i := uint64(1); i <= 4; i++ {
		if i%2 == 1 {
			x.flip(t)
		} else {
			x.write(t)
		}
		if i >= 2 {
			pos = x.position(t, i/2-1, 5)
		}
		prior := rolePoint(t, r, 3*i)
		checkRoleFull(t, x, prior)
		requireError(t, h.Resume(x.config, *r, x.grant, x.sites, prior), ErrWriterPin)
		requireOK(t, h.Roll(x.config, *r, x.grant, x.sites, prior))
		next := rolePoint(t, r, 3*i+1)
		if next.Digest == prior.Digest {
			t.Fatal("unlinked continuation")
		}
		requireError(t, h.Roll(x.config, *r, x.grant, x.sites, prior), ErrWriterPin)
		requireOK(t, h.Resume(x.config, *r, x.grant, x.sites, prior))
		requireOK(t, h.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, next))
		requireError(t, h.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, prior), ErrWriterPin)
		_, err := OpenRegisteredCopies(x.config, *r)
		requireError(t, err, ErrWriterPin)
		_, err = (RoleHistory{}).Open(x.config, *r)
		requireError(t, err, ErrWriterPin)
		if x.position(t, pos.Segment, pos.Point.Index) != pos {
			t.Fatal("application moved during role roll")
		}
		x.reopen(t)
		requireOK(t, x.control.Check(x.grant, x.sites))
		requireError(t, x.control.Check(first, x.sites), ErrWriterPin)
		if got := x.control.roles.log.point; got.Index != 2 || got.Digest != next.Digest {
			t.Fatal("bad segment start")
		}
	}
	if x.grants != 2 || x.grant.Revision != 5 || x.grant.Site != 0 {
		t.Fatal("wrong writer count")
	}
}

func TestRoleHistoryBounds(t *testing.T) {
	for _, capacity := range []uint64{0, 1, 2, 3, 7, 16383, 16384, math.MaxUint64} {
		h := RoleHistory{Intervals: capacity}
		width, err := h.width()
		if capacity > 16383 {
			requireError(t, err, ErrBudget)
			continue
		}
		requireOK(t, err)
		if capacity == 0 {
			capacity = 16383
		}
		if width != capacity*2+1 {
			t.Fatal(width)
		}
		for _, p := range []GuardPoint{{Index: 1}, {Digest: [32]byte{2}}} {
			_, err = h.locate(p)
			requireError(t, err, ErrWriterPin)
		}
		for _, i := range []uint64{1, 2, width - 1, width, width + 1, width + 2, 2 * width, math.MaxUint64 - 2, math.MaxUint64 - 1, math.MaxUint64} {
			p := GuardPoint{i, [32]byte{8}}
			c, e := h.locate(p)
			requireOK(t, e)
			rr := registeredRoles{log: &GuardLog{point: c.Point}, segment: &roleSegment{width: width, number: c.Segment}}
			if rr.point() != p || c.Point.Index == 0 || c.Point.Index > maxGuardEntries || c.Segment > 0 && c.Point.Index < 2 {
				t.Fatal("bad mapping", capacity, i, c)
			}
			n := 1 + (i-1)%width
			need := uint64(1) + n%2
			if (n+need > width || i > math.MaxUint64-need) != errors.Is(rr.room(), ErrBudget) {
				t.Fatal("room", capacity, i)
			}
		}
	}
}

// The first segment has enrollment and 32,766 transitions. Later files
// have two bridge entries and 32,766 transitions. Select actual capacity
// explicitly, leaving a short complete crossing in ordinary coverage.
func TestRoleHistoryCapacity(t *testing.T) {
	r := newRegister(t)
	exerciseRoleCapacity(t, r, newPointPeer(t, r))
}

func exerciseRoleCapacity(t *testing.T, r *RoleRegister, p rolePeer) {
	t.Helper()
	h := RoleHistory{Intervals: 2}
	cycles := 1
	switch os.Getenv("SIMM_ROLE_HISTORY") {
	case "":
	case "paired":
		h.Intervals = 2047
		cycles = 2
	case "full":
		h.Intervals = 16383
	case "bridges":
		cycles = 4
	case "four":
		h.Intervals = 16383
		cycles = 4
	case "twice":
		h.Intervals = 16383
		cycles = 2
	default:
		t.Fatal("expected SIMM_ROLE_HISTORY unset, paired, bridges, full, twice or four")
	}
	width := 1 + 2*h.Intervals
	p.start(t, "committed", width+1)
	x := rollingPair(t, r, h)
	first := x.grant
	start := time.Now()
	var switches uint64
	for i := 1; i <= cycles; i++ {
		done := measureRoles(t, i, "switches")
		window := time.Now()
		for j := uint64(1); j <= h.Intervals; j++ {
			g := x.grant
			next, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
			requireOK(t, err)
			requireOK(t, x.control.Accept(next, x.sites, ed25519.Sign(x.keys[next.Site], next.AcceptBytes())))
			x.grant = next
			switches++
			if j%1024 == 0 || j == h.Intervals {
				got := rolePoint(t, r, uint64(i-1)*width+1+2*j)
				if x.grant.Revision != switches+1 || x.grant.Site != uint8(switches%2) || x.grant.Head != first.Head {
					t.Fatal(x.grant)
				}
				t.Logf("segment=%d switches=%d index=%d local=%d window_ns=%d elapsed_ns=%d", i-1, switches, got.Index, x.control.roles.log.point.Index, time.Since(window).Nanoseconds(), time.Since(start).Nanoseconds())
				window = time.Now()
			}
		}
		done()
		prior := rolePoint(t, r, width*uint64(i))
		done = measureRoles(t, i, "open-full")
		x.reopen(t)
		done()
		done = measureRoles(t, i, "full-and-verify")
		checkRoleFull(t, x, prior)
		done()
		done = measureRoles(t, i, "lost-roll")
		if i == 1 {
			// The participant commits the bridge, then exits with no reply.
			requireError(t, h.Roll(x.config, *r, x.grant, x.sites, prior), ErrReconcile)
			done()
			p.stop(t, 43)
			requireOK(t, guardAbsent(guardPath(r.LogDir, 1)))
			p.start(t, "drop", 2*width+1)
		} else {
			requireError(t, h.Roll(x.config, *r, x.grant, x.sites, prior), ErrReconcile)
			done()
			p.stop(t, 0)
			if i < cycles {
				p.start(t, "drop", uint64(i+1)*width+1)
			} else {
				p.start(t, "", 0)
			}
		}
		committed := rolePoint(t, r, prior.Index+1)
		if a, err := h.Open(x.config, *r); a != nil || err == nil {
			t.Fatal("missing successor accepted")
		}
		requireError(t, h.Roll(x.config, *r, x.grant, x.sites, prior), ErrWriterPin)
		done = measureRoles(t, i, "resume")
		requireOK(t, h.Resume(x.config, *r, x.grant, x.sites, prior))
		done()
		if rolePoint(t, r, prior.Index+1) != committed {
			t.Fatal("second decision")
		}
		done = measureRoles(t, i, "verify")
		requireOK(t, h.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, committed))
		done()
		body := guardContents(t, r.LogDir, uint64(i-1))
		seed := guardContents(t, r.LogDir, uint64(i))
		if int64(len(body)) != roleArchiveSize(uint64(i-1), width) || len(seed) != 2*guardEntry || sha256.Sum256(seed[guardEntry:]) != committed.Digest {
			t.Fatal("wrong archived lengths")
		}
		done = measureRoles(t, i, "open-child")
		x.reopen(t)
		requireOK(t, x.control.Check(x.grant, x.sites))
		done()
		requireError(t, x.control.Check(first, x.sites), ErrWriterPin)
		t.Logf("roll=%d previous=%d next=%d sealed_bytes=%d child_bytes=%d writer_calls=%d", i, prior.Index, committed.Index, len(body), len(seed), x.grants)
	}
	finishWrite := measureRoles(t, cycles, "one-write")
	before := x.grant
	x.position(t, 0, 2)
	x.write(t)
	requireError(t, x.control.Check(before, x.sites), ErrWriterPin)
	if x.grants != 1 || x.grant.Revision != switches+2 || x.grant.Head == first.Head {
		t.Fatal("writer was lost or repeated")
	}
	x.position(t, 0, 5)
	finishWrite()
	final := rolePoint(t, r, uint64(cycles)*width+3)
	p.stop(t, 0)
	p.start(t, "", 0)
	x.reopen(t)
	requireOK(t, x.control.Check(x.grant, x.sites))
	// Four full files, their bridges and the verified write consume
	// every decision after enrollment. Refuse both kinds of new work
	// even though there is space left in the active local file.
	if cycles == 4 && h.Intervals == 16383 && r.limit != 0 {
		if final.Index != decisionEntries-1 || r.limit != final.Index {
			t.Fatal("wrong holder limit")
		}
		g := x.grant
		_, err := x.control.Release(g, x.sites, ed25519.Sign(x.keys[g.Site], g.ReleaseBytes()))
		requireError(t, err, ErrBudget)
		calls := 0
		requireError(t, captureCopy(x, x.change(t), &calls), ErrBudget)
		if calls != 0 || x.grants != 1 || rolePoint(t, r, final.Index) != final {
			t.Fatal("advanced an exhausted holder")
		}
		requireOK(t, x.control.Check(g, x.sites))
		t.Logf("holder full decisions=%d rejected=2 extra_calls=%d", final.Index, calls)
	}
	requireOK(t, x.control.Close())
	requireOK(t, h.Verify(context.Background(), os.DirFS(r.LogDir), r.Pinned, final))
	t.Logf("segments=%d switches=%d final=%d site=%d verified_writes=%d elapsed_ns=%d", cycles+1, switches, final.Index, x.grant.Site, x.grants, time.Since(start).Nanoseconds())
	p.stop(t, 0)
	replaySwitches(t, x, p.evidence(), first, final, cycles, h.Intervals)
}
