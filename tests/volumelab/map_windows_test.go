//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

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
		prior, oldPage = v.key, page
		v.do(t, reset, 0)
		v.reject(t, encode(prior, readDirty, 0), replyBytes+chunkBytes)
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
