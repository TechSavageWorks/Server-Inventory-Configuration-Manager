package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"testing"
	"time"
)

func TestAdaptiveFeedback(t *testing.T) {
	id, _ := selectorIDs(t)
	p := AdaptiveLimits{25, 100, 20 * time.Millisecond, 10 * time.Millisecond}
	for _, bad := range []AdaptiveLimits{{}, {0, 1, 1, 1}, {2, 1, 1, 1}, {1, 2, 0, 1}, {1, 2, 1, -1}} {
		_, err := NewAdaptiveGroups([]Stream{id}, bad)
		requireError(t, err, ErrRate)
	}
	for _, list := range [][]Stream{nil, make([]Stream, 65)} {
		_, err := NewAdaptiveGroups(list, p)
		requireError(t, err, ErrCheckpoint)
	}
	for _, mode := range []string{"empty", "repeated", "job", "epoch"} {
		other := id
		want := ErrStream
		switch mode {
		case "empty":
			other.Volume = ""
		case "job":
			other.Job += "x"
			other.Volume += "x"
		case "epoch":
			other.Epoch = otherEpoch
			other.Volume += "x"
			want = ErrEpoch
		}
		_, err := NewAdaptiveGroups([]Stream{id, other}, p)
		requireError(t, err, want)
	}
	// A single high sample is insufficient. Alternating either side of
	// the upper threshold by a small amount cannot repeatedly cut and
	// restore the rate. Four quiet samples without excess work are idle.
	f := feedback{rate: 100}
	for i := 0; i < 200; i++ {
		d := GroupDelay{Storage: p.StorageTarget - time.Millisecond + time.Duration(i%2)*2*time.Millisecond}
		f.observe(p, d, false, true)
		if f.rate != 100 {
			t.Fatal(i, f)
		}
	}
	for i := 0; i < 48; i++ {
		f.observe(p, GroupDelay{Response: time.Second}, false, true)
	}
	if f.rate != p.Minimum {
		t.Fatal(f)
	}
	for i := 0; i < 64; i++ {
		f.observe(p, GroupDelay{}, false, false)
	}
	if f.rate != p.Minimum {
		t.Fatal("recovery without backlog")
	}
	for i := 0; i < 32; i++ {
		f.observe(p, GroupDelay{}, false, true)
	}
	if f.rate != p.Maximum {
		t.Fatal("no recovery", f)
	}
	for _, cap := range []int64{1, 2, 3, math.MaxInt64} {
		p := AdaptiveLimits{1, cap, 1, 1}
		f := feedback{rate: cap}
		for i := 0; i < 520; i++ {
			f.observe(p, GroupDelay{Storage: math.MaxInt64}, true, true)
			if f.rate < 1 || f.rate > cap {
				t.Fatal("bad cut", f)
			}
		}
		if f.rate != 1 {
			t.Fatal("floor", f)
		}
		for i := 0; i < 300; i++ {
			f.observe(p, GroupDelay{}, false, true)
		}
		if f.rate != cap {
			t.Fatal("overflow or no recovery", f)
		}
	}
	m := groupMeter{}
	if m.charge(maxPayload, 1, time.Hour) != maxPayload*time.Second {
		t.Fatal("initial credit")
	}
	m = groupMeter{true, math.MaxInt64}
	if m.charge(maxPayload, 1, math.MaxInt64) != 0 || m.charge(1, math.MaxInt64, 0) != 1 {
		t.Fatal("excess service credit")
	}
	m = groupMeter{true, time.Millisecond}
	if m.charge(1, 100, 2*time.Millisecond) != 7*time.Millisecond {
		t.Fatal("lost elapsed work")
	}
}

// A writer hands over four groups at once. Three turns see more work,
// and every fourth empties capture before the next refill. Good service
// must survive that boundary, without giving credit for an idle sample.
func TestAdaptiveBatchRefill(t *testing.T) {
	const frame = frameHeader + 5
	_, id, q, d := groupPair(t, 8*frame, 1024*frame)
	tip := id.Boundary()
	p := AdaptiveLimits{25, 100, time.Second, time.Second}
	a, err := NewAdaptiveGroups([]Stream{id}, p)
	requireOK(t, err)
	c := adaptiveClock{}
	c.bind(a)
	ctx := context.Background()
	fail := true
	send := func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
		raw, e := groupPost(d)(ctx, g)
		requireOK(t, e)
		if fail {
			return nil, 0, io.ErrUnexpectedEOF
		}
		return raw, 0, nil
	}
	var last int64
	for batch := 0; batch < 12; batch++ {
		tip = groupChanges(t, q, tip, 32)
		if fail {
			s, err := a.Step(ctx, []*BufferedSource{q}, send)
			requireError(t, err, io.ErrUnexpectedEOF)
			if s.NextRate != 75 {
				t.Fatal(s)
			}
			fail = false
		}
		for j := 0; j < 4; j++ {
			s, err := a.Step(ctx, []*BufferedSource{q}, send)
			requireOK(t, err)
			if s.ConfirmedRecords != 8 || s.NextRate < last {
				t.Fatal(s)
			}
			last = s.NextRate
		}
		checkGroupBacklog(t, q, tip, 0, 0, 0)
	}
	verifyGroupImage(t, d, tip)
	if last != p.Maximum {
		t.Fatalf("rate stuck at %d after 48 healthy turns", last)
	}
}

type adaptiveClock struct{ at time.Time }

func (c *adaptiveClock) bind(a *AdaptiveGroups) {
	a.now = func() time.Time { return c.at }
	a.wait = func(_ context.Context, d time.Duration) error { c.at = c.at.Add(d); return nil }
}

func TestAdaptiveGroupRotation(t *testing.T) {
	// Nineteen high responses allow four reductions on the storage
	// stream. A single later spike must not cause a fifth. Keeping the
	// pressure up for six more turns must reach the floor. In both cases
	// the independent receipt failure also takes its stream to the floor.
	t.Run("short", func(t *testing.T) { exerciseRotation(t, 23, 31) })
	t.Run("extended", func(t *testing.T) { exerciseRotation(t, 29, 25) })
}
func exerciseRotation(t *testing.T, until int, storageFloor int64) {
	ctx := context.Background()
	const groups = 80
	const frame = frameHeader + 5
	p := AdaptiveLimits{25, 100, 20 * time.Millisecond, 10 * time.Millisecond}
	var ids []Stream
	var qs []*BufferedSource
	var dst []*Target
	var tips []Position
	for i := 0; i < 3; i++ {
		id, _ := selectorIDs(t)
		id.Volume = fmt.Sprintf("synthetic-%d", i)
		ids = append(ids, id)
		dir := t.TempDir()
		capacity := int64(frame * (i + 1))
		q := newBuffered(t, dir, id, capacity, groups*capacity)
		d, err := CreateTarget(dir, id, groups*capacity)
		requireOK(t, err)
		keep(t, d)
		proof, err := d.InstallSeed(id, bytes.NewBufferString("0000"))
		requireOK(t, err)
		requireOK(t, q.ConfirmSeed(proof))
		tips = append(tips, groupChanges(t, q, id.Boundary(), groups*(i+1)))
		qs = append(qs, q)
		dst = append(dst, d)
	}
	a, err := NewAdaptiveGroups(ids, p)
	requireOK(t, err)
	c := adaptiveClock{}
	c.bind(a)
	begin, last := c.at, c.at
	var done, calls [3]int
	var lows [3]int64
	var total, retried int64
	var failed []byte
	next := 0
	for turn := 0; ; turn++ {
		if turn > 3*groups+2 {
			t.Fatal("unbounded drain")
		}
		var dispatch time.Time
		var costs GroupDelay
		sample, e := a.Step(ctx, qs, func(ctx context.Context, g []Record) ([]byte, time.Duration, error) {
			dispatch = c.at
			if g[0].Stream != ids[next] || len(g) != next+1 || g[0].Sequence != uint64(done[next]*(next+1)+1) {
				t.Fatal("starved or changed group", turn, next)
			}
			calls[next]++
			costs = GroupDelay{Storage: 2 * time.Millisecond, Response: time.Millisecond}
			if calls[next] >= 4 && calls[next] < until {
				switch next {
				case 0:
					costs.Storage = 150 * time.Millisecond
				case 1:
					costs.Response = 95 * time.Millisecond
				}
			}
			if next == 0 && calls[next] == until+1 {
				costs.Storage = time.Minute
			}
			c.at = c.at.Add(costs.Storage + costs.Response)
			reply, e := groupPost(dst[next])(ctx, g)
			requireOK(t, e)
			if next == 1 && calls[next] == 7 {
				failed = bytes.Clone(reply)
				return nil, costs.Storage, io.ErrUnexpectedEOF
			}
			if next == 1 && failed != nil {
				if !bytes.Equal(failed, reply) {
					t.Fatal("lost cumulative receipt")
				}
				failed = nil
			}
			return reply, costs.Storage, nil
		})
		if sample.Index < 0 {
			requireOK(t, e)
			break
		}
		size := int64((next + 1) * 5)
		total += size
		retried += sample.RetriedBytes
		if sample.Index != next || sample.AttemptedBytes != size || sample.Delay != costs || sample.Rate < p.Minimum || sample.Rate > p.Maximum ||
			sample.NextRate < p.Minimum || sample.NextRate > p.Maximum || dispatch.Sub(last)*time.Duration(sample.Rate) < time.Duration(size)*time.Second ||
			dispatch.Sub(begin)*time.Duration(p.Maximum) < time.Duration(total)*time.Second {
			t.Fatal("unmetered attempt", turn, sample)
		}
		last = dispatch
		if lows[next] == 0 || sample.NextRate < lows[next] {
			lows[next] = sample.NextRate
		}
		if next == 2 && sample.NextRate != p.Maximum {
			t.Fatal("unrelated stream slowed")
		}
		if e != nil {
			if next != 1 || calls[1] != 7 || !errors.Is(e, io.ErrUnexpectedEOF) || sample.ConfirmedBytes != 0 || sample.ConfirmedRecords != 0 {
				t.Fatal(sample, e)
			}
		} else {
			if sample.ConfirmedBytes != size || sample.ConfirmedRecords != uint64(next+1) {
				t.Fatal(sample)
			}
			done[next]++
		}
		for j := 0; j < 3; j++ {
			next = (next + 1) % 3
			if done[next] < groups {
				break
			}
		}
	}
	if lows != [3]int64{storageFloor, 25, 100} || done != [3]int{groups, groups, groups} || total != 30*groups+10 || retried != 10 || failed != nil {
		t.Fatal(lows, done, total, retried)
	}
	for i := range ids {
		if a.states[i].rate != p.Maximum {
			t.Fatal("stalled rate", i, a.states[i])
		}
		checkGroupBacklog(t, qs[i], tips[i], 0, 0, 0)
		verifyGroupImage(t, dst[i], tips[i])
	}
	t.Logf("turns=%v minimum=%v attempted=%d retried=%d virtual=%v", calls, lows, total, retried, c.at.Sub(begin))
}
