package continuousrepl

import (
	"bytes"
	"context"
	"io"
	"math"
	"testing"
	"time"
)

func TestRecoveryWindow(t *testing.T) {
	id, _ := selectorIDs(t)
	p := AdaptiveLimits{32, 128, 20 * time.Millisecond, 10 * time.Millisecond}
	_, err := NewAdaptiveGroupsWithFastRecovery(nil, p)
	requireError(t, err, ErrCheckpoint)
	_, err = NewAdaptiveGroupsWithFastRecovery([]Stream{id, id}, p)
	requireError(t, err, ErrStream)
	_, err = NewAdaptiveGroupsWithFastRecovery([]Stream{id}, AdaptiveLimits{})
	requireError(t, err, ErrRate)
	other := id
	other.Volume += "-other"
	a, err := NewAdaptiveGroupsWithFastRecovery([]Stream{id, other}, p)
	requireOK(t, err)
	slow, err := NewAdaptiveGroups([]Stream{id}, p)
	requireOK(t, err)
	normal, early, second := &slow.states[0], &a.states[0], &a.states[1]
	if normal.recovery != nil || early.recovery == nil || second.recovery == nil || early.recovery == second.recovery {
		t.Fatal("wrong recovery ownership")
	}
	for _, f := range []*feedback{normal, early} {
		f.observe(p, GroupDelay{}, true, true)
		if f.rate != 96 {
			t.Fatal("wrong initial cut", f)
		}
	}
	for i, want := range []int64{96, 96, 96, 108, 108, 120, 120, 128} {
		early.observe(p, GroupDelay{}, false, true)
		normal.observe(p, GroupDelay{}, false, true)
		usual := int64(96)
		if i >= 6 {
			usual = 108
		}
		if early.rate != want || normal.rate != usual || second.rate != 128 || second.sampled || *second.recovery != (recoveryWindow{}) {
			t.Fatalf("confirmation %d, early %d, default %d, other %d", i+1, early.rate, normal.rate, second.rate)
		}
	}
	// Two consecutive failures replace the earlier recovery limit.
	// The second early step is clamped at 75, below the ceiling.
	f := feedback{rate: 100, recovery: new(recoveryWindow)}
	f.observe(p, GroupDelay{}, true, true)
	f.observe(p, GroupDelay{}, true, true)
	for i, want := range []int64{56, 56, 56, 68, 68, 75, 75, 75} {
		f.observe(p, GroupDelay{}, false, true)
		if f.rate != want {
			t.Fatal("second failure", i, f.rate, want)
		}
	}
}

func TestRecoveryEvidence(t *testing.T) {
	p := AdaptiveLimits{32, 128, 20 * time.Millisecond, 10 * time.Millisecond}
	for _, mode := range []string{"idle", "storage", "response", "expire", "latency-only", "slow-mean"} {
		t.Run(mode, func(t *testing.T) {
			a, b := feedback{rate: p.Maximum}, feedback{rate: p.Maximum, recovery: new(recoveryWindow)}
			for i := 0; i < 48; i++ {
				fail, queued := i == 0, true
				d := GroupDelay{}
				switch mode {
				case "idle":
					queued = i != 2
				case "storage":
					if i == 3 {
						d.Storage = p.StorageTarget
					}
				case "response":
					if i == 4 {
						d.Response = p.ResponseTarget
					}
				case "expire":
					// The scaled target is easier to meet. It cannot earn
					// a second window when quiet samples arrive later.
					if i <= 8 {
						d.Storage = 15 * time.Millisecond
					}
				case "latency-only":
					fail = false
					if i < 6 {
						d.Response = time.Second
					}
				case "slow-mean":
					if i == 0 {
						d.Storage = math.MaxInt64
					}
					if i == 7 {
						queued = false
					}
				}
				a.observe(p, d, fail, queued)
				b.observe(p, d, fail, queued)
				if a.rate != b.rate {
					t.Fatalf("unearned increase at %d, %d != %d", i, b.rate, a.rate)
				}
			}
			if b.rate != p.Maximum {
				t.Fatal("ordinary recovery stalled")
			}
		})
	}
}

// Compare each turn with the original controller starting at exactly
// the same rate, smoothing history and hold. Only a bounded increase
// with sufficient independent evidence may differ.
func TestRecoveryProbeBounds(t *testing.T) {
	comparisons, extras := 0, 0
	for _, rates := range [][2]int64{{1, 1}, {1, 2}, {1, 17}, {17, 255}, {2, 1 << 32}, {1, math.MaxInt64}, {math.MaxInt64 - 1, math.MaxInt64}} {
		for _, target := range []time.Duration{1, 15, 200 * time.Millisecond, math.MaxInt64} {
			p := AdaptiveLimits{rates[0], rates[1], target, target}
			f := feedback{rate: p.Maximum, recovery: new(recoveryWindow)}
			var limit int64
			var age, streak int
			for i := 0; i < 4096; i++ {
				fail := i%23 == 0 || i%89 == 1
				queued := i%29 != 7
				var d GroupDelay
				if i%17 == 13 {
					d.Storage = target
				}
				if i%53 == 47 {
					d.Response = math.MaxInt64
				}
				if i%71 == 3 {
					d.Storage = target - target/4
				}
				comparisons++
				before := f.rate
				normal := f
				normal.recovery = nil
				normal.observe(p, d, fail, queued)
				f.observe(p, d, fail, queued)
				age++
				if fail {
					limit, age, streak = before, 0, 0
				} else if !queued || d.Storage >= target || d.Response >= target || before >= limit {
					limit, streak = 0, 0
				} else if stop := target - target/4; d.Storage >= stop || d.Response >= stop || f.mean.Storage >= stop || f.mean.Response >= stop {
					streak = 0
				} else {
					streak++
				}
				if f.rate < p.Minimum || f.rate > p.Maximum || f.mean != normal.mean || f.hold != normal.hold || f.slow != normal.slow {
					t.Fatal("changed bounds or pressure signals", rates, target, i)
				}
				if f.rate != normal.rate {
					maxStep := 1 + (p.Maximum-p.Minimum-1)/8
					if fail || !queued || normal.rate != before || f.rate <= before || f.rate > limit || f.rate-before > maxStep || f.hold != 0 || age < 4 || age > 8 || streak < 2 {
						t.Fatal("unsafe early probe", rates, target, i, age, streak, before, f.rate, limit)
					}
					extras++
				}
				if f.rate > before {
					streak = 0
				}
			}
		}
	}
	if extras == 0 {
		t.Fatal("no early increases")
	}
	t.Logf("comparisons=%d early=%d", comparisons, extras)
}

// Use real stop, receipt and journal code with an exact clock. A lost
// reply charges twice. Cancellation while waiting buys no progress.
func TestRecoveryDispatch(t *testing.T) {
	parallelFileTrial(t)
	dir, id, q, d := groupPair(t, 2*(frameHeader+5), 8192)
	tip := groupChanges(t, q, id.Boundary(), 21)
	a, err := NewAdaptiveGroupsWithFastRecovery([]Stream{id}, AdaptiveLimits{32, 128, 20 * time.Millisecond, 10 * time.Millisecond})
	requireOK(t, err)
	clock := new(adaptiveClock)
	clock.bind(a)
	ctx := context.Background()
	var proof []byte
	var attempts, confirmed, retries int64
	rate := int64(128)
	last := clock.at
	for i, want := range []int64{96, 96, 96, 96, 108, 108, 120, 120, 128, 128, 128, 128} {
		if i == 1 {
			requireOK(t, q.Close())
			requireOK(t, d.Close())
			q = resumeBuffered(t, dir, id)
			d, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, d)
			waitCtx, cancel := context.WithCancel(ctx)
			// Complete the timer before delivering cancellation.
			a.wait = func(_ context.Context, d time.Duration) error {
				clock.at = clock.at.Add(d)
				cancel()
				return nil
			}
			s, e := a.Step(waitCtx, []*BufferedSource{q}, func(context.Context, []Record) ([]byte, time.Duration, error) {
				t.Fatal("sent after cancellation")
				return nil, 0, nil
			})
			cancel()
			requireError(t, e, context.Canceled)
			if s.AttemptedBytes != 0 || s.RetriedBytes != 0 || s.Rate != rate || s.NextRate != rate {
				t.Fatal(s)
			}
			clock.bind(a)
		}
		size := int64(10)
		if i == 11 {
			size = 5
		}
		s, e := a.Step(ctx, []*BufferedSource{q}, func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
			if clock.at.Sub(last) < groupWait(size, rate) {
				t.Fatal("short dispatch interval", i)
			}
			last = clock.at
			raw, err := groupPost(d)(ctx, g)
			requireOK(t, err)
			clock.at = clock.at.Add(2 * time.Millisecond)
			if i == 0 {
				proof = bytes.Clone(raw)
				return nil, time.Millisecond, io.ErrUnexpectedEOF
			}
			if i == 1 && !bytes.Equal(raw, proof) {
				t.Fatal("changed retry")
			}
			return raw, time.Millisecond, nil
		})
		if i == 0 {
			requireError(t, e, io.ErrUnexpectedEOF)
			if s.ConfirmedRecords != 0 || s.ConfirmedBytes != 0 {
				t.Fatal(s)
			}
		} else {
			requireOK(t, e)
			if s.ConfirmedRecords != uint64(size/5) || s.ConfirmedBytes != size {
				t.Fatal(s)
			}
		}
		wait := groupWait(size, rate)
		if i > 1 {
			wait -= 2 * time.Millisecond
		}
		var retry int64
		if i == 1 {
			retry = size
		}
		if s.Index != 0 || s.AttemptedBytes != size || s.RetriedBytes != retry || s.Rate != rate || s.NextRate != want ||
			s.Waiting != wait || s.Delay.Storage != time.Millisecond || s.Delay.Response != time.Millisecond {
			t.Fatal(i, s)
		}
		attempts += s.AttemptedBytes
		confirmed += s.ConfirmedBytes
		retries += s.RetriedBytes
		rate = s.NextRate
	}
	if attempts != 115 || confirmed != 105 || retries != 10 {
		t.Fatal(attempts, confirmed, retries)
	}
	checkGroupBacklog(t, q, tip, 0, 0, 0)
	verifyGroupImage(t, d, tip)
}

// A quiet streak is evidence about the past. If a receiver becomes
// busy again just after a probe, the higher setting can cost a retry.
// Exercise both paths with the same sender and real journal receipts.
// Only the delays and the receiver's temporary limit are simulated.
func TestRecoveryServiceChange(t *testing.T) {
	parallelFileTrial(t)
	for _, dip := range []bool{false, true} {
		var elapsed [3]time.Duration
		var retries [3]int
		for k, policy := range []string{"fixed", "adaptive", "recovery"} {
			p := AdaptiveLimits{32, 128, 20 * time.Millisecond, 10 * time.Millisecond}
			_, id, q, d := groupPair(t, frameHeader+5, 8192)
			tip := groupChanges(t, q, id.Boundary(), 12)
			makeLink := NewAdaptiveGroups
			if policy == "fixed" {
				p.Minimum = p.Maximum
			}
			if policy == "recovery" {
				makeLink = NewAdaptiveGroupsWithFastRecovery
			}
			a, err := makeLink([]Stream{id}, p)
			requireOK(t, err)
			clock := new(adaptiveClock)
			clock.bind(a)
			start, last := clock.at, clock.at
			retry := false
			for n := 0; n < 12; {
				var failed bool
				step, e := a.Step(context.Background(), []*BufferedSource{q}, func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
					gap := clock.at.Sub(last)
					last = clock.at
					if len(g) != 1 || g[0].Sequence != uint64(n+1) {
						t.Fatal("unexpected retry")
					}
					if !retry && n == 0 {
						failed = true
						return nil, 0, io.ErrClosedPipe
					}
					if !retry && dip && n == 4 && gap < groupWait(5, 96) {
						failed = true
						clock.at = clock.at.Add(80 * time.Millisecond)
						return nil, 0, io.ErrClosedPipe
					}
					raw, err := groupPost(d)(ctx, g)
					clock.at = clock.at.Add(time.Millisecond)
					return raw, time.Millisecond, err
				})
				var charge int64
				if retry {
					charge = 5
				}
				if step.AttemptedBytes != 5 || step.RetriedBytes != charge {
					t.Fatal(step)
				}
				if failed {
					requireError(t, e, io.ErrClosedPipe)
					if step.ConfirmedBytes != 0 || step.ConfirmedRecords != 0 {
						t.Fatal(step)
					}
					retries[k]++
				} else {
					requireOK(t, e)
					if step.ConfirmedBytes != 5 || step.ConfirmedRecords != 1 {
						t.Fatal(step)
					}
					n++
				}
				retry = failed
			}
			elapsed[k] = clock.at.Sub(start)
			checkGroupBacklog(t, q, tip, 0, 0, 0)
			verifyGroupImage(t, d, tip)
			t.Logf("service policy=%s dip=%t retries=%d virtual_ns=%d", policy, dip, retries[k], elapsed[k].Nanoseconds())
		}
		if dip {
			if retries != [3]int{2, 1, 2} || elapsed[2] <= elapsed[1] {
				t.Fatal("missing cost of early probe", retries, elapsed)
			}
		} else if retries != [3]int{1, 1, 1} || elapsed[0] >= elapsed[2] || elapsed[2] >= elapsed[1] {
			t.Fatal("unexpected recovery order", retries, elapsed)
		}
	}
}
