//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"os"
	"testing"
)

// ntdddisk.h, IOCTL_DISK_GET_DISK_ATTRIBUTES, no input, one
// GET_DISK_ATTRIBUTES structure. No setter is used in this trial.
const (
	diskGetAttributes = 0x700f0
	diskAttrSize      = 16
)

func refusedAttributeQuery(t *testing.T, v *volume) {
	t.Helper()
	gap := v.require(t, lost)
	if gap.loss != 6 || gap.detail != diskGetAttributes || gap.ack != 0 || gap.tail != 0 {
		t.Fatalf("expected an unsupported disk attributes query, got %s", gap)
	}
	v.logControls(t)
	for _, op := range []uint32{peek, seal, arm, readDirty} {
		v.reject(t, encode(v.key, op, 0), replyBytes+chunkBytes)
	}
	v.reject(t, encode(v.key, ack, 1), replyBytes)
	v.reject(t, encode(v.key, rearmDirty, 1), replyBytes)
	v.do(t, reset, 0)
	v.require(t, off)
}

// Run against the earlier driver before changing the classification.
func TestNTFSDiskAttributesBefore(t *testing.T) {
	assertGuest(t, "SIMM909-SRC")
	if os.Getenv("SIMM_VOLUME_OLD_QUERY") != "observe" {
		t.Skip("requires the previous guest driver")
	}
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	var out [diskAttrSize]byte
	v.do(t, arm, 0)
	n, err := ctl(v.h, diskGetAttributes, nil, out[:])
	t.Logf("disk query returned %d bytes, version %d, result %v", n, le.Uint32(out[:]), err)
	fail(t, err)
	if n != diskAttrSize || le.Uint32(out[:]) != diskAttrSize {
		t.Fatal("unexpected previous disk query result")
	}
	refusedAttributeQuery(t, v)
}

func diskAttributes(t *testing.T, v *volume) {
	t.Helper()
	var out [diskAttrSize]byte
	n, err := ctl(v.h, diskGetAttributes, nil, out[:])
	fail(t, err)
	if n != diskAttrSize || le.Uint32(out[:]) != diskAttrSize {
		t.Fatal("unexpected disk attributes result")
	}
}

func TestNTFSDiskAttributeShapes(t *testing.T) {
	assertGuest(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	diskAttributes(t, v)
	for _, action := range []uint32{arm, armParallelFlushes, armPoints, armTrimPoints} {
		v.do(t, action, 0)
		for i := 0; i < 8; i++ {
			diskAttributes(t, v)
		}
		r := v.require(t, active)
		if r.tail != 0 || r.ack != 0 || r.loss != 0 {
			t.Fatalf("read-only queries changed the log %s", r)
		}
		// A larger result buffer may still work below this filter.
		// Its classification cannot depend on the lower driver's status.
		n, err := ctl(v.h, diskGetAttributes, nil, make([]byte, diskAttrSize+8))
		t.Logf("arm %d, wide output returned %d bytes, result %v", action, n, err)
		refusedAttributeQuery(t, v)
	}
	for _, size := range []int{0, diskAttrSize - 1, diskAttrSize} {
		var in []byte
		if size == diskAttrSize {
			in = []byte{0}
		}
		v.do(t, arm, 0)
		n, err := ctl(v.h, diskGetAttributes, in, make([]byte, size))
		t.Logf("input %d, output %d returned %d bytes, result %v", len(in), size, n, err)
		refusedAttributeQuery(t, v)
	}
}

// Preserve the existing loss. Only the exact read leaves the map usable.
// An unexpected shape must still invalidate it, even on a failed window.
func TestNTFSDiskAttributeMap(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	v, b := prepareNTFS(t, epoch)
	forceFull(t, v, b, epoch)
	lockNTFS(t, v.h)
	first := v.do(t, readDirty, 0)
	diskAttributes(t, v)
	last := v.do(t, readDirty, 0)
	if last.identity != first.identity || last.ack != first.ack || last.tail != first.tail || last.loss != 1 ||
		last.detail != first.detail || !bytes.Equal(first.payload, last.payload) {
		t.Fatal("exact disk attribute query changed failed window")
	}
	count := le.Uint64(last.payload)
	if count < depth+17 {
		t.Fatal("incomplete write count")
	}
	_, _ = ctl(v.h, diskGetAttributes, nil, make([]byte, diskAttrSize+8))
	v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
	v.reject(t, encode(v.key, rearmDirty, count), replyBytes)
	v.reject(t, encode(v.key, seal, 0), replyBytes)
	gap := v.require(t, lost)
	if gap.loss != first.loss || gap.detail != first.detail || gap.ack != first.ack || gap.tail != first.tail {
		t.Fatal("unexpected query hid first loss")
	}
	v.do(t, reset, 0)
	unlockNTFS(t, v.h)
	t.Logf("exact query preserved the map at %d writes, wide result invalidated it", count)
}

func TestNTFSDiskAttributeWriter(t *testing.T) {
	id := trial(t, "SIMM909-SRC")
	mode := os.Getenv("SIMM_NTFS_MODE")
	if mode != "cached" && mode != "mapped" && mode != "overwrite" {
		t.Skip("requires the short external writer")
	}
	v, b := prepareNTFS(t, id)
	before := v.require(t, active)
	diskAttributes(t, v)
	after := v.require(t, active)
	if before.tail != after.tail || before.ack != after.ack {
		t.Fatal("unexpected activity across disk query")
	}
	checkNTFSWriter(t, id, mode, v, b, false, arm)
}
