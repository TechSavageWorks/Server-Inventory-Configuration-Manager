package continuousrepl_test

import (
	"context"
	"crypto/sha256"
	"os"
	"runtime"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Keep a single SQLite ledger, role history and holder enrollment across
// the entire trial. The default exercises one return. The two opt-in
// sizes cross the signature reader's 256-entry boundary, both when
// continuing every interval and when continuing every fifth interval.
func TestSQLiteDecisionChain(t *testing.T) {
	cycles, interval := 1, 3
	switch os.Getenv("SIMM_DECISION_CHAIN") {
	case "":
	case "dense":
		cycles, interval = 16, 1
	case "long":
		cycles, interval = 32, 5
	default:
		t.Fatal("expected SIMM_DECISION_CHAIN unset, dense or long")
	}
	const rows, batch = 256, 16
	start := time.Now()
	p := newStockHolder(t)
	r := p.register
	x := prepareStockSwitch(t, rows, r)
	x.closeRoles(t)
	r.history = &cr.RoleHistory{Intervals: uint64(interval)}
	x.reopenRoles(t)
	x.verifyRegisteredStop(t, 0, 0)
	original := x.saveStockImage(t)
	var chain [sha256.Size]byte
	var peak uint64
	for round := 1; round <= cycles; round++ {
		last := 4 * batch * (round - 1)
		write := func(site uint8, action string, n int) {
			t.Helper()
			x.advance(t, action, n)
			last += n
			x.verifyRegisteredStop(t, site, last)
		}
		handoff := func(site uint8) {
			t.Helper()
			// A genuinely older grant for this SAME database and WAL must
			// fail even if both local votes and the old cursor are presented.
			earlier := x.saveRoles(t)
			x.handoff(t)
			x.verifyRegisteredStop(t, site, last)
			x.refuseRestoredRoles(t, earlier)
		}
		write(0, "", batch)
		handoff(1)
		write(1, "", batch)
		old := x.current.export[1].ID
		write(1, "truncate", 0)
		write(1, "close", 0)
		write(1, "", batch)
		if x.current.export[1].ID <= old {
			t.Fatal("reused retired WAL")
		}
		handoff(0)
		write(0, "", batch)

		// Stop the holder between complete intervals. All files at the
		// sites are current. Neither site may act without a fresh answer.
		point := r.at
		p.stop(t, 0)
		x.refuseStockWriter(t, x.current.copies(t, rows), cr.ErrWriterPin)
		p.start(t, false)
		x.restart(t, x.current)
		got, err := r.roles.Current()
		check(t, err)
		check(t, x.control.Check(x.grant, x.current.copies(t, rows)))
		cursor, err := x.cfg.Guard.Cursor()
		check(t, err)
		bridges := 8 * round / interval
		if got != point || r.at != point || int(point.Index) != 1+16*round+bridges || r.bridges != uint64(bridges) ||
			x.grant.Revision != uint64(8*round+1) || x.grant.Site != 0 || last != 4*round*batch || x.current.last != last ||
			cursor.Segment != 0 || cursor.Point.Index != uint64(2+18*round) || x.grants != [2]int{2 * round, 4 * round} ||
			x.reopens != 1+29*round || r.lost != 10*round+bridges || p.exits != r.lost || p.starts != 1+round+r.lost {
			t.Fatal("unexpected cumulative state", round, point.Index, r.bridges, x.grant.Revision, x.grants, last, cursor, x.reopens, r.lost, p.starts)
		}
		digest := stockDigest(rows, last, 512)
		chain = sha256.Sum256(append(chain[:], digest...))
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if m.HeapAlloc > peak {
			peak = m.HeapAlloc
		}
		t.Logf("holder cycle round=%d interval=%d moves=%d switches=%d writes=%d reopens=%d lost=%d starts=%d bridges=%d decisions=%d application=%d stale=%d outages=%d digest=%x chain=%x heap=%d elapsed_ns=%d",
			round, interval, last, 2*round, x.grants[0]+x.grants[1], x.reopens, r.lost, p.starts, r.bridges, r.at.Index, cursor.Point.Index, 2*round, round, digest, chain, m.HeapAlloc, time.Since(start).Nanoseconds())
	}
	// The original ledger and votes remain internally consistent. The
	// independent process must reject them after all the later changes.
	original.data.reopen(t, x.pub)
	original.checkHistorical(t, x, false)
	closeStockPairs(t, &original.data)
	before, err := x.cfg.Guard.Cursor()
	check(t, err)
	x.consumeLastPermit(t)
	if x.reopens != 29*cycles+2 || x.grants != [2]int{2 * cycles, 4 * cycles} || r.lost != 10*cycles+int(r.bridges)+1 ||
		p.starts != 1+cycles+r.lost || r.at.Index != uint64(16*cycles+2)+r.bridges || x.grant.Head == original.grant.Head {
		t.Fatal("unverified final reservation")
	}
	x.closeRoles(t)
	ctx := context.Background()
	check(t, cr.VerifyGuardArchive(ctx, os.DirFS(x.remote), x.logPub, before))
	check(t, r.history.Verify(ctx, os.DirFS(r.roles.LogDir), r.roles.Pinned, r.at))
	p.verify(t)
	t.Logf("holder history rounds=%d rows=%d interval=%d reopens=%d starts=%d exits=%d decisions=%d application=%d writes=%d movements=%d bridges=%d peak_heap=%d elapsed_ns=%d chain=%x",
		cycles, rows, interval, x.reopens, p.starts, p.exits, r.at.Index, before.Point.Index, x.grants[0]+x.grants[1], x.current.last, r.bridges, peak, time.Since(start).Nanoseconds(), chain)
}
