package continuousrepl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The extra concurrency reduced elapsed time in Linux trials. Hosted
// Windows came close to its package timeout with these cases running
// together. Keep the original scheduling elsewhere. All cases still run.
func parallelFileTrial(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "linux" {
		t.Parallel()
	}
}

// Build an independent reference image without reading the queue or target.
// Each run fills the target exactly, loses its final receipt and leaves writes
// in both source rings. A valid digest for the wrong image must not suffice.
func TestSelectorWrappedOverlap(t *testing.T) {
	parallelFileTrial(t)
	for i := 0; i < 8; i++ {
		for _, damage := range []bool{false, true} {
			i, damage := i, damage // Go 1.20 reuses the loop variables.
			t.Run(fmt.Sprintf("schedule%d/damage%t", i, damage), func(t *testing.T) {
				parallelFileTrial(t)
				rng := rand.New(rand.NewSource(int64(i)))
				image := make([]byte, 512)
				rng.Read(image)
				id := measured(t, 500, image)
				dir := t.TempDir()
				orig := filepath.Join(dir, OriginalSlot)
				requireOK(t, os.Mkdir(orig, 0700))
				q := newBuffered(t, orig, id, 389, 467)
				n := 65 + i
				var writes [][]byte
				var capBytes int64
				for j := 0; j < n+6; j++ {
					size := 1 + rng.Intn(40)
					data := make([]byte, 4+size)
					off := 240 + rng.Intn(48)
					if j == n+5 {
						off = len(image) - size
					}
					binary.BigEndian.PutUint32(data, uint32(off))
					rng.Read(data[4:])
					writes = append(writes, data)
					if j < n {
						capBytes += int64(frameHeader + len(data))
					}
				}
				dst, err := CreateTarget(orig, id, capBytes)
				requireOK(t, err)
				keep(t, dst)
				proof, err := dst.InstallSeed(id, bytes.NewReader(image))
				requireOK(t, err)
				requireOK(t, q.ConfirmSeed(proof))
				tip := id.Boundary()
				var lost Receipt
				for j, data := range writes {
					tip = produce(t, q, tip, data)
					copy(image[binary.BigEndian.Uint32(data):], data[4:])
					if j >= n+3 {
						continue
					}
					requireOK(t, q.CatchUp())
					if j >= n {
						continue
					}
					rec, err := q.Next()
					requireOK(t, err)
					lost = apply(t, dst, rec)
					if j < n-1 {
						requireOK(t, q.Acknowledge(lost))
					}
				}
				requireOK(t, q.Close())
				requireOK(t, dst.Close())
				sel, err := CreateSelector(dir, id, 64<<10)
				requireOK(t, err)
				keep(t, sel)
				if damage {
					image[len(image)-1] ^= 1
				}
				next := measured(t, tip.Cursor, image)
				next.Epoch = otherEpoch
				requireOK(t, sel.Stage(next, SlotLimits{82, 128, 82}, bytes.NewReader(image)))
				err = sel.Switch(next)
				want := next
				if damage {
					if !errors.Is(err, ErrSeed) {
						t.Fatalf("wrong image: %v", err)
					}
					want = id
				} else {
					requireOK(t, err)
				}
				requireOK(t, sel.Close())
				sel = reopenSelector(t, dir, id)
				if !damage {
					requireOK(t, sel.Switch(next))
				}
				active, q, dst, err := sel.OpenActive()
				requireOK(t, err)
				defer q.Close()
				defer dst.Close()
				if active != want {
					t.Fatal("unexpected active epoch")
				}
				head, err := q.InputHead()
				requireOK(t, err)
				if damage {
					if head != tip || q.state.Applied != uint64(n-1) || dst.state.Applied != uint64(n) || q.state.Captured != uint64(n+3) {
						t.Fatal("lost pending suffix")
					}
					requireOK(t, q.Acknowledge(lost))
				} else if head != next.Boundary() || !errors.Is(q.Acknowledge(lost), ErrEpoch) {
					t.Fatal("replacement position or stale receipt")
				}
			})
		}
	}
}
