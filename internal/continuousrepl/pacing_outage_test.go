package continuousrepl

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"
)

// Keep a backlog through every outage. Each call after the first must
// confirm exactly the previous interrupted group before the next hold.
// Both rings wrap at non-frame boundaries. Capture continues while the
// reply is outstanding, even when delivery is paused.
func TestPacedRollingOutages(t *testing.T) {
	const (
		width      = 7
		rounds     = 8
		groupBytes = width * 5
		stored     = width * (frameHeader + 5)
		rate       = 14000
	)
	dir := t.TempDir()
	id, _ := selectorIDs(t)
	q := newBuffered(t, dir, id, stored+3, 2*stored+11)
	dst, err := CreateTarget(dir, id, (rounds+2)*stored)
	requireOK(t, err)
	keep(t, dst)
	seed, err := dst.InstallSeed(id, bytes.NewBufferString("0000"))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(seed))
	tip := groupChanges(t, q, id.Boundary(), 2*width)
	var attempted, confirmed, generation uint64
	var held []Record
	var proof []byte
	account := func(s DrainStats) {
		t.Helper()
		if s.Waiting < time.Duration(s.AttemptedBytes)*time.Second/rate || s.Elapsed < s.Waiting {
			t.Fatalf("unmetered attempt: %+v", s)
		}
		attempted += s.AttemptedBytes
		confirmed += s.ConfirmedBytes
	}
	reopen := func() {
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		q = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
	}
	resume := func() {
		generation++
		requireOK(t, dst.SetPaused(id, generation, false))
		requireOK(t, q.SetPaused(id, generation, false))
	}
	replay := func(ctx context.Context, group []Record) ([]byte, error) {
		t.Helper()
		if len(group) != width || len(held) != width {
			t.Fatal("changed group size")
		}
		for i, r := range group {
			if r.Sequence != held[i].Sequence || r.Digest != held[i].Digest || !bytes.Equal(r.Payload, held[i].Payload) {
				t.Fatal("retry merged, split or rewrote the held records")
			}
		}
		raw, e := groupPost(dst)(ctx, group)
		requireOK(t, e)
		if proof != nil && !bytes.Equal(raw, proof) {
			t.Fatal("changed cumulative receipt")
		}
		held, proof = nil, nil
		return raw, nil
	}
	roundTrip := func(round int) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		mode := round % 4
		var calls int
		s, err := q.DrainGroupsPaced(ctx, rate, func(ctx context.Context, group []Record) ([]byte, error) {
			calls++
			if held != nil {
				return replay(ctx, group)
			}
			if len(group) != width || group[0].Sequence != uint64(round*width+1) {
				t.Fatal("unexpected group at interruption")
			}
			held = group
			if mode != 0 {
				raw, e := groupPost(dst)(ctx, group)
				requireOK(t, e)
				proof = bytes.Clone(raw)
			}
			generation++
			requireOK(t, q.SetPaused(id, generation, true))
			requireOK(t, dst.SetPaused(id, generation, true))
			tip = groupChanges(t, q, tip, width)
			_, e := q.Capture(tip, 5, func() ([]byte, error) { t.Fatal("read past full ring"); return nil, nil })
			requireError(t, e, ErrInputFull)
			checkGroupBacklog(t, q, tip, 2*width, width, generation)
			switch mode {
			case 0:
				return nil, io.ErrClosedPipe // before target apply
			case 1:
				return nil, io.ErrUnexpectedEOF // applied, reply lost
			case 2:
				cancel()
			case 3:
				resume() // the old reply arrives after both commands
			}
			return proof, nil
		})
		requireError(t, err, []error{io.ErrClosedPipe, io.ErrUnexpectedEOF, context.Canceled, ErrPaused}[mode])
		expected := uint64(1)
		if round > 0 {
			expected = 2
		}
		if uint64(calls) != expected || s.InitialBacklog != (expected+1)*width || s.FinalBacklog != 3*width ||
			s.AttemptedBytes != expected*groupBytes || s.ConfirmedBytes != (expected-1)*groupBytes || s.ConfirmedRecords != (expected-1)*width {
			t.Fatalf("outage %d: %+v", round, s)
		}
		account(s)
		reopen()
		checkGroupBacklog(t, q, tip, 2*width, width, generation)
		p, e := dst.Progress()
		requireOK(t, e)
		applied := uint64(round * width)
		if proof != nil {
			applied += width
		}
		if p.Pending || p.Applied != applied || p.PauseGeneration != generation || p.Paused != (generation%2 != 0) {
			t.Fatal(p)
		}
		if p.Paused {
			paused, e := q.DrainGroupsPaced(context.Background(), rate, func(context.Context, []Record) ([]byte, error) { t.Fatal("sent while paused"); return nil, nil })
			requireError(t, e, ErrPaused)
			if paused.FinalBacklog != 3*width || paused.Waiting != 0 || paused.AttemptedBytes != 0 {
				t.Fatal(paused)
			}
			resume()
		}
	}
	for round := 0; round < rounds; round++ {
		roundTrip(round)
	}
	s, err := q.DrainGroupsPaced(context.Background(), rate, func(ctx context.Context, g []Record) ([]byte, error) {
		if held != nil {
			return replay(ctx, g)
		}
		return groupPost(dst)(ctx, g)
	})
	requireOK(t, err)
	account(s)
	if held != nil || s.InitialBacklog != 3*width || s.FinalBacklog != 0 || s.ConfirmedRecords != 3*width ||
		attempted != (2*rounds+2)*groupBytes || confirmed != (rounds+2)*groupBytes || generation != 2*rounds {
		t.Fatalf("attempted %d confirmed %d generation %d: %+v", attempted, confirmed, generation, s)
	}
	reopen()
	checkGroupBacklog(t, q, tip, 0, 0, generation)
	verifyGroupImage(t, dst, tip)
	// Exhaustion after exactly one durable copy of every record.
	p, err := dst.Progress()
	requireOK(t, err)
	if p.StoredBytes != p.CapacityBytes || p.Applied != (rounds+2)*width {
		t.Fatal(p)
	}
}
