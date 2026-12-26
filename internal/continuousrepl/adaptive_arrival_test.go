package continuousrepl

import (
	"context"
	"io"
	"testing"
	"time"
)

// The next group arrives after the sample taken just before dispatch,
// while the current receipt is in flight. Each confirmation except the
// last has another group waiting. Compare with an idle source.
func TestAdaptiveInFlightRefill(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"while-sending", "after-idle"} {
		t.Run(when, func(t *testing.T) {
			ctx := context.Background()
			const frame = frameHeader + 5
			const turns = 48
			_, id, q, d := groupPair(t, frame, turns*frame)
			p := AdaptiveLimits{25, 100, time.Second, time.Second}
			a, err := NewAdaptiveGroups([]Stream{id}, p)
			requireOK(t, err)
			c := adaptiveClock{}
			c.bind(a)
			qs := []*BufferedSource{q}
			tip := groupChanges(t, q, id.Boundary(), 1)
			var last time.Time
			calls := 0
			send := func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
				calls++
				if len(g) != 1 || calls > 1 && g[0].Sequence != uint64(calls-1) {
					t.Fatal("invalid refill group", calls)
				}
				if c.at.Sub(last) < 50*time.Millisecond {
					t.Fatal("missed aggregate charge")
				}
				last = c.at
				raw, e := groupPost(d)(ctx, g)
				requireOK(t, e)
				if calls == 1 {
					return nil, 0, io.ErrUnexpectedEOF
				}
				if when == "while-sending" && calls <= turns {
					tip = groupChanges(t, q, tip, 1)
					checkGroupBacklog(t, q, tip, 1, 1, 0)
				}
				return raw, 0, nil
			}
			failed, err := a.Step(ctx, qs, send)
			requireError(t, err, io.ErrUnexpectedEOF)
			if failed.ConfirmedRecords != 0 || failed.NextRate != 75 {
				t.Fatal(failed)
			}
			rate := failed.NextRate
			backlogged := 0
			for i := 0; i < turns; i++ {
				if when == "after-idle" && i > 0 {
					idle, e := a.Step(ctx, qs, send)
					requireOK(t, e)
					if idle.Index != -1 {
						t.Fatal("expected empty sample", idle)
					}
					tip = groupChanges(t, q, tip, 1)
				}
				step, e := a.Step(ctx, qs, send)
				requireOK(t, e)
				repeated := int64(0)
				if i == 0 {
					repeated = 5
				}
				if step.Rate != rate || step.NextRate < rate || step.NextRate > p.Maximum ||
					step.AttemptedBytes != 5 || step.RetriedBytes != repeated || step.ConfirmedRecords != 1 || step.ConfirmedBytes != 5 ||
					step.Waiting != groupWait(5, rate) {
					t.Fatal("bad charge or rate", i, step)
				}
				rate = step.NextRate
				if when == "while-sending" && i+1 < turns {
					checkGroupBacklog(t, q, tip, 1, 0, 0)
					backlogged++
				} else {
					checkGroupBacklog(t, q, tip, 0, 0, 0)
				}
			}
			verifyGroupImage(t, d, tip)
			want := failed.NextRate
			if when == "while-sending" {
				want = p.Maximum
			}
			if calls != turns+1 || rate != want {
				t.Fatalf("after %d healthy turns (%d with queued work at confirmation), got rate %d, want %d", turns, backlogged, rate, want)
			}
		})
	}
}
