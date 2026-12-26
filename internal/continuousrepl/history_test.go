package continuousrepl

import (
	"errors"
	"io"
	"syscall"
	"testing"
)

func TestRetainedInputSurvivesFailedCapture(t *testing.T) {
	for _, tc := range []struct {
		name        string
		write, sync int
	}{
		{"before-intent", 1, 0},
		{"intent-flush", 0, 1},
		{"data", 2, 0},
		{"checkpoint", 3, 0},
		{"checkpoint-flush", 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, q, dst := seeded(t, 128)
			log := newLog(testID)
			log.add(t, []byte("exact input"))
			log.persist(t, dir)
			q.file = &faultFile{journalFile: q.file, failWrite: tc.write, failSync: tc.sync, err: syscall.ENOSPC}
			requireError(t, q.CatchUp(log), syscall.ENOSPC)
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			q, dst = resumePair(t, dir, testID)
			if p := progress(t, q.journal); p.Captured == 0 && p.DeferredThrough != 1 {
				t.Fatal(p)
			}
			requireOK(t, q.CatchUp(loadLog(t, dir)))
			requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 1, []byte("exact input")))))
			if p := progress(t, q.journal); p.Captured != 1 || p.Applied != 1 || p.DeferredThrough != 0 || p.Pending {
				t.Fatal(p)
			}
		})
	}
}

func TestReopenRequiresIndependentContinuity(t *testing.T) {
	for _, tc := range []string{"missing-log", "failed-loss-marker", "lost-after-full", "shorter-after-full", "replaced-after-full", "fork", "gap", "rolled-back", "wrong-stream", "new-epoch", "replaced-intent", "missing-intent", "unknown-first-write"} {
		t.Run(tc, func(t *testing.T) {
			dir, q, dst := seeded(t, frameHeader+1)
			log := newLog(testID)
			log.add(t, []byte("a"))
			log.persist(t, dir)
			switch tc {
			case "replaced-intent", "missing-intent", "unknown-first-write":
				write := 2
				if tc == "unknown-first-write" {
					write = 1
				}
				q.file = &faultFile{journalFile: q.file, failWrite: write, err: syscall.ENOSPC}
				requireError(t, q.CatchUp(log), syscall.ENOSPC)
				log = newLog(testID)
				if tc == "replaced-intent" {
					log.add(t, []byte("b"))
				}
				if tc == "unknown-first-write" {
					log.Lost = true
				}
			default:
				requireOK(t, q.CatchUp(log))
				switch tc {
				case "failed-loss-marker":
					log.Lost = true
					log.persist(t, dir) // The capture owner records loss first.
					q.file = &faultFile{journalFile: q.file, failWrite: 1, err: syscall.ENOSPC}
					requireError(t, q.MarkCaptureLost(testID), syscall.ENOSPC)
				case "lost-after-full", "shorter-after-full", "replaced-after-full":
					log.add(t, []byte("b"))
					log.persist(t, dir)
					requireError(t, q.CatchUp(log), ErrFull)
					if tc == "lost-after-full" {
						delete(log.Changes, 2)
					} else {
						log = newLog(testID)
						log.add(t, []byte("a"))
						if tc == "replaced-after-full" {
							log.add(t, []byte("c"))
							log.add(t, []byte("d"))
						}
					}
				case "fork":
					log.Tip.Digest[0] ^= 1
				case "gap":
					log.add(t, []byte("b"))
					log.add(t, []byte("c"))
					delete(log.Changes, 2)
				case "rolled-back":
					log = newLog(testID)
				case "wrong-stream":
					log.Tip.Stream.Volume = "another"
				case "new-epoch":
					log.Tip.Stream.Epoch = otherEpoch
				}
			}
			log.persist(t, dir)
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			var input CaptureLog = loadLog(t, dir)
			if tc == "missing-log" {
				input = nil
			}
			got, err := OpenSource(dir, testID, input)
			if got != nil || !errors.Is(err, ErrReconcile) {
				t.Fatalf("unsafe reopen: %v", err)
			}
			// Restoring the original input cannot clear a latched loss.
			log = newLog(testID)
			log.add(t, []byte("a"))
			_, err = OpenSource(dir, testID, log)
			requireError(t, err, ErrReconcile)
		})
	}
}

func TestCaptureStopsOnUnprovableSuffix(t *testing.T) {
	for _, tc := range []string{"missing-behind-full", "too-large", "empty", "wrong-bytes", "conflicting-seed"} {
		t.Run(tc, func(t *testing.T) {
			dir, q, dst := seeded(t, frameHeader+1)
			log := newLog(testID)
			log.add(t, []byte("a"))
			log.add(t, []byte("b"))
			switch tc {
			case "missing-behind-full":
				log.add(t, []byte("c"))
				delete(log.Changes, 3)
			case "too-large":
				log.Changes[2] = []byte("ab")
			case "empty":
				log.Changes[2] = nil
			case "wrong-bytes":
				log.Changes[2] = []byte("c")
			case "conflicting-seed":
				log.Tip.Stream.Seed.Cursor++
			}
			requireError(t, q.CatchUp(log), ErrReconcile)
			_, err := q.Next()
			requireError(t, err, ErrReconcile)
			requireOK(t, q.Close())
			_, err = OpenSource(dir, testID, log)
			requireError(t, err, ErrReconcile)
			if p := progress(t, dst.journal); p.Applied != 0 {
				t.Fatal(p)
			}
		})
	}
}

func TestOnlyUncapturedSuffixMustBeRetained(t *testing.T) {
	dir, q, dst := seeded(t, frameHeader+1)
	log := newLog(testID)
	log.add(t, []byte("a"))
	log.add(t, []byte("b"))
	requireError(t, q.CatchUp(log), ErrFull)
	delete(log.Changes, 1)
	log.add(t, []byte("c"))
	log.persist(t, dir)
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	q, dst = resumePair(t, dir, testID)
	if p := progress(t, q.journal); p.DeferredThrough != 3 {
		t.Fatal(p)
	}
	for i, value := range []string{"a", "b", "c"} {
		requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, uint64(i+1), []byte(value)))))
		err := q.CatchUp(log)
		if i == 0 {
			requireError(t, err, ErrFull)
		} else {
			requireOK(t, err)
		}
	}
	_, err := q.Next()
	requireError(t, err, io.EOF)
	if p := progress(t, q.journal); p.Applied != 3 || p.DeferredThrough != 0 {
		t.Fatal(p)
	}
}
