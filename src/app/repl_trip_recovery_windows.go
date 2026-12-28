//go:build windows

package main

import (
	"context"
	"errors"
	"path/filepath"
	"time"
)

// This is a new, complete reconstruction after takeover. Only the immutable
// recovery files can be checked early. Neither server disk is covered by it.
// Keep both handles until the original's startup has been confirmed.
type tripReturnProof struct {
	plan            tripPlan
	run, scope, sum string
	locked          *tripProof
	start, end      time.Time
}

func (t *tripRun) returnStatus() error {
	p := t.returnProof
	if p == nil {
		return nil
	}
	now := time.Now()
	if !t.clientOverlap() || t.warm != nil || t.early != nil || t.observedReturn != nil ||
		p.run == "" || p.run != t.review.ID || p.scope != nativeHash(t.review) || p.plan != t.plan ||
		p.sum != t.moveSum || !recoveryDigest(p.sum) || t.review.At.IsZero() || p.start.Before(t.review.At) ||
		p.end.Before(p.start) || now.Before(p.end) || now.Sub(t.review.At) > 6*time.Hour ||
		p.locked == nil || p.locked.base == nil || p.locked.archive == nil ||
		p.locked.base.path != p.plan.FallbackBase || p.locked.archive.path != filepath.Join(t.dir, p.plan.fallbackName()) {
		return errTripDelta
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	return p.locked.valid()
}

// Fail either reader promptly and join both before asking clients to drain.
// The monitor can observe the online copy, never start or replay one.
func (t *tripRun) verifyReturn(sum string, observe func(context.Context) error) error {
	if !t.clientOverlap() || t.returnProof != nil || t.warm != nil || t.early != nil || t.observedReturn != nil ||
		t.review.ID == "" || t.dir == "" || !recoveryDigest(sum) || sum != t.moveSum || observe == nil ||
		t.review.At.IsZero() || time.Since(t.review.At) < 0 || time.Since(t.review.At) > 6*time.Hour {
		return errTripDelta
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	p := &tripReturnProof{plan: t.plan, run: t.review.ID, scope: nativeHash(t.review), sum: sum, start: time.Now().UTC()}
	locked, err := p.plan.lockRecovery(filepath.Join(t.dir, p.plan.fallbackName()))
	if err != nil {
		return err
	}
	p.locked = locked
	ctx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		e := p.plan.verifyLocked(ctx, locked, sum, nil)
		p.end = time.Now().UTC()
		if e != nil {
			cancel()
		}
		done <- e
	}()
	err = observe(ctx)
	if err != nil {
		cancel()
	}
	if err = errors.Join(<-done, err, t.ctx.Err()); err != nil {
		locked.close()
		return err
	}
	t.returnProof = p
	if err = t.returnStatus(); err != nil {
		t.closeReturnProof()
	}
	return err
}

func (t *tripRun) closeReturnProof() {
	if p := t.returnProof; p != nil {
		t.returnProof = nil
		p.locked.close()
		p.locked = nil
	}
}
