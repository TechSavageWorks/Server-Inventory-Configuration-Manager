//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const (
	ntfsVolumeData    = 0x90064
	retrievalPointers = 0x90073
	retrievalBase     = 0x90234
	extendedVolumeIO  = 0x90083
)

// Convert the one nonresident extent on this fresh NTFS volume to a
// volume-relative byte offset. Refuse sparse, split or relocated data.
func fileOffset(t *testing.T, h windows.Handle, path string) int {
	t.Helper()
	return fixtureOffset(t, h, path, fileSize)
}

func fixtureOffset(t *testing.T, h windows.Handle, path string, size int) int {
	t.Helper()
	layout := fixtureExtent(t, h, path, size, LedgerSize)
	if layout.Continuation != "" {
		t.Fatal("expected a contiguous non-ledger fixture")
	}
	return layout.Offset
}

func fixtureExtent(t *testing.T, h windows.Handle, path string, size, minimum int) extentMap {
	t.Helper()
	if minimum < 4096 || size < minimum || size > fileSize {
		t.Fatal("unexpected fixture size")
	}
	var info [128]byte
	n, err := ctl(h, ntfsVolumeData, nil, info[:])
	fail(t, err)
	if n < 48 || le.Uint32(info[40:]) != sector || le.Uint32(info[44:]) != 4096 {
		t.Fatal("unexpected NTFS geometry")
	}
	var base [8]byte
	n, err = ctl(h, retrievalBase, nil, base[:])
	fail(t, err)
	if n != 8 || le.Uint64(base[:]) != 0 {
		t.Fatal("expected zero NTFS retrieval base")
	}
	f, err := os.Open(path)
	fail(t, err)
	defer f.Close()
	meta, err := f.Stat()
	fail(t, err)
	if !meta.Mode().IsRegular() || meta.Size() != int64(size) {
		t.Fatal("fixture type or length changed")
	}
	var start [8]byte
	var runs [16 + 16*(fileSize/fixtureCluster)]byte
	n, err = ctl(windows.Handle(f.Fd()), retrievalPointers, start[:], runs[:])
	fail(t, err)
	if n > uint32(len(runs)) {
		t.Fatal("oversized retrieval response")
	}
	layout, err := decodeExtents(runs[:n], size)
	if err != nil {
		t.Fatalf("invalid NTFS extents for %d bytes, returned %d bytes, %d runs: %v", size, n, le.Uint32(runs[:]), err)
	}
	return layout
}

func lockNTFS(t *testing.T, h windows.Handle) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		_, err := ctl(h, lockVolume, nil, nil)
		if err == nil {
			return
		}
		if (err != windows.ERROR_ACCESS_DENIED && err != windows.ERROR_SHARING_VIOLATION) || time.Now().After(deadline) {
			t.Fatalf("exclusive NTFS lock: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func unlockNTFS(t *testing.T, h windows.Handle) {
	t.Helper()
	_, err := ctl(h, unlockVolume, nil, nil)
	fail(t, err)
}

// Mount I/O may still be in flight when Windows returns a handle. This
// wait is permitted only before the trial. Never wait away a capture gap.
func waitDisarmed(t *testing.T, v *volume) {
	t.Helper()
	end := time.Now().Add(12 * time.Second)
	quiet := 0
	for time.Now().Before(end) {
		r := v.do(t, query, 0)
		if r.identity != v.key || r.mode != off || r.tail != 0 || r.ack != 0 {
			t.Fatalf("unexpected state before baseline %s", r)
		}
		if r.pending == 0 {
			quiet++
			if quiet == 4 {
				return
			}
		} else {
			quiet = 0
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("mount did not settle")
}

// Read the full extent under a volume lock or during the independently
// observed quiet interval. The NTFS tests never raw-write a byte.
func scanNTFS(t *testing.T, h windows.Handle, baseline []byte, compare bool) [32]byte {
	t.Helper()
	if len(baseline) != scratchBytes {
		t.Fatal("invalid size")
	}
	// NTFS reports one cluster less than the exact partition extent on
	// this fixture. Only use extended access on the checked read-only
	// handle. The loop reads exactly the previously checked extent.
	_, err := ctl(h, extendedVolumeIO, nil, nil)
	fail(t, err)
	pos, err := windows.SetFilePointer(h, 0, nil, windows.FILE_BEGIN)
	fail(t, err)
	if pos != 0 {
		t.Fatal("wrong initial volume offset")
	}
	sum := sha256.New()
	buf := aligned(1 << 20)
	for at := 0; at < len(baseline); at += len(buf) {
		var n uint32
		fail(t, windows.ReadFile(h, buf, &n, nil))
		if int(n) != len(buf) {
			t.Fatalf("short volume read at %d: %d", at, n)
		}
		_, _ = sum.Write(buf)
		if compare {
			for i, b := range buf {
				if baseline[at+i] != b {
					t.Fatalf("first divergent volume byte at %#x", at+i)
				}
			}
		} else {
			copy(baseline[at:], buf)
		}
	}
	var digest [32]byte
	sum.Sum(digest[:0])
	return digest
}

func witness(initial []byte, mode string) ([][]byte, [][]byte) {
	updates := []int{16384, 65536, 16384, 32768, 65536, 16384}
	count := len(updates)
	if mode == "mixed" {
		count = 108
	}
	var flushed, intermediate [][]byte
	state := bytes.Clone(initial)
	for i := 0; i < count; i++ {
		at := updates[i%len(updates)]
		var alt []byte
		if mode == "overwrite" || (mode == "mixed" && i%18 >= 12) {
			alt = bytes.Clone(state)
		}
		for j := 0; j < 4096; j++ {
			state[at+j] = byte((i+1)*43 + j*11 + (j >> 5))
			if alt != nil {
				alt[at+j] = ^state[at+j]
			}
		}
		flushed = append(flushed, bytes.Clone(state))
		intermediate = append(intermediate, alt)
	}
	return flushed, intermediate
}

func runWriter(t *testing.T, mode string, reader func(<-chan struct{})) {
	t.Helper()
	writer := os.Getenv("SIMM_WRITER")
	if filepath.Dir(writer) != "C:\\SIMM909Driver" || !strings.HasPrefix(filepath.Base(writer), "writer") || filepath.Ext(writer) != ".exe" {
		t.Fatal("unexpected writer path")
	}
	data, err := os.ReadFile(writer)
	fail(t, err)
	if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), os.Getenv("SIMM_WRITER_HASH")) {
		t.Fatal("unverified writer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, writer, mode)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var result bytes.Buffer
	cmd.Stdout, cmd.Stderr = &result, &result
	fail(t, cmd.Start())
	done := make(chan struct{})
	go func() {
		err = cmd.Wait()
		close(done)
	}()
	// A stopped reader must neither interrupt the independent workload
	// nor outlive it. Keep the writer's own one-minute deadline.
	defer func() { <-done }()
	if reader != nil {
		reader(done)
	}
	<-done
	if err != nil || strings.TrimSpace(result.String()) != "writer complete "+mode {
		t.Fatalf("writer %v: %s", err, result.String())
	}
}

func TestNTFSWindow(t *testing.T) {
	runNTFS(t, false, arm)
}

func TestNTFSImage(t *testing.T) {
	runNTFS(t, true, arm)
}

func TestNTFSParallelImage(t *testing.T) {
	runNTFS(t, true, armParallelFlushes)
}

func checkNTFS(t *testing.T) {
	t.Helper()
	checkMemberNTFS(t, false)
}

func checkMemberNTFS(t *testing.T, second bool) {
	t.Helper()
	drive, want := "X:\\", "SIMM909DRV"
	if second {
		drive, want = "Y:\\", "SIMM909PAIR"
	}
	var fs, label [128]uint16
	var serial, component, flags uint32
	fail(t, windows.GetVolumeInformation(windows.StringToUTF16Ptr(drive), &label[0], 128, &serial, &component, &flags, &fs[0], 128))
	if windows.UTF16ToString(fs[:]) != "NTFS" || windows.UTF16ToString(label[:]) != want {
		t.Fatal("unexpected NTFS fixture")
	}
}

// Inspect a failed monitored baseline with the original trial ID after
// the reader exits. Never run the writer or retry a moving seed in place.
func TestNTFSAbortedBaseline(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	gap := v.require(t, lost)
	if gap.ack != 0 || gap.loss != 7 {
		t.Fatalf("expected a failed baseline abandoned by the owner, got %s", gap)
	}
	got, err := os.ReadFile("X:\\SIMM909-" + id + ".bin")
	fail(t, err)
	initial := pattern(fileSize, 911)
	copy(initial, id)
	if !bytes.Equal(got, initial) {
		t.Fatal("fixture changed before baseline acceptance")
	}
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+id+"-ntfs")
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("cannot rule out output from rejected baseline")
	}
	for _, op := range []uint32{peek, seal, arm, readDirty} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	t.Logf("unaltered fixture, no journal or seal, abandoned %s", gap)
	v.do(t, reset, 0)
	waitDisarmed(t, v)
}

// A short, unarchived run may lose ordering even if the external writer
// completes. Only inspect the original file after both processes exit.
func verifyShortWriter(t *testing.T, id string) {
	t.Helper()
	checkNTFS(t)
	mode := os.Getenv("SIMM_NTFS_MODE")
	if mode != "cached" && mode != "mapped" && mode != "overwrite" {
		t.Fatal("requires the original short writer mode")
	}
	initial := pattern(fileSize, 911)
	copy(initial, id)
	states, _ := witness(initial, mode)
	got := inputFiles(t, "X:\\")("SIMM909-"+id+".bin", fileSize)
	if !bytes.Equal(got, states[len(states)-1]) {
		t.Fatal("local bytes differ from the completed short writer")
	}
	dir := filepath.Join("C:\\SIMM909Driver", "simm909-"+id+"-ntfs")
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("cannot rule out a journal or seal for the short writer")
	}
	t.Logf("%s writer, %d final bytes matched, no journal or seal", mode, len(got))
}

func TestNTFSShortWriterConflict(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	gap := v.require(t, lost)
	if gap.loss != 3 || gap.detail>>16 == 0 || gap.ack != 0 || gap.tail == 0 {
		t.Fatalf("expected an ordering conflict on an unconsumed stream, got %s", gap)
	}
	for _, op := range []uint32{peek, seal, arm, armParallelFlushes, armPoints, markPoint, readDirty} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	v.reject(t, encode(v.key, rearmDirty, 1), replyBytes)
	verifyShortWriter(t, id)
	end := v.require(t, lost)
	if end.loss != gap.loss || end.detail != gap.detail || end.ack != gap.ack || end.tail != gap.tail {
		t.Fatal("first loss changed during inspection")
	}
	t.Logf("abandoned %s", end)
	v.do(t, reset, 0)
	waitDisarmed(t, v)
}

func TestNTFSShortWriterReopen(t *testing.T) {
	verifyShortWriter(t, trial(t, "SIMM909-SRC"))
}

// This Server 2025 fixture issues private storage controls while remounting.
// A window which crosses that transition cannot be used, even when the
// filesystem writer completes and the final file contents are correct.
func TestNTFSRemountGap(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_NTFS_MODE") != "cached" {
		t.Skip("requires the independent cached writer")
	}
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	path := "X:\\SIMM909-" + id + ".bin"
	initial := pattern(fileSize, 911)
	copy(initial, id)
	saveNew(t, path, initial)
	lockNTFS(t, v.h)
	v.do(t, arm, 0)
	unlockNTFS(t, v.h)
	fail(t, windows.CloseHandle(v.h))
	v.h = windows.InvalidHandle // keep the control owner alive
	runWriter(t, "cached", nil)
	got, err := os.ReadFile(path)
	fail(t, err)
	want, _ := witness(initial, "cached")
	if !bytes.Equal(got, want[len(want)-1]) {
		t.Fatal("capture failure changed the local file")
	}
	other := openSource(t)
	end := time.Now().Add(10 * time.Second)
	for v.do(t, query, 0).pending != 0 && time.Now().Before(end) {
		time.Sleep(50 * time.Millisecond)
	}
	gap := v.require(t, lost)
	if gap.loss != 6 || gap.ack != 0 || gap.detail == 0 || other.key != v.key {
		t.Fatalf("expected an unsupported remount control, got %s", gap)
	}
	for _, op := range []uint32{peek, seal, arm} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	v.reject(t, encode(v.key, peekAt, 1), replyBytes+chunkBytes)
	cmd := encode(v.key, unsupported, 0)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.reject(t, cmd, replyBytes)
	v.reject(t, encode(v.key, unsupported, 1), replyBytes+chunkBytes)
	other.reject(t, cmd, replyBytes+chunkBytes)
	other.reject(t, encode(other.key, reset, 0), replyBytes)
	list := v.do(t, unsupported, 0)
	if list.detail != gap.detail || list.ack != 0 || list.tail != gap.tail {
		t.Fatal("original diagnostic changed")
	}
	seen := map[uint32]bool{}
	for b := list.payload; len(b) > 0; b = b[4:] {
		code := le.Uint32(b)
		if seen[code] {
			t.Fatalf("duplicate remount code %#x", code)
		}
		seen[code] = true
		t.Logf("unverified remount control %#x", code)
	}
	v.close()
	other.reject(t, cmd, replyBytes+chunkBytes)
	if r := other.require(t, lost); r.detail != gap.detail || r.loss != gap.loss || r.tail != gap.tail || r.ack != 0 {
		t.Fatalf("loss changed on owner exit %s", r)
	}
	other.do(t, reset, 0)
	other.reject(t, cmd, replyBytes+chunkBytes)
	waitDisarmed(t, other)
	t.Logf("local file verified, refused consumption and seal, abandoned %s", gap)
}

type ntfsBaseline struct {
	path   string
	at     int
	data   []byte
	digest [32]byte
	layout extentMap
}

func prepareNTFS(t *testing.T, id string) (*volume, ntfsBaseline) {
	t.Helper()
	return prepareNTFSMode(t, id, arm)
}

func prepareNTFSMode(t *testing.T, id string, action uint32) (*volume, ntfsBaseline) {
	t.Helper()
	if action != arm && action != armParallelFlushes && action != armPoints && action != armTrimPoints {
		t.Fatal("unknown NTFS arm mode")
	}
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	path := "X:\\SIMM909-" + id + ".bin"
	initial := pattern(fileSize, 911)
	copy(initial, id)
	saveNew(t, path, initial)
	return monitoredFixture(t, v, path, initial, action)
}

func monitoredFixture(t *testing.T, v *volume, path string, initial []byte, action uint32) (*volume, ntfsBaseline) {
	t.Helper()
	locations := func() extentMap { return fixtureExtent(t, v.h, path, len(initial), LedgerSize) }
	layout := locations()
	if len(initial) == LedgerSize {
		switch os.Getenv("SIMM_LEDGER_LAYOUT") {
		case "":
		case "split":
			if layout.Continuation == "" {
				t.Fatal("requested split ledger is contiguous, capture not started")
			}
		default:
			t.Fatal("unknown ledger layout")
		}
	}
	if len(initial) != LedgerSize && layout.Continuation != "" {
		t.Fatal("split non-ledger fixture")
	}
	view, err := layout.view(len(initial))
	fail(t, err)
	baseline := make([]byte, scratchBytes)
	lockNTFS(t, v.h)
	preflight := scanNTFS(t, v.h, baseline, false)
	if !bytes.Equal(view.image(baseline), initial) {
		t.Fatal("file and locked baseline disagree")
	}
	// Reopening NTFS can issue private controls and change metadata.
	// Discard the preflight image. The experiment has one writer which
	// cannot run until the new, mounted boundary has been verified.
	unlockNTFS(t, v.h)
	v.close()
	v = openMember(t, false, false, v.second)
	if locations() != layout {
		t.Fatal("fixture moved during remount")
	}
	// Direct reads can flush metadata dirtied by mounting. These bounded
	// samples only determine when to try. Both ordinary and point capture
	// saw a delayed 4 KiB write after two quiet intervals. Discard all
	// samples. The monitored pair below must pass on its first attempt.
	prime := scanNTFS(t, v.h, baseline, false)
	quiet := 0
	const required = 3
	for attempt := 1; attempt <= required+3; attempt++ {
		time.Sleep(2 * time.Second)
		next := scanNTFS(t, v.h, baseline, false)
		if next == prime {
			quiet++
			if quiet == required {
				break
			}
		} else {
			quiet = 0
			t.Logf("discarded changing disarmed preflight %d", attempt)
		}
		prime = next
	}
	if quiet != required {
		t.Fatal("disarmed NTFS preflight never stabilized")
	}
	waitDisarmed(t, v)
	v.do(t, action, 0)
	seed := scanNTFS(t, v.h, baseline, false)
	if !bytes.Equal(view.image(baseline), initial) || scanNTFS(t, v.h, baseline, true) != seed {
		t.Fatal("mounted seed did not repeat")
	}
	observed := v.require(t, active)
	if observed.tail > 64 {
		t.Fatalf("unexpected baseline activity %s", observed)
	}
	for seq := uint64(1); seq <= observed.tail; seq++ {
		r := v.do(t, peekAt, seq)
		if r.seq != seq || r.flags != flushFlag|firstFlag|lastFlag || r.offset != 0 || len(r.payload) != 0 || r.ack != 0 {
			t.Fatalf("baseline changed under observation %s", r)
		}
	}
	if action == armTrimPoints {
		v.reject(t, encode(v.key, readTrim, 0), replyBytes+chunkBytes)
		ready := v.do(t, beginTrim, 0)
		if ready.mode != active || ready.pending != 0 || ready.tail != observed.tail {
			t.Fatal("baseline changed before enabling trim")
		}
		v.reject(t, encode(v.key, beginTrim, 0), replyBytes)
	}
	t.Logf("discarded preflight %x, repeated mounted seed %x, no writes, %d initial flushes retained", preflight, seed, observed.tail)
	return v, ntfsBaseline{path, layout.Offset, baseline, seed, layout}
}

func runNTFS(t *testing.T, archive bool, action uint32) {
	id := trial(t, "SIMM909-SRC")
	mode := os.Getenv("SIMM_NTFS_MODE")
	if mode != "cached" && mode != "mapped" && mode != "overwrite" && !(archive && mode == "mixed") {
		t.Skip("requires a specific guest writer")
	}
	v, b := prepareNTFSMode(t, id, action)
	checkNTFSWriter(t, id, mode, v, b, archive, action)
}

func checkNTFSWriter(t *testing.T, id, mode string, v *volume, b ntfsBaseline, archive bool, action uint32) {
	t.Helper()
	path, at, baseline, seed := b.path, b.at, b.data, b.digest
	file := baseline[at : at+fileSize]
	expected, transient := witness(file, mode)
	var input *ntfsInput
	var reader func(<-chan struct{})
	if archive {
		input = beginNTFS(t, id, mode, at, baseline, seed)
		if mode == "mixed" {
			reader = func(done <-chan struct{}) { input.live(t, v, done) }
		}
	}
	runWriter(t, mode, reader)
	v.require(t, active)
	// Exercise a known overlap on the short fixtures. Keep the mixed
	// workload identical between ordinary and opt-in arms.
	if action == armParallelFlushes && mode != "mixed" {
		flushFileConcurrently(t, path)
		v.require(t, active)
	}
	if fileOffset(t, v.h, path) != at {
		t.Fatal("fixture extent moved")
	}
	lockNTFS(t, v.h)
	state := v.require(t, active)
	end := v.do(t, seal, 0)
	if end.mode != sealed || end.tail != state.tail || (action == arm && end.detail != 0) {
		t.Fatalf("unexpected NTFS seal %s", end)
	}

	if archive {
		input.finish(t, v, state)
	}
	var writes, flushes, matched, paging, payload, early int
	var lastFlush uint64
	var adjacent uint32
	for seq := uint64(1); seq <= state.tail; seq++ {
		var r reply
		if archive {
			r = input.trace[seq-1]
		} else {
			r = v.receive(t)
		}
		if r.seq != seq {
			t.Fatal("sequence gap")
		}
		if r.flags&flushFlag != 0 {
			if len(r.payload) != 0 || r.offset != 0 || r.flags != flushFlag|firstFlag|lastFlag {
				t.Fatalf("bad flush %s", r)
			}
			if lastFlush != 0 && lastFlush+1 == seq {
				adjacent++
			}
			lastFlush = seq
			flushes++
			if matched < len(expected) && bytes.Equal(file, expected[matched]) {
				matched++
			}
			continue
		}
		if r.flags&dataFlag == 0 || len(r.payload) == 0 || r.offset > uint64(len(baseline)-len(r.payload)) {
			t.Fatalf("outside partition %s", r)
		}
		copy(baseline[r.offset:], r.payload)
		writes++
		payload += len(r.payload)
		if r.flags&pagingFlag != 0 {
			paging++
		}
		if matched < len(transient) && bytes.Equal(file, transient[matched]) {
			early++
			transient[matched] = nil
		}
	}
	if !bytes.Equal(file, expected[len(expected)-1]) {
		t.Fatal("replayed file differs from writer")
	}
	final := scanNTFS(t, v.h, baseline, true)
	if end.detail > adjacent || v.require(t, sealed).detail != end.detail {
		t.Fatal("overlap count exceeds adjacent flushes or changed during replay")
	}
	t.Logf("arm %d, %d overlapping ordinary flushes, %d adjacent flush records", action, end.detail, adjacent)
	v.do(t, reset, 0)
	unlockNTFS(t, v.h)
	got, err := os.ReadFile(path)
	fail(t, err)
	if !bytes.Equal(got, file) {
		t.Fatal("filesystem readback mismatch")
	}
	t.Logf("%s seed=%x final=%x extent=%d writes=%d paging=%d payload=%d flushes=%d writer-fences=%d/%d intermediate=%d",
		mode, seed, final, at, writes, paging, payload, flushes, matched, len(expected), early)
	if matched != len(expected) {
		t.Fatal("missing distinct writer state at a volume flush")
	}
	if archive {
		input.ParallelFlushes = action == armParallelFlushes
		input.Overlaps = end.detail
		if input.ParallelFlushes && mode != "mixed" && end.detail == 0 {
			t.Fatal("short trial did not observe overlapping flushes")
		}
		input.publish(t, final)
	}
}
