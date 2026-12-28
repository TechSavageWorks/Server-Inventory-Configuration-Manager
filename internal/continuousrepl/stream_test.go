package continuousrepl

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var testID = Stream{Job: "test-job", Volume: "volume-1", Epoch: testEpoch, Seed: Seed{Digest: sha256.Sum256(nil)}}

// Low-level journal fault tests exercise individual writes without an input
// log. The public capture and restart path is tested with a durable fixture.
func capture(q *Source, id Stream, seq uint64, data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	r := Record{Stream: id, Sequence: seq, Previous: q.state.Tail, Payload: data}
	r.Digest = r.checksum()
	return q.capture(r)
}

func installEmpty(t *testing.T, dst *Target) SeedReceipt {
	t.Helper()
	proof, err := dst.InstallSeed(testID, bytes.NewReader(nil))
	requireOK(t, err)
	return proof
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func keep(t *testing.T, c io.Closer) {
	t.Helper()
	t.Cleanup(func() { requireOK(t, c.Close()) })
}

func pair(t *testing.T, capacity int64) (string, *Source, *Target) {
	t.Helper()
	dir := t.TempDir()
	q, err := CreateSource(dir, testID, capacity)
	requireOK(t, err)
	keep(t, q)
	dst, err := CreateTarget(dir, testID, 64<<20)
	requireOK(t, err)
	keep(t, dst)
	return dir, q, dst
}

func seeded(t *testing.T, capacity int64) (string, *Source, *Target) {
	t.Helper()
	dir, q, dst := pair(t, capacity)
	requireOK(t, q.ConfirmSeed(installEmpty(t, dst)))
	return dir, q, dst
}

func reopenSource(t *testing.T, dir string) *Source {
	t.Helper()
	q, err := openSource(dir, testID)
	requireOK(t, err)
	keep(t, q)
	return q
}

func reopenTarget(t *testing.T, dir string) *Target {
	t.Helper()
	dst, err := OpenTarget(dir, testID)
	requireOK(t, err)
	keep(t, dst)
	return dst
}

func progress(t *testing.T, j *journal) Progress {
	t.Helper()
	p, err := j.Progress()
	requireOK(t, err)
	return p
}

func next(t *testing.T, q *Source, seq uint64, want []byte) Record {
	t.Helper()
	r, err := q.Next()
	requireOK(t, err)
	if r.Stream != testID || r.Sequence != seq || !bytes.Equal(r.Payload, want) || !r.valid() {
		t.Fatalf("unexpected delivery at %d: %+v", seq, r.receipt())
	}
	return r
}

func apply(t *testing.T, dst *Target, r Record) Receipt {
	t.Helper()
	a, err := dst.Apply(r)
	requireOK(t, err)
	if a != r.receipt() {
		t.Fatalf("receipt mismatch: %+v", a)
	}
	return a
}

func refused(t *testing.T, dst *Target, r Record, want error) {
	t.Helper()
	a, err := dst.Apply(r)
	requireError(t, err, want)
	if a != (Receipt{}) {
		t.Fatalf("receipt returned on failure: %+v", a)
	}
}

func TestBoundedQueueRestartAndLostReceipt(t *testing.T) {
	const capacity = 2*frameHeader + 7
	dir, q, dst := pair(t, capacity)
	first, second := []byte("one"), []byte("four")
	requireOK(t, capture(q, testID, 1, first))
	requireOK(t, capture(q, testID, 2, second))
	requireError(t, capture(q, testID, 3, first), ErrFull)
	_, err := q.Next()
	requireError(t, err, ErrPhase)
	requireOK(t, q.Close())
	q = reopenSource(t, dir)
	if p := progress(t, q.journal); p.Phase != Seeding || p.Captured != 2 || p.StoredBytes != capacity {
		t.Fatal(p)
	}
	refused(t, dst, Record{Stream: testID, Sequence: 1}, ErrPhase)
	proof := installEmpty(t, dst)
	_, err = q.Next()
	requireError(t, err, ErrPhase)
	requireOK(t, q.ConfirmSeed(proof))
	r := next(t, q, 1, first)
	apply(t, dst, r) // Drop the reply and restart both endpoints.
	requireOK(t, dst.Close())
	requireOK(t, q.Close())
	q = reopenSource(t, dir)
	dst = reopenTarget(t, dir)
	requireError(t, capture(q, testID, 3, first), ErrFull)
	before := progress(t, dst.journal)
	a := apply(t, dst, next(t, q, 1, first))
	if got := progress(t, dst.journal); got != before || got.Applied != 1 || got.StoredBytes != frameHeader+3 {
		t.Fatal(got)
	}
	requireOK(t, q.Acknowledge(a))
	requireOK(t, q.Acknowledge(a))
	requireOK(t, capture(q, testID, 3, first))
	requireOK(t, q.Close())
	q = reopenSource(t, dir)
	b := apply(t, dst, next(t, q, 2, second))
	requireOK(t, q.Acknowledge(b))
	requireError(t, q.Acknowledge(a), ErrSequence)
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 3, first))))
	apply(t, dst, r) // Even an older duplicate must match the persisted chain.
	requireOK(t, q.Close())
	q = reopenSource(t, dir)
	_, err = q.Next()
	requireError(t, err, io.EOF)
	if p := progress(t, q.journal); p.Applied != 3 || p.Captured != 3 || p.StoredBytes != 0 {
		t.Fatal(p)
	}
	if p := progress(t, dst.journal); p.Applied != 3 || p.StoredBytes != 3*frameHeader+10 {
		t.Fatal(p)
	}
}

func TestRingWrapsHeaderAndPayload(t *testing.T) {
	const capacity = 127
	dir, q, dst := seeded(t, capacity)
	for i := uint64(1); i <= 40; i++ {
		payload := bytes.Repeat([]byte{byte(i)}, int(i%23)+1)
		requireOK(t, capture(q, testID, i, payload))
		requireOK(t, q.Close())
		info, err := os.Stat(filepath.Join(dir, "source.crq"))
		requireOK(t, err)
		if info.Size() != headerSize+capacity {
			t.Fatalf("source grew to %d", info.Size())
		}
		q = reopenSource(t, dir)
		requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, i, payload))))
	}
	requireOK(t, dst.Close())
	dst = reopenTarget(t, dir)
	if p := progress(t, dst.journal); p.Applied != 40 {
		t.Fatal(p)
	}
}

func TestIdentityOrderingAndCumulativeReceipt(t *testing.T) {
	dir, q, dst := seeded(t, 200)
	one, two := []byte("A"), []byte("B")
	requireOK(t, capture(q, testID, 1, one))
	requireOK(t, capture(q, testID, 2, two))
	r1 := next(t, q, 1, one)
	r2 := Record{Stream: testID, Sequence: 2, Previous: r1.Digest, Payload: two}
	r2.Digest = r2.checksum()
	refused(t, dst, r2, ErrSequence)
	for _, bad := range []Stream{{"other", testID.Volume, testEpoch, testID.Seed}, {testID.Job, "other", testEpoch, testID.Seed}, {testID.Job, testID.Volume, otherEpoch, testID.Seed}} {
		want := ErrStream
		if bad.Epoch != testEpoch {
			want = ErrEpoch
		}
		r := r1
		r.Stream = bad
		refused(t, dst, r, want)
		requireError(t, capture(q, bad, 3, one), want)
		requireError(t, q.Acknowledge(r.receipt()), want)
	}
	bad := r1
	bad.Payload = two
	refused(t, dst, bad, ErrPayload)
	a := r1.receipt()
	a.Sequence = 3
	requireError(t, q.Acknowledge(a), ErrSequence)
	a.Sequence = 2
	requireError(t, q.Acknowledge(a), ErrPayload)
	if p := progress(t, q.journal); p.Applied != 0 || p.Captured != 2 {
		t.Fatal(p)
	}
	if p := progress(t, dst.journal); p.Applied != 0 {
		t.Fatal(p)
	}
	apply(t, dst, r1)
	requireOK(t, q.Acknowledge(apply(t, dst, r2)))
	requireError(t, q.Acknowledge(a), ErrPayload)
	if p := progress(t, q.journal); p.Applied != 2 || p.StoredBytes != 0 {
		t.Fatal(p)
	}
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	_, err := openSource(dir, Stream{"another", "volume-1", testEpoch, testID.Seed})
	requireError(t, err, ErrStream)
	_, err = OpenTarget(dir, Stream{testID.Job, testID.Volume, otherEpoch, testID.Seed})
	requireError(t, err, ErrEpoch)
}

func TestConflictsAndCaptureGapsSurviveRestart(t *testing.T) {
	for _, tc := range []string{"duplicate", "gap", "capture-lost", "fork", "wrong-parent"} {
		t.Run(tc, func(t *testing.T) {
			dir, q, dst := seeded(t, 256)
			input := []byte("event")
			requireOK(t, capture(q, testID, 1, input))
			r := next(t, q, 1, input)
			a := apply(t, dst, r)
			switch tc {
			case "fork", "wrong-parent":
				fork := r
				fork.Payload = []byte("changed")
				if tc == "wrong-parent" {
					fork.Sequence = 2
				}
				fork.Digest = fork.checksum()
				refused(t, dst, fork, ErrReconcile)
				requireOK(t, dst.Close())
				dst = reopenTarget(t, dir)
				refused(t, dst, r, ErrReconcile)
				if p := progress(t, dst.journal); p.Phase != ReconcileRequired || p.Applied != 1 {
					t.Fatal(p)
				}
				return
			case "capture-lost":
				requireOK(t, q.MarkCaptureLost(testID))
			case "duplicate":
				requireError(t, capture(q, testID, 1, input), ErrSequence)
			case "gap":
				requireError(t, capture(q, testID, 3, input), ErrSequence)
			}
			requireOK(t, q.Close())
			q = reopenSource(t, dir)
			_, err := q.Next()
			requireError(t, err, ErrReconcile)
			requireError(t, q.Acknowledge(a), ErrReconcile)
			requireError(t, capture(q, testID, 2, input), ErrReconcile)
			requireError(t, q.ConfirmSeed(SeedReceipt{testID}), ErrReconcile)
			if p := progress(t, q.journal); p.Phase != ReconcileRequired || p.Captured != 1 || p.Applied != 0 {
				t.Fatal(p)
			}
		})
	}
}

func TestExclusiveOpenAndConcurrentRedelivery(t *testing.T) {
	dir, q, dst := seeded(t, 100)
	if _, err := CreateSource(dir, testID, 200); err == nil {
		t.Fatal("recreated active queue")
	}
	if _, err := openSource(dir, testID); err == nil {
		t.Fatal("two writers")
	}
	if _, err := OpenTarget(dir, testID); err == nil {
		t.Fatal("two receivers")
	}
	input := []byte("event")
	requireOK(t, capture(q, testID, 1, input))
	r := next(t, q, 1, input)
	var group sync.WaitGroup
	for i := 0; i < 10; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			a, err := dst.Apply(r)
			if err != nil || a != r.receipt() {
				t.Errorf("receipt: %+v %v", a, err)
				return
			}
			if err = q.Acknowledge(a); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	if p := progress(t, dst.journal); p.Applied != 1 || p.StoredBytes != frameHeader+5 {
		t.Fatal(p)
	}
	requireOK(t, q.Close())
	_, err := q.Next()
	requireError(t, err, os.ErrClosed)
}

func TestSourceBoundsAndSeedIdentity(t *testing.T) {
	dir := t.TempDir()
	for _, limit := range []int64{-1, 0, frameHeader, maxCapacity + 1} {
		_, err := CreateSource(dir, testID, limit)
		requireError(t, err, ErrCheckpoint)
	}
	_, err := CreateSource(dir, Stream{" ", "volume", testEpoch, testID.Seed}, 100)
	requireError(t, err, ErrStream)
	_, err = CreateTarget(dir, Stream{"job", "volume", "unknown", testID.Seed}, 128)
	requireError(t, err, ErrCheckpoint)
	_, err = openSource(dir, testID)
	requireError(t, err, os.ErrNotExist)
	_, q, dst := pair(t, maxPayload+frameHeader)
	bad := testID
	bad.Epoch = otherEpoch
	requireError(t, q.ConfirmSeed(SeedReceipt{bad}), ErrEpoch)
	_, err = dst.InstallSeed(bad, bytes.NewReader(nil))
	requireError(t, err, ErrEpoch)
	proof := installEmpty(t, dst)
	requireOK(t, q.ConfirmSeed(proof))
	requireOK(t, q.ConfirmSeed(proof))
	_, err = dst.InstallSeed(testID, bytes.NewReader(nil))
	requireError(t, err, ErrPhase)
	requireError(t, capture(q, testID, 1, nil), ErrPayload)
	b := make([]byte, maxPayload+1)
	requireError(t, capture(q, testID, 1, b), ErrPayload)
	b = b[:maxPayload]
	requireOK(t, capture(q, testID, 1, b))
	b[0] = 1
	r, err := q.Next()
	requireOK(t, err)
	if len(r.Payload) != maxPayload || r.Payload[0] != 0 {
		t.Fatal("queue retained caller memory")
	}
	requireOK(t, q.Acknowledge(apply(t, dst, r)))
}
