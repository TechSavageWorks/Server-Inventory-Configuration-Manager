package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

type frozenAccounts struct {
	refs    []FrozenFixture
	sources []*BufferedSource
	targets []*Target
	dirs    []string
}

// Account zero pays two units to every other account. The seed cursor
// and the number of writes before the transfer vary by member. Delay
// just the final acknowledgment of "missing" when requested.
func makeFrozenAccounts(t *testing.T, n, missing int) frozenAccounts {
	t.Helper()
	return makeAccountHistory(t, n, missing, 0)
}

func makeAccountHistory(t *testing.T, n, missing int, prior byte) frozenAccounts {
	t.Helper()
	var f frozenAccounts
	root := t.TempDir()
	for i := 0; i < n; i++ {
		seed := []byte{byte(i + 1), 6, 100, 0}
		id := measured(t, uint64(100*i+7), seed)
		id.Volume = fmt.Sprintf("account-%d", i)
		dir := filepath.Join(root, id.Volume)
		requireOK(t, os.Mkdir(dir, 0700))
		s := newBuffered(t, dir, id, 4096, 4096)
		d, err := CreateTarget(dir, id, 4096)
		requireOK(t, err)
		keep(t, d)
		receipt, err := d.InstallSeed(id, bytes.NewReader(seed))
		requireOK(t, err)
		requireOK(t, s.ConfirmSeed(receipt))
		tip := id.Boundary()
		write := func(offset, value byte, confirm bool) {
			tip = produce(t, s, tip, []byte{0, 0, 0, offset, value})
			requireOK(t, s.CatchUp())
			r, err := s.Next()
			requireOK(t, err)
			ack := apply(t, d, r)
			if confirm {
				requireOK(t, s.Acknowledge(ack))
			}
		}
		if prior != 0 {
			write(1, prior, true)
		}
		for j := 1; j <= i; j++ {
			write(3, byte(j), true)
		}
		balance := 102
		if i == 0 {
			balance = 100 - 2*(n-1)
		}
		write(1, 7, true)
		write(2, byte(balance), i != missing)
		requireOK(t, s.SetPaused(id, 1, true))
		requireOK(t, d.SetPaused(id, 1, true))
		expected := []byte{byte(i + 1), 7, byte(balance), byte(i)}
		f.refs = append(f.refs, FrozenFixture{tip, 1, sha256.Sum256(expected)})
		f.sources = append(f.sources, s)
		f.targets = append(f.targets, d)
		f.dirs = append(f.dirs, dir)
	}
	return f
}

func (f frozenAccounts) reopen(t *testing.T) {
	t.Helper()
	for i := range f.refs {
		requireOK(t, f.sources[i].Close())
		requireOK(t, f.targets[i].Close())
	}
	for i, m := range f.refs {
		id := m.Tip.Stream
		f.sources[i] = resumeBuffered(t, f.dirs[i], id)
		d, err := OpenTarget(f.dirs[i], id)
		requireOK(t, err)
		keep(t, d)
		f.targets[i] = d
	}
}

func inspectAccounts(images [][]byte) error {
	total := 0
	for i, image := range images {
		if len(image) != 4 || image[0] != byte(i+1) || image[1] != 7 || image[3] != byte(i) ||
			i != 0 && image[2] != 102 {
			return errUnbalanced
		}
		total += int(image[2])
	}
	if total != 100*len(images) {
		return errUnbalanced
	}
	return nil
}

func TestFrozenGroupRestart(t *testing.T) {
	parallelFileTrial(t)
	t.Run("mixed histories", checkMixedAccountHistories)
	for _, n := range []int{2, 3, 4, 8} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			f := makeFrozenAccounts(t, n, -1)
			g, err := NewFrozenGroup(f.refs)
			requireOK(t, err)
			requireOK(t, g.Inspect(f.sources, f.targets, inspectAccounts))
			f.reopen(t)
			// The owner can reuse its input slice without changing g.
			f.refs[1] = FrozenFixture{}
			requireOK(t, g.Inspect(f.sources, f.targets, func(images [][]byte) error {
				if len(images) != n {
					t.Fatal("wrong membership")
				}
				requireOK(t, g.CheckSources(f.sources))
				requireOK(t, g.CheckTargets(f.targets))
				return inspectAccounts(images)
			}))
		})
	}
}

// Both branches overwrite a different earlier transaction number. All
// eight final images, positions and generation numbers match their peers.
// An independently retained chain is the only distinction after restart.
func checkMixedAccountHistories(t *testing.T) {
	const n = 4
	a := makeAccountHistory(t, n, -1, 4)
	b := makeAccountHistory(t, n, -1, 5)
	a.reopen(t)
	b.reopen(t)
	for i, m := range a.refs {
		other := b.refs[i]
		if m.Tip.Digest == other.Tip.Digest {
			t.Fatal("different writes must produce different chains")
		}
		m.Tip.Digest = other.Tip.Digest
		if m != other {
			t.Fatal("branches differ outside the chain")
		}
	}
	// The low four bits select the sources from B. The high four select
	// the targets from B. Only all A or all B can match its own witness.
	const allB = 1<<(2*n) - 1
	for branch, want := range []frozenAccounts{a, b} {
		g, err := NewFrozenGroup(want.refs)
		requireOK(t, err)
		var accepted, rejected, calls int
		for mask := 0; mask <= allB; mask++ {
			src := append([]*BufferedSource(nil), a.sources...)
			dst := append([]*Target(nil), a.targets...)
			for i := 0; i < n; i++ {
				if mask&(1<<i) != 0 {
					src[i] = b.sources[i]
				}
				if mask&(1<<(n+i)) != 0 {
					dst[i] = b.targets[i]
				}
			}
			err := g.Inspect(src, dst, func(images [][]byte) error {
				calls++
				return inspectAccounts(images)
			})
			if mask == branch*allB {
				requireOK(t, err)
				accepted++
			} else {
				requireError(t, err, ErrSequence)
				rejected++
			}
		}
		if calls != 1 || accepted != 1 || rejected != 255 {
			t.Fatalf("application calls %d, accepted %d, rejected %d", calls, accepted, rejected)
		}
	}
}

// All members have reached their own tips. Only the member with a lost
// reply should report an outstanding five-byte account update.
func (f frozenAccounts) checkBacklog(t *testing.T, missing int) {
	t.Helper()
	for i, ref := range f.refs {
		pending, err := f.sources[i].Backlog()
		requireOK(t, err)
		var want uint64
		if i == missing {
			want = 1
		}
		if pending.Head != ref.Tip || !pending.Paused || pending.PauseGeneration != ref.PauseGeneration ||
			pending.Capture.Records != 0 || pending.Delivery.Records != want || pending.PayloadBytes() != int64(want)*5 {
			t.Fatalf("member %d has unexpected backlog %+v", i, pending)
		}
	}
}

func TestFrozenGroupMissingConfirmation(t *testing.T) {
	parallelFileTrial(t)
	for missing := 0; missing < 4; missing++ {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			f := makeFrozenAccounts(t, 4, missing)
			f.reopen(t)
			f.checkBacklog(t, missing)
			g, err := NewFrozenGroup(f.refs)
			requireOK(t, err)
			requireOK(t, g.InspectTargets(f.targets, inspectAccounts))
			requireError(t, g.Inspect(f.sources, f.targets, func([][]byte) error {
				t.Fatal("unconfirmed source reached application inspection")
				return nil
			}), ErrSequence)
			for i, m := range f.refs {
				id := m.Tip.Stream
				requireOK(t, f.targets[i].SetPaused(id, 2, false))
				requireOK(t, f.sources[i].SetPaused(id, 2, false))
			}
			r, err := f.sources[missing].Next()
			requireOK(t, err)
			requireOK(t, f.sources[missing].Acknowledge(apply(t, f.targets[missing], r)))
			for i, m := range f.refs {
				id := m.Tip.Stream
				requireOK(t, f.sources[i].SetPaused(id, 3, true))
				requireOK(t, f.targets[i].SetPaused(id, 3, true))
				f.refs[i].PauseGeneration = 3
			}
			f.reopen(t)
			f.checkBacklog(t, -1)
			requireError(t, g.CheckSources(f.sources), ErrPaused)
			requireError(t, g.CheckTargets(f.targets), ErrPaused)
			g, err = NewFrozenGroup(f.refs)
			requireOK(t, err)
			requireOK(t, g.Inspect(f.sources, f.targets, inspectAccounts))
		})
	}
}

// The third volume is a read-only reference for both accounts. Its seed
// is its entire history. Neither its cursor nor its bytes can reveal an
// unconfirmed seed or a missed Pause when the writer is quiet.
func TestFrozenGroupIdleVolume(t *testing.T) {
	f := makeFrozenAccounts(t, 2, -1)
	const idle = 2
	seed := []byte{2, 200} // account count and expected total
	id := measured(t, 0, seed)
	id.Volume = "ledger-terms"
	dir := t.TempDir()
	s := newBuffered(t, dir, id, 4096, 4096)
	d, err := CreateTarget(dir, id, 4096)
	requireOK(t, err)
	keep(t, d)
	_, err = d.InstallSeed(id, bytes.NewReader(seed)) // lose the reply
	requireOK(t, err)
	requireOK(t, s.SetPaused(id, 1, true))
	requireOK(t, d.SetPaused(id, 1, true))
	f.refs = append(f.refs, FrozenFixture{id.Boundary(), 1, sha256.Sum256(seed)})
	f.sources = append(f.sources, s)
	f.targets = append(f.targets, d)
	f.dirs = append(f.dirs, dir)

	check := func(images [][]byte) error {
		if len(images) != 3 || len(images[idle]) != 2 || inspectAccounts(images[:idle]) != nil {
			return errUnbalanced
		}
		terms := images[idle]
		if int(terms[0]) != idle || int(terms[1]) != int(images[0][2])+int(images[1][2]) {
			return errUnbalanced
		}
		return nil
	}
	unexpected := func([][]byte) error {
		t.Fatal("incomplete group reached application validation")
		return nil
	}
	first, err := NewFrozenGroup(f.refs)
	requireOK(t, err)
	f.reopen(t)
	// No data frames are pending. The lost seed receipt still blocks the group.
	f.checkBacklog(t, -1)
	requireOK(t, first.InspectTargets(f.targets, check))
	requireError(t, first.Inspect(f.sources, f.targets, unexpected), ErrPhase)

	// Resume the receiver first. Read back its seed instead of installing
	// it again. The source cannot apply the receipt until it also resumes.
	for i, m := range f.refs {
		requireOK(t, f.targets[i].SetPaused(m.Tip.Stream, 2, false))
	}
	f.reopen(t)
	receipt, err := f.targets[idle].SeedReceipt()
	requireOK(t, err)
	requireError(t, f.sources[idle].ConfirmSeed(receipt), ErrPaused)
	for i, m := range f.refs {
		requireOK(t, f.sources[i].SetPaused(m.Tip.Stream, 2, false))
		f.refs[i].PauseGeneration = 3
	}
	requireOK(t, f.sources[idle].ConfirmSeed(receipt))
	next, err := NewFrozenGroup(f.refs)
	requireOK(t, err)

	// No new writes. Stop before the last source and then before the
	// last receiver. Only the complete new generation can pass.
	for i, m := range f.refs[:idle] {
		requireOK(t, f.sources[i].SetPaused(m.Tip.Stream, 3, true))
		requireOK(t, f.targets[i].SetPaused(m.Tip.Stream, 3, true))
	}
	f.reopen(t)
	requireError(t, next.CheckSources(f.sources), ErrPaused)
	requireError(t, next.Inspect(f.sources, f.targets, unexpected), ErrPaused)
	requireOK(t, f.sources[idle].SetPaused(id, 3, true))
	f.reopen(t)
	requireOK(t, next.CheckSources(f.sources))
	requireError(t, next.CheckTargets(f.targets), ErrPaused)
	requireError(t, next.Inspect(f.sources, f.targets, unexpected), ErrPaused)
	requireOK(t, f.targets[idle].SetPaused(id, 3, true))
	f.reopen(t)
	f.checkBacklog(t, -1)
	requireOK(t, f.targets[idle].SetPaused(id, 3, true))
	requireError(t, f.targets[idle].SetPaused(id, 2, false), ErrSequence)
	requireError(t, f.sources[idle].SetPaused(id, 2, false), ErrSequence)
	requireError(t, first.Inspect(f.sources, f.targets, unexpected), ErrPaused)
	requireOK(t, next.Inspect(f.sources, f.targets, check))
}

func TestFrozenGroupMembership(t *testing.T) {
	f := makeFrozenAccounts(t, 4, -1)
	g, err := NewFrozenGroup(f.refs)
	requireOK(t, err)
	for _, tc := range []struct {
		name string
		edit func(*FrozenFixture)
		err  error
	}{
		{"duplicate", func(m *FrozenFixture) { m.Tip.Stream.Volume = f.refs[0].Tip.Stream.Volume }, ErrStream},
		{"other job", func(m *FrozenFixture) { m.Tip.Stream.Job += "x" }, ErrStream},
		{"other epoch", func(m *FrozenFixture) { m.Tip.Stream.Epoch = otherEpoch }, ErrEpoch},
		{"generation", func(m *FrozenFixture) { m.PauseGeneration = 2 }, ErrPaused},
		{"before seed", func(m *FrozenFixture) { m.Tip.Cursor = 1 }, ErrCheckpoint},
		{"missing image", func(m *FrozenFixture) { m.ImageDigest = [32]byte{} }, ErrCheckpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := append([]FrozenFixture(nil), f.refs...)
			tc.edit(&m[3])
			_, err := NewFrozenGroup(m)
			requireError(t, err, tc.err)
		})
	}
	for i := 0; i < 2; i++ {
		_, err := NewFrozenGroup(f.refs[:i])
		requireError(t, err, ErrCheckpoint)
	}
	requireError(t, (FrozenGroup{}).CheckTargets(nil), ErrCheckpoint)
	requireError(t, g.CheckTargets(f.targets[1:]), ErrCheckpoint)
	requireError(t, g.CheckSources(append(f.sources[:4:4], f.sources[0])), ErrCheckpoint)
	requireError(t, g.Inspect(f.sources, f.targets, nil), ErrCheckpoint)
	requireError(t, g.Inspect(f.sources[:3], f.targets, inspectAccounts), ErrCheckpoint)
	requireError(t, g.InspectTargets(f.targets[:3], inspectAccounts), ErrCheckpoint)
	a := append([]*BufferedSource(nil), f.sources...)
	a[2] = nil
	requireError(t, g.CheckSources(a), ErrCheckpoint)
	b := append([]*Target(nil), f.targets...)
	b[3] = nil
	requireError(t, g.CheckTargets(b), ErrCheckpoint)
	b[3] = f.targets[1]
	requireError(t, g.CheckTargets(b), ErrStream)
	f.sources[1], f.sources[2] = f.sources[2], f.sources[1]
	requireError(t, g.CheckSources(f.sources), ErrStream)
}

func TestFrozenGroupInspection(t *testing.T) {
	parallelFileTrial(t)
	for _, tc := range []struct {
		name string
		want error
	}{
		{"new middle write", ErrSequence},
		{"source resume", ErrPaused},
		{"target resume", ErrPaused},
		{"closed source", os.ErrClosed},
		{"closed target", os.ErrClosed},
		{"application error", errUnbalanced},
		{"balance preserved", ErrReconcile},
		{"replaced member", ErrReconcile},
		{"removed view", ErrReconcile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := makeFrozenAccounts(t, 3, -1)
			g, err := NewFrozenGroup(f.refs)
			requireOK(t, err)
			called := 0
			err = g.Inspect(f.sources, f.targets, func(images [][]byte) error {
				called++
				requireOK(t, inspectAccounts(images))
				id := f.refs[1].Tip.Stream
				switch tc.name {
				case "new middle write":
					produce(t, f.sources[1], f.refs[1].Tip, []byte{0, 0, 0, 1, 8})
				case "source resume":
					requireOK(t, f.sources[1].SetPaused(id, 2, false))
					requireOK(t, f.sources[1].SetPaused(id, 3, true))
				case "target resume":
					requireOK(t, f.targets[1].SetPaused(id, 2, false))
					requireOK(t, f.targets[1].SetPaused(id, 3, true))
				case "closed source":
					requireOK(t, f.sources[1].Close())
					f.sources[1] = resumeBuffered(t, f.dirs[1], id)
				case "closed target":
					requireOK(t, f.targets[1].Close())
					replacement, err := OpenTarget(f.dirs[1], id)
					requireOK(t, err)
					keep(t, replacement)
					f.targets[1] = replacement
				case "application error":
					return errUnbalanced
				case "balance preserved":
					images[0][2]--
					images[1][2]++
				case "replaced member":
					clean := bytes.Clone(images[1])
					images[1][2]++
					images[1] = clean
				case "removed view":
					images[2] = nil
				}
				return nil
			})
			if called != 1 {
				t.Fatal("unexpected callback count")
			}
			requireError(t, err, tc.want)
			if errors.Is(tc.want, ErrReconcile) || errors.Is(tc.want, errUnbalanced) {
				requireError(t, err, ErrReconcile)
				requireOK(t, g.Inspect(f.sources, f.targets, inspectAccounts))
			}
		})
	}
}

func TestFrozenGroupBracket(t *testing.T) {
	f := makeFrozenAccounts(t, 4, -1)
	g, err := NewFrozenGroup(f.refs)
	requireOK(t, err)
	var seen []int
	requireOK(t, g.bracket(4, func(i int, m FrozenFixture) error {
		seen = append(seen, i)
		if m != f.refs[i] {
			t.Fatal("wrong receipt order")
		}
		return nil
	}))
	if !reflect.DeepEqual(seen, []int{0, 1, 2, 3, 2, 1, 0}) {
		t.Fatal("incomplete receipt checks")
	}
	// Interrupt each previously checked member when the last is read.
	// The backward checks must catch the invalidation at every depth.
	for i := 0; i < 3; i++ {
		expired := false
		err := g.bracket(4, func(k int, _ FrozenFixture) error {
			if k == 3 {
				expired = true
			}
			if k == i && expired {
				return ErrSequence
			}
			return nil
		})
		requireError(t, err, ErrSequence)
	}
}

func TestFrozenGroupBounds(t *testing.T) {
	f := makeFrozenAccounts(t, 3, -1)
	for _, tc := range []struct {
		n  []int64
		ok bool
	}{
		{[]int64{maxFixtureImage, maxFixtureImage}, true},
		{[]int64{maxFixtureImage, maxFixtureImage - 1, 1}, true},
		{[]int64{maxFixtureImage, maxFixtureImage, 1}, false},
		{[]int64{1, maxFixtureImage + 1}, false},
		{[]int64{maxCapacity, maxCapacity}, false},
	} {
		members := append([]FrozenFixture(nil), f.refs[:len(tc.n)]...)
		for i, count := range tc.n {
			members[i].Tip.Stream.Seed.Bytes = count
		}
		g, err := NewFrozenGroup(members)
		requireOK(t, err)
		if tc.ok {
			requireOK(t, g.imageBudget())
		} else {
			requireError(t, g.imageBudget(), ErrSeed)
		}
	}
	// An incorrect independent digest stops the entire callback, even
	// though all three receipts are individually current.
	f.refs[2].ImageDigest[0] ^= 1
	g, err := NewFrozenGroup(f.refs)
	requireOK(t, err)
	requireOK(t, g.CheckTargets(f.targets))
	requireError(t, g.Inspect(f.sources, f.targets, func([][]byte) error {
		t.Fatal("validator saw an unverified member")
		return nil
	}), ErrReconcile)
}

// Multiple inspectors can reach application validation together.
// Invalidate the common reference only once all callbacks have the
// complete images, then require every observer to reject the group.
func TestFrozenGroupConcurrentObservers(t *testing.T) {
	for _, side := range []string{"source", "target"} {
		t.Run(side, func(t *testing.T) {
			f := makeFrozenAccounts(t, 4, -1)
			g, err := NewFrozenGroup(f.refs)
			requireOK(t, err)
			const readers = 4
			ready := make(chan struct{}, readers)
			release := make(chan struct{})
			result := make(chan error, readers)
			var observers sync.WaitGroup
			defer observers.Wait()
			var unblock sync.Once
			done := func() { unblock.Do(func() { close(release) }) }
			defer done()
			for i := 0; i < readers; i++ {
				observers.Add(1)
				go func() {
					defer observers.Done()
					result <- g.Inspect(f.sources, f.targets, func(images [][]byte) error {
						if err := inspectAccounts(images); err != nil {
							return err
						}
						ready <- struct{}{}
						<-release
						return nil
					})
				}()
			}
			timeout := time.After(15 * time.Second)
			for i := 0; i < readers; i++ {
				select {
				case <-ready:
				case err := <-result:
					t.Fatalf("observer finished before validation: %v", err)
				case <-timeout:
					t.Fatal("inspectors blocked one another")
				}
			}
			want := ErrSequence
			if side == "source" {
				produce(t, f.sources[2], f.refs[2].Tip, []byte{0, 0, 0, 1, 8})
			} else {
				want = ErrPaused
				id := f.refs[2].Tip.Stream
				requireOK(t, f.targets[2].SetPaused(id, 2, false))
				requireOK(t, f.targets[2].SetPaused(id, 3, true))
			}
			done()
			for i := 0; i < readers; i++ {
				requireError(t, <-result, want)
			}
		})
	}
}
