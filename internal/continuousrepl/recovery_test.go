package continuousrepl

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// Inject failures against real temporary files. A partial write can leave
// bytes on disk even though the call returned an error.
type faultFile struct {
	journalFile
	writes, syncs       int
	failWrite, failSync int
	partial             int
	err                 error
}

func (f *faultFile) WriteAt(b []byte, off int64) (int, error) {
	f.writes++
	if f.writes != f.failWrite {
		return f.journalFile.WriteAt(b, off)
	}
	if f.partial == 0 {
		return 0, f.err
	}
	n, err := f.journalFile.WriteAt(b[:f.partial], off)
	if err != nil {
		return n, err
	}
	return n, f.err
}

func (f *faultFile) Sync() error {
	f.syncs++
	if f.syncs == f.failSync {
		return f.err
	}
	return f.journalFile.Sync()
}

func TestDiskFullAndInterruptedWrite(t *testing.T) {
	for _, role := range []string{sourceRole, targetRole} {
		for _, tc := range []struct {
			name                 string
			write, sync, partial int
			err                  error
			pending              bool
		}{
			{"intent", 1, 0, 0, syscall.ENOSPC, false},
			{"intent-sync", 0, 1, 0, syscall.ENOSPC, true},
			{"data", 2, 0, 0, syscall.ENOSPC, true},
			{"partial-data", 2, 0, 7, syscall.ENOSPC, true},
			{"short-write", 2, 0, 4, nil, true},
			{"data-sync", 0, 2, 0, syscall.ENOSPC, true},
			{"after-data", 3, 0, 0, syscall.ENOSPC, true},
			{"checkpoint-sync", 0, 3, 0, syscall.ENOSPC, false},
		} {
			t.Run(role+"/"+tc.name, func(t *testing.T) {
				dir, q, dst := seeded(t, 200)
				j := dst.journal
				if role == sourceRole {
					j = q.journal
				}
				j.file = &faultFile{journalFile: j.file, failWrite: tc.write, failSync: tc.sync, partial: tc.partial, err: tc.err}
				want := tc.err
				if want == nil {
					want = io.ErrShortWrite
				}
				input := []byte("durable input")
				if role == sourceRole {
					requireError(t, capture(q, testID, 1, input), want)
					_, err := q.Next()
					requireError(t, err, want)
				} else {
					requireOK(t, capture(q, testID, 1, input))
					r := next(t, q, 1, input)
					refused(t, dst, r, want)
					refused(t, dst, r, want) // A failed flush cannot become a duplicate ack.
				}
				_, err := j.Progress()
				requireError(t, err, want)
				requireOK(t, j.Close())
				// When only the final sync failed, this fixture left a complete
				// page in the OS cache. Reopen validates and flushes it first.
				var committed uint64
				if tc.sync == 3 {
					committed = 1
				}
				if role == sourceRole {
					q = reopenSource(t, dir)
					p := progress(t, q.journal)
					if p.Captured != committed || p.Pending != tc.pending || p.Applied != 0 {
						t.Fatal(p)
					}
					if p.Captured == 0 {
						_, err = q.Next()
						requireError(t, err, io.EOF)
						requireOK(t, capture(q, testID, 1, input))
					}
				} else {
					dst = reopenTarget(t, dir)
					if p := progress(t, dst.journal); p.Applied != committed || p.Pending != tc.pending {
						t.Fatal(p)
					}
				}
				r := next(t, q, 1, input)
				requireOK(t, q.Acknowledge(apply(t, dst, r)))
				if p := progress(t, dst.journal); p.Pending || p.Applied != 1 || p.StoredBytes != int64(frameHeader+len(input)) {
					t.Fatal(p)
				}
			})
		}
	}
}

func TestInterruptedSourceAcknowledgment(t *testing.T) {
	for _, tc := range []string{"before-write", "torn-page", "failed-sync"} {
		t.Run(tc, func(t *testing.T) {
			input := []byte("record")
			dir, q, dst := seeded(t, int64(frameHeader+len(input)))
			requireOK(t, capture(q, testID, 1, input))
			a := apply(t, dst, next(t, q, 1, input))
			f := &faultFile{journalFile: q.file, err: syscall.ENOSPC, failWrite: 1}
			if tc == "torn-page" {
				f.partial = 16
			}
			if tc == "failed-sync" {
				f.failWrite = 0
				f.failSync = 1
			}
			q.file = f
			requireError(t, q.Acknowledge(a), syscall.ENOSPC)
			if q.state.Applied != 0 || q.state.Used == 0 {
				t.Fatal("freed before durable receipt")
			}
			requireError(t, capture(q, testID, 2, input), syscall.ENOSPC)
			requireOK(t, q.Close())
			if tc == "torn-page" {
				_, err := openSource(dir, testID)
				requireError(t, err, ErrReconcile)
				return
			}
			q = reopenSource(t, dir)
			if tc == "before-write" {
				requireError(t, capture(q, testID, 2, input), ErrFull)
				a = apply(t, dst, next(t, q, 1, input))
			}
			requireOK(t, q.Acknowledge(a))
			requireOK(t, capture(q, testID, 2, input))
			next(t, q, 2, input)
		})
	}
}

func TestPendingRetryCannotSubstituteData(t *testing.T) {
	for _, role := range []string{sourceRole, targetRole} {
		t.Run(role, func(t *testing.T) {
			dir, q, dst := seeded(t, 200)
			j := q.journal
			if role == targetRole {
				j = dst.journal
			}
			j.file = &faultFile{journalFile: j.file, failWrite: 3, err: syscall.ENOSPC}
			input := []byte("a")
			if role == sourceRole {
				requireError(t, capture(q, testID, 1, input), syscall.ENOSPC)
				requireOK(t, q.Close())
				q = reopenSource(t, dir)
				requireError(t, capture(q, testID, 1, []byte("b")), ErrReconcile)
			} else {
				requireOK(t, capture(q, testID, 1, input))
				r := next(t, q, 1, input)
				refused(t, dst, r, syscall.ENOSPC)
				requireOK(t, dst.Close())
				dst = reopenTarget(t, dir)
				r.Payload = []byte("b")
				r.Digest = r.checksum()
				refused(t, dst, r, ErrReconcile)
			}
		})
	}
}

func TestRejectCorruptJournals(t *testing.T) {
	for _, role := range []string{sourceRole, targetRole} {
		for _, tc := range []string{"header", "length", "digest", "payload", "truncate", "extra"} {
			t.Run(role+"/"+tc, func(t *testing.T) {
				dir, q, dst := seeded(t, 128)
				b := []byte("do not acknowledge damaged bytes")
				requireOK(t, capture(q, testID, 1, b))
				apply(t, dst, next(t, q, 1, b))
				requireOK(t, q.Close())
				requireOK(t, dst.Close())
				path := filepath.Join(dir, role+".crq")
				data, err := os.ReadFile(path)
				requireOK(t, err)
				switch tc {
				case "header":
					data[50] ^= 1
				case "length":
					data[headerSize] = 0xff
				case "digest":
					data[headerSize+4] ^= 1
				case "payload":
					data[headerSize+frameHeader] ^= 1
				case "truncate":
					data = data[:len(data)-1]
				case "extra":
					data = append(data, 0)
				}
				requireOK(t, os.WriteFile(path, data, 0600))
				if role == sourceRole {
					_, err = openSource(dir, testID)
				} else {
					_, err = OpenTarget(dir, testID)
				}
				requireError(t, err, ErrReconcile)
			})
		}
	}
}

// Stop a separate process without cleanup or an acknowledgment. Both files
// are under the parent test's TempDir. No production paths or services.
type crashAfterSync struct {
	journalFile
	remaining int
}

func (f *crashAfterSync) Sync() error {
	if err := f.journalFile.Sync(); err != nil {
		return err
	}
	f.remaining--
	if f.remaining == 0 {
		os.Exit(42)
	}
	return nil
}

func TestReceiverCrashBeforeReply(t *testing.T) {
	const key = "SIMM_TEST_RECEIVER_CRASH"
	input := []byte("restart")
	if stage := os.Getenv(key); stage != "" {
		q := reopenSource(t, ".")
		dst := reopenTarget(t, ".")
		remaining := 2 // after intent and data, before checkpoint
		if stage == "checkpoint" {
			remaining = 3
		}
		dst.file = &crashAfterSync{dst.file, remaining}
		_, err := dst.Apply(next(t, q, 1, input))
		t.Fatalf("did not reach crash boundary: %v", err)
	}
	for _, stage := range []string{"data", "checkpoint"} {
		t.Run(stage, func(t *testing.T) {
			dir, q, dst := seeded(t, 100)
			requireOK(t, capture(q, testID, 1, input))
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestReceiverCrashBeforeReply$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+stage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child: %v %s", err, out)
			}
			q = reopenSource(t, dir)
			dst = reopenTarget(t, dir)
			p := progress(t, dst.journal)
			if stage == "data" && (p.Applied != 0 || !p.Pending) || stage == "checkpoint" && (p.Applied != 1 || p.Pending) {
				t.Fatal(p)
			}
			requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 1, input))))
			if p = progress(t, dst.journal); p.Applied != 1 || p.Pending || p.StoredBytes != int64(frameHeader+len(input)) {
				t.Fatal(p)
			}
		})
	}
}

func TestInterruptedWrapKeepsOlderRecords(t *testing.T) {
	// Each frame is 40 bytes. The third frame straddles the boundary,
	// with the second still awaiting a receipt in the middle of the ring.
	dir, q, dst := seeded(t, 100)
	first, second, third := []byte("1111"), []byte("2222"), []byte("3333")
	requireOK(t, capture(q, testID, 1, first))
	requireOK(t, capture(q, testID, 2, second))
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 1, first))))
	q.file = &faultFile{journalFile: q.file, failWrite: 3, partial: 5, err: syscall.ENOSPC}
	requireError(t, capture(q, testID, 3, third), syscall.ENOSPC)
	requireOK(t, q.Close())
	q = reopenSource(t, dir)
	if p := progress(t, q.journal); !p.Pending || p.Captured != 2 || p.Applied != 1 || p.StoredBytes != 40 {
		t.Fatal(p)
	}
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 2, second))))
	requireOK(t, q.Close())
	q = reopenSource(t, dir)
	requireOK(t, capture(q, testID, 3, third))
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 3, third))))
	if p := progress(t, q.journal); p.Pending || p.StoredBytes != 0 || p.Applied != 3 {
		t.Fatal(p)
	}
}

type damagedWrite struct{ journalFile }

func (f damagedWrite) WriteAt(p []byte, off int64) (int, error) {
	if off >= headerSize {
		p = append([]byte(nil), p...)
		p[len(p)-1] ^= 1
	}
	return f.journalFile.WriteAt(p, off)
}

func TestDamagedWriteWithSuccessfulSyncDoesNotAck(t *testing.T) {
	dir, q, dst := seeded(t, 128)
	input := []byte("content")
	requireOK(t, capture(q, testID, 1, input))
	r := next(t, q, 1, input)
	dst.file = damagedWrite{dst.file}
	refused(t, dst, r, ErrReconcile)
	requireOK(t, dst.Close())
	dst = reopenTarget(t, dir)
	if p := progress(t, dst.journal); p.Applied != 0 || !p.Pending {
		t.Fatal(p)
	}
	requireOK(t, q.Acknowledge(apply(t, dst, next(t, q, 1, input))))
}
