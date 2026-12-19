package continuousrepl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

func newBuffered(t *testing.T, dir string, id Stream, queue, input int64) *BufferedSource {
	t.Helper()
	b, err := CreateBufferedSource(dir, id, queue, input)
	requireOK(t, err)
	keep(t, b)
	return b
}

func resumeBuffered(t *testing.T, dir string, id Stream) *BufferedSource {
	t.Helper()
	b, err := OpenBufferedSource(dir, id)
	requireOK(t, err)
	keep(t, b)
	return b
}

func produce(t *testing.T, b *BufferedSource, p Position, data []byte) Position {
	t.Helper()
	want, err := p.Advance(data)
	requireOK(t, err)
	got, err := b.Capture(p, len(data), func() ([]byte, error) { return data, nil })
	requireOK(t, err)
	if got != want {
		t.Fatalf("wrong input commitment at %d", want.Cursor)
	}
	return got
}

func TestBufferedBackpressureAndRedelivery(t *testing.T) {
	const frame = frameHeader + 8
	const count = 96
	seed := bytes.Repeat([]byte{0x42}, 64)
	live := bytes.Clone(seed)
	id := measured(t, 2701, seed)
	dir := t.TempDir()
	b := newBuffered(t, dir, id, frame+1, 3*frame+5)
	dst, err := CreateTarget(dir, id, count*frame)
	requireOK(t, err)
	keep(t, dst)
	p := id.Boundary()
	var inputs [][]byte
	add := func() {
		t.Helper()
		off := (len(inputs) * 7) % 60
		data := binary.BigEndian.AppendUint32(nil, uint32(off))
		data = binary.BigEndian.AppendUint32(data, uint32(len(inputs)+900))
		p = produce(t, b, p, data)
		copy(live[off:], data[4:])
		inputs = append(inputs, data)
	}
	restart := func() {
		t.Helper()
		requireOK(t, b.Close())
		requireOK(t, dst.Close())
		for name, size := range map[string]int64{"source.crq": headerSize + frame + 1, "capture.crq": headerSize + 3*frame + 5, "capture.head": 32} {
			info, err := os.Stat(filepath.Join(dir, name))
			requireOK(t, err)
			if info.Size() != size {
				t.Fatalf("%s size %d, want %d", name, info.Size(), size)
			}
		}
		b = resumeBuffered(t, dir, id)
		dst, err = OpenTarget(dir, id)
		requireOK(t, err)
		keep(t, dst)
		if head, err := b.InputHead(); err != nil || head != p {
			t.Fatalf("lost input head at %d: %v", p.Cursor, err)
		}
	}
	add()
	requireOK(t, b.CatchUp()) // Queue during seed.
	proof, err := dst.InstallSeed(id, bytes.NewReader(seed))
	requireOK(t, err)
	requireOK(t, b.ConfirmSeed(proof))
	requireOK(t, b.SetPaused(id, 1, true))
	requireOK(t, dst.SetPaused(id, 1, true))
	add()
	add()
	add()
	_, err = b.Capture(p, 8, func() ([]byte, error) { t.Fatal("consumed input despite full ring"); return nil, nil })
	requireError(t, err, ErrInputFull)
	requireError(t, b.CatchUp(), ErrFull)
	restart()
	_, err = b.Next()
	requireError(t, err, ErrPaused)
	if state := progress(t, b.journal); state.DeferredThrough != p.Cursor || state.CapturedCursor != id.Seed.Cursor+1 {
		t.Fatal(state)
	}
	requireOK(t, dst.SetPaused(id, 2, false))
	requireOK(t, b.SetPaused(id, 2, false))
	for i := 0; i < count; i++ {
		r, err := b.Next()
		requireOK(t, err)
		if r.Sequence != uint64(i+1) || !bytes.Equal(r.Payload, inputs[i]) {
			t.Fatalf("wrong delivery %d", i)
		}
		a := apply(t, dst, r)
		if i%7 == 0 {
			restart() // Drop receipt and require the exact same record.
			retry, err := b.Next()
			requireOK(t, err)
			if retry.receipt() != a {
				t.Fatal("changed record after lost reply")
			}
			a = apply(t, dst, retry)
		}
		requireOK(t, b.Acknowledge(a))
		err = b.CatchUp()
		if len(inputs)-i > 2 {
			requireError(t, err, ErrFull)
		} else {
			requireOK(t, err)
		}
		if len(inputs) < count {
			add()
		}
	}
	restart()
	if s := progress(t, b.journal); s.AppliedCursor != p.Cursor || s.StoredBytes != 0 || s.DeferredThrough != 0 || b.input.state.Used != 0 {
		t.Fatal(s)
	}
	requireOK(t, dst.Close())
	checkImage(t, dir, seed, live, count)
}

func TestBufferedInterruptedHandoff(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		queueWrite, queueSync, trimWrite, trimSync int
	}{
		{"before-intent", 1, 0, 0, 0},
		{"pending", 2, 0, 0, 0},
		{"after-data", 3, 0, 0, 0},
		{"commit-sync", 0, 3, 0, 0},
		{"before-trim", 0, 0, 1, 0},
		{"trim-sync", 0, 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			b := newBuffered(t, dir, testID, 80, 80)
			dst, err := CreateTarget(dir, testID, 80)
			requireOK(t, err)
			keep(t, dst)
			requireOK(t, b.ConfirmSeed(installEmpty(t, dst)))
			p := produce(t, b, testID.Boundary(), []byte("one"))
			p = produce(t, b, p, []byte("two"))
			b.file = &faultFile{journalFile: b.file, err: syscall.ENOSPC, failWrite: tc.queueWrite, failSync: tc.queueSync}
			b.input.file = &faultFile{journalFile: b.input.file, err: syscall.ENOSPC, failWrite: tc.trimWrite, failSync: tc.trimSync}
			requireError(t, b.CatchUp(), syscall.ENOSPC)
			_, err = b.Next()
			requireError(t, err, syscall.ENOSPC)
			requireOK(t, b.Close())
			b = resumeBuffered(t, dir, testID)
			head, err := b.InputHead()
			requireOK(t, err)
			if head != p {
				t.Fatal("lost committed input")
			}
			requireOK(t, b.CatchUp())
			for i, want := range []string{"one", "two"} {
				r, err := b.Next()
				requireOK(t, err)
				if string(r.Payload) != want || r.Sequence != uint64(i+1) {
					t.Fatal("lost ordering")
				}
				a := apply(t, dst, r)
				if i == 0 {
					b.file = &faultFile{journalFile: b.file, err: syscall.ENOSPC, failWrite: 1}
					requireError(t, b.Acknowledge(a), syscall.ENOSPC)
					requireOK(t, b.Close())
					b = resumeBuffered(t, dir, testID)
					r, err = b.Next()
					requireOK(t, err)
					if apply(t, dst, r) != a {
						t.Fatal("changed retry")
					}
				}
				requireOK(t, b.Acknowledge(a))
			}
			if s := progress(t, dst.journal); s.AppliedCursor != p.Cursor || s.StoredBytes != 2*(frameHeader+3) {
				t.Fatal(s)
			}
		})
	}
}

func TestBufferedCaptureLossAndDiskFull(t *testing.T) {
	for _, tc := range []string{"head-before-read", "head-sync", "loss", "loss-write", "loss-torn", "loss-sync", "short-input", "input-intent", "input-data", "input-sync", "publish", "publish-sync"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			b := newBuffered(t, dir, testID, 128, 128)
			p := produce(t, b, testID.Boundary(), []byte("first"))
			requireOK(t, b.CatchUp())
			f := &faultFile{journalFile: b.input.file, err: syscall.ENOSPC}
			h := &faultFile{journalFile: b.fence.file, err: syscall.ENOSPC}
			b.input.file, b.fence.file = f, h
			lost := errors.New("producer discontinuity")
			want := error(syscall.ENOSPC)
			switch tc {
			case "head-before-read":
				h.failWrite = 1
			case "head-sync":
				h.failSync = 1
			case "loss":
				want = lost
			case "loss-write", "input-intent":
				f.failWrite = 1
			case "loss-torn":
				f.failWrite, f.partial = 1, 12
			case "loss-sync":
				f.failSync = 1
			case "short-input":
				want = ErrPayload
			case "input-data":
				f.failWrite, f.partial = 2, 5
			case "input-sync":
				f.failSync = 3
			case "publish":
				h.failWrite, h.partial = 2, 9
			case "publish-sync":
				h.failSync = 2
			}
			consumed := false
			got, err := b.Capture(p, 1, func() ([]byte, error) {
				consumed = true
				switch tc {
				case "loss", "loss-write", "loss-torn", "loss-sync":
					return nil, lost
				case "short-input":
					return nil, nil
				}
				return []byte("x"), nil
			})
			requireError(t, err, want)
			if got != (Position{}) || consumed != (tc != "head-before-read" && tc != "head-sync") {
				t.Fatal("unsafe admission")
			}
			_, err = b.Next()
			if consumed {
				requireError(t, err, ErrReconcile)
			} else {
				requireError(t, err, syscall.ENOSPC)
			}
			requireOK(t, b.Close())
			again, err := OpenBufferedSource(dir, testID)
			switch tc {
			case "head-before-read", "publish-sync":
				// No input was observed, or both complete writes survived
				// and reopen flushed them before exposing the new position.
				requireOK(t, err)
				keep(t, again)
				if tc == "publish-sync" {
					p, err = p.Advance([]byte("x"))
					requireOK(t, err)
				}
				head, err := again.InputHead()
				requireOK(t, err)
				if head != p {
					t.Fatal("wrong recovered head")
				}
			default:
				requireError(t, err, ErrReconcile)
				if again != nil {
					t.Fatal("reopened uncertain capture")
				}
			}
		})
	}
}

func TestBufferedProcessExit(t *testing.T) {
	const key = "SIMM_TEST_INPUT_CRASH"
	data := []byte("retained")
	if stage := os.Getenv(key); stage != "" {
		b := resumeBuffered(t, ".", testID)
		switch stage {
		case "loss":
			b.input.file = &crashAfterSync{b.input.file, 1}
		case "input":
			b.input.file = &crashAfterSync{b.input.file, 3}
		case "before-queue":
			b.fence.file = &crashAfterSync{b.fence.file, 2}
		case "before-trim":
			b.file = &crashAfterSync{b.file, 3}
		}
		_, err := b.Capture(testID.Boundary(), len(data), func() ([]byte, error) {
			switch stage {
			case "before-loss":
				os.Exit(42)
			case "loss":
				return nil, io.ErrUnexpectedEOF
			}
			return data, nil
		})
		requireOK(t, err)
		t.Fatalf("did not exit during transfer: %v", b.CatchUp())
	}
	for _, stage := range []string{"before-loss", "loss", "input", "before-queue", "before-trim"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			b := newBuffered(t, dir, testID, 128, 128)
			dst, err := CreateTarget(dir, testID, 128)
			requireOK(t, err)
			keep(t, dst)
			requireOK(t, b.ConfirmSeed(installEmpty(t, dst)))
			requireOK(t, b.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestBufferedProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+stage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child %v: %s", err, out)
			}
			if stage != "before-queue" && stage != "before-trim" {
				_, err = OpenBufferedSource(dir, testID)
				requireError(t, err, ErrReconcile)
				return
			}
			b = resumeBuffered(t, dir, testID)
			s := progress(t, b.journal)
			if stage == "before-queue" && (s.Captured != 0 || s.DeferredThrough != 1) || stage == "before-trim" && (s.Captured != 1 || b.input.state.Used != 0) {
				t.Fatal(s)
			}
			// A crash before trimming can leave the same frame in both files.
			// Reopen must account for it once, in the correct ring.
			tip, err := testID.Boundary().Advance(data)
			requireOK(t, err)
			check := func(in, out uint64) {
				t.Helper()
				pending, err := b.Backlog()
				requireOK(t, err)
				if pending.Head != tip || pending.Capture.Records != in || pending.Delivery.Records != out ||
					pending.PayloadBytes() != int64(in+out)*int64(len(data)) {
					t.Fatalf("wrong recovered backlog %+v", pending)
				}
			}
			if stage == "before-queue" {
				check(1, 0)
			} else {
				check(0, 1)
			}
			requireOK(t, b.CatchUp())
			check(0, 1)
			r, err := b.Next()
			requireOK(t, err)
			if r.Sequence != 1 || !bytes.Equal(r.Payload, data) {
				t.Fatal("incorrect recovered input")
			}
			requireOK(t, b.Acknowledge(apply(t, dst, r)))
			check(0, 0)
			_, err = b.Next()
			requireError(t, err, io.EOF)
		})
	}
}

func TestBufferedRejectsCorruptionAndRollback(t *testing.T) {
	for _, tc := range []string{"payload", "header", "missing", "head-extra", "head-truncated", "input-rollback", "head-rollback", "queue-rollback", "fork"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			b := newBuffered(t, dir, testID, 128, 128)
			requireOK(t, b.Close())
			read := func(name string) []byte {
				data, err := os.ReadFile(filepath.Join(dir, name))
				requireOK(t, err)
				return data
			}
			write := func(name string, data []byte) { requireOK(t, os.WriteFile(filepath.Join(dir, name), data, 0600)) }
			queue, ring, head := read("source.crq"), read("capture.crq"), read("capture.head")
			b = resumeBuffered(t, dir, testID)
			produce(t, b, testID.Boundary(), []byte("a"))
			if tc == "queue-rollback" || tc == "fork" {
				requireOK(t, b.CatchUp())
			}
			requireOK(t, b.Close())
			_, err := OpenSource(dir, testID, newLog(testID))
			requireError(t, err, ErrReconcile) // No alternate owner can bypass the guard.
			want := ErrReconcile
			switch tc {
			case "missing":
				requireOK(t, os.Remove(filepath.Join(dir, "capture.head")))
				want = os.ErrNotExist
			case "head-extra":
				write("capture.head", append(read("capture.head"), 1))
			case "head-truncated":
				write("capture.head", read("capture.head")[:31])
			case "input-rollback":
				write("capture.crq", ring)
			case "head-rollback":
				write("capture.head", head)
			case "queue-rollback":
				write("source.crq", queue)
			case "fork":
				other := t.TempDir()
				branch := newBuffered(t, other, testID, 128, 128)
				produce(t, branch, testID.Boundary(), []byte("b"))
				requireOK(t, branch.CatchUp())
				requireOK(t, branch.Close())
				data, err := os.ReadFile(filepath.Join(other, "source.crq"))
				requireOK(t, err)
				write("source.crq", data)
			default:
				data := read("capture.crq")
				if tc == "payload" {
					data[headerSize+frameHeader] ^= 1
				} else {
					data[40] ^= 1
				}
				write("capture.crq", data)
			}
			again, err := OpenBufferedSource(dir, testID)
			requireError(t, err, want)
			if again != nil {
				t.Fatal("opened damaged state")
			}
		})
	}
}

func TestBufferedAdmissionAndConcurrentProducers(t *testing.T) {
	id := measured(t, math.MaxUint64-1, nil)
	dir := t.TempDir()
	for _, size := range []int64{0, frameHeader, maxCapacity + 1} {
		_, err := CreateBufferedSource(dir, id, 128, size)
		requireError(t, err, ErrCheckpoint)
		_, err = CreateBufferedSource(dir, id, size, 128)
		requireError(t, err, ErrCheckpoint)
	}
	b := newBuffered(t, dir, id, 128, 64)
	if _, err := OpenBufferedSource(dir, id); err == nil {
		t.Fatal("second owner")
	}
	for _, n := range []int{-1, 0, 32, 128, maxPayload + 1} {
		_, err := b.Capture(id.Boundary(), n, func() ([]byte, error) { t.Fatal("read invalid input"); return nil, nil })
		requireError(t, err, ErrPayload)
	}
	foreign := id.Boundary()
	foreign.Stream.Epoch = otherEpoch
	_, err := b.Capture(foreign, 1, func() ([]byte, error) { t.Fatal("read foreign input"); return nil, nil })
	requireError(t, err, ErrEpoch)
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Capture(id.Boundary(), 1, func() ([]byte, error) { return []byte("a"), nil })
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else {
			requireError(t, err, ErrSequence)
		}
	}
	if wins != 1 {
		t.Fatalf("%d successful producers", wins)
	}
	requireOK(t, b.CatchUp())
	requireOK(t, b.Close())
	_, err = b.InputHead()
	requireError(t, err, os.ErrClosed)
	b = resumeBuffered(t, dir, id)
	head, err := b.InputHead()
	requireOK(t, err)
	if head.Cursor != math.MaxUint64 {
		t.Fatal("lost terminal cursor")
	}
	_, err = b.Capture(head, 1, func() ([]byte, error) { t.Fatal("read past end"); return nil, nil })
	requireError(t, err, ErrSequence)
}

func TestBufferedCorruptionBehindFullQueueLatchesLoss(t *testing.T) {
	dir := t.TempDir()
	b := newBuffered(t, dir, testID, frameHeader+1, 128)
	dst, err := CreateTarget(dir, testID, 128)
	requireOK(t, err)
	keep(t, dst)
	requireOK(t, b.ConfirmSeed(installEmpty(t, dst)))
	p := testID.Boundary()
	for _, c := range []byte("abc") {
		p = produce(t, b, p, []byte{c})
	}
	requireError(t, b.CatchUp(), ErrFull)
	off := int64(headerSize + 2*(frameHeader+1) + frameHeader)
	requireOK(t, writeAt(b.input.file, []byte("x"), off))
	requireError(t, b.CatchUp(), ErrReconcile)
	_, err = b.Next()
	requireError(t, err, ErrReconcile)
	// Restoring the old bytes must not clear the queue's loss marker.
	requireOK(t, writeAt(b.input.file, []byte("c"), off))
	requireOK(t, b.input.file.Sync())
	requireOK(t, b.Close())
	_, err = OpenBufferedSource(dir, testID)
	requireError(t, err, ErrReconcile)
	if state := progress(t, dst.journal); state.Applied != 0 {
		t.Fatal(state)
	}
}

func TestBufferedSinglePassReclamation(t *testing.T) {
	const limit = 2*frameHeader + 5
	dir := t.TempDir()
	b := newBuffered(t, dir, testID, limit, 3*frameHeader+10)
	p := testID.Boundary()
	for _, value := range []string{"a", "bcde", "fghij"} {
		p = produce(t, b, p, []byte(value))
	}
	meter := &countingJournal{journalFile: b.input.file}
	b.input.file = meter
	requireError(t, b.CatchUp(), ErrFull)
	// One complete input scan plus the readback of the updated input header.
	if meter.read != 3*frameHeader+10+headerSize || b.input.state.Used != frameHeader+5 || b.input.state.Applied != 2 {
		t.Fatalf("read %d bytes and retained %d at %d", meter.read, b.input.state.Used, b.input.state.Applied)
	}
	requireOK(t, b.Close())
	b = resumeBuffered(t, dir, testID)
	if s := progress(t, b.journal); s.StoredBytes != limit || s.Captured != 2 || s.DeferredThrough != p.Cursor {
		t.Fatal(s)
	}
}
