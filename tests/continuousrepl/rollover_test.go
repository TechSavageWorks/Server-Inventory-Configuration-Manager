package continuousrepl_test

import (
	"context"
	"errors"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Repeat a whole WAL lifecycle so an older valid WAL crosses each of
// two different handoffs. Ordinary runs use short delays. Private
// trials can keep the same peer disconnected for longer.
func TestSQLiteGuardRollover(t *testing.T) {
	exerciseChunkedStock(t, 16384, 48, &stockHandoffs{offline: 60 * time.Millisecond})
}

type stockHandoffs struct {
	offline time.Duration
	changes *stockDelta
}

// The loopback peer is closed after losing a committed block's reply.
// The next block contains partial bytes. Restart the independent log,
// both paused pairs and the chunk file without restarting the writer.
// Neither a complete metadata pair nor elapsed time can grant publication.
func (h stockHandoffs) interrupt(t *testing.T, step, next int, minimum cr.GuardPoint, v *stockGuard, r *cr.ChunkReplica, files []cr.ChunkFile, reopen func(cr.GuardPoint)) {
	t.Helper()
	start := time.Now()
	rounds := 2
	var interval time.Duration
	if step == 2 || step == 6 || step == 10 {
		rounds = 7
		interval = h.offline / time.Duration(rounds-1)
	}
	ctx := context.Background()
	never := func([]cr.ChunkFile) error { t.Fatal("released an incomplete stock set"); return nil }
	var expected cr.ChunkRequest
	for i := 0; i < rounds; i++ {
		if i > 0 && interval > 0 {
			time.Sleep(interval)
		}
		check(t, v.log.Close())
		at := cr.GuardCursor{Segment: v.segment, Point: minimum}
		if got, err := cr.RollGuardLog(v.remote, v.logKey, at, v.a, r.Index); !errors.Is(err, cr.ErrWriterPin) || got != (cr.GuardCursor{}) {
			t.Fatal("rolled a prepared stock set", got, err)
		}
		reopen(minimum)
		q, more, err := r.Store.Next()
		check(t, err)
		if !more || q.Number != next || i > 0 && q != expected {
			t.Fatal("lost pending block", next, q.Number)
		}
		expected = q
		if err = r.Publish(ctx, v.g, files, never); !errors.Is(err, cr.ErrSequence) {
			t.Fatal("unexpected incomplete publication", err)
		}
		if err = r.Inspect(ctx, v.g, never); !errors.Is(err, cr.ErrWriterPin) {
			t.Fatal("unexpected incomplete inspection", err)
		}
		tip, err := v.log.Point()
		check(t, err)
		if tip != minimum {
			t.Fatal("changed prepared log")
		}
		check(t, r.Store.Close())
	}
	t.Logf("offline step=%d segment=%d pending=%d reopens=%d elapsed=%v", step, v.segment, next, rounds, time.Since(start))
}

// A successful Inspect immediately precedes the switch. Lose the first
// answer, discard both handles and resolve against the original cursor.
// The replacement must authorize a new application check on fresh copies.
func (v *stockGuard) roll(t *testing.T, point cr.GuardPoint, r *cr.ChunkReplica, reopen func(cr.GuardPoint), validate func([]cr.ChunkFile) error) {
	t.Helper()
	at := cr.GuardCursor{Segment: v.segment, Point: point}
	check(t, v.log.Close())
	_, err := cr.RollGuardLog(v.remote, v.logKey, at, v.a, r.Index)
	check(t, err)
	check(t, v.a.Close())
	if stale, e := cr.OpenGuardSegment(v.remote, v.logKey, at); !errors.Is(e, cr.ErrWriterPin) || stale != nil {
		t.Fatal("reopened a retired log", e)
	}
	v.a, err = cr.OpenFileAuthority(v.local, v.pub)
	check(t, err)
	child, err := cr.RollGuardLog(v.remote, v.logKey, at, v.a, r.Index)
	check(t, err)
	if child.Segment != at.Segment+1 || child.Point.Index != 2 || child.Point.Digest == point.Digest {
		t.Fatal("wrong handoff", child)
	}
	v.segment = child.Segment
	reopen(child.Point)
	check(t, r.Inspect(context.Background(), v.g, validate))
	got, err := v.log.Point()
	check(t, err)
	if got != child.Point {
		t.Fatal("inspection changed successor")
	}
	t.Logf("new segment=%d parent_entries=%d starting_entries=%d", child.Segment, point.Index, got.Index)
}
