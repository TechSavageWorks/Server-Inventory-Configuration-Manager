//go:build windows

package main

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"time"
)

// The three original handles stay open without write or delete sharing
// from cold verification until the return proof is consumed. There is no
// reuse across commands or re-open on failure. Only the reviewed private
// client workload uses this path.
type tripBootPin struct {
	plan                    tripPlan
	run, scope, sum, packed string
	src                     *tripStableDisk
	locked                  *tripProof
}

func (p *tripBootPin) close() {
	if p.src != nil {
		p.src.file.Close()
		p.src = nil
	}
	if p.locked != nil {
		p.locked.close()
		p.locked = nil
	}
}

func tripReread(ctx context.Context, d *tripStableDisk) (string, error) {
	if err := d.valid(); err != nil {
		return "", err
	}
	sum, err := tripStream(ctx, io.NewSectionReader(d.file, 0, d.size), d.size, nil)
	if err != nil {
		return "", err
	}
	return sum, d.valid()
}

func (p *tripBootPin) check() error {
	if p == nil || p.src == nil || p.locked == nil || p.locked.archive == nil || p.locked.base == nil ||
		p.locked.base.path != p.plan.FallbackBase || p.run == "" || !p.plan.ClientDrain || !p.plan.delta() ||
		!recoveryDigest(p.sum) || !recoveryDigest(p.scope) || !recoveryDigest(p.packed) {
		return errTripDelta
	}
	if e := p.src.valid(); e != nil {
		return e
	}
	return p.locked.valid()
}

// Decode every byte independently after close and flush, including the
// complete base digest. Record the compressed bytes under the same lock.
func (p *tripBootPin) receive(ctx context.Context, plan tripPlan, src *tripStableDisk, path, want string) error {
	if p.src != nil || p.locked != nil || src == nil || plan != p.plan || !plan.ClientDrain || !plan.delta() || !recoveryDigest(want) || p.run == "" || !recoveryDigest(p.scope) {
		return errTripDelta
	}
	proof, e := plan.lockRecovery(path)
	if e != nil {
		return e
	}
	var packed string
	e = plan.verifyLocked(ctx, proof, want, func(ch context.Context) error {
		value, err := tripReread(ch, proof.archive)
		if err == nil {
			packed = value
		}
		return err
	})
	if e == nil {
		e = src.valid()
	}
	if e == nil {
		e = ctx.Err()
	}
	if e != nil {
		proof.close()
		return e
	}
	p.src, p.locked, p.sum, p.packed = src, proof, want, packed
	return nil
}

func (t *tripRun) pinStatus() error {
	if t.warm == nil {
		return nil
	}
	p := t.warm
	if p.run != t.review.ID || p.scope != nativeHash(t.review) || p.plan != t.plan || p.sum != t.moveSum || t.confirmation != nil || t.early != nil {
		return errTripDelta
	}
	return p.check()
}

// The first full reconstruction has already succeeded under the same
// three handles. Do not start the extra sequential read while the paired
// service is still proving ownership and performing the single-use probes.
func (t *tripRun) startAfterTest(tag, source, binding string, current applicationProof, now time.Time) error {
	var proof applicationProof
	var ports []tripObservation
	if tag != "move" || !current.ready(binding, now) || current.At.Before(t.review.At) || !applicationPassedWords(current) || current.Verdict != current.verdictFor() ||
		tripReadEvent(t.dir, t.review, "move-application", &proof) != nil || proof != current ||
		tripReadEvent(t.dir, t.review, "move-test-ports", &ports) != nil || len(ports) != 2 || !tripPorts(ports[0], ports[1], t.plan, "test") {
		return errAccessDrift
	}
	return t.startAfterClosed(tag, source)
}

// The same handles remain pinned from independent reconstruction until
// takeover. No reread, admission or client request follows a failed probe.
func (t *tripRun) startAfterClosed(tag, source string) error {
	if tag != "move" || t.plan.TestIP == "" || t.plan.ObserverIP == "" || t.plan.TestIP == t.plan.ObserverIP || !t.plan.ClientDrain || t.early != nil || t.warm == nil || source == "" || t.warm.src == nil || source != t.warm.src.path {
		return errTripDelta
	}
	var ports []tripObservation
	if e := tripReadEvent(t.dir, t.review, "move-closed-ports", &ports); e != nil {
		return e
	}
	if len(ports) != 2 || !tripPorts(ports[0], ports[1], t.plan, "closed") {
		return errAccessDrift
	}
	return t.beginAfterBoot(source)
}

func (t *tripRun) beginAfterBoot(source string) error {
	if !t.plan.ClientDrain || t.warm == nil || t.early != nil || t.confirmation != nil {
		return errTripDelta
	}
	if e := t.pinStatus(); e != nil {
		return e
	}
	if e := t.ctx.Err(); e != nil {
		return e
	}
	p := t.warm
	if p.src.path != source || p.locked.archive.path != filepath.Join(t.dir, t.plan.fallbackName()) {
		return errTripDelta
	}
	started := time.Now().UTC()
	if started.Before(t.review.At) || started.Sub(t.review.At) > 6*time.Hour {
		return errTripDelta
	}
	// A sealed proof commits to the run as well as the recovery files.
	if e := t.mark("return-check-started", map[string]any{"hash": p.sum, "started": started, "archive": p.packed, "locked": true}); e != nil {
		return e
	}
	child, cancel := context.WithCancel(t.ctx)
	f := &tripEarlyProof{plan: t.plan, sum: p.sum, run: p.run, original: p.src, proof: p.locked, stop: cancel, done: make(chan struct{}), started: started}
	t.early = f
	t.warm = nil
	go func() {
		defer close(f.done)
		f.failure = p.recheck(child)
		f.ended = time.Now().UTC()
	}()
	return nil
}

// With the immutable base continuously pinned after a complete read,
// check the entire frozen original and all stored archive bytes again.
// No big reads compete with the replacement Windows boot. Later return
// and final protection checks still perform independent full decodes.
func (p *tripBootPin) recheck(ctx context.Context) error {
	if e := p.check(); e != nil {
		return e
	}
	v, e := tripReread(ctx, p.src)
	if e != nil {
		return e
	}
	if v != p.sum {
		return errors.New("the offline original changed before the reverse copy")
	}
	a, e := tripReread(ctx, p.locked.archive)
	if e != nil {
		return e
	}
	if a != p.packed {
		return errors.New("the recovery archive changed before the reverse copy")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	return p.check()
}
