//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Force a finite burst of unbuffered, synchronous writes to the one
// marked FILE. There is no direct volume write on the NTFS fixture.
func forceFull(t *testing.T, v *volume, b ntfsBaseline, epoch string) {
	t.Helper()
	if b.path != "X:\\SIMM909-"+epoch+".bin" || fileOffset(t, v.h, b.path) != b.at {
		t.Fatal("wrong file for ring pressure")
	}
	info, err := os.Lstat(b.path)
	fail(t, err)
	if !info.Mode().IsRegular() || info.Size() != fileSize {
		t.Fatal("invalid ring pressure fixture")
	}
	path, err := windows.UTF16PtrFromString(b.path)
	fail(t, err)
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	fail(t, err)
	defer windows.CloseHandle(h)
	first := aligned(pageBytes)
	var n uint32
	fail(t, windows.ReadFile(h, first, &n, nil))
	if n != pageBytes || !bytes.Equal(first[:32], []byte(epoch)) {
		t.Fatal("invalid trial marker")
	}
	buf := aligned(pageBytes)
	const offset = 16384
	for i := 0; i < depth+17; i++ {
		pos, err := windows.SetFilePointer(h, offset, nil, windows.FILE_BEGIN)
		fail(t, err)
		if pos != offset {
			t.Fatal("wrong file offset")
		}
		le.PutUint64(buf, uint64(i+1))
		fail(t, windows.WriteFile(h, buf, &n, nil))
		if n != pageBytes {
			t.Fatal("short writer burst")
		}
	}
	fail(t, windows.FlushFileBuffers(h))
	pos, err := windows.SetFilePointer(h, offset, nil, windows.FILE_BEGIN)
	fail(t, err)
	if pos != offset {
		t.Fatal("wrong read offset")
	}
	fail(t, windows.ReadFile(h, first, &n, nil))
	if n != pageBytes || !bytes.Equal(first, buf) {
		t.Fatal("pressure stopped local writer")
	}
	gap := v.require(t, lost)
	if gap.loss != 1 || gap.tail-gap.ack != depth {
		t.Fatalf("did not exhaust the ring %s", gap)
	}
	t.Logf("local readback after %d file writes, %s", depth+17, gap)
}

// A later unsupported control must disqualify the map even when the
// first loss was eligible. Separately test losing the original owner.
func TestNTFSMapInvalidation(t *testing.T) {
	testInvalidMap(t, true)
}

func TestNTFSMapOwnerExit(t *testing.T) {
	testInvalidMap(t, false)
}

// A same-instance reset must discard the old bitmap even if both
// epochs end with the same loss. Use distinct, still allocated files.
func TestNTFSMapReset(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	var next [16]byte
	_, err := rand.Read(next[:])
	fail(t, err)
	var prior identity
	var oldPage int
	for i, id := range []string{epoch, hex.EncodeToString(next[:])} {
		v, b := prepareNTFS(t, id)
		page := (b.at + 16384) / pageBytes
		if i != 0 {
			if prior.instance != v.key.instance || prior.epoch+1 != v.key.epoch || oldPage == page {
				t.Fatal("unexpected instance, epoch or extent")
			}
			if fileOffset(t, v.h, "X:\\SIMM909-"+epoch+".bin")+16384 != oldPage*pageBytes {
				t.Fatal("prior fixture moved")
			}
		}
		forceFull(t, v, b, id)
		lockNTFS(t, v.h)
		if i != 0 {
			v.reject(t, encode(prior, readDirty, 0), replyBytes+chunkBytes)
		}
		sample := v.do(t, readDirty, 0)
		writes := le.Uint64(sample.payload)
		bitmap := sample.payload[8:]
		if writes < depth+17 || !pageChanged(bitmap, page) || (i != 0 && pageChanged(bitmap, oldPage)) {
			t.Fatal("missing current page or leaked prior page")
		}
		t.Logf("epoch %d, %d observed writes, page %d", v.key.epoch, writes, page)
		if i != 0 {
			v.reject(t, encode(prior, rearmDirty, writes), replyBytes)
		}
		prior, oldPage = v.key, page
		v.do(t, reset, 0)
		v.reject(t, encode(prior, readDirty, 0), replyBytes+chunkBytes)
		v.reject(t, encode(prior, rearmDirty, writes), replyBytes)
		unlockNTFS(t, v.h)
		v.close()
	}
}

func testInvalidMap(t *testing.T, remount bool) {
	epoch := trial(t, "SIMM909-SRC")
	v, b := prepareNTFS(t, epoch)
	forceFull(t, v, b, epoch)
	lockNTFS(t, v.h)
	sample := v.do(t, readDirty, 0)
	if le.Uint64(sample.payload) < depth+17 || !pageChanged(sample.payload[8:], (b.at+16384)/pageBytes) {
		t.Fatal("write count or map missed an overwrite")
	}
	req := encode(v.key, readDirty, 0)
	if remount {
		unlockNTFS(t, v.h)
		fail(t, windows.CloseHandle(v.h))
		v.h = windows.InvalidHandle
		got, err := os.ReadFile(b.path)
		fail(t, err)
		if len(got) != fileSize || le.Uint64(got[16384:]) != depth+17 {
			t.Fatal("remount file changed")
		}
		v.reject(t, req, replyBytes+chunkBytes)
		t.Log("unsupported remount invalidated the previously readable map")
	} else {
		// Close the control owner while still locked. A different
		// control handle cannot inherit that map.
		fail(t, windows.CloseHandle(v.ctrl))
		v.ctrl = windows.InvalidHandle
		reader, err := windows.CreateFile(windows.StringToUTF16Ptr("\\\\.\\Simm909VolumeLab"), windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		fail(t, err)
		v.ctrl = reader
		v.reject(t, req, replyBytes+chunkBytes)
		t.Log("owner exit invalidated the previously readable map")
	}
	// Even an exact count just returned to the owner cannot start an
	// epoch once an unsupported remount or handle close invalidated it.
	v.reject(t, encode(sample.identity, rearmDirty, le.Uint64(sample.payload)), replyBytes)
	gap := v.require(t, lost)
	if gap.loss != 1 || gap.detail != sample.detail || gap.ack != sample.ack || gap.tail != sample.tail {
		t.Fatalf("later event hid the original loss %s", gap)
	}
	v.do(t, reset, 0)
	v.reject(t, req, replyBytes+chunkBytes)
	if !remount {
		unlockNTFS(t, v.h)
	}
}

// An atomic counter check does not keep a locked NTFS image current
// through a remount. Prove the refusal, then take a new monitored seed
// before allowing the independent file writer to run.
func TestNTFSRearmRemount(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	mode := os.Getenv("SIMM_NTFS_MODE")
	if mode != "cached" && mode != "mapped" && mode != "overwrite" {
		t.Skip("requires the separate short writer")
	}
	expected := pattern(fileSize, 911)
	copy(expected, epoch)
	page := make([]byte, pageBytes)
	le.PutUint64(page, depth+17)
	copy(expected[16384:], page)
	failed := lockedRearmRemount(t, epoch, expected)

	v := openSource(t)
	waitDisarmed(t, v)
	v, b := monitoredFixture(t, v, "X:\\SIMM909-"+epoch+".bin", expected, arm)
	if v.key.instance != failed.instance || v.key.epoch != failed.epoch+1 {
		t.Fatal("wrong post-remount identity")
	}
	v.reject(t, encode(failed, ack, 1), replyBytes)
	// All earlier windows were discarded. There is no delivery or
	// journal here. Verify the fresh trace against a separate process.
	checkNTFSWriter(t, epoch, mode, v, b, false, arm)
}

func lockedRearmRemount(t *testing.T, epoch string, expected []byte) identity {
	t.Helper()
	v, b := prepareNTFS(t, epoch)
	forceFull(t, v, b, epoch)
	lockNTFS(t, v.h)
	first := v.do(t, readDirty, 0)
	count := le.Uint64(first.payload)
	if first.loss != 1 || count < depth+17 || !pageChanged(first.payload[8:], (b.at+16384)/pageBytes) {
		t.Fatal("pressure did not produce the expected loss and writes")
	}
	pages := readChanged(t, v.h, first.payload[8:], b.data)
	if !bytes.Equal(b.data[b.at:b.at+fileSize], expected) {
		t.Fatal("lost local update during replacement")
	}
	digest := scanNTFS(t, v.h, b.data, true)
	last := v.do(t, readDirty, 0)
	if last.identity != first.identity || last.tail != first.tail || last.ack != first.ack || !bytes.Equal(last.payload, first.payload) {
		t.Fatal("changed replacement under lock")
	}
	fresh := v.do(t, rearmDirty, count)
	v.reject(t, encode(first.identity, rearmDirty, count), replyBytes)
	v.reject(t, encode(first.identity, ack, 1), replyBytes)
	if fresh.pending != 0 || fresh.ack != 0 || fresh.tail != 0 {
		t.Fatal("restart carried lost data")
	}
	t.Logf("compared all %d bytes, %d changed pages, locked seed %x, epoch %d", len(b.data), len(pages)/pageBytes, digest, fresh.epoch)

	unlockNTFS(t, v.h)
	fail(t, windows.CloseHandle(v.h))
	v.h = windows.InvalidHandle
	file, err := os.ReadFile(b.path)
	fail(t, err)
	if !bytes.Equal(file, expected) {
		t.Fatal("remounted file changed")
	}
	// A remount may return before its background operations finish. It
	// must have already invalidated the window. Wait only for the
	// outstanding completions, never for a loss to appear.
	observed := v.do(t, query, 0)
	if observed.identity != fresh.identity || observed.mode != lost || observed.ack != 0 || observed.loss != 6 || observed.detail == 0 {
		t.Fatalf("expected an unsupported control during remount, got %s", observed)
	}
	end := time.Now().Add(10 * time.Second)
	for observed.pending != 0 && time.Now().Before(end) {
		time.Sleep(50 * time.Millisecond)
		next := v.do(t, query, 0)
		if next.identity != observed.identity || next.mode != lost || next.loss != observed.loss || next.detail != observed.detail || next.ack != 0 || next.tail != observed.tail {
			t.Fatal("changed loss before quiescence")
		}
		observed = next
	}
	gap := v.require(t, lost)
	if gap.loss != observed.loss || gap.detail != observed.detail || gap.ack != 0 || gap.tail != observed.tail {
		t.Fatal("changed loss at quiescence")
	}
	v.logControls(t)
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, rearmDirty, count), replyBytes)
	v.do(t, reset, 0)
	v.require(t, off)
	v.close()
	return gap.identity
}
