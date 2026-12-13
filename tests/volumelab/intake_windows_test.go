//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// A single storage write may cross slot and journal group boundaries.
// Track fragments across both. Never accept an orphaned continuation,
// an interleaved flush or a seal in the middle of a storage write.
func (in *ntfsInput) appendRecord(t *testing.T, r reply) {
	t.Helper()
	var prev reply
	if n := len(in.trace); n != 0 {
		prev = in.trace[n-1]
	}
	start := prev.seq == 0 || prev.flags&lastFlag != 0
	if (r.flags&firstFlag != 0) != start || (!start &&
		(prev.offset+uint64(len(prev.payload)) != r.offset || len(prev.payload) != chunkBytes ||
			prev.flags&(pagingFlag|throughFlag|dataFlag) != r.flags&(pagingFlag|throughFlag|dataFlag))) {
		t.Fatalf("discontinuous NTFS request between %s and %s", prev, r)
	}
	in.trace = append(in.trace, r)
}

// Bound this read at the tail observed on entry. During active intake
// new data may be appended but an earlier ready slot cannot change.
func (in *ntfsInput) admit(t *testing.T, v *volume, first reply, mode uint32) error {
	t.Helper()
	base := in.Tip.Cursor
	if first.tail-first.ack > in.peak {
		in.peak = first.tail - first.ack
	}
	var parts [][]byte
	r := first
	for seq := base + 1; seq <= first.tail && len(parts) < cr.MaxCaptureBatch; seq++ {
		if seq != base+1 {
			next, err := v.request(peekAt, seq)
			if err != nil {
				return err
			}
			r = next
			if r.seq == 0 && mode == active {
				break
			}
		}
		patch, err := ntfsPatch(r, seq, base, first.tail, mode)
		fail(t, err)
		in.appendRecord(t, r)
		parts = append(parts, patch)
	}
	if len(parts) == 0 {
		t.Fatal("NTFS group did not advance")
	}
	next, err := in.q.CaptureBatch(in.Tip, groupSizes(parts), func(i int) ([]byte, error) {
		seq := base + uint64(i) + 1
		r, err := v.request(peekAt, seq)
		if err != nil {
			return nil, err
		}
		again, err := ntfsPatch(r, seq, base, first.tail, mode)
		if err != nil || r.flags != in.trace[seq-1].flags || !bytes.Equal(again, parts[i]) {
			return nil, cr.ErrReconcile
		}
		return again, nil
	})
	if err != nil {
		return err
	}
	size := uint64(len(parts))
	if next.Cursor != base+size {
		t.Fatal("partial NTFS journal admission")
	}
	// The input journal and its independent head precede every receipt.
	// Keep the committed position even if the driver rejects a receipt
	// during a concurrent gap. This is not a seal.
	in.Tip = next
	for seq := base + 1; seq <= next.Cursor; seq++ {
		r, err := v.request(ack, seq)
		if err != nil {
			return err
		}
		if r.mode != mode || r.ack != seq || r.tail < first.tail || (mode == sealed && r.tail != first.tail) {
			t.Fatal("wrong NTFS acknowledgment")
		}
	}
	in.commits++
	if size > in.largest {
		in.largest = size
	}
	return nil
}

func (in *ntfsInput) live(t *testing.T, v *volume, done <-chan struct{}) {
	t.Helper()
	if err := in.consume(t, v, done); err != nil {
		r := v.do(t, query, 0)
		if r.mode == lost && r.loss == 6 && r.identity == v.key {
			v.logControls(t)
		}
		t.Fatalf("live intake stopped at %s: %v", r, err)
	}
}

// Only the separate recovery trial keeps the same control owner after
// a gap. The ordinary capture test must still fail on every error.
func (in *ntfsInput) consume(t *testing.T, v *volume, done <-chan struct{}) error {
	t.Helper()
	start := time.Now()
	var during uint64
	for {
		select {
		case <-done:
			if during <= depth {
				t.Fatalf("only %d records acknowledged while the writer ran", during)
			}
			t.Logf("active NTFS intake %s, %d records acknowledged before writer exit", time.Since(start), during)
			return nil
		default:
		}
		first, err := v.request(peek, 0)
		if err != nil {
			return err
		}
		if first.mode != active || first.ack != in.Tip.Cursor || first.tail > maxMixedRecords {
			t.Fatalf("live NTFS input discontinuity %s", first)
		}
		if first.seq == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		if err := in.admit(t, v, first, active); err != nil {
			return err
		}
		select {
		case <-done:
		default:
			during = in.Tip.Cursor
		}
	}
}

func (in *ntfsInput) finish(t *testing.T, v *volume, state reply) {
	t.Helper()
	if state.mode != active || state.ack != in.Tip.Cursor || state.tail == 0 ||
		state.tail > maxMixedRecords || state.loss != 0 || (in.Mode == "mixed") != (state.tail > depth) {
		t.Fatalf("invalid NTFS boundary %s", state)
	}
	for in.Tip.Cursor < state.tail {
		r := v.do(t, peek, 0)
		if r.tail != state.tail {
			t.Fatal("NTFS capture changed at seal")
		}
		fail(t, in.admit(t, v, r, sealed))
	}
	end := v.require(t, sealed)
	if end.tail != state.tail || end.ack != end.tail || uint64(len(in.trace)) != end.tail ||
		in.trace[end.tail-1].flags&lastFlag == 0 {
		t.Fatalf("NTFS seal did not cover the whole window %s", end)
	}
	fail(t, in.q.Close())
	pausedPrefix(t, in.dir, in.Tip)
}
