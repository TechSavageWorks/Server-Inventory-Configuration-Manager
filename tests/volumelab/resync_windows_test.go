//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	cr "serverinventory/internal/continuousrepl"
)

const (
	pageBytes  = 4096
	mapBytes   = scratchBytes / pageBytes / 8
	maxChanged = 16 << 20
)

// No ordered event after a gap can be inferred from these pages. A
// replacement is a new stream at cursor zero, independently verified
// against a full read under the source lock.
type replacement struct {
	Previous                     cr.Position
	Next                         cr.Stream
	FileOffset                   int
	Original, MapHash, PagesHash [32]byte
	OldJournal                   [32]byte
}

func pageChanged(bitmap []byte, page int) bool {
	return bitmap[page/8]&(1<<(page%8)) != 0
}

// Bind the replacement to the exact three files left on the source.
// A conflict can stop the reader mid-commit or after durable admission
// but before the last driver receipt. Neither state permits publication.
func abandonedJournal(t *testing.T, dir string, tip cr.Position) [32]byte {
	t.Helper()
	read := inputFiles(t, dir)
	head := read("capture.head", sha256.Size)
	ring := read("capture.crq", 4096+NTFSHistory)
	queue := read("source.crq", 4096+64<<10)
	if len(head) != sha256.Size || len(ring) != 4096+NTFSHistory || len(queue) != 4096+64<<10 {
		t.Fatal("unexpected abandoned journal size")
	}
	if _, err := os.Lstat(filepath.Join(dir, "image.seal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned journal cannot have a seal")
	}
	if _, _, err := sealedImage(tip.Stream.Epoch, nil, head, ring); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("unsealed journal accepted")
	}
	if bytes.Equal(head, make([]byte, sha256.Size)) {
		var h struct {
			ID       cr.Stream
			Captured uint64
			Tail     [32]byte
			Phase    cr.Phase
		}
		body := ring[sha256.Size:4096]
		sum := sha256.Sum256(body)
		if !bytes.Equal(sum[:], ring[:sha256.Size]) || json.Unmarshal(bytes.TrimRight(body, "\x00"), &h) != nil ||
			h.ID != tip.Stream || h.Captured != tip.Cursor || h.Tail != tip.Digest || h.Phase != cr.ReconcileRequired {
			t.Fatal("interrupted group did not preserve the last known commit")
		}
		rejectInterruptedGroup(t, tip, head, ring, queue)
		t.Log("interrupted admission remains unrecoverable")
	} else {
		_, err := decodeInput(tip, head, ring, NTFSHistory)
		fail(t, err)
		pausedPrefix(t, copyNTFSQueue(t, head, ring, queue), tip)
	}
	h := sha256.New()
	for _, data := range [][]byte{head, ring, queue} {
		_, _ = h.Write(data)
	}
	var digest [32]byte
	h.Sum(digest[:0])
	return digest
}

func readChanged(t *testing.T, h windows.Handle, bitmap, image []byte) []byte {
	t.Helper()
	if len(bitmap) != mapBytes || len(image) != scratchBytes {
		t.Fatal("invalid map geometry")
	}
	_, err := ctl(h, extendedVolumeIO, nil, nil)
	fail(t, err)
	buf := aligned(pageBytes)
	var changed []byte
	for at := 0; at < scratchBytes; at += pageBytes {
		if !pageChanged(bitmap, at/pageBytes) {
			continue
		}
		if len(changed) >= maxChanged {
			t.Fatal("too many changed blocks for this trial")
		}
		pos, err := windows.SetFilePointer(h, int32(at), nil, windows.FILE_BEGIN)
		fail(t, err)
		if int(pos) != at {
			t.Fatal("unexpected recovery offset")
		}
		var n uint32
		fail(t, windows.ReadFile(h, buf, &n, nil))
		if n != pageBytes {
			t.Fatal("short recovery read")
		}
		copy(image[at:], buf)
		changed = append(changed, buf...)
	}
	return changed
}

// Place a known page before the lost window and another after the
// error. Neither page intersects the independent writer's three offsets.
func writeMarker(t *testing.T, path string, offset int64, data []byte) {
	t.Helper()
	if (offset != 4096 && offset != 112<<10) || len(data) != pageBytes {
		t.Fatal("unexpected marker")
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	fail(t, err)
	defer f.Close()
	_, err = f.WriteAt(data, offset)
	fail(t, err)
	fail(t, f.Sync())
	fail(t, f.Close())
}

func recoveryFile(epoch string) []byte {
	initial := pattern(fileSize, 911)
	copy(initial, epoch)
	states, _ := witness(initial, "mixed")
	final := states[len(states)-1]
	copy(final[4096:], pattern(pageBytes, 271))
	copy(final[112<<10:], pattern(pageBytes, 347))
	return final
}

func TestNTFSReseed(t *testing.T) {
	runReseed(t, stoppedReader)
}

func TestNTFSFullRingReseed(t *testing.T) {
	runReseed(t, saturatedRing)
}

func TestNTFSLiveReseed(t *testing.T) {
	runReseed(t, liveReader)
}

func TestNTFSLaggingReseed(t *testing.T) {
	runReseed(t, laggingReader)
}

func TestNTFSParallelReseed(t *testing.T) {
	runReseed(t, parallelReader)
}

func TestNTFSInterruptedReseed(t *testing.T) {
	runReseed(t, interruptedReader)
}

type gapTrial int

const (
	stoppedReader gapTrial = iota
	saturatedRing
	liveReader
	parallelReader
	interruptedReader
	laggingReader
)

// Stop consuming only after the first independent file update has
// reached the durable journal. Leave the writer and driver untouched.
// Do not inject a control failure or acknowledge anything during the hold.
func (in *ntfsInput) lagBehindWriter(t *testing.T, v *volume, done <-chan struct{}) error {
	t.Helper()
	const at = 16384
	states, _ := witness(make([]byte, fileSize), "cached")
	want := states[0][at : at+pageBytes]
	start := uint64(in.Offset + at)
	var held, tail uint64
	for {
		select {
		case <-done:
			t.Fatal("writer finished before a live refusal")
		default:
		}
		if held != 0 {
			r := v.do(t, query, 0)
			if r.identity != v.key || r.ack != held || r.tail < tail || r.tail > maxMixedRecords {
				t.Fatalf("unexpected change during held intake %s", r)
			}
			if r.mode == lost {
				if r.tail == tail {
					t.Fatal("no intake growth after the hold")
				}
				_, err := v.request(peek, 0)
				select {
				case <-done:
					t.Fatal("writer exited before the refused read completed")
				default:
				}
				t.Logf("held at %d, outstanding slots grew from %d to %d before writer exit",
					held, tail-held, r.tail-held)
				return err
			}
			if r.mode != active {
				t.Fatalf("unexpected held mode %s", r)
			}
			time.Sleep(5 * time.Millisecond)
			continue
		}
		first := v.do(t, peek, 0)
		if first.mode != active || first.ack != in.Tip.Cursor || first.tail > maxMixedRecords {
			t.Fatalf("unexpected first writer input %s", first)
		}
		if first.seq == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		from := len(in.trace)
		fail(t, in.admit(t, v, first, active))
		for _, r := range in.trace[from:] {
			if r.offset <= start && r.offset+uint64(len(r.payload)) >= start+pageBytes &&
				bytes.Equal(r.payload[start-r.offset:start-r.offset+pageBytes], want) {
				begin := v.do(t, query, 0)
				if begin.identity != v.key || begin.mode != active || begin.ack != in.Tip.Cursor {
					t.Fatalf("cannot hold active input %s", begin)
				}
				held, tail = begin.ack, begin.tail
				break
			}
		}
	}
}

// Cause real ring loss after CaptureBatch flushes its intent, before
// the first recheck. Do not fake a driver error or edit a journal.
func interruptAdmission(t *testing.T, in *ntfsInput, v *volume, b ntfsBaseline, id string) {
	t.Helper()
	writeMarker(t, b.path, 4096, pattern(pageBytes, 271))
	r := v.do(t, peek, 0)
	patch, err := ntfsPatch(r, in.Tip.Cursor+1, in.Tip.Cursor, r.tail, active)
	fail(t, err)
	_, err = in.q.CaptureBatch(in.Tip, []int{len(patch)}, func(i int) ([]byte, error) {
		forceFull(t, v, b, id)
		_, err := v.request(peekAt, r.seq)
		return nil, err
	})
	if !errors.Is(err, cr.ErrReconcile) || !errors.Is(err, windows.ERROR_NOT_READY) {
		t.Fatalf("expected a refused recheck and reconciliation, got %v", err)
	}
	if _, err = in.q.InputHead(); !errors.Is(err, cr.ErrReconcile) {
		t.Fatal("interrupted admission still has a usable head")
	}
}

func runReseed(t *testing.T, kind gapTrial) {
	epoch := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_NTFS_MODE") != "mixed" {
		t.Skip("requires the separate mixed workload")
	}
	live := kind == liveReader || kind == parallelReader || kind == laggingReader
	action := uint32(arm)
	if kind == parallelReader {
		action = armParallelFlushes
	}
	v, b := prepareNTFSMode(t, epoch, action)
	in := beginNTFS(t, epoch, "mixed", b.at, b.data, b.digest)
	request := encode(v.key, readDirty, 0)
	v.reject(t, request, replyBytes+chunkBytes)
	marker := 271
	if kind == interruptedReader {
		marker = 270
	}
	writeMarker(t, b.path, 4096, pattern(pageBytes, marker))
	before := v.require(t, active)
	if before.tail == 0 {
		t.Fatal("no pre-gap input")
	}
	for in.Tip.Cursor < before.tail {
		fail(t, in.admit(t, v, v.do(t, peek, 0), active))
	}
	start := in.Tip.Cursor
	if live {
		var stopped error
		runWriter(t, "mixed", func(done <-chan struct{}) {
			if kind == laggingReader {
				stopped = in.lagBehindWriter(t, v, done)
			} else {
				stopped = in.consume(t, v, done)
			}
		})
		if !errors.Is(stopped, windows.ERROR_NOT_READY) {
			t.Fatalf("expected driver refusal during live intake, got %v", stopped)
		}
		t.Logf("writer finished after reader stopped: %v", stopped)
	} else {
		// Stop consuming before the independent workload. The stricter
		// saturation case first forces all remaining slots to fill.
		if kind == saturatedRing {
			forceFull(t, v, b, epoch)
		} else if kind == interruptedReader {
			interruptAdmission(t, in, v, b, epoch)
		}
		runWriter(t, "mixed", nil)
	}
	gap := v.require(t, lost)
	const maxWriteSlots = (1 << 20) / chunkBytes
	if kind == laggingReader && (gap.ack != in.Tip.Cursor ||
		(gap.loss == 1 && (gap.detail == 0 || gap.detail > maxWriteSlots || gap.tail-gap.ack+uint64(gap.detail) <= depth))) {
		t.Fatalf("inconsistent refusal during held intake %s", gap)
	}
	if kind == parallelReader && (gap.loss != 3 || (gap.detail|(gap.detail>>8))&dataFlag == 0) {
		t.Fatalf("expected a real write conflict with parallel flushes enabled, got %s", gap)
	}
	if (gap.loss != 1 && gap.loss != 3) || gap.ack < start || gap.ack > in.Tip.Cursor ||
		in.Tip.Cursor > gap.tail || in.Tip.Cursor-gap.ack > cr.MaxCaptureBatch ||
		(live && gap.ack == start) || (!live && gap.ack != start) {
		t.Fatalf("ineligible loss %s", gap)
	}
	fail(t, in.q.Close())
	if kind == interruptedReader {
		head := inputFiles(t, in.dir)("capture.head", sha256.Size)
		if !bytes.Equal(head, make([]byte, sha256.Size)) {
			t.Fatal("interrupted admission retained a valid head")
		}
	}
	oldJournal := abandonedJournal(t, in.dir, in.Tip)
	t.Logf("capture stopped %s, initial %d, last commit %d", gap, start, in.Tip.Cursor)
	v.reject(t, encode(v.key, ack, gap.ack+1), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	other := openSource(t)
	other.reject(t, request, replyBytes+chunkBytes)
	other.close()
	writeMarker(t, b.path, 112<<10, pattern(pageBytes, 347))
	if fileOffset(t, v.h, b.path) != b.at {
		t.Fatal("recovery fixture moved")
	}
	expected := recoveryFile(epoch)
	lockNTFS(t, v.h)
	v.require(t, lost)
	v.reject(t, request, replyBytes+8+mapBytes-1)
	v.reject(t, encode(v.key, readDirty, 1), replyBytes+chunkBytes)
	first := v.do(t, readDirty, 0)
	if first.ack != gap.ack || first.tail != gap.tail || first.loss != gap.loss || first.detail != gap.detail {
		t.Fatal("map sample changed the loss")
	}
	bitmap := first.payload[8:]
	for _, offset := range []int{4096, 16384, 32768, 65536, 112 << 10} {
		if !pageChanged(bitmap, (b.at+offset)/pageBytes) {
			t.Fatalf("map omitted file page at %d", offset)
		}
	}
	pages := readChanged(t, v.h, bitmap, b.data)
	if !bytes.Equal(b.data[b.at:b.at+fileSize], expected) {
		t.Fatal("reconstructed file differs from local writes")
	}
	digest := scanNTFS(t, v.h, b.data, true)
	last := v.do(t, readDirty, 0)
	if !bytes.Equal(first.payload, last.payload) || last.ack != gap.ack || last.tail != gap.tail {
		t.Fatal("write count, map or original prefix changed under lock")
	}
	v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	v.do(t, reset, 0)
	v.reject(t, request, replyBytes+chunkBytes)
	unlockNTFS(t, v.h)
	got, err := os.ReadFile(b.path)
	fail(t, err)
	if !bytes.Equal(got, expected) {
		t.Fatal("reopened file differs after the gap")
	}
	if _, err := os.Lstat(filepath.Join(in.dir, "image.seal")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("original capture must remain unpublished")
	}
	var random [16]byte
	_, err = rand.Read(random[:])
	fail(t, err)
	seed, err := cr.MeasureSeed(0, bytes.NewReader(b.data))
	fail(t, err)
	next := cr.Stream{Job: "volume-lab", Volume: "ntfs-rebuilt", Epoch: hex.EncodeToString(random[:]), Seed: seed}
	if seed.Digest != digest || seed.Bytes != scratchBytes || next.Epoch == epoch {
		t.Fatal("replacement seed differs from locked image")
	}
	qdir := filepath.Join(in.dir, "replacement")
	fail(t, os.Mkdir(qdir, 0700))
	q, err := cr.CreateBufferedSource(qdir, next, 64<<10, NTFSHistory)
	fail(t, err)
	defer q.Close()
	fail(t, q.SetPaused(next, 1, true))
	fail(t, q.Close())
	pausedPrefix(t, qdir, next.Boundary())
	saveNew(t, filepath.Join(in.dir, "dirty.bin"), first.payload)
	saveNew(t, filepath.Join(in.dir, "pages.bin"), pages)
	m := replacement{Previous: in.Tip, Next: next, FileOffset: b.at, Original: b.digest,
		MapHash: sha256.Sum256(first.payload), PagesHash: sha256.Sum256(pages), OldJournal: oldJournal}
	body, err := json.Marshal(m)
	fail(t, err)
	hash := sha256.Sum256(body)
	saveNew(t, filepath.Join(in.dir, "reseed.seal"), append(hash[:], body...))
	t.Logf("abandoned at %d, %d observed writes, %d changed pages, %d bytes reread plus full comparison, fresh paused seed SHA256=%x",
		gap.ack, le.Uint64(first.payload), len(pages)/pageBytes, len(pages), digest)
}
