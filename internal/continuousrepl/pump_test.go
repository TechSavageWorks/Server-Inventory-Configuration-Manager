package continuousrepl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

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
