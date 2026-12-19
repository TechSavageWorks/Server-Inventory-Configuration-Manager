package continuousrepl

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// One false EOF at the handoff boundary must never erase an accepted
// reservation. The local witness may still be current after a lost reply.
type hiddenSuffix struct {
	journalFile
	offset int64
	hit    bool
}

func (f *hiddenSuffix) ReadAt(b []byte, pos int64) (int, error) {
	if !f.hit && pos == f.offset {
		f.hit = true
		return 0, io.EOF
	}
	return f.journalFile.ReadAt(b, pos)
}
func TestGuardRolloverShortRead(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	at := GuardCursor{0, x.point(t, 2)}
	current := x.authority.word(fileCurrent, x.first.pin, [16]byte{})
	reservation := x.authority.word(fileReserved, x.first.pin, [16]byte{7})
	requireOK(t, x.guard.confirm(x.first.anchor.Job, current, reservation, false))
	requireOK(t, x.log.Close())
	path := guardPath(x.remote, 0)
	before, err := os.ReadFile(path)
	requireOK(t, err)
	g, err := openGuardSegment(x.remote, x.signer, at, true)
	requireOK(t, err)
	p := g.store.file.(guardPrefix)
	fault := &hiddenSuffix{journalFile: p.journalFile, offset: 2 * guardEntry}
	p.journalFile = fault
	g.store.file = p
	got, e := sealGuard(x.remote, 1, g)
	requireOK(t, g.Close())
	after, err := os.ReadFile(path)
	requireOK(t, err)
	if !fault.hit || !bytes.Equal(before, after) || e == nil || got != (GuardCursor{}) {
		t.Fatalf("a false EOF changed a pending reservation: %v", e)
	}
}

// Exercise the two durable decisions with a process exit instead of a
// returned error. The parent retains the exact old point and state.
func TestGuardRolloverProcessExit(t *testing.T) {
	const env = "SIMM_TEST_GUARD_ROLL_EXIT"
	type input struct {
		Dir string
		Key ed25519.PrivateKey
		At  GuardCursor
	}
	if stage := os.Getenv(env); stage != "" {
		var v input
		raw, err := os.ReadFile("roll-input")
		requireOK(t, err)
		requireOK(t, json.Unmarshal(raw, &v))
		g, err := openGuardSegment(v.Dir, v.Key, v.At, true)
		requireOK(t, err)
		p := g.store.file.(guardPrefix)
		count := 1
		if stage == "commit" {
			count = 2
		}
		p.journalFile = &crashAfterSync{p.journalFile, count}
		g.store.file = p
		_, err = sealGuard(v.Dir, 1, g)
		t.Fatalf("missed exit %s: %v", stage, err)
	}
	exe, err := os.Executable()
	requireOK(t, err)
	for _, stage := range []string{"prepare", "commit"} {
		t.Run(stage, func(t *testing.T) {
			x := makeGuard(t)
			x.publishFirst(t)
			at := GuardCursor{0, x.point(t, 2)}
			requireOK(t, x.log.Close())
			dir := t.TempDir()
			raw, err := json.Marshal(input{x.remote, x.signer, at})
			requireOK(t, err)
			requireOK(t, os.WriteFile(filepath.Join(dir, "roll-input"), raw, 0600))
			cmd := exec.Command(exe, "-test.run=^TestGuardRolloverProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), env+"="+stage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("%v: %s", err, out)
			}
			size := 2*guardEntry + ed25519.SignatureSize
			if stage == "commit" {
				size += ed25519.SignatureSize
			} else {
				requireOK(t, guardAbsent(guardPath(x.remote, 1)))
			}
			if len(guardContents(t, x.remote, 0)) != size {
				t.Fatal("wrong exit boundary")
			}
			_, err = OpenGuardSegment(x.remote, x.signer, at)
			requireError(t, err, ErrWriterPin)
			x.roll(t, at, x.first)
			requireOK(t, x.guard.Inspect(x.first, x.original.q, x.original.d, matchFiles(x.first.views(x.first.images[1]))))
		})
	}
}

func TestGuardRolloverEvidence(t *testing.T) {
	x := makeGuard(t)
	x.publishFirst(t)
	at := GuardCursor{0, x.point(t, 2)}
	next := x.roll(t, at, x.first)
	requireOK(t, x.log.Close())
	old := guardContents(t, x.remote, 0)
	start := guardContents(t, x.remote, 1)
	offset := 2 * guardEntry
	if len(old) != offset+guardSealSize || len(start) != offset {
		t.Fatal("wrong file sizes")
	}
	for _, mode := range []string{"prefix", "torn-prepare", "wrong-prepare", "torn-commit", "wrong-commit", "missing", "empty", "short", "changed", "extra", "unconfirmed", "retired", "renumbered"} {
		t.Run(mode, func(t *testing.T) {
			a, b := bytes.Clone(old), bytes.Clone(start)
			dir := t.TempDir()
			seg := uint64(0)
			switch mode {
			case "prefix":
				a[5] ^= 1
			case "torn-prepare":
				a = a[:offset+ed25519.SignatureSize-1]
				b = nil
			case "wrong-prepare":
				a[offset] ^= 1
			case "torn-commit":
				a = a[:len(a)-1]
			case "wrong-commit":
				a[len(a)-1] ^= 1
			case "missing":
				b = nil
			case "empty":
				b = b[:0]
			case "short":
				b = b[:len(b)-1]
			case "changed":
				b[0] ^= 1
			case "extra":
				b = append(b, 0)
			case "unconfirmed":
				a = a[:offset+ed25519.SignatureSize]
			case "retired":
				a = a[:offset]
			case "renumbered":
				seg = 1
			}
			requireOK(t, os.WriteFile(guardPath(dir, seg), a, 0600))
			if b != nil {
				requireOK(t, os.WriteFile(guardPath(dir, seg+1), b, 0600))
			}
			from, to := at, next
			from.Segment = seg
			to.Segment = seg + 1
			for _, cursor := range []GuardCursor{from, to} {
				_, err := OpenGuardSegment(dir, x.signer, cursor)
				requireError(t, err, ErrWriterPin)
			}
			got, err := RollGuardLog(dir, x.signer, from, x.authority, x.first)
			if mode == "unconfirmed" {
				// The prepared segment and the complete unopened child
				// agree. Only the missing final signature may be added.
				requireOK(t, err)
				if got != next {
					t.Fatal("changed child")
				}
				a = old
			} else {
				requireError(t, err, ErrWriterPin)
				if got != (GuardCursor{}) {
					t.Fatal("granted uncertain successor")
				}
			}
			if !bytes.Equal(guardContents(t, dir, seg), a) {
				t.Fatal("changed parent")
			}
			if b == nil {
				requireOK(t, guardAbsent(guardPath(dir, seg+1)))
			} else if !bytes.Equal(b, guardContents(t, dir, seg+1)) {
				t.Fatal("changed child")
			}
		})
	}
}
