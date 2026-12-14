package continuousrepl

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type pairedFixture struct {
	sources [2]*BufferedSource
	targets [2]*Target
	dirs    [2]string
	witness FrozenPair
}

// Different seed cursors and different numbers of changes. Both sides
// carry the same independently expected transaction number in byte one.
func frozenTransfer(t *testing.T, unconfirmed bool) pairedFixture {
	t.Helper()
	var f pairedFixture
	root := t.TempDir()
	for i, vol := range []string{"debit", "credit"} {
		dir := filepath.Join(root, vol)
		seed := []byte{50, 0}
		if i == 0 {
			seed[1] = 1
		}
		id := measured(t, 10+uint64(90*i), seed)
		id.Volume = vol
		s, d := stagedPair(t, dir, id, string(seed))
		tip := id.Boundary()
		final := []byte{byte(40 + 20*i), 1}
		for j := 0; j <= i; j++ {
			tip = produce(t, s, tip, []byte{0, 0, 0, byte(j), final[j]})
			requireOK(t, s.CatchUp())
			r, err := s.Next()
			requireOK(t, err)
			ack := apply(t, d, r)
			if !unconfirmed || i != 1 || j != 1 {
				requireOK(t, s.Acknowledge(ack))
			}
		}
		requireOK(t, s.SetPaused(id, 1, true))
		requireOK(t, d.SetPaused(id, 1, true))
		f.sources[i], f.targets[i], f.dirs[i] = s, d, dir
		f.witness[i] = FrozenFixture{tip, 1, sha256.Sum256(final)}
	}
	return f
}

func (f *pairedFixture) restart(t *testing.T) {
	t.Helper()
	for i := range f.dirs {
		requireOK(t, f.sources[i].Close())
		requireOK(t, f.targets[i].Close())
	}
	for i := range f.dirs {
		id := f.witness[i].Tip.Stream
		f.sources[i] = resumeBuffered(t, f.dirs[i], id)
		dst, err := OpenTarget(f.dirs[i], id)
		requireOK(t, err)
		keep(t, dst)
		f.targets[i] = dst
	}
}

func checkTransfer(b [2][]byte) error {
	x, y := b[0], b[1]
	if len(x) != 2 || len(y) != 2 || int(x[0])+int(y[0]) != 100 || x[1] != 1 || y[1] != x[1] {
		return errUnbalanced
	}
	return nil
}

func TestFrozenPairRestart(t *testing.T) {
	f := frozenTransfer(t, false)
	f.restart(t)
	p := f.witness
	if p[0].Tip.Cursor != 11 || p[1].Tip.Cursor != 102 {
		t.Fatal("wrong member cursors")
	}
	requireOK(t, p.CheckSources(f.sources))
	requireOK(t, p.InspectTargets(f.targets, checkTransfer))
	requireOK(t, p.CheckSources(f.sources))
	// A local capture after the receiver inspection invalidates the pair,
	// even though both receivers still match the old writer witness.
	produce(t, f.sources[0], p[0].Tip, []byte{0, 0, 0, 0, 39})
	requireOK(t, p.CheckTargets(f.targets))
	requireError(t, p.CheckSources(f.sources), ErrSequence)
	f.restart(t)
	requireError(t, p.CheckSources(f.sources), ErrSequence)
}

func TestFrozenPairMissingConfirmation(t *testing.T) {
	f := frozenTransfer(t, true)
	f.restart(t)
	p := f.witness
	requireOK(t, p.InspectTargets(f.targets, checkTransfer))
	requireError(t, p.CheckSources(f.sources), ErrSequence)
	// Resume in the existing target-first order and repeat the final
	// change. The duplicate must not apply a second credit.
	for i, m := range p {
		id := m.Tip.Stream
		requireOK(t, f.targets[i].SetPaused(id, 2, false))
		requireOK(t, f.sources[i].SetPaused(id, 2, false))
	}
	last, err := f.sources[1].Next()
	requireOK(t, err)
	requireOK(t, f.sources[1].Acknowledge(apply(t, f.targets[1], last)))
	for i, m := range p {
		id := m.Tip.Stream
		requireOK(t, f.sources[i].SetPaused(id, 3, true))
		requireOK(t, f.targets[i].SetPaused(id, 3, true))
	}
	f.restart(t)
	requireError(t, p.CheckSources(f.sources), ErrPaused)
	requireError(t, p.CheckTargets(f.targets), ErrPaused)
	for i := range p {
		p[i].PauseGeneration = 3
	}
	requireOK(t, p.CheckSources(f.sources))
	requireOK(t, p.InspectTargets(f.targets, checkTransfer))
	requireOK(t, p.CheckSources(f.sources))
}

func TestFrozenPairMembership(t *testing.T) {
	f := frozenTransfer(t, false)
	p := f.witness
	requireError(t, p.InspectTargets(f.targets, nil), ErrCheckpoint)
	requireError(t, p.CheckSources([2]*BufferedSource{nil, f.sources[1]}), ErrCheckpoint)
	requireError(t, p.CheckSources([2]*BufferedSource{f.sources[0], {}}), ErrCheckpoint)
	requireError(t, p.CheckTargets([2]*Target{f.targets[0], nil}), ErrCheckpoint)
	requireError(t, p.CheckTargets([2]*Target{f.targets[1], f.targets[0]}), ErrStream)
	requireError(t, p.CheckSources([2]*BufferedSource{f.sources[0], f.sources[0]}), ErrStream)
	for _, tc := range []struct {
		name   string
		mutate func(*FrozenPair)
		want   error
	}{
		{"other job", func(w *FrozenPair) { w[1].Tip.Stream.Job += "x" }, ErrStream},
		{"same volume", func(w *FrozenPair) { w[1].Tip.Stream.Volume = w[0].Tip.Stream.Volume }, ErrStream},
		{"epoch", func(w *FrozenPair) { w[0].Tip.Stream.Epoch = otherEpoch }, ErrEpoch},
		{"seed", func(w *FrozenPair) { w[0].Tip.Stream.Seed.Digest[1] ^= 1 }, ErrSeed},
		{"missing tip", func(w *FrozenPair) { w[0].Tip.Digest = [32]byte{} }, ErrCheckpoint},
		{"prior cursor", func(w *FrozenPair) { w[1].Tip.Cursor-- }, ErrSequence},
		{"before seed", func(w *FrozenPair) { w[0].Tip.Cursor = 0 }, ErrCheckpoint},
		{"changed chain", func(w *FrozenPair) { w[1].Tip.Digest[0] ^= 1 }, ErrSequence},
		{"pause generations", func(w *FrozenPair) { w[0].PauseGeneration = 3 }, ErrPaused},
		{"missing image", func(w *FrozenPair) { w[1].ImageDigest = [32]byte{} }, ErrCheckpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := p
			tc.mutate(&w)
			requireError(t, w.CheckSources(f.sources), tc.want)
			requireError(t, w.InspectTargets(f.targets, func([2][]byte) error { t.Fatal("ran validator after rejection"); return nil }), tc.want)
		})
	}
	bad := p
	bad[0].ImageDigest = p[1].ImageDigest
	requireError(t, bad.InspectTargets(f.targets, checkTransfer), ErrReconcile)
	requireOK(t, p.CheckSources(f.sources))
	requireOK(t, p.InspectTargets(f.targets, checkTransfer))
}

func TestFrozenPairValidation(t *testing.T) {
	for _, stage := range []string{"debit", "credit", "invariant", "resume", "close", "new write"} {
		t.Run(stage, func(t *testing.T) {
			f := frozenTransfer(t, false)
			p := f.witness
			requireOK(t, p.CheckSources(f.sources))
			called := 0
			err := p.InspectTargets(f.targets, func(images [2][]byte) error {
				called++
				requireOK(t, checkTransfer(images))
				// Exercise reentrancy while the validator has both images.
				requireOK(t, p.CheckTargets(f.targets))
				switch stage {
				case "debit":
					images[0][0]++
				case "credit":
					images[1][0]--
				case "invariant":
					return errUnbalanced
				case "resume":
					id := p[1].Tip.Stream
					requireOK(t, f.targets[1].SetPaused(id, 2, false))
					requireOK(t, f.targets[1].SetPaused(id, 3, true))
				case "close":
					requireOK(t, f.targets[0].Close())
				case "new write":
					produce(t, f.sources[1], p[1].Tip, []byte{0, 0, 0, 1, 2})
				}
				return nil
			})
			if called != 1 {
				t.Fatal("unexpected validation count")
			}
			switch stage {
			case "resume":
				requireError(t, err, ErrPaused)
			case "close":
				requireError(t, err, os.ErrClosed)
			case "new write":
				requireOK(t, err)
				requireError(t, p.CheckSources(f.sources), ErrSequence)
			default:
				requireError(t, err, ErrReconcile)
				if stage == "invariant" && !errors.Is(err, errUnbalanced) {
					t.Fatal("lost application error")
				}
				requireOK(t, p.InspectTargets(f.targets, checkTransfer))
			}
		})
	}
}
