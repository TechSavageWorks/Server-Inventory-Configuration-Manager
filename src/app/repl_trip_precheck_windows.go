//go:build windows

package main

import (
	"context"
	"errors"
	"path/filepath"
	"time"
)

// Build the base index during the first online replication. Neither side
// can release the original writer until both reads finish successfully.
func (t *tripRun) waitIndexed(d *tripDisc, id string) (replJobView, *tripDeltaIndex, error) {
	if !t.plan.delta() {
		v, err := t.idle(d, id, 1)
		return v, nil, err
	}
	ctx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	started := time.Now().UTC()
	p := t.plan
	var index *tripDeltaIndex
	var failure error
	var end time.Time
	run, scope := t.review.ID, nativeHash(t.review)
	done := make(chan struct{})
	go func() {
		defer close(done)
		index, failure = p.indexBeforeDrain(ctx, run, scope)
		end = time.Now().UTC()
		if failure != nil {
			cancel()
		}
	}()
	monitor := *t
	monitor.ctx = ctx
	v, err := monitor.idle(d, id, 1)
	t.step = monitor.step
	if err != nil {
		cancel()
	}
	<-done
	if failure != nil || err != nil {
		index.release()
		return v, nil, errors.Join(failure, err)
	}
	if err = t.ctx.Err(); err == nil {
		err = t.mark("fallback-indexed", map[string]any{"hash": index.base, "blocks": len(index.blocks), "started": started, "finished": end})
	}
	if err != nil {
		index.release()
		return v, nil, err
	}
	return v, index, nil
}

type tripProof struct {
	archive, base *tripStableDisk
}

func (p tripPlan) lockRecovery(path string) (*tripProof, error) {
	archive, err := tripReadDisk(path, true)
	if err != nil {
		return nil, err
	}
	base, err := p.openBase()
	if err != nil {
		archive.file.Close()
		return nil, err
	}
	return &tripProof{archive, base}, nil
}
func (proof *tripProof) close() {
	proof.archive.file.Close()
	if proof.base != nil {
		proof.base.file.Close()
	}
}
func (proof *tripProof) valid() error {
	if proof.base != nil {
		if err := proof.base.valid(); err != nil {
			return err
		}
	}
	return proof.archive.valid()
}

// Only this invocation can spend an in-flight proof. The reader has no
// access to the network, service or job store. Keep all three deny-write,
// deny-delete handles through the fresh owner check at takeover.
type tripEarlyProof struct {
	plan           tripPlan
	sum, run       string
	original       *tripStableDisk
	proof          *tripProof
	stop           context.CancelFunc
	done           chan struct{}
	failure        error
	started, ended time.Time
}

func (p tripPlan) startProof(ctx context.Context, run, source, path, sum string) (*tripEarlyProof, error) {
	if !p.delta() || run == "" || !recoveryDigest(sum) {
		return nil, errTripDelta
	}
	original, err := tripReadDisk(source, false)
	if err != nil {
		return nil, err
	}
	proof, err := p.lockRecovery(path)
	if err != nil {
		original.file.Close()
		return nil, err
	}
	c, stop := context.WithCancel(ctx)
	f := &tripEarlyProof{plan: p, sum: sum, run: run, original: original, proof: proof, stop: stop, done: make(chan struct{}), started: time.Now().UTC()}
	go func() {
		defer close(f.done)
		f.failure = p.verifyLocked(c, proof, sum, func(ctx context.Context) error {
			got, e := original.digest(ctx, nil)
			if e != nil {
				return e
			}
			if got != sum {
				return errors.New("the isolated original diverged before reverse copy")
			}
			return nil
		})
		f.ended = time.Now().UTC()
	}()
	return f, nil
}
func (f *tripEarlyProof) status() error {
	if f == nil {
		return nil
	}
	select {
	case <-f.done:
		if f.failure != nil {
			return f.failure
		}
		if err := f.original.valid(); err != nil {
			return err
		}
		return f.proof.valid()
	default:
		if f.plan.ClientDrain {
			if err := f.original.valid(); err != nil {
				return err
			}
			return f.proof.valid()
		}
		return nil
	}
}
func (t *tripRun) beginReturnCheck(source string) error {
	if t.plan.ClientDrain || t.warm != nil {
		return errTripDelta
	}
	if !t.plan.delta() {
		return nil
	}
	if t.early != nil || t.confirmation != nil || t.moveSum == "" {
		return errTripDelta
	}
	path := filepath.Join(t.dir, t.plan.fallbackName())
	f, err := t.plan.startProof(t.ctx, t.review.ID, source, path, t.moveSum)
	if err != nil {
		return err
	}
	t.early = f
	return t.mark("return-check-started", map[string]any{"hash": f.sum, "started": f.started})
}
func (t *tripRun) closeEarly() {
	if t.warm != nil {
		t.warm.close()
		t.warm = nil
	}
	if f := t.early; f != nil {
		f.stop()
		<-f.done
		f.original.file.Close()
		f.proof.close()
		t.early = nil
	}
}
func (t *tripRun) takeProof(source, path, sum string) error {
	f := t.early
	if f == nil {
		return errTripDelta
	}
	defer t.closeEarly()
	if t.plan != f.plan || t.review.ID != f.run || sum != f.sum || t.moveSum != sum || source != f.original.path || path != f.proof.archive.path || t.confirmation != nil {
		return errTripDelta
	}
	select {
	case <-t.ctx.Done():
		return t.ctx.Err()
	case <-f.done:
	}
	if err := f.status(); err != nil {
		return err
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if f.started.Before(t.review.At) || f.ended.Before(f.started) || f.ended.After(time.Now()) {
		return errTripDelta
	}
	return t.mark("return-check-verified", map[string]any{"hash": sum, "started": f.started, "finished": f.ended})
}
