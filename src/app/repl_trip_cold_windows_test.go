//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestP7ColdCopyScope(t *testing.T) {
	a, _, _ := tripBoundIndex(t, 40)
	run := tripRun{plan: a.p}
	if !run.freshClientDrain() {
		t.Fatal("fresh rehearsal")
	}
	for i, change := range []func(*tripRun){
		func(r *tripRun) { r.plan.ClientDrain = false },
		func(r *tripRun) { r.plan.FallbackBase, r.plan.FallbackBaseSHA = "", "" },
		func(r *tripRun) { r.plan.ConfirmedReturn = "earlier" },
		func(r *tripRun) { r.plan.Retirement = "earlier" },
		func(r *tripRun) { r.plan.ReconciledOperation = "earlier" },
		func(r *tripRun) { r.plan.ReconciledDigest = "earlier" },
		func(r *tripRun) { r.plan.ClosedHistory = "earlier" },
		func(r *tripRun) { r.plan.StoppedHistory = "earlier" },
		func(r *tripRun) { r.plan.StoppedProof = "earlier" },
		func(r *tripRun) { r.confirmation = new(tripConfirmation) },
		func(r *tripRun) { r.observedReturn = new(tripReview) },
	} {
		r := tripRun{plan: a.p}
		change(&r)
		if r.freshClientDrain() {
			t.Fatal("unrelated path", i)
		}
	}
}

func TestP7ColdCopyPairDrift(t *testing.T) {
	h := tripHost{SourcePath: "first", TargetPath: "second", Observer: tripObserver{State: "Off"}}
	h.Pair.Original = accessNode{VM: "a", Disk: "one", Power: "Off"}
	h.Pair.Replacement = accessNode{VM: "b", Disk: "two", Power: "Off"}
	if !tripSameColdPair(h, h) {
		t.Fatal("stable pair")
	}
	for i, change := range []func(*tripHost){
		func(p *tripHost) { p.SourcePath = "other" },
		func(p *tripHost) { p.TargetPath = "other" },
		func(p *tripHost) { p.Pair.Original.Disk = "other" },
		func(p *tripHost) { p.Pair.Replacement.Adapter = "other" },
		func(p *tripHost) { p.Pair.Original.Rules = []string{"other"} },
		func(p *tripHost) { p.Observer.ID = "other" },
		func(p *tripHost) { p.Pair.Original.Power = "Running" },
		func(p *tripHost) { p.Pair.Replacement.Power = "Running" },
		func(p *tripHost) { p.Observer.State = "Running" },
	} {
		v := h
		change(&v)
		if tripSameColdPair(h, v) || (i >= 6 && tripSameColdPair(v, v)) {
			t.Fatal("unsafe pair", i)
		}
	}
}

// Neither side can finish before the other starts. Use real independent
// recovery bytes and the same exclusive handles as the foreground move.
func TestP7ColdCopyWhileInspecting(t *testing.T) {
	a, index, pin := tripBoundIndex(t, 93)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	inspecting, saved := make(chan struct{}), make(chan struct{})
	got, err := tripSaveWithInspection(ctx, pin, func() error {
		close(inspecting)
		select {
		case <-saved:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, func(c context.Context) (string, error) {
		defer close(saved)
		select {
		case <-inspecting:
			return a.p.saveForBoot(c, a.src, a.out, index, pin)
		case <-c.Done():
			return "", c.Err()
		}
	})
	if err != nil || got != a.sum || pin.check() != nil || !index.pin.verified || pin.recheck(ctx) != nil {
		t.Fatal("overlapped recovery", got, err)
	}
	tripFixtureLocks(t, a)
	attempt := func() error { t.Error("second inspection"); return nil }
	save := func(context.Context) (string, error) { t.Error("second save"); return "", nil }
	if _, err = tripSaveWithInspection(ctx, pin, attempt, save); !errors.Is(err, errTripDelta) {
		t.Fatal("pin reuse")
	}
	tripFixtureLocks(t, a)
}

func TestP7ColdCopyWaitsForDetachAndSave(t *testing.T) {
	badDisk := errors.New("disk mismatch")
	badArchive := errors.New("archive error")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	joined := false
	got, err := tripSaveWithInspection(ctx, new(tripBootPin), func() error {
		return badDisk
	}, func(c context.Context) (string, error) {
		<-c.Done()
		joined = true
		return "", c.Err()
	})
	if got != "" || !errors.Is(err, badDisk) || !errors.Is(err, context.Canceled) || !joined || ctx.Err() != nil {
		t.Fatal("failed comparison did not cancel and join the save", got, err)
	}
	detached := false
	failed := make(chan struct{})
	got, err = tripSaveWithInspection(ctx, new(tripBootPin), func() error {
		select {
		case <-failed:
			detached = true
			return badDisk
		case <-ctx.Done():
			return ctx.Err()
		}
	}, func(context.Context) (string, error) {
		close(failed)
		return "unconfirmed", badArchive
	})
	if got != "" || !errors.Is(err, badArchive) || !errors.Is(err, badDisk) || !detached {
		t.Fatal("lost an error or returned before detach", got, err)
	}
	cancel()
	got, err = tripSaveWithInspection(ctx, new(tripBootPin), func() error {
		t.Fatal("inspection after cancellation")
		return nil
	}, func(context.Context) (string, error) {
		t.Error("save after cancellation")
		return "", nil
	})
	if got != "" || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled run")
	}
}

func TestP7ColdCopyDiscardsLateResult(t *testing.T) {
	for _, mode := range []string{"mismatch", "cancel", "wrong digest"} {
		t.Run(mode, func(t *testing.T) {
			a, index, pin := tripBoundIndex(t, 80)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			saved := make(chan struct{})
			got, err := tripSaveWithInspection(ctx, pin, func() error {
				select {
				case <-saved:
				case <-ctx.Done():
					return ctx.Err()
				}
				switch mode {
				case "cancel":
					cancel()
				case "mismatch":
					first := tripCold{Database: []rvObject{{Content: a.sum}}}
					second := tripCold{Database: []rvObject{{Content: a.p.FallbackBaseSHA}}}
					return new(tripRun).equalCold("move", tripData{}, first, second)
				}
				return nil
			}, func(c context.Context) (string, error) {
				defer close(saved)
				sum, e := a.p.saveForBoot(c, a.src, a.out, index, pin)
				if mode == "wrong digest" {
					sum = ""
				}
				return sum, e
			})
			if err == nil || got != "" || pin.src != nil || pin.locked != nil || !index.pin.verified {
				t.Fatal("accepted or retained a late proof", got, err)
			}
			for _, path := range []string{a.base, a.src, a.out} {
				if err := os.Rename(path, path+".held"); err != nil {
					t.Fatal("leaked lock", err)
				}
			}
		})
	}
}
