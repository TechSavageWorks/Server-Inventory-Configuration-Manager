package continuousrepl

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var errUnbalanced = errors.New("synthetic transfer is incomplete")

func checkBalance(image []byte) error {
	if len(image) != 4 || int(image[0])+int(image[1]) != 100 {
		return errUnbalanced
	}
	return nil
}

func freezePair(t *testing.T, dir string, finish bool) (*BufferedSource, *Target, FrozenFixture) {
	t.Helper()
	image := []byte{50, 50, 0, 0}
	id := measured(t, 100, image)
	q, dst := stagedPair(t, dir, id, string(image))
	tip := id.Boundary()
	for i, value := range []byte{40, 60} {
		if i == 1 && !finish {
			break
		}
		tip = produce(t, q, tip, []byte{0, 0, 0, byte(i), value})
		image[i] = value
		requireOK(t, q.CatchUp())
		r, err := q.Next()
		requireOK(t, err)
		requireOK(t, q.Acknowledge(apply(t, dst, r)))
	}
	requireOK(t, q.SetPaused(id, 1, true))
	requireOK(t, dst.SetPaused(id, 1, true))
	return q, dst, FrozenFixture{tip, 1, sha256.Sum256(image)}
}

func TestFrozenFixtureConsistency(t *testing.T) {
	for _, finish := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "pair")
		q, dst, witness := freezePair(t, dir, finish)
		requireOK(t, q.Close())
		requireOK(t, dst.Close())
		q = resumeBuffered(t, dir, witness.Tip.Stream)
		dst, err := OpenTarget(dir, witness.Tip.Stream)
		requireOK(t, err)
		keep(t, dst)
		err = q.InspectFrozen(dst, witness, checkBalance)
		if finish {
			requireOK(t, err)
		} else {
			requireError(t, err, errUnbalanced)
		}
		src, err := q.Progress()
		requireOK(t, err)
		target, err := dst.Progress()
		requireOK(t, err)
		if !src.Paused || !target.Paused || src.AppliedCursor != witness.Tip.Cursor || target.AppliedCursor != src.AppliedCursor {
			t.Fatal("inspection changed the pair")
		}
	}
}

func TestFrozenSeparateEndpoints(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pair")
	q, dst, witness := freezePair(t, dir, true)
	id := witness.Tip.Stream
	requireOK(t, dst.Close())
	requireOK(t, q.CheckFrozenSource(witness.Tip, 1))
	requireOK(t, q.Close())

	dst, err := OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, dst)
	requireOK(t, dst.InspectFrozen(witness, checkBalance))
	requireError(t, dst.InspectFrozen(witness, nil), ErrCheckpoint)
	bad := witness
	bad.ImageDigest[0] ^= 1
	requireError(t, dst.InspectFrozen(bad, checkBalance), ErrReconcile)
	bad = witness
	bad.Tip.Cursor = id.Seed.Cursor - 1
	requireError(t, dst.InspectFrozen(bad, checkBalance), ErrSequence)
	bad = witness
	bad.Tip.Stream.Epoch = otherEpoch
	requireError(t, dst.InspectFrozen(bad, checkBalance), ErrEpoch)
	requireError(t, dst.InspectFrozen(witness, func([]byte) error {
		requireOK(t, dst.SetPaused(id, 2, false))
		requireOK(t, dst.SetPaused(id, 3, true))
		return nil
	}), ErrPaused)
	requireOK(t, dst.Close())

	q = resumeBuffered(t, dir, id)
	requireOK(t, q.CheckFrozenSource(witness.Tip, 1))
	requireError(t, q.CheckFrozenSource(witness.Tip, 3), ErrPaused)
	// A successful remote observation cannot cover a subsequent local write.
	produce(t, q, witness.Tip, []byte{0, 0, 0, 1, 59})
	requireError(t, q.CheckFrozenSource(witness.Tip, 1), ErrSequence)
}

func TestFrozenTargetReceipt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pair")
	q, dst, witness := freezePair(t, dir, true)
	tip := witness.Tip
	requireOK(t, q.Close())
	requireOK(t, dst.CheckFrozenTarget(tip, 1))
	requireOK(t, dst.Close())
	requireError(t, dst.CheckFrozenTarget(tip, 1), os.ErrClosed)
	requireError(t, (*Target)(nil).CheckFrozenTarget(tip, 1), ErrCheckpoint)
	requireError(t, new(Target).CheckFrozenTarget(tip, 1), ErrCheckpoint)
	dst, err := OpenTarget(dir, tip.Stream)
	requireOK(t, err)
	keep(t, dst)
	before, err := dst.Progress()
	requireOK(t, err)
	requireOK(t, dst.CheckFrozenTarget(tip, 1))
	bad := tip
	bad.Digest[0] ^= 1
	requireError(t, dst.CheckFrozenTarget(bad, 1), ErrSequence)
	bad = tip
	bad.Cursor--
	requireError(t, dst.CheckFrozenTarget(bad, 1), ErrSequence)
	bad.Cursor = tip.Stream.Seed.Cursor - 1
	requireError(t, dst.CheckFrozenTarget(bad, 1), ErrSequence)
	bad = tip
	bad.Stream.Epoch = otherEpoch
	requireError(t, dst.CheckFrozenTarget(bad, 1), ErrEpoch)
	requireError(t, dst.CheckFrozenTarget(tip, 3), ErrPaused)
	after, err := dst.Progress()
	requireOK(t, err)
	if after != before {
		t.Fatal("receipt check changed the journal")
	}
	requireOK(t, dst.SetPaused(tip.Stream, 2, false))
	requireError(t, dst.CheckFrozenTarget(tip, 2), ErrPaused)
	requireOK(t, dst.SetPaused(tip.Stream, 3, true))
	requireError(t, dst.CheckFrozenTarget(tip, 1), ErrPaused)
	requireOK(t, dst.CheckFrozenTarget(tip, 3))
}

func TestFrozenSeparateUnconfirmedReceipt(t *testing.T) {
	q, dst, witness := freezePair(t, filepath.Join(t.TempDir(), "pair"), false)
	id := witness.Tip.Stream
	requireOK(t, dst.SetPaused(id, 2, false))
	requireOK(t, q.SetPaused(id, 2, false))
	tip := produce(t, q, witness.Tip, []byte{0, 0, 0, 1, 60})
	requireOK(t, q.CatchUp())
	r, err := q.Next()
	requireOK(t, err)
	_ = apply(t, dst, r) // reply lost after durable apply
	requireOK(t, q.SetPaused(id, 3, true))
	requireOK(t, dst.SetPaused(id, 3, true))
	next := FrozenFixture{tip, 3, sha256.Sum256([]byte{40, 60, 0, 0})}
	requireOK(t, dst.InspectFrozen(next, checkBalance))
	requireError(t, q.CheckFrozenSource(tip, 3), ErrSequence)
	requireError(t, q.InspectFrozen(dst, next, checkBalance), ErrSequence)
}

func TestFrozenFixtureGuards(t *testing.T) {
	for _, stage := range []string{"no-validator", "wrong-hash", "wrong-tip", "stale-pause", "resumed", "new-input", "concurrent-input", "concurrent-resume", "tampered-copy", "damaged-head", "damaged-history"} {
		t.Run(stage, func(t *testing.T) {
			q, dst, witness := freezePair(t, filepath.Join(t.TempDir(), "pair"), true)
			id := witness.Tip.Stream
			verify := checkBalance
			want := ErrReconcile
			switch stage {
			case "no-validator":
				verify = nil
				want = ErrCheckpoint
			case "wrong-hash":
				witness.ImageDigest[0] ^= 1
			case "wrong-tip":
				witness.Tip.Digest[0] ^= 1
				want = ErrSequence
			case "stale-pause":
				witness.PauseGeneration = 3
				want = ErrPaused
			case "resumed":
				requireOK(t, dst.SetPaused(id, 2, false))
				want = ErrPaused
			case "new-input":
				produce(t, q, witness.Tip, []byte{0, 0, 0, 0, 39})
				want = ErrSequence
			case "concurrent-input":
				verify = func([]byte) error { produce(t, q, witness.Tip, []byte{0, 0, 0, 0, 39}); return nil }
				want = ErrSequence
			case "concurrent-resume":
				verify = func([]byte) error {
					requireOK(t, dst.SetPaused(id, 2, false))
					requireOK(t, dst.SetPaused(id, 3, true))
					return nil
				}
				want = ErrPaused
			case "tampered-copy":
				verify = func(image []byte) error { image[1]++; return nil }
			case "damaged-head":
				_, err := q.fence.file.WriteAt(make([]byte, 32), 0)
				requireOK(t, err)
			case "damaged-history":
				_, err := dst.file.WriteAt([]byte{0xff}, dst.state.dataOffset()+frameHeader)
				requireOK(t, err)
			}
			requireError(t, q.InspectFrozen(dst, witness, verify), want)
		})
	}
}
