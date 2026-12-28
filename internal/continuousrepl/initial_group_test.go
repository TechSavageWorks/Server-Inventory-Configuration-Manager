package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
)

// Each pair has a separate writer log and two changes that leave the
// seed bytes unchanged. Both are closed and reopened at the same stop.
func frozenInitialPairs(t *testing.T) (FrozenGroup, []InitialSync, []FixtureTrace, []byte) {
	t.Helper()
	ctx := context.Background()
	var pairs []InitialSync
	var traces []FixtureTrace
	var members []FrozenFixture
	for lane := 0; lane < 2; lane++ {
		seed := bytes.Repeat([]byte{'s'}, 4096+lane)
		s := startMixed(t, seed, 1, lane, 2, 64)
		s.pause(t, false)
		requireOK(t, s.CopySeed(ctx, s.id, bytes.NewReader(seed)))
		for i := 0; i < 2; i++ {
			data := initialPatch(i, len(seed))
			tip, err := s.Writer.Append(s.tip, data)
			requireOK(t, err)
			s.tip = tip
			s.trace.Changes = append(s.trace.Changes, data)
		}
		s.flush(t)
		s.pause(t, true)
		s.reopen(t)
		members = append(members, FrozenFixture{s.tip, s.generation, s.id.Seed.Digest})
		pairs = append(pairs, s.InitialSync)
		traces = append(traces, s.trace)
	}
	g, err := NewFrozenGroup(members)
	requireOK(t, err)
	pin, err := g.WriterPin()
	requireOK(t, err)
	return g, pairs, traces, pin
}

// An earlier per-member check cannot cover changes during the later
// cross-file application check. Exercise both ends of the frozen group.
func TestInitialGroupEvidence(t *testing.T) {
	t.Parallel()
	for i, mode := range []string{"lost", "delivery", "capture", "retention", "head", "seed", "frame", "target", "read"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			g, pairs, traces, pin := frozenInitialPairs(t)
			latest := func() ([]byte, error) { return pin, nil }
			s := pairs[i%2]
			called := 0
			err := g.InspectInitial(ctx, pairs, traces, latest, func(images [][]byte) error {
				called++
				if !bytes.Equal(images[0], traces[0].Image) || !bytes.Equal(images[1], traces[1].Image) {
					t.Fatal("incorrect initial images")
				}
				var file journalFile
				var offset int64
				switch mode {
				case "lost":
					return s.Writer.MarkLost(traces[i%2].From.Stream)
				case "read":
					s.Writer.log.file = failedInitialRead{s.Writer.log.file}
					return nil
				case "retention":
					file = s.Writer.log.file
				case "capture":
					file = s.Source.input.file
				case "delivery":
					file = s.Source.file
				case "head":
					f := s.Source.fence.file.(*os.File)
					info, e := f.Stat()
					requireOK(t, e)
					requireOK(t, f.Truncate(info.Size()+1))
					return f.Sync()
				case "seed", "frame", "target":
					file = s.Target.file
					if mode != "target" {
						offset = headerSize
					}
					if mode == "frame" {
						offset += int64(len(traces[i%2].Image)) + frameHeader
					}
				}
				var b [1]byte
				requireOK(t, chunkRead(file, b[:], offset))
				b[0] ^= 1
				requireOK(t, writeAt(file, b[:], offset))
				return file.Sync()
			})
			if called != 1 || !errors.Is(err, ErrReconcile) || mode == "read" && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("group evidence %s: called=%d err=%v", mode, called, err)
			}
			if g.InspectInitial(ctx, pairs, traces, latest, func([][]byte) error {
				t.Fatal("validated without current evidence")
				return nil
			}) == nil {
				t.Fatal("accepted damaged evidence")
			}
		})
	}
}

// Errors and control changes at either pin read must block success.
// A valid replacement cannot substitute for the observed open handles.
func TestInitialGroupControl(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	g, pairs, traces, pin := frozenInitialPairs(t)
	latest := func() ([]byte, error) { return bytes.Clone(pin), nil }
	never := func([][]byte) error { t.Fatal("validated an unverified group"); return nil }
	for _, bad := range [][]InitialSync{nil, pairs[:1], {pairs[0], {}}, {pairs[0], pairs[0]}} {
		if g.InspectInitial(ctx, bad, traces, latest, never) == nil {
			t.Fatal("accepted wrong member")
		}
	}
	requireError(t, g.InspectInitial(ctx, pairs, traces[:1], latest, never), ErrCheckpoint)
	requireError(t, g.InspectInitial(ctx, pairs, traces, nil, never), ErrCheckpoint)
	requireError(t, g.InspectInitial(ctx, pairs, traces, latest, nil), ErrCheckpoint)
	requireError(t, g.InspectInitial(ctx, pairs, traces, func() ([]byte, error) { return nil, io.ErrClosedPipe }, never), io.ErrClosedPipe)
	requireError(t, g.InspectInitial(ctx, pairs, []FixtureTrace{traces[1], traces[0]}, latest, never), ErrSeed)
	bad := append([]FixtureTrace(nil), traces...)
	bad[1].Changes = bad[1].Changes[1:]
	requireError(t, g.InspectInitial(ctx, pairs, bad, latest, never), ErrSequence)
	bad[1].Changes = append([][]byte(nil), traces[1].Changes...)
	bad[1].Changes[0] = bytes.Clone(bad[1].Changes[0])
	bad[1].Changes[0][4] ^= 1
	requireError(t, g.InspectInitial(ctx, pairs, bad, latest, never), ErrSequence)
	requireError(t, g.InspectInitial(ctx, pairs, traces, latest, func(images [][]byte) error {
		images[1][0] ^= 1
		return nil
	}), ErrReconcile)
	requireError(t, g.InspectInitial(ctx, pairs, traces, latest, func([][]byte) error { return io.ErrUnexpectedEOF }), io.ErrUnexpectedEOF)
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	requireError(t, g.InspectInitial(canceled, pairs, traces, latest, func([][]byte) error { cancel(); return nil }), context.Canceled)
	requireError(t, g.InspectInitial(canceled, pairs, traces, latest, never), context.Canceled)
	var reads, calls int
	err := g.InspectInitial(ctx, pairs, traces, func() ([]byte, error) {
		reads++
		if reads == 2 {
			return nil, nil
		}
		return latest()
	}, func([][]byte) error { calls++; return nil })
	requireError(t, err, ErrWriterPin)
	if reads != 2 || calls != 1 {
		t.Fatal("pin read order", reads, calls)
	}
	requireOK(t, g.InspectInitial(ctx, pairs, traces, latest, func([][]byte) error { return nil }))

	_, replacement, _, newPin := frozenInitialPairs(t)
	if !bytes.Equal(newPin, pin) {
		t.Fatal("different stop")
	}
	original := pairs[0].Writer
	reads = 0
	err = g.InspectInitial(ctx, pairs, traces, func() ([]byte, error) {
		reads++
		if reads == 1 {
			pairs[0] = replacement[0]
		} else {
			requireOK(t, original.MarkLost(traces[0].From.Stream))
		}
		return latest()
	}, func([][]byte) error { return nil })
	requireError(t, err, ErrReconcile)
	if reads != 2 {
		t.Fatal(reads)
	}
	requireOK(t, g.InspectInitial(ctx, replacement, traces, latest, func([][]byte) error { return nil }))
}
