//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

// Only this bounded fixture accepts these offsets. Larger, fragmented or
// unrelated writes require a new trial, even if a partial image looks good.
func windowPatch(r reply, expected uint64) ([]byte, error) {
	if r.mode != sealed || r.loss != 0 || r.seq != expected || r.tail != Records || r.ack+1 != expected ||
		r.flags & ^uint32(throughFlag|firstFlag|lastFlag|dataFlag|flushFlag) != 0 ||
		r.flags&(firstFlag|lastFlag) != firstFlag|lastFlag {
		return nil, cr.ErrReconcile
	}
	if r.flags&flushFlag != 0 {
		if expected%5 != 0 || r.flags&dataFlag != 0 || r.offset != 0 || len(r.payload) != 0 {
			return nil, cr.ErrReconcile
		}
		p := binary.BigEndian.AppendUint32(nil, WindowSize)
		return binary.BigEndian.AppendUint64(p, expected), nil
	}
	if expected%5 == 0 || r.flags&dataFlag == 0 || len(r.payload) == 0 || len(r.payload) > WindowSize ||
		r.offset < rawBase || r.offset > uint64(rawBase+WindowSize-len(r.payload)) ||
		r.offset%sector != 0 || len(r.payload)%sector != 0 {
		return nil, cr.ErrReconcile
	}
	p := binary.BigEndian.AppendUint32(nil, uint32(r.offset-rawBase))
	return append(p, r.payload...), nil
}

// The writer never waits for a ring consumer or for journal admission.
// Only a complete, sealed, independently verified trial may be delivered.
func TestCapturePausedWindow(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	want, image, err := Reference(epoch)
	fail(t, err)
	id := want.Stream
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+epoch+"-source")
	fail(t, os.Mkdir(dir, 0700))
	v := openRaw(t)
	frozen := aligned(WindowSize)
	copy(frozen, Baseline())
	fail(t, rawIO(v.h, rawBase, frozen, true))
	fail(t, windows.FlushFileBuffers(v.h))
	clearBytes(frozen)
	fail(t, rawIO(v.h, rawBase, frozen, false))
	seed := append(bytes.Clone(frozen), make([]byte, 8)...)
	measured, err := cr.MeasureSeed(0, bytes.NewReader(seed))
	fail(t, err)
	if measured != id.Seed {
		t.Fatal("unexpected frozen source bytes")
	}
	saveNew(t, filepath.Join(dir, "seed.bin"), seed)
	q, err := cr.CreateBufferedSource(dir, id, 64<<10, 1<<20)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(id, 1, true))
	v.do(t, arm, 0)
	start := time.Now()
	for i := 0; i < Operations; i++ {
		at, value := WriterBlock(i)
		data := aligned(len(value))
		copy(data, value)
		fail(t, rawIO(v.h, rawBase+at, data, true))
		if (i+1)%4 == 0 {
			fail(t, windows.FlushFileBuffers(v.h))
		}
	}
	elapsed := time.Since(start)
	state := v.require(t, active)
	if state.tail != Records || state.ack != 0 {
		t.Fatalf("invalid capture window %s", state)
	}
	v.do(t, seal, 0)
	final := aligned(WindowSize)
	fail(t, rawIO(v.h, rawBase, final, false))
	if !bytes.Equal(final, image[:WindowSize]) {
		t.Fatal("writer readback mismatch")
	}
	tip := id.Boundary()
	queued := time.Now()
	for seq := uint64(1); seq <= Records; seq++ {
		r := v.do(t, peek, 0)
		patch, err := windowPatch(r, seq)
		fail(t, err)
		// The peek is nondestructive. Do not consume from the driver
		// before the independent head and input journal are both durable.
		next, err := q.Capture(tip, len(patch), func() ([]byte, error) {
			again, err := windowPatch(v.do(t, peek, 0), seq)
			if err != nil || !bytes.Equal(patch, again) {
				return nil, cr.ErrReconcile
			}
			return again, nil
		})
		fail(t, err)
		if next.Cursor != seq {
			t.Fatal("durable input sequence mismatch")
		}
		if receipt := v.do(t, ack, seq); receipt.ack != seq {
			t.Fatal("driver acknowledgement mismatch")
		}
		tip = next
	}
	durable := time.Since(queued)
	if tip != want {
		t.Fatal("ordered trace differs from independent writer")
	}
	if _, err = q.Drain(context.Background(), func(context.Context, cr.Record) ([]byte, error) {
		t.Fatal("delivery while paused")
		return nil, nil
	}); !errors.Is(err, cr.ErrPaused) {
		t.Fatalf("pause was not retained: %v", err)
	}
	fail(t, q.Close())
	reopened, err := cr.OpenBufferedSource(dir, id)
	fail(t, err)
	defer reopened.Close()
	head, err := reopened.InputHead()
	fail(t, err)
	p, err := reopened.Progress()
	fail(t, err)
	if head != want || !p.Paused || p.PauseGeneration != 1 || p.Applied != 0 {
		t.Fatal("paused source did not reopen intact")
	}
	fail(t, reopened.Close())
	if end := v.require(t, sealed); end.ack != Records || end.tail != Records {
		t.Fatalf("incomplete final state %s", end)
	}
	v.do(t, reset, 0)
	saveNew(t, filepath.Join(dir, "sealed.bin"), head.Digest[:])
	t.Logf("locked seed %x, %d writes, %d flushes, writer=%s durable=%s, paused head=%d chain=%x, volume SHA256=%x",
		id.Seed.Digest, Operations, Records-Operations, elapsed, durable, head.Cursor, head.Digest, sha256.Sum256(final))
}
