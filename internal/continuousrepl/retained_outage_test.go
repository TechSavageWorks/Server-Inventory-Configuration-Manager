package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

// An even group has a fixed total charge but its records have unequal
// sizes. Overlapping writes mean a correct final image alone cannot prove
// that no intermediate change was dropped.
func backlogPatch(index, average, extent int) []byte {
	n := average - 37
	if index%2 != 0 {
		n += 74
	}
	b := make([]byte, n)
	off := (index * 2053) % (extent - n + 5)
	binary.BigEndian.PutUint32(b, uint32(off))
	for i := 4; i < len(b); i++ {
		b[i] = byte(index*29 + index/251 + i*13)
	}
	return b
}

// The larger private trials change only these workload sizes and rate.
func TestInterruptedWriterBacklog(t *testing.T) {
	parallelFileTrial(t)
	exerciseWriterBacklog(t, 4096, 31, 8, 4, 64<<20)
}

func exerciseWriterBacklog(t *testing.T, average, groups, retained, stride int, rate int64) {
	t.Helper()
	const width = 16
	total := width*groups - 3 // partial final group
	unit := int64(width * (frameHeader + average))
	charge := func(n int) uint64 { return uint64(n*average - n%2*37) }
	image := make([]byte, 1<<20)
	id := measured(t, 9703, image)
	dir, logDir := t.TempDir(), t.TempDir()
	// Force all three rings to wrap inside a frame.
	q := newBuffered(t, dir, id, unit+7, 3*unit+11)
	dst, err := CreateTarget(dir, id, int64(charge(total))+int64(total*frameHeader))
	requireOK(t, err)
	keep(t, dst)
	seed, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(seed))
	log := retainedLog(t, logDir, id, int64(retained)*unit+17)
	writer := id.Boundary()
	offered, confirmed, applied, held := 0, 0, 0, 0
	var pending bool
	var proof []byte
	var generation, attempted, repeated, peak uint64
	var pacing time.Duration
	var recoveries int
	ctx := context.Background()
	patch := func(i int) []byte { return backlogPatch(i, average, len(image)) }
	fill := func() {
		t.Helper()
		for {
			for offered < total {
				b := patch(offered)
				next, e := log.Append(writer, b)
				if errors.Is(e, ErrRetentionFull) {
					break
				}
				requireOK(t, e)
				writer, e = writer.Advance(b)
				requireOK(t, e)
				if next != writer {
					t.Fatal("writer boundary changed")
				}
				copy(image[binary.BigEndian.Uint32(b):], b[4:])
				offered++
			}
			n, e := log.Replay(ctx, q)
			if errors.Is(e, ErrInputFull) {
				return
			}
			requireOK(t, e)
			if n == 0 {
				return
			}
		}
	}
	verify := func() {
		t.Helper()
		r, e := log.Backlog()
		requireOK(t, e)
		s, e := q.Backlog()
		requireOK(t, e)
		p, e := dst.Progress()
		requireOK(t, e)
		if r.Head != writer || r.Released != s.Head || s.Paused != (generation%2 == 1) || s.PauseGeneration != generation ||
			r.Stored.Records+s.Records() != uint64(offered-confirmed) || s.Delivery.Records != uint64(held) ||
			p.Pending != pending || p.Applied != uint64(applied) || p.StoredBytes != int64(charge(applied))+int64(applied*frameHeader) ||
			p.Paused != s.Paused || p.PauseGeneration != generation {
			t.Fatalf("writer=%d confirmed=%d applied=%d held=%d log=%+v source=%+v target=%+v", offered, confirmed, applied, held, r, s, p)
		}
		n := uint64(r.Stored.PayloadBytes + s.PayloadBytes())
		if n != charge(offered)-charge(confirmed) {
			t.Fatal("wrong outstanding bytes", n)
		}
		if n > peak {
			peak = n
		}
	}
	reopen := func() {
		t.Helper()
		requireOK(t, log.Close())
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		log = reopenLog(t, logDir, writer, nil)
		q = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
		verify()
	}
	fill()
	verify()
	start := time.Now()
	faults := []error{io.ErrUnexpectedEOF, io.ErrClosedPipe, io.ErrShortWrite, context.Canceled, ErrPaused, ErrPayload}
	for confirmed < total {
		initial, e := q.Backlog()
		requireOK(t, e)
		if initial.Records() == 0 {
			t.Fatal("stalled")
		}
		before := confirmed
		run, cancel := context.WithCancel(ctx)
		var want error
		var tried uint64
		stats, e := q.DrainGroupsPaced(run, rate, func(ctx context.Context, g []Record) ([]byte, error) {
			length := width
			if total-confirmed < width {
				length = total - confirmed
			}
			if len(g) != length || held != 0 && held != length {
				t.Fatal("regrouped retry")
			}
			for i, r := range g {
				index := confirmed + i
				if r.Stream != id || r.Sequence != uint64(index+1) || !bytes.Equal(r.Payload, patch(index)) {
					t.Fatal("changed writer record", index)
				}
				tried += uint64(len(r.Payload))
			}
			mode := -1
			if held == 0 && (confirmed/width%stride == 0 || confirmed+length == total) {
				mode = recoveries % len(faults)
				held = length
				want = faults[mode]
			} else if held != 0 {
				repeated += charge(confirmed+length) - charge(confirmed)
			}
			if mode == 1 {
				return nil, want
			}
			if mode == 2 {
				dst.file = &faultFile{journalFile: dst.file, failWrite: 2, partial: average / 2, err: io.ErrShortWrite}
				_, e := dst.ApplyGroup(g)
				requireError(t, e, want)
				pending = true
				return nil, e
			}
			raw, e := groupPost(dst)(ctx, g)
			requireOK(t, e)
			pending = false
			applied = confirmed + length
			if mode >= 0 {
				proof = bytes.Clone(raw)
			}
			switch mode {
			case 0:
				return nil, want
			case 3:
				cancel()
			case 4:
				generation++
				requireOK(t, q.SetPaused(id, generation, true))
				requireOK(t, dst.SetPaused(id, generation, true))
			case 5:
				raw[len(raw)-1] ^= 1
			default:
				if proof != nil && !bytes.Equal(proof, raw) {
					t.Fatal("duplicate proof changed")
				}
				proof = nil
				confirmed = applied
				held = 0
			}
			return raw, nil
		})
		cancel()
		if want != nil {
			requireError(t, e, want)
		} else {
			requireOK(t, e)
		}
		if stats.ConfirmedRecords != uint64(confirmed-before) || stats.InitialBacklog != initial.Records() ||
			stats.FinalBacklog+stats.ConfirmedRecords != initial.Records() || stats.AttemptedBytes != tried ||
			stats.ConfirmedBytes != charge(confirmed)-charge(before) ||
			stats.Waiting < time.Duration(tried)*time.Second/time.Duration(rate) || stats.Elapsed < stats.Waiting {
			t.Fatal("wrong drain accounting", stats)
		}
		attempted += tried
		pacing += stats.Waiting
		fill()
		if want != nil {
			recoveries++
			reopen()
			if generation%2 == 1 {
				_, err := q.DrainGroupsPaced(ctx, rate, func(context.Context, []Record) ([]byte, error) { t.Fatal("sent before resume"); return nil, nil })
				requireError(t, err, ErrPaused)
				generation++
				requireOK(t, dst.SetPaused(id, generation, false))
				requireOK(t, q.SetPaused(id, generation, false))
			}
		}
		verify()
	}
	elapsed := time.Since(start)
	reopen()
	got, pos, err := dst.FixtureImage()
	requireOK(t, err)
	if pos != writer || !bytes.Equal(got, image) || held != 0 || pending || proof != nil || confirmed != total ||
		peak != charge((retained+4)*width) || recoveries < len(faults) || attempted != charge(total)+repeated {
		t.Fatalf("writer differs or incomplete pressure: confirmed=%d peak=%d recoveries=%d attempted=%d retries=%d", confirmed, peak, recoveries, attempted, repeated)
	}
	t.Logf("records=%d peak=%d confirmed=%d attempted=%d retries=%d outages=%d reopens=%d generation=%d rate=%d wait=%v elapsed=%v", total, peak, charge(total), attempted, repeated, recoveries, recoveries+1, generation, rate, pacing, elapsed)
}
