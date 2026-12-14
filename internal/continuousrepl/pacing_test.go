package continuousrepl

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestPacedDeliveryBoundaries(t *testing.T) {
	for _, mode := range []string{"loss", "pause-resume", "cancel", "max-rate", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := selectorIDs(t)
			q, dst := stagedPair(t, filepath.Join(t.TempDir(), "pair"), a, "0000")
			tip := produce(t, q, a.Boundary(), []byte{0, 0, 0, 0, '1'})
			produce(t, q, tip, []byte{0, 0, 0, 1, '2'})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			waits := 0
			rate := int64(3)
			delay := 1666666667 * time.Nanosecond
			if mode == "invalid" {
				rate = 0
			}
			if mode == "max-rate" {
				rate = math.MaxInt64
				delay = time.Nanosecond
			}
			stats, err := q.drainPaced(ctx, rate, func(ctx context.Context, r Record) ([]byte, error) {
				ack := apply(t, dst, r)
				if mode == "loss" && r.Sequence == 2 {
					return nil, io.ErrUnexpectedEOF
				}
				return ack.MarshalBinary()
			}, func(_ context.Context, d time.Duration) error {
				if d != delay {
					t.Fatalf("delay %v, want %v", d, delay)
				}
				waits++
				if waits == 2 {
					switch mode {
					case "pause-resume":
						requireOK(t, q.SetPaused(a, 1, true))
						requireOK(t, q.SetPaused(a, 2, false))
					case "cancel":
						cancel()
					}
				}
				return nil
			})
			var want error
			switch mode {
			case "invalid":
				requireError(t, err, ErrRate)
				if waits != 0 || stats.AttemptedBytes != 0 {
					t.Fatal("invalid rate consumed a record")
				}
				return
			case "max-rate":
				requireOK(t, err)
				if stats.ConfirmedBytes != 10 || stats.FinalBacklog != 0 {
					t.Fatal(stats)
				}
				return
			case "loss":
				want = io.ErrUnexpectedEOF
			case "cancel":
				want = context.Canceled
			case "pause-resume":
				want = ErrPaused
			}
			requireError(t, err, want)
			tried := uint64(5)
			if mode == "loss" {
				tried = 10
			}
			if stats.InitialBacklog != 2 || stats.FinalBacklog != 1 || stats.ConfirmedRecords != 1 || stats.AttemptedBytes != tried || stats.ConfirmedBytes != 5 {
				t.Fatal(stats)
			}
			retry, err := q.DrainPaced(context.Background(), 1<<20, func(_ context.Context, r Record) ([]byte, error) { return apply(t, dst, r).MarshalBinary() })
			requireOK(t, err)
			if retry.AttemptedBytes != 5 || retry.ConfirmedBytes != 5 || retry.FinalBacklog != 0 {
				t.Fatal(retry)
			}
		})
	}
}

func TestPacedBacklogRecovery(t *testing.T) {
	const count = 128
	const length = 4096
	const frame = length + 4 + frameHeader
	const rate = 2 << 20
	dir := t.TempDir()
	image := make([]byte, 64<<10)
	id := measured(t, 3000, image)
	q := newBuffered(t, dir, id, 8*frame, count*frame)
	dst, err := CreateTarget(dir, id, count*frame)
	requireOK(t, err)
	keep(t, dst)
	proof, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	tip := id.Boundary()
	for i := 0; i < count; i++ {
		offset := (i * 2053) % (len(image) - length + 1)
		data := binary.BigEndian.AppendUint32(nil, uint32(offset))
		data = append(data, bytes.Repeat([]byte{byte(i + 1)}, length)...)
		tip = produce(t, q, tip, data)
		copy(image[offset:], data[4:])
	}
	requireOK(t, q.Close())
	q = resumeBuffered(t, dir, id)
	stats, err := q.DrainPaced(context.Background(), rate, func(_ context.Context, r Record) ([]byte, error) {
		return apply(t, dst, r).MarshalBinary()
	})
	requireOK(t, err)
	if stats.InitialBacklog != count || stats.FinalBacklog != 0 || stats.ConfirmedBytes != count*(length+4) || stats.Waiting < time.Duration(stats.ConfirmedBytes)*time.Second/rate {
		t.Fatalf("incorrect pacing or recovery: %+v", stats)
	}
	actual, position, err := dst.FixtureImage()
	requireOK(t, err)
	if position != tip || !bytes.Equal(actual, image) {
		t.Fatal("paced target differs")
	}
	t.Logf("synthetic backlog %+v", stats)
}
