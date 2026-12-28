package continuousrepl

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFileCaptureVerifiedStop(t *testing.T) {
	ctx := context.Background()
	x := makeGuard(t)
	x.publishFirst(t)
	first, changes, stop := sampleFiles(t)
	op := [16]byte{2}
	expected, err := first.Replace(ctx, op, changes, stop)
	requireOK(t, err)
	sig := ed25519.Sign(x.writer, expected.SigningBytes())
	var late func(FileChange) error
	captured, err := x.guard.CaptureFiles(ctx, first, op, func(ctx context.Context, record func(FileChange) error) (FileStop, []byte, error) {
		late = record
		x.point(t, 3)
		// Both controls must refuse even a genuine signature while the
		// independently observed trace is incomplete.
		requireError(t, x.guard.Prepare(expected, sig), ErrWriterPin)
		requireError(t, x.guard.Reserve(first, [16]byte{3}), ErrWriterPin)
		buf := make([]byte, 32)
		for _, c := range changes {
			c.Data = append(buf[:0], c.Data...)
			requireOK(t, record(c))
			for i := range buf {
				buf[i] = 0xff
			}
		}
		return stop, sig, nil
	})
	requireOK(t, err)
	requireError(t, late(changes[0]), ErrPhase)
	if !bytes.Equal(captured.SigningBytes(), expected.SigningBytes()) || captured.Anchor() != expected.Anchor() {
		t.Fatal("provider result differs from writer")
	}
	x.reopen(t, x.point(t, 4))
	p := filePairs(t, t.TempDir(), captured, true)
	requireOK(t, x.guard.Stage(ctx, captured, p.q, p.d))
	requireOK(t, x.guard.Publish(captured, p.q, p.d, matchFiles(stop.Files)))
	x.reopen(t, x.point(t, 5))
	requireOK(t, x.guard.Inspect(expected, p.q, p.d, matchFiles(stop.Files)))
}

func TestFileCaptureLossSurvivesReopen(t *testing.T) {
	for _, mode := range []string{"gap", "duplicate", "reorder", "early-stop", "extra", "lost-notice", "cancel", "overwritten", "reused-id", "wrong-file", "wrong-stop", "signature", "malformed", "swallowed"} {
		t.Run(mode, func(t *testing.T) {
			x := makeGuard(t)
			x.publishFirst(t)
			floor := x.point(t, 2)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			first, changes, stop := sampleFiles(t)
			op := [16]byte{2}
			expected, err := first.Replace(ctx, op, changes, stop)
			requireOK(t, err)
			valid := ed25519.Sign(x.writer, expected.SigningBytes())
			signature := bytes.Clone(valid)
			want := error(ErrSequence)
			switch mode {
			case "gap":
				changes = append(changes[:1], changes[2:]...)
			case "duplicate":
				changes[2] = changes[1]
			case "reorder":
				changes[1], changes[2] = changes[2], changes[1]
			case "early-stop":
				changes = changes[:len(changes)-1]
			case "extra":
				changes = append(changes, FileChange{Cursor: stop.Cursor + 1, Action: ResizeFile, ID: 4, Name: "data", Offset: 7})
			case "lost-notice":
				want = io.ErrUnexpectedEOF
			case "cancel":
				want = context.Canceled
			case "overwritten":
				changes[0].Data[0] ^= 1
				other, e := first.Replace(ctx, op, changes, stop)
				requireOK(t, e)
				if !bytes.Equal(other.images[1], expected.images[1]) {
					t.Fatal("negative control changed final bytes")
				}
				want = ErrWriterPin
			case "reused-id":
				changes[5].ID = 2
			case "wrong-file":
				changes[7].ID = 4
			case "wrong-stop":
				stop.Files[2].Data[0]++
				want = ErrReconcile
			case "signature":
				signature[0]++
				want = ErrWriterPin
			case "malformed":
				changes[2].Name = "../other"
				want = ErrPayload
			}
			got, err := x.guard.CaptureFiles(ctx, first, op, func(ctx context.Context, record func(FileChange) error) (FileStop, []byte, error) {
				if mode == "swallowed" {
					requireError(t, record(changes[1]), ErrSequence)
				}
				for _, c := range changes {
					e := record(c)
					if mode == "swallowed" {
						requireError(t, e, ErrSequence)
						continue
					}
					if e != nil {
						return FileStop{}, nil, e
					}
				}
				if mode == "lost-notice" {
					return stop, signature, io.ErrUnexpectedEOF
				}
				if mode == "cancel" {
					cancel()
				}
				return stop, signature, nil
			})
			requireError(t, err, ErrReconcile)
			requireError(t, err, want)
			if got.SigningBytes() != nil {
				t.Fatal("returned candidate on failure")
			}
			x.reopen(t, floor)
			never := func([]FixtureFile) error { t.Fatal("used old authority"); return nil }
			requireError(t, x.guard.Inspect(first, x.original.q, x.original.d, never), ErrWriterPin)
			requireError(t, x.guard.Prepare(expected, valid), ErrWriterPin)
			requireError(t, x.guard.Stage(context.Background(), expected, nil, nil), ErrWriterPin)
			_, err = x.guard.CaptureFiles(context.Background(), first, op, func(context.Context, func(FileChange) error) (FileStop, []byte, error) {
				t.Fatal("attempted a second writer")
				return stop, valid, nil
			})
			requireError(t, err, ErrWriterPin)
			x.point(t, 3)
		})
	}
}

// Two distinct histories have identical names, IDs, cursor and final
// bytes. Swapping independent writes and renumbering must still fail.
func TestFileCaptureRenumbered(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	op := [16]byte{2}
	events := []FileChange{
		{11, WriteFile, "data", 4, 0, []byte("X")},
		{12, WriteFile, "snapshot", 2, 0, []byte("Y")},
		{13, WriteFile, "data", 4, 0, []byte("a")},
		{14, WriteFile, "snapshot", 2, 0, []byte("o")},
	}
	ctx := context.Background()
	stop := FileStop{14, x.first.views(x.first.images[1])}
	written, err := x.first.Replace(ctx, op, events, stop)
	requireOK(t, err)
	events[0], events[1] = events[1], events[0]
	events[0].Cursor, events[1].Cursor = 11, 12
	_, err = x.first.Replace(ctx, op, events, stop)
	requireOK(t, err)
	_, err = x.guard.CaptureFiles(ctx, x.first, op, func(ctx context.Context, record func(FileChange) error) (FileStop, []byte, error) {
		for _, c := range events {
			requireOK(t, record(c))
		}
		return stop, ed25519.Sign(x.writer, written.SigningBytes()), nil
	})
	requireError(t, err, ErrWriterPin)
	x.point(t, 3)
}

// No provider trace can survive an unclean stop by simply reusing the
// signed writer stop. The incomplete marker precedes the first callback.
func TestFileCaptureProcessExit(t *testing.T) {
	const variable = "SIMM_TEST_CAPTURE_STOP"
	first, events, stop := sampleFiles(t)
	ctx := context.Background()
	op := [16]byte{2}
	next, err := first.Replace(ctx, op, events, stop)
	requireOK(t, err)
	type setup struct {
		Local, Log string
		Signer     ed25519.PrivateKey
		Public     ed25519.PublicKey
		Floor      GuardPoint
	}
	if at := os.Getenv(variable); at != "" {
		raw, err := os.ReadFile("capture-input")
		requireOK(t, err)
		var in setup
		requireOK(t, json.Unmarshal(raw, &in))
		a, err := OpenFileAuthority(in.Local, in.Public)
		requireOK(t, err)
		log, err := OpenGuardLog(in.Log, in.Signer, in.Floor)
		requireOK(t, err)
		g, err := GuardFiles(a, log, in.Signer.Public().(ed25519.PublicKey))
		requireOK(t, err)
		_, err = g.CaptureFiles(ctx, first, op, func(_ context.Context, record func(FileChange) error) (FileStop, []byte, error) {
			if at == "before" {
				os.Exit(42)
			}
			for i, c := range events {
				requireOK(t, record(c))
				if at == "after-delete" && c.Action == DeleteFile || at == "after-final" && i+1 == len(events) {
					os.Exit(42)
				}
			}
			return stop, nil, io.ErrUnexpectedEOF
		})
		t.Fatal("did not interrupt", err)
	}
	exe, err := os.Executable()
	requireOK(t, err)
	for _, at := range []string{"before", "after-delete", "after-final"} {
		t.Run(at, func(t *testing.T) {
			x := makeGuard(t)
			x.publishFirst(t)
			floor := x.point(t, 2)
			raw, err := json.Marshal(setup{x.home, x.remote, x.signer, x.writer.Public().(ed25519.PublicKey), floor})
			requireOK(t, err)
			requireOK(t, x.log.Close())
			requireOK(t, x.authority.Close())
			dir := t.TempDir()
			requireOK(t, os.WriteFile(filepath.Join(dir, "capture-input"), raw, 0600))
			cmd := exec.Command(exe, "-test.run=^TestFileCaptureProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), variable+"="+at)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			x.reopen(t, floor)
			requireError(t, x.guard.Prepare(next, ed25519.Sign(x.writer, next.SigningBytes())), ErrWriterPin)
			requireError(t, x.guard.Reserve(first, op), ErrWriterPin)
			requireError(t, x.guard.Inspect(first, x.original.q, x.original.d, func([]FixtureFile) error {
				t.Fatal("inspected stale files")
				return nil
			}), ErrWriterPin)
			x.point(t, 3)
		})
	}
}

func TestFileCaptureAdmission(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	never := func(context.Context, func(FileChange) error) (FileStop, []byte, error) {
		t.Fatal("admitted invalid request")
		return FileStop{}, nil, nil
	}
	_, err := x.guard.CaptureFiles(ctx, x.first, [16]byte{2}, never)
	requireError(t, err, context.Canceled)
	_, err = x.guard.CaptureFiles(context.Background(), x.first, [16]byte{2}, nil)
	requireError(t, err, ErrCheckpoint)
	_, err = x.guard.CaptureFiles(context.Background(), x.first, x.first.Anchor().Operation, never)
	requireError(t, err, ErrCheckpoint)
	x.point(t, 2)
}

func TestFileCaptureLimits(t *testing.T) {
	for _, mode := range []string{"count", "bytes", "overflow", "offset", "action", "empty", "large", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b := fileObservations{ctx: ctx, remaining: 2 * maxFixtureImage}
			c := FileChange{1, WriteFile, "data", 1, 0, []byte("data")}
			want := error(ErrPayload)
			switch mode {
			case "count":
				for i := 0; i < maxSetChanges; i++ {
					requireOK(t, b.record(c))
					c.Cursor++
				}
				want = ErrBudget
			case "bytes":
				c.Data = make([]byte, maxPayload)
				for i := 0; i < 4; i++ {
					requireOK(t, b.record(c))
					c.Cursor++
				}
				want = ErrBudget
			case "overflow":
				b.cursor = math.MaxUint64 - 1
				c.Cursor = math.MaxUint64
				want = ErrSequence
			case "offset":
				c.Offset = -1
			case "action":
				c.Action = DeleteFile
			case "empty":
				c.Data = nil
			case "large":
				c.Data = make([]byte, maxPayload+1)
			case "canceled":
				cancel()
				want = context.Canceled
			}
			requireError(t, b.record(c), want)
			_, err := b.finish()
			requireError(t, err, ErrReconcile)
			requireError(t, err, want)
			requireError(t, b.record(c), ErrPhase)
		})
	}
}

func TestFileCaptureLostAgreement(t *testing.T) {
	for _, after := range []bool{false, true} {
		name := "before"
		if after {
			name = "after"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			x := makeGuard(t)
			x.publishFirst(t)
			floor := x.point(t, 2)
			op := [16]byte{2}
			first, events, stop := sampleFiles(t)
			expected, err := first.Replace(ctx, op, events, stop)
			requireOK(t, err)
			sig := ed25519.Sign(x.writer, expected.SigningBytes())
			exchange := x.guard.exchange
			attempts := 0
			x.guard.exchange = func(r guardRequest) ([]byte, error) {
				attempts++
				if attempts == 2 {
					if after {
						_, e := exchange(r)
						requireOK(t, e)
					}
					return nil, io.ErrClosedPipe
				}
				return exchange(r)
			}
			_, err = x.guard.CaptureFiles(ctx, first, op, func(ctx context.Context, record func(FileChange) error) (FileStop, []byte, error) {
				for _, c := range events {
					requireOK(t, record(c))
				}
				return stop, sig, nil
			})
			requireError(t, err, io.ErrClosedPipe)
			x.reopen(t, floor)
			err = x.guard.Prepare(expected, sig)
			if after {
				requireOK(t, err)
				x.point(t, 4)
			} else {
				if !errors.Is(err, ErrWriterPin) {
					t.Fatalf("prepared without agreement: %v", err)
				}
				x.point(t, 3)
			}
		})
	}
}

// A lost observation reply, uncertain local reservation or damaged local
// comparison must not permit a second writer. Only an agreed successor
// can finish local preparation without starting a new observation.
func TestFileCaptureCommitBoundaries(t *testing.T) {
	for _, mode := range []string{"lost-start", "reserve-write", "cancel-reserve", "closed-after-stop", "prepare-write", "prepare-sync"} {
		t.Run(mode, func(t *testing.T) {
			x := makeGuard(t)
			x.publishFirst(t)
			floor := x.point(t, 2)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			first, changes, stop := sampleFiles(t)
			op := [16]byte{2}
			next, err := first.Replace(ctx, op, changes, stop)
			requireOK(t, err)
			sig := ed25519.Sign(x.writer, next.SigningBytes())
			local := x.authority.witness.store
			want := error(io.ErrClosedPipe)
			switch mode {
			case "lost-start":
				exchange := x.guard.exchange
				x.guard.exchange = func(r guardRequest) ([]byte, error) {
					_, e := exchange(r)
					requireOK(t, e)
					return nil, io.ErrClosedPipe
				}
			case "reserve-write":
				local.file = &faultFile{journalFile: local.file, failWrite: 1, err: want}
			case "cancel-reserve":
				local.file = cancelOnSync{local.file, cancel}
				want = context.Canceled
			case "closed-after-stop":
				want = os.ErrClosed
			case "prepare-write":
				local.file = &faultFile{journalFile: local.file, failWrite: 2, err: want}
			case "prepare-sync":
				local.file = &faultFile{journalFile: local.file, failSync: 2, err: want}
			}
			calls := 0
			got, err := x.guard.CaptureFiles(ctx, first, op, func(_ context.Context, record func(FileChange) error) (FileStop, []byte, error) {
				calls++
				for _, c := range changes {
					requireOK(t, record(c))
				}
				if mode == "closed-after-stop" {
					requireOK(t, x.authority.Close())
				}
				return stop, sig, nil
			})
			requireError(t, err, want)
			agreed := mode == "prepare-write" || mode == "prepare-sync"
			wantCalls := 0
			if agreed || mode == "closed-after-stop" {
				wantCalls = 1
			}
			if got.Anchor() != (FileAnchor{}) || calls != wantCalls {
				t.Fatal("unexpected writer interval or successor", calls)
			}
			x.reopen(t, floor)
			requireError(t, x.guard.Reserve(first, op), ErrWriterPin)
			_, err = x.guard.CaptureFiles(context.Background(), first, op, func(context.Context, func(FileChange) error) (FileStop, []byte, error) {
				t.Fatal("repeated the writer")
				return FileStop{}, nil, nil
			})
			requireError(t, err, ErrWriterPin)
			err = x.guard.Prepare(next, sig)
			if !agreed {
				requireError(t, err, ErrWriterPin)
				x.point(t, 3)
				return
			}
			requireOK(t, err)
			x.point(t, 4)
			p := filePairs(t, t.TempDir(), next, true)
			requireOK(t, x.guard.Stage(context.Background(), next, p.q, p.d))
			requireOK(t, x.guard.Publish(next, p.q, p.d, matchFiles(stop.Files)))
			x.point(t, 5)
		})
	}
}
