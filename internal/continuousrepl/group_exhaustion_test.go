//go:build simm_repl_lab

package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// This is a supervised reseed of three file fixtures, not an atomic
// multi-volume switch. Never let the writer run during a partial selection.
const (
	exhaustedChild = "SIMM_TEST_GROUP_RESEED"
	exhaustedPage  = 4096
)

var switchOrders = [6][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}

type exhaustedMember struct {
	old, next   Stream
	seed, image []byte
	limits      SlotLimits
	pending     uint64
}

func exhaustedGroup(t *testing.T) [3]exhaustedMember {
	t.Helper()
	seed := make([]byte, 6*exhaustedPage)
	image := bytes.Clone(seed)
	for i := range image {
		image[i] = byte(1 + i/exhaustedPage)
	}
	before, after := sha256.Sum256(seed), sha256.Sum256(image)
	var members [3]exhaustedMember
	for i, name := range []string{"pages", "digest", "count"} {
		m := &members[i]
		m.seed = [][]byte{seed, before[:], {6}}[i]
		m.image = [][]byte{image, after[:], {6}}[i]
		m.old = measured(t, uint64(701+i*100), m.seed)
		m.old.Volume = name
		m.next = measured(t, m.old.Seed.Cursor+[]uint64{6, 1, 0}[i], m.image)
		m.next.Volume, m.next.Epoch = name, otherEpoch
		n := int64(2 * (frameHeader + 4 + exhaustedPage))
		m.limits = SlotLimits{n, n, n}
		m.pending = []uint64{4, 1, 0}[i]
	}
	return members
}

func (m exhaustedMember) prepare(t *testing.T, root string) (Position, Record) {
	t.Helper()
	dir := filepath.Join(root, m.old.Volume)
	slot := filepath.Join(dir, OriginalSlot)
	requireOK(t, os.MkdirAll(slot, 0700))
	q := newBuffered(t, slot, m.old, m.limits.Queue, m.limits.Input)
	dst, err := CreateTarget(slot, m.old, m.limits.History)
	requireOK(t, err)
	keep(t, dst)
	seed, err := dst.InstallSeed(m.old, bytes.NewReader(m.seed))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(seed))
	tip := m.old.Boundary()
	var stale Record
	switch m.old.Volume {
	case "pages":
		for i := 0; i < 6; i++ {
			off := i * exhaustedPage
			data := append(binary.BigEndian.AppendUint32(nil, uint32(off)), m.image[off:off+exhaustedPage]...)
			tip = produce(t, q, tip, data)
			if i < 4 {
				requireOK(t, q.CatchUp())
			}
			if i < 2 {
				stale, err = q.Next()
				requireOK(t, err)
				requireOK(t, q.Acknowledge(apply(t, dst, stale)))
			}
		}
		count, err := q.Drain(context.Background(), func(_ context.Context, r Record) ([]byte, error) {
			if r.Sequence != 3 {
				t.Fatal("skipped full history boundary")
			}
			refused(t, dst, r, ErrTargetFull)
			return nil, ErrTargetFull
		})
		requireError(t, err, ErrTargetFull)
		before, err := q.Backlog()
		requireOK(t, err)
		if count != 0 || before.Head != tip || before.Records() != 4 || before.Capture.StoredBytes != m.limits.Input || before.Delivery.StoredBytes != m.limits.Queue {
			t.Fatal("target exhaustion lost the outstanding suffix")
		}
		_, err = q.Capture(tip, 5, func() ([]byte, error) { t.Fatal("consumed input after exhaustion"); return nil, nil })
		requireError(t, err, ErrInputFull)
	case "digest":
		tip = produce(t, q, tip, append(make([]byte, 4), m.image...))
		requireOK(t, q.CatchUp())
		stale, err = q.Next()
		requireOK(t, err)
		apply(t, dst, stale) // target has the new digest, reply lost
	}
	requireOK(t, q.SetPaused(m.old, 1, true))
	requireOK(t, dst.SetPaused(m.old, 1, true))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	cost, err := m.limits.bytes(m.old.Seed.Bytes)
	requireOK(t, err)
	s, err := CreateSelector(dir, m.old, selectorBytes+2*cost)
	requireOK(t, err)
	keep(t, s)
	requireError(t, s.Stage(m.next, m.limits, bytes.NewReader(m.image)), ErrPaused)
	id, q, dst, err := s.OpenActive()
	requireOK(t, err)
	requireOK(t, dst.SetPaused(id, 2, false))
	requireOK(t, q.SetPaused(id, 2, false))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	requireOK(t, s.Stage(m.next, m.limits, bytes.NewReader(m.image)))
	requireOK(t, s.Close())
	return tip, stale
}

// The original input, queued changes and target remain under their
// original identity. The new seed must not erase an old receipt gap.
func (m exhaustedMember) checkPrevious(t *testing.T, root string, tip Position) {
	t.Helper()
	dir := filepath.Join(root, m.old.Volume, OriginalSlot)
	q := resumeBuffered(t, dir, m.old)
	backlog, err := q.Backlog()
	requireOK(t, err)
	if backlog.Head != tip || backlog.Records() != m.pending || backlog.Paused || backlog.PauseGeneration != 2 {
		t.Fatal("prior backlog changed on reopen")
	}
	d, err := OpenTarget(dir, m.old)
	requireOK(t, err)
	keep(t, d)
	got, boundary, err := d.FixtureImage()
	requireOK(t, err)
	want := bytes.Clone(m.image)

	var applied uint64
	switch m.old.Volume {
	case "pages":
		copy(want[2*exhaustedPage:], m.seed[2*exhaustedPage:])
		applied = 2
	case "digest":
		applied = 1
	}
	if boundary.Cursor != m.old.Seed.Cursor+applied || !bytes.Equal(got, want) {
		t.Fatal("old application image changed")
	}
	requireOK(t, d.Close())
	requireOK(t, q.Close())
}

func TestLabGroupHistoryExhaustion(t *testing.T) {
	members := exhaustedGroup(t)
	if env := os.Getenv(exhaustedChild); env != "" {
		n, err := strconv.Atoi(env)
		requireOK(t, err)
		if n < 0 || n >= 2*len(switchOrders) {
			t.Fatal("unexpected cut")
		}
		for _, i := range switchOrders[n/2][:1+n%2] {
			m := members[i]
			s, err := OpenSelector(m.old.Volume, m.old)
			requireOK(t, err)
			requireOK(t, s.Switch(m.next))
		}
		os.Exit(43) // abandon the selectors with only part of the group replaced
	}
	for n := 0; n < 2*len(switchOrders); n++ {
		t.Run(fmt.Sprintf("order-%d-cut-%d", n/2, 1+n%2), func(t *testing.T) {
			runExhaustedGroup(t, n, members)
		})
	}
}

func runExhaustedGroup(t *testing.T, n int, members [3]exhaustedMember) {
	t.Helper()
	root := t.TempDir()
	var tips [3]Position
	var stale [3]Record
	for i, m := range members {
		tips[i], stale[i] = m.prepare(t, root)
	}
	exe, err := os.Executable()
	requireOK(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLabGroupHistoryExhaustion$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), exhaustedChild+"="+strconv.Itoa(n))
	output, err := cmd.CombinedOutput()
	var status *exec.ExitError
	if !errors.As(err, &status) || status.ExitCode() != 43 || len(output) != 0 {
		t.Fatalf("unplanned history switch exit %v, %.500s", err, output)
	}

	order, cut := switchOrders[n/2], 1+n%2
	var mixed, expected [3]FrozenFixture
	var selectors [3]*EpochSelector
	var opened [3]*BufferedSource
	var targets [3]*Target
	var active, intended [3]Stream
	for k, i := range order {
		m := members[i]
		dir := filepath.Join(root, m.old.Volume)
		m.checkPrevious(t, root, tips[i])
		s := reopenSelector(t, dir, m.old)
		selectors[i] = s
		id, q, d, err := s.OpenActive()
		requireOK(t, err)
		ref := FrozenFixture{m.next.Boundary(), 1, sha256.Sum256(m.image)}
		expected[i], mixed[i] = ref, ref
		if k >= cut {
			mixed[i].Tip = tips[i]
		}
		if id != mixed[i].Tip.Stream {
			t.Fatal("wrong member active after exit")
		}
		opened[i], targets[i], active[i], intended[i] = q, d, id, m.next
		keep(t, q)
		keep(t, d)
	}
	// Neither the mixed selection nor a request for the intended
	// selection may report a partial or misleadingly empty backlog.
	for _, ids := range [][]Stream{active[:], intended[:]} {
		s, err := TryBacklogs(ids, opened[:])
		if s != nil || !errors.Is(err, ErrEpoch) {
			t.Fatalf("published mixed epoch: %+v, %v", s, err)
		}
	}
	for i := range opened {
		requireOK(t, opened[i].Close())
		requireOK(t, targets[i].Close())
	}
	_, err = NewFrozenGroup(mixed[:])
	requireError(t, err, ErrEpoch)

	// Repeat the complete plan, including already switched members.
	// Keep the writer stopped until every selected seed has been checked.
	var group frozenAccounts
	for _, i := range order {
		requireOK(t, selectors[i].Switch(members[i].next))
	}
	for i, m := range members {
		s := selectors[i]
		id, q, d, err := s.OpenActive()
		requireOK(t, err)
		keep(t, q)
		keep(t, d)
		view, err := q.Backlog()
		requireOK(t, err)
		if id != m.next || view.Head != m.next.Boundary() || view.Records() != 0 {
			t.Fatal("wrong replacement boundary")
		}
		if i < 2 {
			refused(t, d, stale[i], ErrEpoch)
			requireError(t, q.Acknowledge(stale[i].receipt()), ErrEpoch)
		}
		requireOK(t, q.SetPaused(id, 1, true))
		requireOK(t, d.SetPaused(id, 1, true))
		group.refs = append(group.refs, expected[i])
		group.sources = append(group.sources, q)
		group.targets = append(group.targets, d)
	}
	observe := func(pending int) {
		t.Helper()
		views, err := TryBacklogs(intended[:], group.sources)
		requireOK(t, err)
		if len(views) != len(group.refs) {
			t.Fatal("incomplete group")
		}
		for i, v := range views {
			ref := group.refs[i]
			var count uint64
			var payload int64
			gen := ref.PauseGeneration
			if i == pending {
				count, payload, gen = 1, []int64{4 + exhaustedPage, 4 + sha256.Size}[i], 2
			}
			if v.Head != ref.Tip || v.Paused != (i != pending) || v.PauseGeneration != gen ||
				v.Capture.Records != 0 || v.Delivery.Records != count || v.PayloadBytes() != payload {
				t.Fatalf("unexpected observation for member %d: %+v", i, v)
			}
		}
	}
	inspect := func() {
		t.Helper()
		for i, s := range selectors {
			requireOK(t, group.sources[i].Close())
			requireOK(t, group.targets[i].Close())
			requireOK(t, s.Close())
			m := members[i]
			s = reopenSelector(t, filepath.Join(root, m.old.Volume), m.old)
			selectors[i] = s
			id, q, d, err := s.OpenActive()
			requireOK(t, err)
			keep(t, q)
			keep(t, d)
			if id != m.next {
				t.Fatal("group rolled back on reopen")
			}
			group.sources[i], group.targets[i] = q, d
		}
		observe(-1)
		g, err := NewFrozenGroup(group.refs)
		requireOK(t, err)
		requireOK(t, g.Inspect(group.sources, group.targets, func(views [][]byte) error {
			h := sha256.Sum256(views[0])
			if !bytes.Equal(h[:], views[1]) || !bytes.Equal(views[2], []byte{6}) {
				return ErrReconcile
			}
			return nil
		}))
	}
	inspect()
	// Cross the previous full boundary on fresh histories and keep
	// the layout member idle through both pauses.
	data := bytes.Clone(members[0].image)
	data[0]++
	hash := sha256.Sum256(data)
	for i, ref := range group.refs {
		q, d, id := group.sources[i], group.targets[i], ref.Tip.Stream
		requireOK(t, d.SetPaused(id, 2, false))
		requireOK(t, q.SetPaused(id, 2, false))
		if i < 2 {
			value := [][]byte{data, hash[:]}[i]
			group.refs[i].ImageDigest = sha256.Sum256(value)
			if i == 0 {
				value = value[:exhaustedPage]
			}
			group.refs[i].Tip = produce(t, q, ref.Tip, append(make([]byte, 4), value...))
			requireOK(t, q.CatchUp())
			observe(i)
			r, err := q.Next()
			requireOK(t, err)
			requireOK(t, q.Acknowledge(apply(t, d, r)))
		}
		requireOK(t, q.SetPaused(id, 3, true))
		requireOK(t, d.SetPaused(id, 3, true))
		group.refs[i].PauseGeneration = 3
	}
	inspect()
	for i, m := range members {
		m.checkPrevious(t, root, tips[i])
	}
	t.Log("group observations mixed_refused=2 pending=2 empty=2")
	t.Logf("history full, remaining=4/1/0 order=%v cut=%d, mixed set refused, fresh group and next update verified", order, cut)
}
