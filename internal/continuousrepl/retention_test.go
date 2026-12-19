package continuousrepl

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type countingJournal struct {
	journalFile
	read int
}

func (f *countingJournal) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.journalFile.ReadAt(p, off)
	f.read += n
	return n, err
}

func TestTargetRecentIndexRebuiltFromVerifiedFrames(t *testing.T) {
	image := []byte("nonzero frame base")
	id := measured(t, 72, image)
	dir, q, dst := createPair(t, id, 256)
	proof, err := dst.InstallSeed(id, bytes.NewReader(image))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	input := newLog(id)
	var records []Record
	for i := 0; i < 2*recentCount+3; i++ {
		input.add(t, bytes.Repeat([]byte{byte(i)}, i%29+1))
		requireOK(t, q.CatchUp(input))
		r, err := q.Next()
		requireOK(t, err)
		records = append(records, r)
		requireOK(t, q.Acknowledge(apply(t, dst, r)))
	}
	before := progress(t, dst.journal)
	for pass := 0; pass < 2; pass++ {
		if pass != 0 {
			requireOK(t, dst.Close())
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
		}
		meter := &countingJournal{journalFile: dst.file}
		dst.file = meter
		for i := len(records) - 1; i >= len(records)-recentCount; i-- {
			meter.read = 0
			apply(t, dst, records[i])
			if meter.read != frameHeader+len(records[i].Payload) {
				t.Fatalf("pass %d record %d read %d bytes", pass, i+1, meter.read)
			}
		}
		// A stale slot belongs to a later sequence. Fall back to the prefix.
		apply(t, dst, records[0])
		apply(t, dst, records[len(records)-recentCount-1])
		if p := progress(t, dst.journal); p != before {
			t.Fatal(p)
		}
	}
	// Even an indexed retry must read the actual committed payload.
	requireOK(t, writeAt(dst.file, []byte{0xff}, dst.state.dataOffset()+before.StoredBytes-1))
	refused(t, dst, records[len(records)-1], ErrReconcile)
	requireOK(t, dst.Close())
	_, err = OpenTarget(dir, id)
	requireError(t, err, ErrReconcile)
}

func TestTargetHistoryLimitAndInterruptedReplacement(t *testing.T) {
	const limit = 2 * (frameHeader + 5)
	dir := t.TempDir()
	seed := []byte("0000")
	id := measured(t, 100, seed)
	for _, n := range []int64{-1, 0, frameHeader, maxCapacity + 1} {
		_, err := CreateTarget(dir, id, n)
		requireError(t, err, ErrCheckpoint)
	}
	dst, err := CreateTarget(dir, id, limit)
	requireOK(t, err)
	keep(t, dst)
	q, err := CreateSource(dir, id, 512)
	requireOK(t, err)
	keep(t, q)
	proof, err := dst.InstallSeed(id, bytes.NewReader(seed))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	log := newLog(id)
	for i := byte(0); i < 3; i++ {
		log.add(t, []byte{0, 0, 0, i, '1' + i})
	}
	log.persist(t, dir)
	requireOK(t, q.CatchUp(log))
	var last Record
	for i := 0; i < 2; i++ {
		last, err = q.Next()
		requireOK(t, err)
		requireOK(t, q.Acknowledge(apply(t, dst, last)))
	}
	held, err := q.Next()
	requireOK(t, err)
	for n := 0; n < 2; n++ {
		if n == 1 {
			requireOK(t, dst.Close())
			requireOK(t, q.Close())
			q, dst = resumePair(t, dir, id)
		}
		refused(t, dst, held, ErrTargetFull)
		apply(t, dst, last)
		if p := progress(t, dst.journal); p.StoredBytes != limit || p.CapacityBytes != limit || p.AppliedCursor != 102 || p.Pending {
			t.Fatal(p)
		}
		if p := progress(t, q.journal); p.AppliedCursor != 102 || p.StoredBytes != frameHeader+5 {
			t.Fatal(p)
		}
	}
	requireOK(t, dst.Close())
	path := filepath.Join(dir, "target.crq")
	old, err := os.ReadFile(path)
	requireOK(t, err)
	if len(old) != headerSize+len(seed)+limit {
		t.Fatalf("target grew to %d", len(old))
	}
	checkImage(t, dir, seed, []byte("1200"), 2)

	// The external snapshot at cursor 103 includes the unacknowledged
	// change. An interrupted replacement cannot discard the original copy.
	fresh := []byte("1230")
	replacement := measured(t, 103, fresh)
	replacement.Epoch = otherEpoch
	newDir, newSource, newTarget := createPair(t, replacement, 128)
	newTarget.file = &faultFile{journalFile: newTarget.file, failWrite: 1, partial: 2, err: syscall.ENOSPC}
	_, err = newTarget.InstallSeed(replacement, bytes.NewReader(fresh))
	requireError(t, err, syscall.ENOSPC)
	requireOK(t, newTarget.Close())
	newTarget, err = OpenTarget(newDir, replacement)
	requireOK(t, err)
	keep(t, newTarget)
	_, err = newTarget.SeedReceipt()
	requireError(t, err, ErrPhase)
	proof, err = newTarget.InstallSeed(replacement, bytes.NewReader(fresh))
	requireOK(t, err)
	requireOK(t, newSource.ConfirmSeed(proof))
	refused(t, newTarget, held, ErrEpoch)
	input := newLog(replacement)
	input.add(t, []byte{0, 0, 0, 3, '4'})
	requireOK(t, newSource.CatchUp(input))
	r, err := newSource.Next()
	requireOK(t, err)
	requireOK(t, newSource.Acknowledge(apply(t, newTarget, r)))
	requireOK(t, newTarget.Close())
	checkImage(t, newDir, fresh, []byte("1234"), 1)
	got, err := os.ReadFile(path)
	requireOK(t, err)
	if !bytes.Equal(got, old) {
		t.Fatal("changed the prior target during replacement")
	}
	again, err := q.Next()
	requireOK(t, err)
	if again.receipt() != held.receipt() {
		t.Fatal("retired an unacknowledged input")
	}
}

func TestTargetCapacityWithPendingAppend(t *testing.T) {
	dir := t.TempDir()
	dst, err := CreateTarget(dir, testID, frameHeader+1)
	requireOK(t, err)
	keep(t, dst)
	installEmpty(t, dst)
	_, r, err := testID.Boundary().advance([]byte("x"))
	requireOK(t, err)
	dst.file = &faultFile{journalFile: dst.file, failWrite: 2, partial: 1, err: io.ErrShortWrite}
	refused(t, dst, r, io.ErrShortWrite)
	requireOK(t, dst.Close())
	dst = reopenTarget(t, dir)
	apply(t, dst, r)
	if p := progress(t, dst.journal); p.StoredBytes != p.CapacityBytes || p.Pending {
		t.Fatal(p)
	}
}
