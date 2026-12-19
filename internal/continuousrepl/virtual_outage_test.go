package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

// The clock drives offers and service only. Every frame, cursor and
// receipt still crosses the ordinary journals. No wall time is credited
// as outage time or as simulated network throughput.
func TestVirtualOutages(t *testing.T) {
	for _, c := range []struct {
		name           string
		down           time.Duration
		overload, lose bool
	}{
		{"minutes", 5 * time.Minute, false, false},
		{"overload", 10 * time.Minute, true, false},
		{"loss", 10 * time.Minute, true, true},
		{"hour", time.Hour, false, false},
		{"six-hours", 6 * time.Hour, false, false},
		{"hour-overload", time.Hour, true, false},
		{"six-hour-loss", 6 * time.Hour, true, true},
	} {
		if c.down >= time.Hour && os.Getenv("SIMM_VIRTUAL_HOURS") != "1" {
			continue
		}
		t.Run(c.name, func(t *testing.T) { virtualOutage(t, c.down, c.overload, c.lose) })
	}
}

func virtualOutage(t *testing.T, down time.Duration, overload, lose bool) {
	const size, width, depth = 300, 8, 16
	const frame = size + frameHeader
	const interval = 15 * time.Second
	ctx := context.Background()
	start := time.Now()
	horizon := 2 * down
	rate := int64(60)
	retained := int(down/interval) + depth
	if overload {
		rate = 15
		retained = 12
		horizon = down
	}
	limit := int((down + horizon) / interval)
	image := make([]byte, 8192)
	id := measured(t, 9755, image)
	dir, ld := t.TempDir(), t.TempDir()
	q := newBuffered(t, dir, id, width*frame, depth*frame)
	log := retainedLog(t, ld, id, int64(retained*frame))
	dst, err := CreateTarget(dir, id, int64(limit*frame))
	requireOK(t, err)
	keep(t, dst)
	seed, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(seed))
	plan, err := log.PlanRecovery(q, RecoveryWorkload{
		BurstRecords: 1, BurstBytes: size, Interval: interval, Outage: down, Goal: horizon,
		Rate: rate, RetryBytes: width * size,
	})
	requireOK(t, err)
	if plan.CanCatchUp == overload || plan.IncomingRate != 20 || plan.ResumeRecords != int64(down/interval) || plan.ResumeBytes != size*plan.ResumeRecords {
		t.Fatal(plan)
	}
	patch := func(i int) []byte {
		b := bytes.Repeat([]byte{byte(i + 1)}, size)
		binary.BigEndian.PutUint32(b, uint32((i*89)%(len(image)-size+5)))
		binary.BigEndian.PutUint32(b[4:], uint32(i+1))
		return b
	}
	writer := id.Boundary()
	var admitted, confirmed, applied, blocked, peak, peakDue int
	var now, pacing, storage, reply time.Duration
	var held, proof []byte
	var attempted uint64
	verify := func() {
		t.Helper()
		r, e := log.Backlog()
		requireOK(t, e)
		s, e := q.Backlog()
		requireOK(t, e)
		p, e := dst.Progress()
		requireOK(t, e)
		n := admitted - confirmed
		if r.Head != writer || r.Released != s.Head || s.Records()+r.Stored.Records != uint64(n) ||
			s.PayloadBytes()+r.Stored.PayloadBytes != int64(n*size) || n > width+depth+retained ||
			r.Stored.StoredBytes+s.Capture.StoredBytes+s.Delivery.StoredBytes != int64(n*frame) ||
			s.Capture.Records > depth || s.Delivery.Records > width || r.Stored.Records > uint64(retained) ||
			p.Applied != uint64(applied) || p.StoredBytes != int64(applied*frame) || p.Pending || applied < confirmed || applied > admitted {
			t.Fatalf("lost or overfilled history at %v: %d/%d/%d %+v %+v %+v", now, admitted, applied, confirmed, r, s, p)
		}
		if n > peak {
			peak = n
		}
	}
	// A scheduled offer is not a committed write. Retain only the first
	// blocked payload. The integers defining the workload never move a due
	// time forward or allocate a second unbounded queue outside the log.
	pump := func(due int) {
		t.Helper()
		if due > limit {
			due = limit
		}
		if due-confirmed > peakDue {
			peakDue = due - confirmed
		}
		for {
			n, e := log.Replay(ctx, q)
			if e != nil && !errors.Is(e, ErrInputFull) {
				t.Fatal(e)
			}
			if n != 0 {
				continue
			}
			if admitted == due {
				break
			}
			b := patch(admitted)
			if held != nil && !bytes.Equal(b, held) {
				t.Fatal("changed held offer")
			}
			got, e := log.Append(writer, b)
			if errors.Is(e, ErrRetentionFull) {
				blocked++
				held = b
				break
			}
			requireOK(t, e)
			held = nil
			writer, e = writer.Advance(b)
			requireOK(t, e)
			if got != writer {
				t.Fatal("writer position")
			}
			copy(image[binary.BigEndian.Uint32(b):], b[4:])
			admitted++
		}
		verify()
	}
	advance := func(d time.Duration) {
		now += d
		pump(int(now/interval) + 1)
	}
	reopen := func() {
		t.Helper()
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		requireOK(t, log.Close())
		log = reopenLog(t, ld, writer, nil)
		q = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
		verify()
	}
	now = down
	pump(int(down / interval)) // outage is [0, down)
	if (held != nil) != overload || overload && admitted != retained+depth || !overload && int64(admitted) != plan.ResumeRecords {
		t.Fatal(admitted, blocked)
	}
	reopen()
	if lose {
		// A producer unable to keep this one offered change may never turn
		// a verified partial prefix into authority for later writes.
		requireOK(t, log.MarkLost(id))
		_, err = log.Replay(ctx, q)
		requireError(t, err, ErrReconcile)
		_, err = log.Append(writer, held)
		requireError(t, err, ErrReconcile)
		requireOK(t, log.Close())
		_, err = OpenRetentionLog(ld, writer, nil)
		requireError(t, err, ErrReconcile)
		t.Logf("reconcile virtual_down=%v due=%d admitted=%d confirmed=%d held=%d real_ns=%d", down, down/interval, admitted, confirmed, len(held), time.Since(start).Nanoseconds())
		return
	}
	advance(0)
	retries, groups := 0, 0
	for confirmed < admitted || held != nil {
		before := confirmed
		stats, e := q.drainGroupsPaced(ctx, rate, func(ctx context.Context, g []Record) ([]byte, error) {
			groups++
			for j, r := range g {
				if r.Stream != id || r.Sequence != uint64(confirmed+j+1) || !bytes.Equal(r.Payload, patch(confirmed+j)) {
					t.Fatal("out of order", confirmed, j)
				}
			}
			cost := time.Duration(len(g)) * 100 * time.Millisecond
			storage += cost
			advance(cost)
			raw, e := groupPost(dst)(ctx, g)
			requireOK(t, e)
			applied = confirmed + len(g)
			reply += 250 * time.Millisecond
			advance(250 * time.Millisecond)
			if groups == 1 {
				if len(g) != width {
					t.Fatal("short initial group")
				}
				proof = bytes.Clone(raw)
				return nil, io.ErrUnexpectedEOF
			}
			if proof != nil {
				if !bytes.Equal(proof, raw) || len(g) != width {
					t.Fatal("regrouped retry")
				}
				retries++
				proof = nil
			}
			confirmed = applied
			return raw, nil
		}, func(_ context.Context, d time.Duration) error {
			pacing += d
			advance(d)
			return nil
		})
		attempted += stats.AttemptedBytes
		if stats.ConfirmedRecords != uint64(confirmed-before) || stats.ConfirmedBytes != uint64((confirmed-before)*size) {
			t.Fatal(stats)
		}
		if proof != nil {
			requireError(t, e, io.ErrUnexpectedEOF)
			if confirmed != 0 || applied != width {
				t.Fatal("lost reply freed a prefix")
			}
			reopen()
		} else {
			requireOK(t, e)
			if before == confirmed {
				t.Fatal("stalled")
			}
		}
		advance(0)
		if groups > limit+1 {
			t.Fatal("unbounded recovery")
		}
	}
	reopen()
	got, pos, e := dst.FixtureImage()
	requireOK(t, e)
	elapsed := now - down
	if pos != writer || !bytes.Equal(got, image) || retries != 1 || confirmed != admitted || proof != nil || held != nil ||
		attempted != uint64((confirmed+width)*size) || pacing != time.Duration(attempted)*time.Second/time.Duration(rate) || elapsed != pacing+storage+reply ||
		storage != time.Duration(confirmed+width)*100*time.Millisecond || reply != time.Duration(groups)*250*time.Millisecond {
		t.Fatal("virtual service or history mismatch", confirmed, retries, now)
	}
	if overload {
		if blocked == 0 || peakDue <= peak || peak != width+depth+retained || confirmed != limit || elapsed <= horizon || elapsed-horizon < plan.TailIfStopped {
			t.Fatal("missing overload", peak, confirmed, elapsed, plan)
		}
	} else if blocked != 0 || elapsed < plan.FirstEmpty || elapsed >= horizon || confirmed != int(now/interval)+1 || confirmed <= int(plan.ResumeRecords) {
		t.Fatal("did not catch up under ongoing arrivals", confirmed, now, plan)
	}
	t.Logf("outage virtual_down=%v rate=%d arrivals_per_min=4 confirmed=%d attempted=%d retry_bytes=%d peak_resident=%d peak_due=%d full_events=%d virtual_resume_to_empty=%v pacing=%v storage=%v replies=%v ideal_first=%v virtual_offer_cutoff=%v real_ns=%d", down, rate, confirmed, attempted, width*size, peak, peakDue, blocked, elapsed, pacing, storage, reply, plan.FirstEmpty, down+horizon, time.Since(start).Nanoseconds())
}
