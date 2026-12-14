//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	cr "serverinventory/internal/continuousrepl"
)

// Only the independent writer can publish final.ready. The supervisor
// returns final.done after verifying the shadow copy. Neither authorizes
// the terminal group. That still needs the post-thaw journal and image.
type snapshotWindow struct {
	dir  string
	hash [sha256.Size]byte
	end  uint64
	done <-chan struct{}
}

func (w snapshotWindow) open() (bool, error) {
	select {
	case <-w.done:
		return false, nil
	default:
	}
	ready := filepath.Join(w.dir, "final.ready")
	info, err := os.Lstat(ready)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != sha256.Size {
		return false, cr.ErrReconcile
	}
	b, err := os.ReadFile(ready)
	if err != nil || !bytes.Equal(b, w.hash[:]) {
		return false, cr.ErrReconcile
	}
	_, err = os.Lstat(filepath.Join(w.dir, "final.done"))
	if os.IsNotExist(err) {
		return true, nil
	}
	return false, err
}

func (w snapshotWindow) provisional(records []cr.Record) (bool, error) {
	if len(records) == 0 || len(records) > cr.MaxDeliveryGroup || w.end == 0 {
		return false, cr.ErrSequence
	}
	for i, r := range records {
		if r.Sequence == 0 || r.Sequence > w.end || (i > 0 && r.Sequence != records[i-1].Sequence+1) {
			return false, cr.ErrSequence
		}
	}
	return records[len(records)-1].Sequence < w.end, nil
}

func (in *ntfsInput) duringSnapshot(t *testing.T, ctx context.Context, l *pointLink, s PointSeal, done <-chan struct{}) {
	t.Helper()
	if !l.grouped || in.Mode != "hold" || l.id != in.Tip.Stream || s.Tip != in.Tip || s.Crash == nil ||
		s.Trim == nil || s.LedgerLog != "" || s.File == ([32]byte{}) || l.last.Cursor >= s.Tip.Cursor {
		t.Fatal("wrong provisional delivery boundary")
	}
	noPoint(t, in.dir)
	w := snapshotWindow{filepath.Join(os.TempDir(), "simm909-"+l.id.Epoch+"-ledger"), s.File, s.Tip.Cursor, done}
	wait := time.NewTicker(20 * time.Millisecond)
	defer wait.Stop()
	for {
		meta, err := os.Lstat(filepath.Join(w.dir, "final.ready"))
		if err == nil && meta.Size() != 0 {
			break
		}
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-done:
			t.Fatal("writer exited before the final reservation")
		case <-wait.C:
		}
	}
	start := time.Now()
	before, confirmed := l.last.Cursor, l.last.Cursor
	stop := errors.New("retain group until post-thaw checks")
	n, err := in.q.DrainGroups(ctx, func(c context.Context, records []cr.Record) ([]byte, error) {
		open, err := w.open()
		if err != nil {
			return nil, err
		}
		if !open {
			return nil, stop
		}
		// The previous proof has passed the source journal commit too.
		// Count no exchange that could have straddled final.done.
		confirmed = l.last.Cursor
		ok, err := w.provisional(records)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, stop
		}
		return l.send(c, records)
	})
	if !errors.Is(err, stop) || n == 0 || confirmed <= before || confirmed > l.last.Cursor ||
		l.last.Cursor != before+n || l.last.Cursor >= w.end {
		t.Fatalf("unproven snapshot progress %d -> %d -> %d of %d: %v", before, confirmed, l.last.Cursor, w.end, err)
	}
	p, err := in.q.Progress()
	fail(t, err)
	head, err := in.q.InputHead()
	fail(t, err)
	if head != s.Tip || p.AppliedCursor != l.last.Cursor || p.Paused || p.PauseGeneration != 4 || p.Pending ||
		p.CapturedCursor <= p.AppliedCursor || p.CapturedCursor > head.Cursor {
		t.Fatal("terminal group escaped provisional delivery")
	}
	noPoint(t, in.dir)
	t.Logf("during final reservation confirmed %d additional records, last confirmed before release %d, stopped at %d of %d in %s, no seal", confirmed-before, confirmed, l.last.Cursor, w.end, time.Since(start))
}

func TestLedgerSnapshotWindow(t *testing.T) {
	assertGuest(t, "SIMM909-DST")
	done := make(chan struct{})
	w := snapshotWindow{t.TempDir(), sha256.Sum256([]byte("held ledger")), 9, done}
	if open, err := w.open(); open || !os.IsNotExist(err) {
		t.Fatal("missing witness accepted")
	}
	saveNew(t, filepath.Join(w.dir, "final.ready"), w.hash[:])
	open, err := w.open()
	fail(t, err)
	if !open {
		t.Fatal("expected open reservation")
	}
	bad := w
	bad.hash[0] ^= 1
	if open, err = bad.open(); open || !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("wrong witness accepted")
	}
	for _, tc := range []struct {
		seq    []uint64
		send   bool
		reject error
	}{
		{nil, false, cr.ErrSequence},
		{[]uint64{0}, false, cr.ErrSequence},
		{[]uint64{7, 9}, false, cr.ErrSequence},
		{[]uint64{8, 7}, false, cr.ErrSequence},
		{[]uint64{9, 9}, false, cr.ErrSequence},
		{[]uint64{9, 10}, false, cr.ErrSequence},
		{[]uint64{10}, false, cr.ErrSequence},
		{[]uint64{1, 2, 3}, true, nil},
		{[]uint64{7, 8}, true, nil},
		{[]uint64{8, 9}, false, nil},
		{[]uint64{9}, false, nil},
	} {
		var group []cr.Record
		for _, n := range tc.seq {
			group = append(group, cr.Record{Sequence: n})
		}
		send, err := w.provisional(group)
		if send != tc.send || !errors.Is(err, tc.reject) {
			t.Fatalf("group %v: send=%t, error=%v", tc.seq, send, err)
		}
	}
	tooLarge := make([]cr.Record, cr.MaxDeliveryGroup+1)
	for i := range tooLarge {
		tooLarge[i].Sequence = uint64(i + 1)
	}
	long := w
	long.end = uint64(len(tooLarge) + 1)
	if send, err := long.provisional(tooLarge); send || !errors.Is(err, cr.ErrSequence) {
		t.Fatal("oversize delivery group accepted")
	}
	close(done)
	if open, err := w.open(); open || err != nil {
		t.Fatal("writer exit ignored")
	}
	w.done = nil
	saveNew(t, filepath.Join(w.dir, "final.done"), w.hash[:])
	if open, err := w.open(); open || err != nil {
		t.Fatal("snapshot release ignored")
	}
	t.Log("checked group boundaries, missing and mismatched writer evidence, actor exit and snapshot release")
}
