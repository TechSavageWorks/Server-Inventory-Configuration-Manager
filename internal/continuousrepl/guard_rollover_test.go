package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"math"
	"os"
	"testing"
)

func (x *guardFixture) openSegment(t *testing.T, at GuardCursor) {
	t.Helper()
	g, err := OpenGuardSegment(x.remote, x.signer, at)
	requireOK(t, err)
	keep(t, g)
	x.log = g
	x.guard, err = GuardFiles(x.authority, g, x.signer.Public().(ed25519.PublicKey))
	requireOK(t, err)
}

func (x *guardFixture) roll(t *testing.T, at GuardCursor, s FileSet) GuardCursor {
	t.Helper()
	requireOK(t, x.log.Close())
	next, err := RollGuardLog(x.remote, x.signer, at, x.authority, s)
	requireOK(t, err)
	if next.Segment != at.Segment+1 || next.Point.Index != 2 || next.Point.Digest == at.Point.Digest || next.Point.Digest == [32]byte{} {
		t.Fatal("invalid starting cursor", next)
	}
	// Recover a lost acknowledgement before granting any further work.
	again, err := RollGuardLog(x.remote, x.signer, at, x.authority, s)
	requireOK(t, err)
	if next != again {
		t.Fatal("retry forked the history")
	}
	_, err = OpenGuardSegment(x.remote, x.signer, at)
	requireError(t, err, ErrWriterPin)
	x.openSegment(t, next)
	if x.point(t, 2) != next.Point {
		t.Fatal("different starting cursor")
	}
	return next
}

func TestGuardRollover(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	first := GuardCursor{0, x.point(t, 2)}
	// A supervisor must close the old handle first.
	_, err := RollGuardLog(x.remote, x.signer, first, x.authority, x.first)
	requireError(t, err, ErrWriterPin)
	old := x.guard
	child := x.roll(t, first, x.first)
	_, err = OpenGuardLog(x.remote, x.signer, first.Point)
	requireError(t, err, ErrWriterPin)
	check := matchFiles(x.first.views(x.first.images[1]))
	p := x.original
	requireOK(t, x.guard.Inspect(x.first, p.q, p.d, check))
	op := [16]byte{2}
	requireError(t, old.Reserve(x.first, op), os.ErrClosed)
	ctx := context.Background()
	_, changes, stop := sampleFiles(t)
	want, err := x.first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	next, err := x.guard.CaptureFiles(ctx, x.first, op, func(_ context.Context, record func(FileChange) error) (FileStop, []byte, error) {
		for _, c := range changes {
			requireOK(t, record(c))
		}
		return stop, ed25519.Sign(x.writer, want.SigningBytes()), nil
	})
	requireOK(t, err)
	q := filePairs(t, t.TempDir(), next, true)
	requireOK(t, x.guard.Stage(ctx, next, q.q, q.d))
	requireOK(t, x.guard.Publish(next, q.q, q.d, matchFiles(stop.Files)))
	tip := GuardCursor{1, x.point(t, 5)}
	requireOK(t, x.log.Close())
	// Only the new independently measured state can be carried forward.
	for _, v := range []struct {
		at GuardCursor
		s  FileSet
	}{{first, x.first}, {child, x.first}, {child, next}, {tip, x.first}} {
		_, err = RollGuardLog(x.remote, x.signer, v.at, x.authority, v.s)
		requireError(t, err, ErrWriterPin)
	}
	x.openSegment(t, child)
	if x.point(t, 5) != tip.Point {
		t.Fatal("lost suffix")
	}
	grandchild := x.roll(t, tip, next)
	requireOK(t, x.guard.Inspect(next, q.q, q.d, matchFiles(stop.Files)))
	requireError(t, x.guard.Inspect(x.first, p.q, p.d, check), ErrWriterPin)
	requireOK(t, x.log.Close())
	for _, v := range []GuardCursor{first, child, tip, {1, grandchild.Point}, {2, child.Point}, {2, tip.Point}, {3, grandchild.Point}} {
		_, err = OpenGuardSegment(x.remote, x.signer, v)
		requireError(t, err, ErrWriterPin)
	}
	x.openSegment(t, grandchild)
	requireOK(t, x.guard.Reserve(next, [16]byte{3}))
	requireError(t, x.guard.Reserve(next, [16]byte{3}), ErrWriterPin)
	x.point(t, 3)
}

func TestGuardRolloverRefusals(t *testing.T) {
	for _, mode := range []string{"initial", "wrong-tip", "overflow", "orphan", "wrong-key", "reserved", "pending", "prepared", "local-disagrees", "local-closed"} {
		t.Run(mode, func(t *testing.T) {
			x := makeGuard(t)
			if mode != "initial" {
				x.publishFirst(t)
			}
			s := x.first
			key := x.signer
			op := [16]byte{2}
			switch mode {
			case "reserved", "prepared":
				requireOK(t, x.guard.Reserve(s, op))
				if mode == "prepared" {
					_, changes, stop := sampleFiles(t)
					v, e := s.Replace(context.Background(), op, changes, stop)
					requireOK(t, e)
					requireOK(t, x.guard.Prepare(v, ed25519.Sign(x.writer, v.SigningBytes())))
					s = v
				}
			case "pending":
				_, e := x.guard.CaptureFiles(context.Background(), s, op, func(context.Context, func(FileChange) error) (FileStop, []byte, error) {
					return FileStop{}, nil, ErrReconcile
				})
				requireError(t, e, ErrReconcile)
			case "wrong-key":
				key = x.writer
			case "local-disagrees":
				requireOK(t, x.authority.Reserve(s, op))
			case "local-closed":
				requireOK(t, x.authority.Close())
			case "orphan":
				requireOK(t, os.WriteFile(guardPath(x.remote, 1), []byte("keep"), 0600))
			}
			p, err := x.log.Point()
			requireOK(t, err)
			at := GuardCursor{0, p}
			if mode == "wrong-tip" {
				at.Point.Digest[0]++
			}
			if mode == "overflow" {
				at.Segment = math.MaxUint64
			}
			requireOK(t, x.log.Close())
			before := guardContents(t, x.remote, 0)
			got, err := RollGuardLog(x.remote, key, at, x.authority, s)
			requireError(t, err, ErrWriterPin)
			if got != (GuardCursor{}) || !bytes.Equal(before, guardContents(t, x.remote, 0)) {
				t.Fatal("changed old log")
			}
			if mode == "orphan" {
				if string(guardContents(t, x.remote, 1)) != "keep" {
					t.Fatal("overwrote orphan")
				}
				_, err = OpenGuardSegment(x.remote, key, at)
				requireError(t, err, ErrWriterPin)
			} else {
				requireOK(t, guardAbsent(guardPath(x.remote, 1)))
			}
		})
	}
}

func guardContents(t *testing.T, dir string, n uint64) []byte {
	t.Helper()
	b, err := os.ReadFile(guardPath(dir, n))
	requireOK(t, err)
	return b
}

func TestGuardRolloverConcurrent(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	first := GuardCursor{0, x.point(t, 2)}
	requireOK(t, x.log.Close())
	type result struct {
		at  GuardCursor
		err error
	}
	const count = 12
	done := make(chan result, count)
	start := make(chan struct{})
	for i := 0; i < count; i++ {
		go func() {
			<-start
			got, err := RollGuardLog(x.remote, x.signer, first, x.authority, x.first)
			done <- result{got, err}
		}()
	}
	close(start)
	var owner GuardCursor
	for i := 0; i < count; i++ {
		r := <-done
		if r.err == nil {
			if r.at.Segment != 1 || owner != (GuardCursor{}) && r.at != owner {
				t.Error("conflicting handoff")
			}
			owner = r.at
		} else if !errors.Is(r.err, ErrWriterPin) || r.at != (GuardCursor{}) {
			t.Error("bad refusal", r)
		}
	}
	if owner == (GuardCursor{}) {
		t.Fatal("no owner")
	}
	x.openSegment(t, owner)
	for i := 0; i < count; i++ {
		go func(i int) { done <- result{err: x.guard.Reserve(x.first, [16]byte{byte(2 + i)})} }(i)
	}
	grants := 0
	for i := 0; i < count; i++ {
		if r := <-done; r.err == nil {
			grants++
		} else {
			requireError(t, r.err, ErrWriterPin)
		}
	}
	if grants != 1 {
		t.Fatal("writer grants", grants)
	}
	x.point(t, 3)
}
