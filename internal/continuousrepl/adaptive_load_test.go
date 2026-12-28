package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"testing"
	"time"
)

const (
	linkWidth = 8
	linkDepth = 32
	linkRate  = 8 << 20
)

// Compare the existing full wait, service credit alone and service
// credit plus feedback. All use identical eight-record boundaries,
// scheduled arrivals, receiver work and lost replies. The opt-in trial
// uses 96 MiB at the sizes from BenchmarkPauseUnderRetainedLoad.
func TestAdaptiveLoad(t *testing.T) {
	size, count, offer := 2048, 128, 0
	if raw := os.Getenv("SIMM_ADAPTIVE_MIB"); raw != "" {
		rate, err := strconv.Atoi(raw)
		if err != nil || rate != 4 && rate != 8 && rate != 16 {
			t.Fatal("expected 4, 8 or 16 MiB per second")
		}
		size, count, offer = 32<<10, 3072, 32*rate
	}
	modes := []string{"fixed", "credit", "adaptive"}
	if os.Getenv("SIMM_ADAPTIVE_REVERSE") == "1" {
		modes[0], modes[2] = modes[2], modes[0]
	}
	faults := offer == 0 || os.Getenv("SIMM_ADAPTIVE_CLEAN") != "1"
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) { measureLink(t, mode, count, size, offer, faults) })
	}
}

type linkWriter struct {
	image []byte
	tip   Position
	full  int
}

// Keep only one blocked offer, with its original due time. Fill capture
// in exact batches so a policy cannot win by changing group boundaries.
func (w *linkWriter) produce(ctx context.Context, log *RetentionLog, q *BufferedSource, count, size int, due func(int) time.Time) error {
	var held []byte
	for written, copied := 0, 0; copied < count; {
		if err := ctx.Err(); err != nil {
			return err
		}
		if written-copied >= linkDepth {
			s, err := q.Backlog()
			if err != nil {
				return err
			}
			if s.Capture.Records == 0 {
				n, e := log.Replay(ctx, q)
				if e != nil && !errors.Is(e, ErrIntakeBusy) {
					return e
				}
				if n != 0 {
					if n != linkDepth {
						return ErrSequence
					}
					copied += int(n)
					continue
				}
			}
		}
		if written < count && !time.Now().Before(due(written)) {
			if held == nil {
				held = backlogPatch(written, size, len(w.image))
			}
			next, err := log.Append(w.tip, held)
			if err == nil {
				w.tip, err = w.tip.Advance(held)
				if err != nil || next != w.tip {
					return ErrSequence
				}
				copy(w.image[binary.BigEndian.Uint32(held):], held[4:])
				written++
				held = nil
				continue
			}
			if !errors.Is(err, ErrRetentionFull) {
				return err
			}
			w.full++
		}
		if e := waitPayload(ctx, time.Millisecond); e != nil {
			return e
		}
	}
	return nil
}

func measureLink(t *testing.T, mode string, count, size, offer int, faults bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	image := make([]byte, 1<<20)
	id := measured(t, 9741, image)
	dir := t.TempDir()
	frame := int64(frameHeader + size)
	log := retainedLog(t, dir, id, 2*linkDepth*frame)
	q := newBuffered(t, dir, id, linkWidth*frame, linkDepth*frame)
	dst, err := CreateTarget(dir, id, int64(count)*frame)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	p := AdaptiveLimits{linkRate / 4, linkRate, 25 * time.Millisecond, 6 * time.Millisecond}
	if mode == "credit" {
		p.Minimum = p.Maximum
	}
	controller, err := NewAdaptiveGroups([]Stream{id}, p)
	requireOK(t, err)
	var attempted, accepted, retried int64
	var confirmed, turns, peak, lost, changes int
	var waiting, receiver, replies, oldest time.Duration
	var measuredRetries int64
	var restored int
	var retry []byte
	low, lastRate := p.Maximum, p.Maximum
	start := time.Now()
	due := func(i int) time.Time {
		if offer == 0 {
			return start
		}
		return start.Add(time.Duration(i) * time.Second / time.Duration(offer))
	}
	writer := linkWriter{image: image, tip: id.Boundary()}
	var failure error
	done := make(chan struct{})
	go func() {
		defer close(done)
		failure = writer.produce(ctx, log, q, count, size, due)
		if failure != nil {
			cancel()
		}
	}()
	defer func() {
		cancel()
		<-done
		if failure != nil {
			t.Error("writer", failure)
		}
	}()
	// The fault schedule counts dispatches, including retries. Neither
	// a lost receipt nor a slow return permits an extra unmetered send.
	send := func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
		turns++
		if len(g) != linkWidth {
			t.Fatal("unexpected width", len(g))
		}
		for j, r := range g {
			if r.Sequence != uint64(confirmed+j+1) || !bytes.Equal(r.Payload, backlogPatch(confirmed+j, size, len(image))) {
				t.Fatal("changed payload", turns)
			}
		}
		if time.Since(start) < time.Duration(int64(turns)*linkWidth*int64(size))*time.Second/linkRate {
			t.Fatal("burst at dispatch", turns)
		}
		begin := time.Now()
		if faults && turns >= 2 && turns <= 5 {
			requireOK(t, waitPayload(ctx, 45*time.Millisecond))
		}
		raw, e := groupPost(dst)(ctx, g)
		requireOK(t, e)
		cost := time.Since(begin)
		receiver += cost
		if faults && turns >= 9 && turns <= 12 {
			requireOK(t, waitPayload(ctx, 15*time.Millisecond))
		}
		replies += time.Since(begin) - cost
		if retry != nil {
			if !bytes.Equal(raw, retry) {
				t.Fatal("changed receipt")
			}
			retried += int64(size) * linkWidth
			retry = nil
		}
		if faults && turns%96 == 7 {
			lost++
			retry = bytes.Clone(raw)
			return nil, cost, io.ErrUnexpectedEOF
		}
		// Age of the first scheduled offer through its successful peer
		// reply, before the subsequent source journal confirmation.
		age := time.Since(due(confirmed))
		if age > oldest {
			oldest = age
		}
		dueCount := count
		if offer > 0 {
			dueCount = int(time.Since(start)*time.Duration(offer)/time.Second) + 1
			if dueCount > count {
				dueCount = count
			}
		}
		if n := dueCount - confirmed; n > peak {
			peak = n
		}
		confirmed += len(g)
		return raw, cost, nil
	}
	for confirmed < count {
		requireOK(t, ctx.Err())
		before := confirmed
		if mode == "fixed" {
			s, e := q.DrainGroupsPaced(ctx, linkRate, func(ctx context.Context, g []Record) ([]byte, error) {
				raw, _, e := send(ctx, g)
				return raw, e
			})
			err = e
			waiting += s.Waiting
			attempted += int64(s.AttemptedBytes)
			accepted += int64(s.ConfirmedBytes)
			if s.ConfirmedRecords != uint64(confirmed-before) {
				t.Fatal(s)
			}
		} else {
			s, e := controller.Step(ctx, []*BufferedSource{q}, send)
			if errors.Is(e, ErrBacklogBusy) {
				requireOK(t, waitPayload(ctx, time.Millisecond))
				continue
			}
			err = e
			waiting += s.Waiting
			attempted += s.AttemptedBytes
			accepted += s.ConfirmedBytes
			measuredRetries += s.RetriedBytes
			if s.ConfirmedRecords != uint64(confirmed-before) {
				t.Fatal(s)
			}
			if s.Index == 0 {
				if s.Rate != lastRate || s.NextRate < p.Minimum || s.NextRate > p.Maximum {
					t.Fatal(s)
				}
				if s.NextRate != s.Rate {
					changes++
					if s.NextRate == p.Maximum {
						restored++
					}
				}
				if s.NextRate < low {
					low = s.NextRate
				}
				lastRate = s.NextRate
				if s.RetriedBytes != 0 && s.RetriedBytes != int64(size*linkWidth) {
					t.Fatal(s)
				}
			}
		}
		if retry != nil {
			requireError(t, err, io.ErrUnexpectedEOF)
		} else {
			requireOK(t, err)
			if before == confirmed {
				requireOK(t, waitPayload(ctx, time.Millisecond))
			}
		}
	}
	elapsed := time.Since(start)
	<-done
	requireOK(t, failure)
	expected := int64(count) * int64(size)
	if confirmed != count || accepted != expected || attempted != accepted+retried || retried != int64(lost*size*linkWidth) ||
		turns != count/linkWidth+lost || faults != (lost > 0) || retry != nil || elapsed < time.Duration(attempted)*time.Second/linkRate ||
		mode != "fixed" && retried != measuredRetries || mode == "adaptive" && faults && low >= linkRate || mode != "adaptive" && changes != 0 {
		t.Fatal("inconsistent trial", confirmed, accepted, attempted, retried, turns, lost, elapsed, low)
	}
	l, err := log.Backlog()
	requireOK(t, err)
	s, err := q.Backlog()
	requireOK(t, err)
	progress, err := dst.Progress()
	requireOK(t, err)
	data, through, err := dst.FixtureImage()
	requireOK(t, err)
	if l.Head != writer.tip || l.Released != writer.tip || s.Head != writer.tip || through != writer.tip ||
		s.Records() != 0 || l.Stored.Records != 0 || progress.Pending || progress.StoredBytes != progress.CapacityBytes ||
		!bytes.Equal(data, writer.image) {
		t.Fatal("incomplete application state")
	}
	t.Logf("link mode=%s faults=%t offer_rps=%d confirmed=%d attempted=%d retries=%d turns=%d lost=%d low_rate=%d last_rate=%d changes=%d restored=%d full=%d peak_due=%d oldest_ns=%d wait_ns=%d receiver_ns=%d replies_ns=%d elapsed_ns=%d", mode, faults, offer, accepted, attempted, retried, turns, lost, low, lastRate, changes, restored, writer.full, peak, oldest.Nanoseconds(), waiting.Nanoseconds(), receiver.Nanoseconds(), replies.Nanoseconds(), elapsed.Nanoseconds())
}
