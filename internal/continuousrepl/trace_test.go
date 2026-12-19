package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"math"
	"testing"
)

func tracePair(t *testing.T, cursor uint64) (FrozenGroup, FrozenGroup, []FixtureTrace) {
	t.Helper()
	base := []byte("abcd")
	id := measured(t, cursor, base)
	peer := id
	peer.Volume += "-peer"
	prior, err := id.Boundary().Advance([]byte{0, 0, 0, 1, 'B'})
	requireOK(t, err)
	image := []byte("aBcd")
	members := []FrozenFixture{
		{prior, 1, sha256.Sum256(image)},
		{peer.Boundary(), 1, peer.Seed.Digest},
	}
	previous := witnessGroup(t, members)
	traces := []FixtureTrace{
		{prior, image, [][]byte{{0, 0, 0, 1, 'x', 'y'}, {0, 0, 0, 2, 'z', '!'}}},
		{peer.Boundary(), base, nil},
	}
	for _, change := range traces[0].Changes {
		members[0].Tip, err = members[0].Tip.Advance(change)
		requireOK(t, err)
	}
	members[0].ImageDigest = sha256.Sum256([]byte("axz!"))
	members[0].PauseGeneration, members[1].PauseGeneration = 3, 3
	return previous, witnessGroup(t, members), traces
}

// A later cursor and exact final bytes are insufficient. The first
// operation in the supplied suffix overwrites the fork's different byte.
func TestWriterPinOverwrittenFork(t *testing.T) {
	previous, next, traces := tracePair(t, math.MaxUint64-3)
	dir := t.TempDir()
	w := startWitness(t, dir, previous)
	op := [16]byte{39}
	requireOK(t, w.Reserve(previous, op))
	ctx := context.Background()
	fork := append([]FrozenFixture(nil), next.members...)
	tip, err := traces[0].From.Stream.Boundary().Advance([]byte{0, 0, 0, 1, 'X'})
	requireOK(t, err)
	for _, data := range traces[0].Changes {
		tip, err = tip.Advance(data)
		requireOK(t, err)
	}
	if tip.Cursor != math.MaxUint64 || tip.Digest == fork[0].Tip.Digest {
		t.Fatal("invalid fork")
	}
	fork[0].Tip = tip
	pin, err := witnessGroup(t, fork).WriterPinFromTrace(ctx, previous, traces)
	requireError(t, err, ErrSequence)
	if pin != nil {
		t.Fatal("released a fork")
	}
	requireOK(t, w.Close())
	w = restartWitness(t, dir)
	_, err = w.ReadPin(previous.WriterPin)
	requireError(t, err, ErrWriterPin)
	_, err = w.ReadPin(next.WriterPin)
	requireError(t, err, ErrWriterPin)
	pin, err = next.WriterPinFromTrace(ctx, previous, traces)
	requireOK(t, err)
	if string(traces[0].Image) != "aBcd" || string(traces[1].Image) != "abcd" {
		t.Fatal("mutated writer evidence")
	}
	want, err := next.WriterPin()
	requireOK(t, err)
	if !bytes.Equal(pin, want) {
		t.Fatal("changed pin format")
	}
	requireOK(t, w.Commit(previous, next, op))
	_, err = w.ReadPin(func() ([]byte, error) { return pin, nil })
	requireOK(t, err)
}

func TestWriterPinTraceRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		alter func([]FrozenFixture, []FixtureTrace)
		want  error
	}{
		{"wrong-start", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].From.Digest[0] ^= 1 }, ErrSequence},
		{"swapped-streams", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0], tr[1] = tr[1], tr[0] }, ErrSequence},
		{"swapped-members", func(m []FrozenFixture, _ []FixtureTrace) { m[0], m[1] = m[1], m[0] }, ErrStream},
		{"stale-generation", func(m []FrozenFixture, _ []FixtureTrace) { m[0].PauseGeneration, m[1].PauseGeneration = 1, 1 }, ErrSequence},
		{"resumed", func(m []FrozenFixture, _ []FixtureTrace) { m[0].PauseGeneration, m[1].PauseGeneration = 4, 4 }, ErrCheckpoint},
		{"seed", func(m []FrozenFixture, _ []FixtureTrace) { m[0].Tip.Stream.Seed.Digest[0] ^= 1 }, ErrSeed},
		{"short-image", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Image = tr[0].Image[:3] }, ErrSeed},
		{"overwritten-start", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Image[1] ^= 1 }, ErrWriterPin},
		{"unchanged-peer", func(_ []FrozenFixture, tr []FixtureTrace) { tr[1].Image[0] ^= 1 }, ErrWriterPin},
		{"missing", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Changes = tr[0].Changes[1:] }, ErrSequence},
		{"extra", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Changes = append(tr[0].Changes, tr[0].Changes[0]) }, ErrSequence},
		{"reordered", func(_ []FrozenFixture, tr []FixtureTrace) { c := tr[0].Changes; c[0], c[1] = c[1], c[0] }, ErrSequence},
		{"altered-overwrite", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Changes[0][5] ^= 1 }, ErrSequence},
		{"empty-write", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Changes[1] = []byte{0, 0, 0, 0} }, ErrPayload},
		{"past-end", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Changes[1][3] = 3 }, ErrPayload},
		{"large-offset", func(_ []FrozenFixture, tr []FixtureTrace) { tr[0].Changes[1][0] = 255 }, ErrPayload},
		{"wrong-image", func(m []FrozenFixture, _ []FixtureTrace) { m[0].ImageDigest[0] ^= 1 }, ErrWriterPin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, next, traces := tracePair(t, 107)
			members := append([]FrozenFixture(nil), next.members...)
			tc.alter(members, traces)
			pin, err := witnessGroup(t, members).WriterPinFromTrace(context.Background(), old, traces)
			requireError(t, err, tc.want)
			if pin != nil {
				t.Fatal("unexpected pin")
			}
		})
	}
}

func TestWriterPinTraceLimits(t *testing.T) {
	ctx := context.Background()
	old, next, traces := tracePair(t, 100)
	check := func(ctx context.Context, a, b FrozenGroup, tr []FixtureTrace, want error) {
		t.Helper()
		pin, err := b.WriterPinFromTrace(ctx, a, tr)
		requireError(t, err, want)
		if pin != nil {
			t.Fatal("unexpected publication")
		}
	}
	check(ctx, old, next, traces[:1], ErrCheckpoint)
	check(ctx, FrozenGroup{}, FrozenGroup{}, nil, ErrCheckpoint)
	check(ctx, next, old, traces, ErrSequence)
	stop, cancel := context.WithCancel(ctx)
	cancel()
	check(stop, old, next, traces, context.Canceled)
	// Exercise the group budget before attempting to read an oversized image.
	members := append([]FrozenFixture(nil), next.members...)
	members[0].Tip.Stream.Seed.Bytes = maxFixtureImage + 1
	check(ctx, old, witnessGroup(t, members), traces, ErrSeed)
}
