package continuousrepl

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// This small independent producer retains every post-snapshot change. A test
// restart discards the in-memory copy and reads the persisted input again.
type fixtureLog struct {
	Tip     Position
	Changes map[uint64][]byte
	Lost    bool
}

func newLog(id Stream) *fixtureLog {
	return &fixtureLog{Tip: id.Boundary(), Changes: make(map[uint64][]byte)}
}

func (l *fixtureLog) add(t *testing.T, data []byte) {
	t.Helper()
	next, err := l.Tip.Advance(data)
	requireOK(t, err)
	l.Changes[next.Cursor] = bytes.Clone(data)
	l.Tip = next
}

func (l *fixtureLog) Head() (Position, error) {
	if l.Lost {
		return Position{}, ErrSequence
	}
	return l.Tip, nil
}

func (l *fixtureLog) Change(cursor uint64) ([]byte, error) {
	data, ok := l.Changes[cursor]
	if !ok {
		return nil, ErrSequence
	}
	return data, nil
}

func (l *fixtureLog) persist(t *testing.T, dir string) {
	t.Helper()
	f, err := os.CreateTemp(dir, "changes-*")
	requireOK(t, err)
	requireOK(t, json.NewEncoder(f).Encode(l))
	requireOK(t, f.Sync())
	requireOK(t, f.Close())
	requireOK(t, os.Rename(f.Name(), filepath.Join(dir, "input.json")))
	requireOK(t, syncDirectory(dir))
}

func loadLog(t *testing.T, dir string) *fixtureLog {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "input.json"))
	requireOK(t, err)
	var l fixtureLog
	requireOK(t, json.Unmarshal(raw, &l))
	return &l
}

func measured(t *testing.T, cursor uint64, image []byte) Stream {
	t.Helper()
	id := testID
	var err error
	id.Seed, err = MeasureSeed(cursor, bytes.NewReader(image))
	requireOK(t, err)
	return id
}

func createPair(t *testing.T, id Stream, capacity int64) (string, *Source, *Target) {
	t.Helper()
	dir := t.TempDir()
	q, err := CreateSource(dir, id, capacity)
	requireOK(t, err)
	keep(t, q)
	dst, err := CreateTarget(dir, id, 64<<20)
	requireOK(t, err)
	keep(t, dst)
	return dir, q, dst
}

func resumePair(t *testing.T, dir string, id Stream) (*Source, *Target) {
	t.Helper()
	q, err := OpenSource(dir, id, loadLog(t, dir))
	requireOK(t, err)
	keep(t, q)
	dst, err := OpenTarget(dir, id)
	requireOK(t, err)
	keep(t, dst)
	return q, dst
}

// The synthetic changes encode a 32-bit byte offset and replacement bytes.
// Decode directly from the closed target, independently of queue counters.
func checkImage(t *testing.T, dir string, baseline, live []byte, changes int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "target.crq"))
	requireOK(t, err)
	image := raw[headerSize : headerSize+len(baseline)]
	if !bytes.Equal(image, baseline) {
		t.Fatal("baseline overwritten by replay")
	}
	frames := raw[headerSize+len(baseline):]
	for i := 0; i < changes; i++ {
		n := int(binary.BigEndian.Uint32(frames))
		patch := frames[frameHeader : frameHeader+n]
		off := int(binary.BigEndian.Uint32(patch))
		copy(image[off:], patch[4:])
		frames = frames[frameHeader+n:]
	}
	if len(frames) != 0 || !bytes.Equal(image, live) {
		t.Fatal("reconstructed bytes differ or duplicate data was stored")
	}
}

func TestFrozenSnapshotAndQueuedChanges(t *testing.T) {
	live := bytes.Repeat([]byte("0123456789abcdef"), 8192)
	snapshot := bytes.Clone(live)
	id := measured(t, 764, snapshot)
	dir, q, dst := createPair(t, id, 2*(frameHeader+8))
	log := newLog(id)
	log.persist(t, dir)
	change := func(offset int, value string) {
		copy(live[offset:], value)
		data := binary.BigEndian.AppendUint32(nil, uint32(offset))
		log.add(t, append(data, value...))
		log.persist(t, dir)
	}

	// A short copy cannot be confirmed, even after the target reopens.
	_, err := dst.InstallSeed(id, bytes.NewReader(snapshot[:64]))
	requireError(t, err, io.ErrUnexpectedEOF)
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	q, dst = resumePair(t, dir, id)
	_, err = dst.SeedReceipt()
	requireError(t, err, ErrPhase)

	// Block transfer halfway. Mutate bytes on both sides of the copy boundary.
	reader, writer := io.Pipe()
	defer writer.Close()
	done := make(chan error, 1)
	go func(target *Target) {
		_, err := target.InstallSeed(id, reader) // Lose the confirmation.
		reader.CloseWithError(err)
		done <- err
	}(dst)
	mid := len(snapshot) / 2
	_, err = writer.Write(snapshot[:mid])
	requireOK(t, err)
	change(2, "ABCD")
	change(mid+5, "EFGH")
	requireOK(t, q.CatchUp(log))
	change(4, "1234") // Overlap the first write. The order matters.
	requireError(t, q.CatchUp(log), ErrFull)
	_, err = q.Next()
	requireError(t, err, ErrPhase)
	if p := progress(t, q.journal); p.CapturedCursor != 766 || p.AppliedCursor != 0 || p.DeferredThrough != 767 {
		t.Fatal(p)
	}
	_, err = writer.Write(snapshot[mid:])
	requireOK(t, err)
	requireOK(t, writer.Close())
	requireOK(t, <-done)
	requireOK(t, q.Close())
	requireOK(t, dst.Close())

	q, dst = resumePair(t, dir, id)
	_, err = q.Next()
	requireError(t, err, ErrPhase)
	proof, err := dst.SeedReceipt()
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	q, dst = resumePair(t, dir, id)
	for seq := uint64(1); seq <= 3; seq++ {
		r, err := q.Next()
		requireOK(t, err)
		if r.Sequence != seq || !bytes.Equal(r.Payload, log.Changes[id.Seed.Cursor+seq]) {
			t.Fatalf("incorrect record %d", seq)
		}
		if seq == 1 {
			apply(t, dst, r) // Lose the first change receipt too.
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			q, dst = resumePair(t, dir, id)
			r, err = q.Next()
			requireOK(t, err)
		}
		requireOK(t, q.Acknowledge(apply(t, dst, r)))
		requireOK(t, q.CatchUp(loadLog(t, dir)))
	}
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	q, dst = resumePair(t, dir, id)
	for _, j := range []*journal{q.journal, dst.journal} {
		if p := progress(t, j); p.AppliedCursor != 767 || p.CapturedCursor != 767 || p.DeferredThrough != 0 || p.Pending {
			t.Fatal(p)
		}
	}
	_, err = q.Next()
	requireError(t, err, io.EOF)
	requireOK(t, dst.Close())
	checkImage(t, dir, snapshot, live, 3)
}

func TestSeedVerificationRefusesWrongBytesAndCursor(t *testing.T) {
	image := []byte("immutable baseline")
	id := measured(t, 18, image)
	for _, tc := range []string{"altered", "readback", "short", "trailing", "sync", "committed-damage", "receipt-damage", "cursor", "digest", "old-epoch"} {
		t.Run(tc, func(t *testing.T) {
			dir, q, dst := createPair(t, id, 128)
			input := bytes.Clone(image)
			want := ErrSeed
			switch tc {
			case "altered":
				input[2] ^= 1
			case "readback":
				dst.file = damagedWrite{dst.file}
			case "short":
				input = input[:len(input)-1]
				want = io.ErrUnexpectedEOF
			case "trailing":
				input = append(input, 1)
			case "sync":
				dst.file = &faultFile{journalFile: dst.file, failSync: 1, err: syscall.ENOSPC}
				want = syscall.ENOSPC
			case "committed-damage", "receipt-damage":
				_, err := dst.InstallSeed(id, bytes.NewReader(image))
				requireOK(t, err)
				requireOK(t, writeAt(dst.file, []byte{0}, headerSize))
				if tc == "receipt-damage" {
					receipt, err := dst.SeedReceipt()
					requireError(t, err, ErrReconcile)
					if receipt != (SeedReceipt{}) {
						t.Fatal("confirmed damaged baseline")
					}
				} else {
					requireOK(t, dst.Close())
					_, err = OpenTarget(dir, id)
					requireError(t, err, ErrReconcile)
				}
				return
			case "cursor", "digest", "old-epoch":
				other := id
				switch tc {
				case "cursor":
					other.Seed.Cursor++
				case "digest":
					input[0] ^= 1
					other = measured(t, id.Seed.Cursor, input)
				case "old-epoch":
					other.Epoch = otherEpoch
					want = ErrEpoch
				}
				_, _, otherTarget := createPair(t, other, 128)
				proof, err := otherTarget.InstallSeed(other, bytes.NewReader(input))
				requireOK(t, err)
				requireError(t, q.ConfirmSeed(proof), want)
				if tc != "old-epoch" {
					requireOK(t, q.Close())
					_, err = OpenSource(dir, id, newLog(id))
					requireError(t, err, ErrReconcile)
				}
				return
			}
			proof, err := dst.InstallSeed(id, bytes.NewReader(input))
			requireError(t, err, want)
			if proof != (SeedReceipt{}) {
				t.Fatal("confirmed invalid seed")
			}
			requireOK(t, dst.Close())
			dst, err = OpenTarget(dir, id)
			requireOK(t, err)
			keep(t, dst)
			if _, err = dst.SeedReceipt(); err == nil {
				t.Fatal("recovered an unverified baseline")
			}
		})
	}
}

func TestSeedProcessExit(t *testing.T) {
	const key = "SIMM_TEST_SEED_CRASH"
	image := []byte("recovering seed")
	id := measured(t, 42, image)
	if stage := os.Getenv(key); stage != "" {
		q, dst := resumePair(t, ".", id)
		switch stage {
		case "bytes":
			dst.file = &crashAfterSync{dst.file, 1}
		case "target":
			dst.file = &crashAfterSync{dst.file, 2}
		case "source":
			q.file = &crashAfterSync{q.file, 1}
		}
		proof, err := dst.InstallSeed(id, bytes.NewReader(image))
		requireOK(t, err)
		requireOK(t, q.ConfirmSeed(proof))
		t.Fatal("missed crash point")
	}
	for _, stage := range []string{"bytes", "target", "source"} {
		t.Run(stage, func(t *testing.T) {
			dir, q, dst := createPair(t, id, 128)
			log := newLog(id)
			log.add(t, []byte("held during copy"))
			log.persist(t, dir)
			requireOK(t, q.CatchUp(log))
			requireOK(t, q.Close())
			requireOK(t, dst.Close())
			exe, err := os.Executable()
			requireOK(t, err)
			cmd := exec.Command(exe, "-test.run=^TestSeedProcessExit$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), key+"="+stage)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatalf("child: %v %s", err, out)
			}
			q, dst = resumePair(t, dir, id)
			if (progress(t, q.journal).Phase == Streaming) != (stage == "source") {
				t.Fatal("wrong source phase")
			}
			proof, err := dst.SeedReceipt()
			if stage == "bytes" {
				requireError(t, err, ErrPhase)
				proof, err = dst.InstallSeed(id, bytes.NewReader(image))
			}
			requireOK(t, err)
			requireOK(t, q.ConfirmSeed(proof))
			r, err := q.Next()
			requireOK(t, err)
			requireOK(t, q.Acknowledge(apply(t, dst, r)))
			if p := progress(t, q.journal); p.AppliedCursor != 43 {
				t.Fatal(p)
			}
		})
	}
}

func TestSeedCursorBounds(t *testing.T) {
	_, err := MeasureSeed(math.MaxUint64, bytes.NewReader(nil))
	requireError(t, err, ErrSeed)
	id := measured(t, math.MaxUint64-1, nil)
	dir, q, dst := createPair(t, id, 128)
	log := newLog(id)
	log.add(t, []byte{1})
	_, err = log.Tip.Advance([]byte{2})
	requireError(t, err, ErrSequence)
	log.persist(t, dir)
	requireOK(t, q.CatchUp(log))
	proof, err := dst.InstallSeed(id, bytes.NewReader(nil))
	requireOK(t, err)
	requireOK(t, q.ConfirmSeed(proof))
	r, err := q.Next()
	requireOK(t, err)
	requireOK(t, q.Acknowledge(apply(t, dst, r)))
	r.Sequence = 2
	r.Previous = r.Digest
	r.Digest = r.checksum()
	refused(t, dst, r, ErrSequence)
	requireOK(t, q.Close())
	requireOK(t, dst.Close())
	q, dst = resumePair(t, dir, id)
	if p := progress(t, q.journal); p.AppliedCursor != math.MaxUint64 {
		t.Fatal(p)
	}
}
