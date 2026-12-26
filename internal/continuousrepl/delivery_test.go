package continuousrepl

import (
	"bytes"
	"syscall"
	"testing"
)

func TestDeliveryPauseSurvivesRestartAndStaleResume(t *testing.T) {
	dir, q, dst := pair(t, 128)
	log := newLog(testID)
	other := testID
	other.Epoch = otherEpoch
	for _, j := range []*journal{q.journal, dst.journal} {
		requireError(t, j.SetPaused(other, 1, true), ErrEpoch)
		requireError(t, j.SetPaused(testID, 0, false), ErrSequence)
		requireError(t, j.SetPaused(testID, 2, true), ErrSequence)
		requireOK(t, j.SetPaused(testID, 1, true))
		requireOK(t, j.SetPaused(testID, 1, true))
		requireError(t, j.SetPaused(testID, 1, false), ErrSequence)
	}
	_, err := dst.InstallSeed(testID, bytes.NewReader(nil))
	requireError(t, err, ErrPaused)
	requireOK(t, dst.SetPaused(testID, 2, false))
	proof := installEmpty(t, dst)
	requireError(t, q.ConfirmSeed(proof), ErrPaused)
	requireOK(t, q.SetPaused(testID, 2, false))
	requireOK(t, q.ConfirmSeed(proof))
	log.add(t, []byte("first"))
	requireOK(t, q.CatchUp(log))
	first := next(t, q, 1, []byte("first"))
	ack := apply(t, dst, first)
	requireOK(t, q.SetPaused(testID, 3, true))
	requireOK(t, dst.SetPaused(testID, 3, true))
	requireError(t, q.Acknowledge(ack), ErrPaused)
	log.add(t, []byte("while paused"))
	log.persist(t, dir)
	requireOK(t, q.CatchUp(log))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	q, dst = resumePair(t, dir, testID)
	for _, j := range []*journal{q.journal, dst.journal} {
		requireError(t, j.SetPaused(testID, 2, false), ErrSequence)
		requireOK(t, j.SetPaused(testID, 3, true))
		if p := progress(t, j); !p.Paused || p.PauseGeneration != 3 {
			t.Fatal(p)
		}
	}
	_, err = q.Next()
	requireError(t, err, ErrPaused)
	_, err = dst.SeedReceipt()
	requireError(t, err, ErrPaused)
	refused(t, dst, first, ErrPaused)
	requireOK(t, dst.SetPaused(testID, 4, false))
	requireOK(t, q.SetPaused(testID, 4, false))
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 1, []byte("first")))))
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 2, []byte("while paused")))))
	if p := progress(t, q.journal); p.Paused || p.Applied != 2 || p.StoredBytes != 0 {
		t.Fatal(p)
	}
}

func TestFailedPauseFlushBlocksHandleAndReopensPaused(t *testing.T) {
	dir, q, _ := seeded(t, 128)
	q.file = &faultFile{journalFile: q.file, failSync: 1, err: syscall.ENOSPC}
	requireError(t, q.SetPaused(testID, 1, true), syscall.ENOSPC)
	_, err := q.Next()
	requireError(t, err, syscall.ENOSPC)
	requireOK(t, q.Close())
	q, err = OpenSource(dir, testID, newLog(testID))
	requireOK(t, err)
	keep(t, q)
	_, err = q.Next()
	requireError(t, err, ErrPaused)
	requireOK(t, q.SetPaused(testID, 1, true))
	requireOK(t, q.MarkCaptureLost(testID))
	requireError(t, q.SetPaused(testID, 2, false), ErrReconcile)
}

func TestPairedRepliesBoundToExactRequest(t *testing.T) {
	_, q, dst := pair(t, 128)
	seed, err := installEmpty(t, dst).MarshalBinary()
	requireOK(t, err)
	proof, err := testID.VerifySeedReply(seed)
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	log := newLog(testID)
	log.add(t, []byte("first"))
	log.add(t, []byte("second"))
	requireOK(t, q.CatchUp(log))
	first := next(t, q, 1, []byte("first"))
	reply, err := apply(t, dst, first).MarshalBinary()
	requireOK(t, err)
	for _, bad := range [][]byte{nil, reply, seed[1:], append(bytes.Clone(seed), 0)} {
		_, err := testID.VerifySeedReply(bad)
		requireError(t, err, ErrSeed)
	}
	other := testID
	other.Seed.Cursor++
	_, err = other.VerifySeedReply(seed)
	requireError(t, err, ErrSeed)
	damaged := bytes.Clone(reply)
	damaged[len(damaged)-1] ^= 1
	for _, bad := range [][]byte{nil, seed, reply[1:], damaged, append(bytes.Clone(reply), 0)} {
		_, err := first.VerifyReply(bad)
		requireError(t, err, ErrPayload)
	}
	if p := progress(t, q.journal); p.Applied != 0 {
		t.Fatal(p)
	}
	ack, err := first.VerifyReply(reply)
	requireOK(t, err)
	requireOK(t, q.Acknowledge(ack))
	second := next(t, q, 2, []byte("second"))
	_, err = second.VerifyReply(reply)
	requireError(t, err, ErrPayload)
}

func TestUnawareOrInconsistentPauseStateRequiresReconciliation(t *testing.T) {
	for _, tc := range []string{"old-format", "bad-pause"} {
		t.Run(tc, func(t *testing.T) {
			dir, q, dst := seeded(t, 128)
			for _, j := range []*journal{q.journal, dst.journal} {
				s := j.state
				if tc == "old-format" {
					s.Version = 2
				} else {
					s.PauseGeneration = 1
				}
				requireOK(t, j.commit(s))
				requireOK(t, j.Close())
			}
			_, err := OpenSource(dir, testID, newLog(testID))
			requireError(t, err, ErrReconcile)
			_, err = OpenTarget(dir, testID)
			requireError(t, err, ErrReconcile)
		})
	}
}
