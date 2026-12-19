package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

// The receiver has committed the record, but its reply is still in flight
// when both sides pause and resume. The old caller must not recycle the
// record or consume new input until a fresh delivery confirms the receipt.
func TestDrainAcrossResume(t *testing.T) {
	for _, mode := range []string{"single", "paced"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir() + "/pair"
			id, _ := selectorIDs(t)
			q, dst := stagedPair(t, dir, id, "0000")
			first := produce(t, q, id.Boundary(), []byte{0, 0, 0, 0, '1'})
			var tip Position
			send := func(_ context.Context, r Record) ([]byte, error) {
				reply, err := apply(t, dst, r).MarshalBinary()
				requireOK(t, err)
				requireOK(t, q.SetPaused(id, 1, true))
				requireOK(t, dst.SetPaused(id, 1, true))
				tip = produce(t, q, first, []byte{0, 0, 0, 1, '2'})
				requireOK(t, dst.SetPaused(id, 2, false))
				requireOK(t, q.SetPaused(id, 2, false))
				return reply, nil
			}
			ctx := context.Background()
			if mode == "paced" {
				s, err := q.DrainPaced(ctx, 1<<20, send)
				requireError(t, err, ErrPaused)
				if s.AttemptedBytes != 5 || s.ConfirmedBytes != 0 || s.ConfirmedRecords != 0 || s.InitialBacklog != 1 || s.FinalBacklog != 2 {
					t.Fatalf("late reply changed pacing totals: %+v", s)
				}
			} else {
				n, err := q.Drain(ctx, send)
				requireError(t, err, ErrPaused)
				if n != 0 {
					t.Fatalf("late reply confirmed %d records", n)
				}
			}
			requireOK(t, q.Close())
			requireOK(t, dst.Close())

			q = resumeBuffered(t, dir, id)
			dst, err := OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			src, recv := progress(t, q.journal), progress(t, dst.journal)
			if src.Paused || recv.Paused || src.PauseGeneration != 2 || recv.PauseGeneration != 2 ||
				src.Applied != 0 || src.Captured != 1 || recv.Applied != 1 {
				t.Fatalf("unexpected restart positions: source %+v, target %+v", src, recv)
			}
			_, err = q.nextForDrain(0)
			requireError(t, err, ErrPaused)
			n, err := q.Drain(ctx, func(_ context.Context, r Record) ([]byte, error) {
				return apply(t, dst, r).MarshalBinary()
			})
			requireOK(t, err)
			image, got, err := dst.FixtureImage()
			requireOK(t, err)
			if n != 2 || got != tip || string(image) != "1200" || progress(t, q.journal).Applied != 2 {
				t.Fatal("retry did not confirm the duplicate and the write captured during Pause")
			}
		})
	}
}

func TestDrainBoundaries(t *testing.T) {
	for _, point := range []string{"cancel", "pause", "lost", "bad-proof", "advance"} {
		t.Run(point, func(t *testing.T) {
			dir := t.TempDir()
			id, _ := selectorIDs(t)
			q, dst := stagedPair(t, dir+"/pair", id, "0000")
			tip := produce(t, q, id.Boundary(), []byte{0, 0, 0, 0, '1'})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			want := io.ErrUnexpectedEOF
			count, err := q.Drain(ctx, func(_ context.Context, r Record) ([]byte, error) {
				proof := apply(t, dst, r)
				switch point {
				case "cancel":
					cancel()
					want = context.Canceled
				case "pause":
					requireOK(t, q.SetPaused(id, 1, true))
					want = ErrPaused
				case "lost":
					return nil, io.ErrUnexpectedEOF
				case "bad-proof":
					want = ErrPayload
					return []byte("bad"), nil
				case "advance":
					tip = produce(t, q, tip, []byte{0, 0, 0, 1, '2'})
					want = nil
				}
				return proof.MarshalBinary()
			})
			if !errors.Is(err, want) || (err == nil && count != 1) || (err != nil && count != 0) {
				t.Fatalf("drain %d: %v", count, err)
			}
			if point == "pause" {
				requireOK(t, q.SetPaused(id, 2, false))
			}
			count, err = q.Drain(context.Background(), func(_ context.Context, r Record) ([]byte, error) {
				return apply(t, dst, r).MarshalBinary()
			})
			requireOK(t, err)
			if count != 1 {
				t.Fatal("missing or duplicated retry")
			}
			image, position, err := dst.FixtureImage()
			requireOK(t, err)
			expected := "1000"
			if point == "advance" {
				expected = "1200"
			}
			if !bytes.Equal(image, []byte(expected)) || position != tip {
				t.Fatal("recovery mismatch")
			}
		})
	}
}
