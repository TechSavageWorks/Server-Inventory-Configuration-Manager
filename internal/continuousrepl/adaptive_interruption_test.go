package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestAdaptiveInterruption(t *testing.T) {
	for _, mode := range []string{"short-wait", "wait-error", "pause-wait", "cancel-wait", "bad-proof", "lost", "pause-flight", "cancel-flight", "invalid-delay", "negative-delay"} {
		t.Run(mode, func(t *testing.T) {
			dir, id, q, d := groupPair(t, 2*(frameHeader+5), 8192)
			tip := groupChanges(t, q, id.Boundary(), 3)
			limits := AdaptiveLimits{25, 100, time.Second, time.Second}
			a, err := NewAdaptiveGroups([]Stream{id}, limits)
			requireOK(t, err)
			clock := adaptiveClock{}
			clock.bind(a)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var generation uint64
			pause := func() {
				requireOK(t, q.SetPaused(id, 1, true))
				requireOK(t, q.SetPaused(id, 2, false))
				generation = 2
			}
			want := map[string]error{
				"short-wait": ErrRate, "wait-error": io.ErrShortWrite, "pause-wait": ErrPaused, "cancel-wait": context.Canceled,
				"bad-proof": ErrPayload, "lost": io.ErrUnexpectedEOF, "pause-flight": ErrPaused, "cancel-flight": context.Canceled,
				"invalid-delay": ErrCheckpoint, "negative-delay": ErrCheckpoint,
			}
			a.wait = func(_ context.Context, d time.Duration) error {
				if d != 100*time.Millisecond {
					t.Fatal(d)
				}
				if mode == "short-wait" {
					return nil
				}
				clock.at = clock.at.Add(d)
				switch mode {
				case "wait-error":
					return io.ErrShortWrite
				case "pause-wait":
					pause()
				case "cancel-wait":
					cancel()
				}
				return nil
			}
			var proof []byte
			stats, e := a.Step(ctx, []*BufferedSource{q}, func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
				raw, e := groupPost(d)(ctx, g)
				requireOK(t, e)
				proof = bytes.Clone(raw)
				g[0].Payload = nil
				switch mode {
				case "bad-proof":
					raw[len(raw)-1] ^= 1
				case "lost":
					return nil, 0, io.ErrUnexpectedEOF
				case "pause-flight":
					pause()
				case "cancel-flight":
					cancel()
				case "invalid-delay":
					return raw, 1, nil
				case "negative-delay":
					return raw, -1, nil
				default:
					t.Fatal("sent after failed wait")
				}
				return raw, 0, nil
			})
			requireError(t, e, want[mode])
			var tried int64
			next := int64(100)
			if proof != nil {
				tried = 10
				next = 75
			}
			if stats.Index != 0 || stats.AttemptedBytes != tried || stats.RetriedBytes != 0 || stats.ConfirmedRecords != 0 || stats.ConfirmedBytes != 0 || stats.NextRate != next {
				t.Fatal(stats)
			}
			checkGroupBacklog(t, q, tip, 1, 2, generation)
			requireOK(t, q.Close())
			requireOK(t, d.Close())
			q = resumeBuffered(t, dir, id)
			d, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, d)
			clock.bind(a)
			send := func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
				raw, e := groupPost(d)(ctx, g)
				if proof != nil && !bytes.Equal(proof, raw) {
					t.Fatal("changed retry")
				}
				return raw, 0, e
			}
			s, e := a.Step(context.Background(), []*BufferedSource{q}, send)
			requireOK(t, e)
			if s.Rate != next || s.AttemptedBytes != 10 || s.ConfirmedBytes != 10 || s.ConfirmedRecords != 2 || s.RetriedBytes != tried || s.Waiting != groupWait(10, next) {
				t.Fatal(s)
			}
			proof = nil
			s, e = a.Step(context.Background(), []*BufferedSource{q}, send)
			requireOK(t, e)
			if s.ConfirmedRecords != 1 || s.ConfirmedBytes != 5 || s.RetriedBytes != 0 {
				t.Fatal(s)
			}
			checkGroupBacklog(t, q, tip, 0, 0, generation)
			verifyGroupImage(t, d, tip)
		})
	}
}

func TestAdaptiveIndependentTurns(t *testing.T) {
	_, id, q, d := groupPair(t, 8192, 8192)
	other := id
	other.Volume += "x"
	dir := t.TempDir()
	second := newBuffered(t, dir, other, 8192, 8192)
	peer, e := CreateTarget(dir, other, 8192)
	requireOK(t, e)
	keep(t, peer)
	seed, e := peer.InstallSeed(other, bytes.NewBufferString("0000"))
	requireOK(t, e)
	requireOK(t, second.ConfirmSeed(seed))
	tip := groupChanges(t, q, id.Boundary(), 2)
	end := groupChanges(t, second, other.Boundary(), 1)
	qs := []*BufferedSource{q, second}
	ids := []Stream{id, other}
	a, e := NewAdaptiveGroups(ids, AdaptiveLimits{1, 100, time.Second, time.Second})
	requireOK(t, e)
	ids[0] = other
	clock := adaptiveClock{}
	clock.bind(a)
	ctx := context.Background()
	send := func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
		b := *a
		_, busy := b.Step(ctx, qs, nil)
		requireError(t, busy, ErrBacklogBusy)
		target := d
		if g[0].Stream == other {
			target = peer
		}
		raw, err := groupPost(target)(ctx, g)
		return raw, 0, err
	}
	_, e = (*AdaptiveGroups)(nil).Step(ctx, qs, send)
	requireError(t, e, ErrCheckpoint)
	_, e = a.Step(ctx, qs, nil)
	requireError(t, e, ErrStream)
	_, e = a.Step(ctx, nil, send)
	requireError(t, e, ErrCheckpoint)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, e = a.Step(cancelled, qs, send)
	requireError(t, e, context.Canceled)
	_, e = a.Step(ctx, []*BufferedSource{second, q}, send)
	requireError(t, e, ErrStream)
	func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		s, err := a.Step(ctx, qs, send)
		requireOK(t, err)
		if s.Index != 1 || s.ConfirmedBytes != 5 {
			t.Fatal("busy peer blocked turn", s)
		}
		_, err = a.Step(ctx, qs, send)
		requireError(t, err, ErrBacklogBusy)
	}()
	requireOK(t, q.SetPaused(id, 1, true))
	_, e = a.Step(ctx, qs, send)
	requireError(t, e, ErrPaused)
	end = groupChanges(t, second, end, 1)
	s, e := a.Step(ctx, qs, send)
	requireOK(t, e)
	if s.Index != 1 || s.ConfirmedBytes != 5 {
		t.Fatal("paused peer blocked turn", s)
	}
	requireOK(t, q.SetPaused(id, 2, false))
	s, e = a.Step(ctx, qs, send)
	requireOK(t, e)
	if s.Index != 0 || s.ConfirmedBytes != 10 {
		t.Fatal("resume", s)
	}
	s, e = a.Step(ctx, qs, send)
	requireOK(t, e)
	if s.Index != -1 || s.AttemptedBytes != 0 {
		t.Fatal("empty", s)
	}
	verifyGroupImage(t, d, tip)
	verifyGroupImage(t, peer, end)
}

func TestAdaptiveRetainsAttempt(t *testing.T) {
	_, id, q, d := groupPair(t, 8192, 8192)
	tip := groupChanges(t, q, id.Boundary(), 3)
	a, err := NewAdaptiveGroups([]Stream{id}, AdaptiveLimits{25, 100, time.Second, time.Second})
	requireOK(t, err)
	clock := adaptiveClock{}
	clock.bind(a)
	ctx := context.Background()
	calls := 0
	send := func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
		calls++
		if calls == 1 {
			return nil, 0, io.ErrClosedPipe
		}
		raw, err := groupPost(d)(ctx, g)
		return raw, 0, err
	}
	s, err := a.Step(ctx, []*BufferedSource{q}, send)
	if !errors.Is(err, io.ErrClosedPipe) || s.AttemptedBytes != 15 || s.NextRate != 75 {
		t.Fatal(s, err)
	}
	for _, n := range []int{0, 1, 2, 4} {
		_, _, stale, _ := groupPair(t, 8192, 8192)
		groupChanges(t, stale, id.Boundary(), n)
		s, err = a.Step(ctx, []*BufferedSource{stale}, send)
		requireError(t, err, ErrReconcile)
		if calls != 1 || s.AttemptedBytes != 0 {
			t.Fatal("changed group sent", s)
		}
	}
	s, err = a.Step(ctx, []*BufferedSource{q}, send)
	requireOK(t, err)
	if calls != 2 || s.RetriedBytes != 15 || s.ConfirmedBytes != 15 {
		t.Fatal(s)
	}
	verifyGroupImage(t, d, tip)
}
