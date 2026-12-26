//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"os"
	"testing"
)

// Shared ntddvol.h, IOCTL_VOLUME_IS_DYNAMIC. No input, BOOLEAN output.
const volumeIsDynamic = 0x560048

func volumeTypeQuery(t *testing.T, v *volume, size int) {
	t.Helper()
	out := []byte{0xff, 0xff, 0xff, 0xff}
	n, err := ctl(v.h, volumeIsDynamic, nil, out[:size])
	t.Logf("volume type query output buffer %d, returned %d, value %d, result %v", size, n, out[0], err)
	fail(t, err)
	if n != 1 || out[0] != 0 {
		t.Fatal("expected BOOLEAN false for the basic scratch volume")
	}
}

// A wider output buffer also succeeds in the lower stack. It is not
// the documented shape and must still invalidate the capture.
func TestNTFSVolumeTypeSize(t *testing.T) {
	assertGuest(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	v.do(t, armPoints, 0)
	volumeTypeQuery(t, v, 4)
	r := v.require(t, lost)
	if r.loss != 6 || r.detail != volumeIsDynamic || r.ack != 0 {
		t.Fatalf("wrong classified loss %s", r)
	}
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	t.Logf("refused capture on query: %s", r)
	v.do(t, reset, 0)
	v.require(t, off)
}

func TestNTFSVolumeTypePoint(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_NTFS_MODE") != "mixed" {
		t.Skip("requires mixed workload")
	}
	v, b := prepareNTFSMode(t, epoch, armPoints)
	in := beginNTFS(t, epoch, "points", b.at, b.data, b.digest)
	volumeTypeQuery(t, v, 1)
	if r := v.do(t, query, 0); r.mode != active || r.identity != v.key {
		t.Fatalf("query invalidated capture %s", r)
	}
	finishMixedPoint(t, epoch, v, b, in)
}
