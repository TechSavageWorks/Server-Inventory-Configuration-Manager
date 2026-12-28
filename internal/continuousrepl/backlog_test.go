package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
)

func TestBacklogCapacityAndReceipts(t *testing.T) {
	const small, large = 29, 871
	const capacity = small + large + 2*frameHeader
	dir := t.TempDir()
	image := bytes.Repeat([]byte{0x4b}, 32)
	id := measured(t, 4321, image)
	q := newBuffered(t, dir, id, capacity, capacity)
	dst, err := CreateTarget(dir, id, 2*capacity)
	requireOK(t, err)
	keep(t, dst)
	head := id.Boundary()
	check := func(in, out uint64, payload int64, paused bool, gen uint64) SourceBacklog {
		t.Helper()
		s, err := q.Backlog()
		requireOK(t, err)
		if s.Head != head || s.Paused != paused || s.PauseGeneration != gen || s.Records() != in+out ||
			s.Capture.Records != in || s.Delivery.Records != out || s.PayloadBytes() != payload ||
			s.Capture.CapacityBytes != capacity || s.Delivery.CapacityBytes != capacity ||
			s.Capture.StoredBytes+s.Delivery.StoredBytes != payload+int64(in+out)*frameHeader {
			t.Fatalf("unexpected source backlog %+v", s)
		}
		return s
	}
	check(0, 0, 0, false, 0)
	add := func(size int) { head = produce(t, q, head, bytes.Repeat([]byte{byte(head.Cursor)}, size)) }
	add(small)
	add(large)
	check(2, 0, small+large, false, 0)
	requireOK(t, q.CatchUp())
	check(0, 2, small+large, false, 0)
	proof, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	requireOK(t, q.SetPaused(id, 1, true))
	add(large)
	add(small)
	full := check(2, 2, 2*(small+large), true, 1)
	if full.Capture.StoredBytes != capacity || full.Delivery.StoredBytes != capacity {
		t.Fatal("rings should be full")
	}
	_, err = q.Capture(head, 1, func() ([]byte, error) { t.Fatal("full input consumed another payload"); return nil, nil })
	requireError(t, err, ErrInputFull)
	requireError(t, q.CatchUp(), ErrFull)
	ctx := context.Background()
	_, err = q.Drain(ctx, func(context.Context, Record) ([]byte, error) { t.Fatal("paused delivery"); return nil, nil })
	requireError(t, err, ErrPaused)
	requireOK(t, q.Close())
	_, err = q.Backlog()
	requireError(t, err, os.ErrClosed)
	q = resumeBuffered(t, dir, id)
	if check(2, 2, 2*(small+large), true, 1) != full {
		t.Fatal("paused backlog changed on reopen")
	}
	requireOK(t, q.SetPaused(id, 2, false))
	first, err := q.Next()
	requireOK(t, err)
	lost := apply(t, dst, first)
	before := check(2, 2, 2*(small+large), false, 2)
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, id)
	if check(2, 2, 2*(small+large), false, 2) != before {
		t.Fatal("unconfirmed work reclaimed")
	}
	retry, err := q.Next()
	requireOK(t, err)
	if a := apply(t, dst, retry); a != lost {
		t.Fatal("changed duplicate receipt")
	}
	requireOK(t, q.Acknowledge(lost))
	still := check(2, 1, small+2*large, false, 2)
	if still.Delivery.PayloadBytes != large || still.Capture.StoredBytes != capacity {
		t.Fatal("wrong split")
	}
	// A short free region does not allow skipping the next, larger input.
	requireError(t, q.CatchUp(), ErrFull)
	if check(2, 1, small+2*large, false, 2) != still {
		t.Fatal("bypassed oldest input")
	}
	count, err := q.Drain(ctx, func(_ context.Context, r Record) ([]byte, error) {
		return apply(t, dst, r).MarshalBinary()
	})
	requireOK(t, err)
	if count != 3 {
		t.Fatal("wrong number of remaining receipts")
	}
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, id)
	check(0, 0, 0, false, 2)
}

func TestBacklogUncertainHandoff(t *testing.T) {
	dir := t.TempDir()
	b := newBuffered(t, dir, testID, 80, 80)
	head := produce(t, b, testID.Boundary(), []byte("one"))
	head = produce(t, b, head, []byte("two"))
	b.input.file = &faultFile{journalFile: b.input.file, err: syscall.ENOSPC, failWrite: 1}
	requireError(t, b.CatchUp(), syscall.ENOSPC)
	if s, err := b.Backlog(); !errors.Is(err, syscall.ENOSPC) || s != (SourceBacklog{}) {
		t.Fatal("published an ambiguous backlog while both rings hold the same prefix")
	}
	requireOK(t, b.Close())
	b = resumeBuffered(t, dir, testID)
	s, err := b.Backlog()
	requireOK(t, err)
	if s.Head != head || s.Records() != 2 || s.PayloadBytes() != 6 || s.Capture.StoredBytes != 0 || s.Delivery.StoredBytes != 78 {
		t.Fatal("overlap survived restart")
	}
}

func TestBacklogConcurrentCapture(t *testing.T) {
	const count = 48
	const size = 47
	const capacity = 3*(size+frameHeader) + 1
	dir := t.TempDir()
	q := newBuffered(t, dir, testID, capacity, capacity)
	dst, err := CreateTarget(dir, testID, count*(size+frameHeader))
	requireOK(t, err)
	keep(t, dst)
	requireOK(t, q.ConfirmSeed(installEmpty(t, dst)))
	// Sample across wraps and during delivery, from another goroutine.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var cursor uint64
		for {
			select {
			case <-stop:
				return
			default:
			}
			s, err := q.Backlog()
			if err != nil || s.Head.Cursor < cursor || s.Head.Cursor-testID.Seed.Cursor < s.Records() ||
				s.Records() > 6 || s.PayloadBytes() != int64(s.Records())*size ||
				s.Capture.StoredBytes != int64(s.Capture.Records)*(size+frameHeader) ||
				s.Delivery.StoredBytes != int64(s.Delivery.Records)*(size+frameHeader) {
				t.Errorf("inconsistent concurrent snapshot %+v, %v", s, err)
				return
			}
			cursor = s.Head.Cursor
			runtime.Gosched()
		}
	}()
	defer func() { close(stop); <-done }()
	head := testID.Boundary()
	for batch := 0; batch < count/6; batch++ {
		for i := 0; i < 6; i++ {
			head = produce(t, q, head, bytes.Repeat([]byte{byte(head.Cursor)}, size))
			if i == 2 {
				requireOK(t, q.CatchUp())
			}
		}
		n, err := q.Drain(context.Background(), func(_ context.Context, r Record) ([]byte, error) {
			s, err := q.Backlog()
			requireOK(t, err)
			if s.Records() != head.Cursor-testID.Seed.Cursor-r.Sequence+1 {
				t.Fatal("in-flight record missing")
			}
			return apply(t, dst, r).MarshalBinary()
		})
		requireOK(t, err)
		if n != 6 {
			t.Fatal("incomplete batch")
		}
	}
}
