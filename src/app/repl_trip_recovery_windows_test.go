//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func tripReturnFixture(t *testing.T) (tripBlockFixture, *tripRun) {
	t.Helper()
	a := newTripBlockFixture(t, 89)
	a.p.ClientDrain = true
	a.save(t)
	r := &tripRun{ctx: context.Background(), review: tripReview{ID: "return", At: time.Now().UTC()},
		dir: filepath.Dir(a.out), plan: a.p, moveSum: a.sum}
	t.Cleanup(r.closeReturnProof)
	return a, r
}

func TestP7ReturnProofLocksAndScope(t *testing.T) {
	a, r := tripReturnFixture(t)
	locks := func() {
		t.Helper()
		for _, path := range []string{a.out, a.base} {
			if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
				f.Close()
				t.Fatal("writable recovery input")
			}
			if err := os.Rename(path, path+".moved"); err == nil {
				t.Fatal("recovery file could be replaced")
			}
		}
	}
	calls := 0
	observe := func(ctx context.Context) error {
		calls++
		locks()
		return ctx.Err()
	}
	if err := r.verifyReturn(a.sum, observe); err != nil {
		t.Fatal(err)
	}
	locks()
	if r.returnProof == nil || r.returnStatus() != nil || r.verifyReturn(a.sum, observe) == nil || calls != 1 {
		t.Fatal("missing or reusable proof")
	}
	for _, edit := range []func(*tripRun){
		func(x *tripRun) { x.review.ID += "2" },
		func(x *tripRun) { x.review.Decisions = []string{"return-restart"} },
		func(x *tripRun) { x.plan.ServerIP = "192.0.2.10" },
		func(x *tripRun) { x.dir = filepath.Join(x.dir, "different") },
		func(x *tripRun) { x.moveSum = strings.Repeat("0", 64) },
		func(x *tripRun) { x.confirmation = &tripConfirmation{} },
		func(x *tripRun) { x.early = &tripEarlyProof{} },
		func(x *tripRun) { x.returnProof.end = time.Now().Add(time.Hour) },
		func(x *tripRun) { x.returnProof.start = x.review.At.Add(-time.Hour) },
	} {
		x, p := *r, *r.returnProof
		x.returnProof = &p
		edit(&x)
		if x.returnStatus() == nil {
			t.Fatal("accepted changed recovery scope")
		}
	}
	r.returnProof.locked.archive.file.Close()
	if r.returnStatus() == nil || r.service() == nil {
		t.Fatal("lost lock accepted")
	}
	r.closeReturnProof()
	if r.returnProof != nil {
		t.Fatal("retained closed proof")
	}
	if err := os.Rename(a.out, a.out+".released"); err != nil {
		t.Fatal(err)
	}
}

func TestP7ReturnProofStopsBeforeDrain(t *testing.T) {
	a, r := tripReturnFixture(t)
	observed := errors.New("online copy failed")
	if err := r.verifyReturn(a.sum, func(context.Context) error { return observed }); !errors.Is(err, observed) || r.returnProof != nil {
		t.Fatal("monitor error ignored", err)
	}
	unexpected := func(context.Context) error {
		t.Fatal("started the monitor with invalid inputs")
		return nil
	}
	r.review.At = time.Now().Add(-7 * time.Hour)
	if r.verifyReturn(a.sum, unexpected) == nil {
		t.Fatal("stale review")
	}
	r.review.At = time.Now().UTC()
	r.plan.ClientDrain = false
	if r.verifyReturn(a.sum, unexpected) == nil {
		t.Fatal("changed mode")
	}
	r.plan.ClientDrain = true
	if r.verifyReturn(strings.Repeat("0", 64), unexpected) == nil {
		t.Fatal("mismatched recovery digest")
	}
	// Damage the sealed copy, then make sure the observer is cancelled
	// and joined before returning the failure. No proof may survive.
	if err := os.Chmod(a.out, 0600); err != nil {
		t.Fatal(err)
	}
	tripBlockFile(t, a.out, []byte("bad archive"))
	if err := os.Chmod(a.out, 0400); err != nil {
		t.Fatal(err)
	}
	joined := false
	err := r.verifyReturn(a.sum, func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			joined = true
			return ctx.Err()
		case <-time.After(15 * time.Second):
			return errors.New("observer did not stop")
		}
	})
	if err == nil || !joined || r.returnProof != nil {
		t.Fatal("did not stop on corrupt recovery", err, joined)
	}
}

func TestP7ClosedObservationsExpire(t *testing.T) {
	now := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := tripPortDeadline(ctx, now, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{{}, now.Add(time.Second), now.Add(-6 * time.Second)} {
		if tripPortDeadline(ctx, at, now) == nil {
			t.Fatal("missing, future or stale observation")
		}
	}
	cancel()
	if !errors.Is(tripPortDeadline(ctx, now, now), context.Canceled) {
		t.Fatal("cancelled check accepted")
	}
}
