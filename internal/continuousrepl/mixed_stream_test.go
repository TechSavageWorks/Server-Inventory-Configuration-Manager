package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

// Keep the writer's trace, application state and admission times outside
// all journals. A blocked writer owns a single uncommitted offer.
type mixedStream struct {
	*initialPair
	trace                             FixtureTrace
	tip                               Position
	image, offer                      []byte
	arrival                           []time.Time
	average, total, due, pattern      int
	confirmed, blocked, peak, reopens int
	generation                        uint64
	proof                             []byte
	retry                             bool
}

const mixedWidth = 8

func startMixed(t *testing.T, baseline []byte, round, lane, groups, average int) *mixedStream {
	t.Helper()
	count := groups * mixedWidth
	id := measured(t, 9000+uint64((round-1)*count), baseline)
	id.Volume = fmt.Sprintf("synthetic-%d", lane)
	id.Epoch = fmt.Sprintf("%032x", round)
	pair := &initialPair{home: t.TempDir(), retention: t.TempDir(), id: id}
	s := &mixedStream{initialPair: pair, trace: FixtureTrace{From: id.Boundary(), Image: baseline}, tip: id.Boundary(),
		image: bytes.Clone(baseline), average: average, total: count, due: count, pattern: ((round*2 + lane) * count) % 800000}
	// Force wrap inside a frame in each of the three rings.
	unit := int64(mixedWidth * (frameHeader + average))
	s.Writer = retainedLog(t, s.retention, id, 4*unit+17)
	s.Source = newBuffered(t, s.home, id, unit+7, 2*unit+11)
	var err error
	s.Target, err = CreateTarget(s.home, id, int64(groups)*unit)
	requireOK(t, err)
	keep(t, s.Target)
	s.pause(t, true)
	return s
}

func (s *mixedStream) feed(t *testing.T) {
	t.Helper()
	s.pause(t, false)
	s.seed(t, true)
	s.reopen(t)
	s.seed(t, false)
	requireOK(t, s.CopySeed(context.Background(), s.id, nil))
	s.fill(t)
}

func (s *mixedStream) reopen(t *testing.T) {
	t.Helper()
	s.restart(t, s.tip)
	s.reopens++
}

// Withhold the second half while four changes are retained and captured.
// Drop the first transfer, then keep writing during a complete retry.
func (s *mixedStream) seed(t *testing.T, abort bool) {
	t.Helper()
	ctx := context.Background()
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		e := s.CopySeed(ctx, s.id, r)
		r.CloseWithError(e)
		done <- e
		close(done)
	}()
	defer func() { w.Close(); <-done }()
	mid := len(s.trace.Image) / 2
	_, err := w.Write(s.trace.Image[:mid])
	requireOK(t, err)
	for i := 0; i < mixedWidth/2; i++ {
		if !s.appendOne(t) {
			t.Fatal("premature retention limit")
		}
	}
	n, err := s.Writer.Replay(ctx, s.Source)
	requireOK(t, err)
	if n != mixedWidth/2 {
		t.Fatal("overlap", n)
	}
	select {
	case err := <-done:
		t.Fatal("seed finished before tail", err)
	default:
	}
	if abort {
		requireOK(t, w.CloseWithError(io.ErrUnexpectedEOF))
		requireError(t, <-done, io.ErrUnexpectedEOF)
		return
	}
	_, err = w.Write(s.trace.Image[mid:])
	requireOK(t, err)
	requireOK(t, w.Close())
	requireOK(t, <-done)
}

func (s *mixedStream) appendOne(t *testing.T) bool {
	t.Helper()
	if s.offer == nil {
		i := len(s.trace.Changes)
		s.offer = backlogPatch(s.pattern+i, s.average, len(s.image))
		// The longer second patch replaces the first one in full.
		if i < 2 {
			binary.BigEndian.PutUint32(s.offer, 0)
		}
	}
	got, err := s.Writer.Append(s.tip, bytes.Clone(s.offer))
	if errors.Is(err, ErrRetentionFull) {
		s.blocked++
		return false
	}
	requireOK(t, err)
	s.arrival = append(s.arrival, time.Now())
	s.tip, err = s.tip.Advance(s.offer)
	requireOK(t, err)
	if got != s.tip {
		t.Fatal("wrong writer acknowledgement")
	}
	copy(s.image[binary.BigEndian.Uint32(s.offer):], s.offer[4:])
	s.trace.Changes = append(s.trace.Changes, s.offer)
	s.offer = nil
	return true
}

func (s *mixedStream) fill(t *testing.T) {
	t.Helper()
	if s.due < len(s.trace.Changes) || s.due > s.total || s.due%mixedWidth != 0 {
		t.Fatal("invalid scheduled demand", s.due, s.total)
	}
	for {
		for len(s.trace.Changes) < s.due {
			if !s.appendOne(t) {
				break
			}
		}
		n, err := s.Writer.Replay(context.Background(), s.Source)
		if errors.Is(err, ErrInputFull) {
			break
		}
		requireOK(t, err)
		if n == 0 {
			break
		}
	}
	r, err := s.Writer.Backlog()
	requireOK(t, err)
	b, err := s.Source.Backlog()
	requireOK(t, err)
	outstanding := len(s.trace.Changes) - s.confirmed
	if r.Head != s.tip || r.Released != b.Head || b.Records()+r.Stored.Records != uint64(outstanding) ||
		b.PayloadBytes()+r.Stored.PayloadBytes != int64(outstanding*s.average) || outstanding > 7*mixedWidth {
		t.Fatal("divergent queues", outstanding, b, r)
	}
	if outstanding > s.peak {
		s.peak = outstanding
	}
}

func (s *mixedStream) pause(t *testing.T, value bool) {
	t.Helper()
	s.generation++
	if value {
		requireOK(t, s.Source.SetPaused(s.id, s.generation, true))
		requireOK(t, s.Target.SetPaused(s.id, s.generation, true))
	} else {
		requireOK(t, s.Target.SetPaused(s.id, s.generation, false))
		requireOK(t, s.Source.SetPaused(s.id, s.generation, false))
	}
}

// Restart on each failure without replacing the link owner. Even with
// continued intake, the next attempt must cover the identical group.
func (s *mixedStream) exchange(t *testing.T, ctx context.Context, cancel context.CancelFunc, g []Record, fault error) ([]byte, time.Duration, error) {
	t.Helper()
	if len(g) != mixedWidth || s.confirmed+len(g) > len(s.trace.Changes) {
		t.Fatal("regrouped delivery")
	}
	for j, r := range g {
		n := s.confirmed + j
		if r.Stream != s.id || r.Sequence != uint64(n+1) || !bytes.Equal(r.Payload, s.trace.Changes[n]) {
			t.Fatal("changed record", n)
		}
	}
	s.fill(t) // refill while the delivery group is held
	if fault == io.ErrClosedPipe {
		return nil, 0, io.ErrClosedPipe
	}
	start := time.Now()
	if fault == io.ErrShortWrite {
		s.Target.file = &faultFile{journalFile: s.Target.file, failWrite: 2, partial: s.average / 2, err: io.ErrShortWrite}
		_, err := s.Target.ApplyGroup(g)
		return nil, time.Since(start), err
	}
	raw, err := groupPost(s.Target)(ctx, g)
	storage := time.Since(start)
	requireOK(t, err)
	if fault != nil {
		s.proof = bytes.Clone(raw)
	}
	switch fault {
	case io.ErrUnexpectedEOF:
		return nil, storage, io.ErrUnexpectedEOF
	case context.Canceled:
		cancel()
	case ErrPaused:
		s.pause(t, true)
	case ErrPayload:
		raw[len(raw)-1] ^= 1
	default:
		if s.proof != nil && !bytes.Equal(raw, s.proof) {
			t.Fatal("different proof on retry")
		}
		s.proof = nil
	}
	return raw, storage, nil
}

func (s *mixedStream) inspect(t *testing.T, ctx context.Context) FrozenFixture {
	t.Helper()
	if s.confirmed != s.total || s.retry || s.offer != nil || s.proof != nil || s.blocked == 0 || s.peak != 7*mixedWidth || s.generation != 4 {
		t.Fatal("unfinished delivery", s.confirmed, s.blocked, s.peak, s.generation)
	}
	s.pause(t, true)
	s.reopen(t)
	want := FrozenFixture{s.tip, s.generation, sha256.Sum256(s.image)}
	// Both traces would reconstruct the right bytes. Neither describes
	// the ordered writes retained at the independent stop.
	never := func([]byte) error { t.Fatal("accepted incomplete trace"); return nil }
	bad := s.trace
	bad.Changes = bad.Changes[1:]
	requireError(t, s.InspectStopped(ctx, want, bad, never), ErrSequence)
	bad.Changes = append([][]byte(nil), s.trace.Changes...)
	bad.Changes[0] = bytes.Clone(bad.Changes[0])
	bad.Changes[0][7] ^= 1
	requireError(t, s.InspectStopped(ctx, want, bad, never), ErrSequence)
	requireOK(t, s.InspectStopped(ctx, want, s.trace, func(got []byte) error {
		if !bytes.Equal(got, s.image) {
			return ErrReconcile
		}
		return nil
	}))
	return want
}
