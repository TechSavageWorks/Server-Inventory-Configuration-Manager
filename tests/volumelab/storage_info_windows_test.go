//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"os"
	"testing"
)

// ntddstor.h. Only the GET_INFO request is ever sent, and only on the
// bound scratch volume. There is no device, slot or firmware selection.
const storageInfoQuery = 0x2d1c00

type infoShape struct {
	input, output int
}

// This Hyper-V fixture answers with a header and one complete slot.
// Never accept an unsupported request in place of an observed reply.
type infoReply [56]byte

func (shape infoShape) read(t *testing.T, v *volume) infoReply {
	t.Helper()
	if (shape.input != 16 && shape.input != 20) || (shape.output != 56 && shape.output != 60 && shape.output != 88) {
		t.Fatal("unexpected information query size")
	}
	in, out := make([]byte, shape.input), make([]byte, shape.output)
	le.PutUint32(in, 16)
	le.PutUint32(in[4:], uint32(len(in)))
	n, err := ctl(v.h, storageInfoQuery, in, out)
	t.Logf("storage information request %d/%d, returned %d bytes, status %v", len(in), len(out), n, err)
	fail(t, err)
	var reply infoReply
	if n != uint32(len(reply)) || le.Uint32(out) != n || le.Uint32(out[4:]) != n || out[9] != 1 {
		t.Fatalf("unexpected information header %d/%d, slots %d", le.Uint32(out), le.Uint32(out[4:]), out[9])
	}
	copy(reply[:], out)
	return reply
}

func (r infoReply) same(t *testing.T, other infoReply) {
	t.Helper()
	if r != other {
		t.Fatal("changed information reply")
	}
}

// An extended input and space for a partial extra slot both succeed
// below this filter. Neither shape may retain a capture window.
func TestNTFSStorageInfoBounds(t *testing.T) {
	assertGuest(t, "SIMM909-SRC")
	checkNTFS(t)
	v := openSource(t)
	shapes := []infoShape{{20, 56}, {16, 60}}
	switch os.Getenv("SIMM_STORAGE_BASELINE") {
	case "":
	case "023":
		shapes = append(shapes, infoShape{16, 56}, infoShape{16, 88})
	default:
		t.Fatal("unexpected storage baseline")
	}
	for _, shape := range shapes {
		waitDisarmed(t, v)
		before := shape.read(t, v)
		v.do(t, armPoints, 0)
		before.same(t, shape.read(t, v))
		r := v.require(t, lost)
		if r.loss != 6 || r.detail != storageInfoQuery || r.ack != 0 {
			t.Fatalf("wrong loss from storage query %s", r)
		}
		v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
		v.reject(t, encode(v.key, readDirty, 0), replyBytes+chunkBytes)
		v.reject(t, encode(v.key, markPoint, r.tail), replyBytes)
		v.reject(t, encode(v.key, seal, 0), replyBytes)
		v.reject(t, encode(v.key, ack, 1), replyBytes)
		t.Logf("stopped on unclassified query: %s", r)
		v.do(t, reset, 0)
		v.require(t, off)
	}
}

func TestNTFSStorageInfoPoint(t *testing.T) {
	epoch := trial(t, "SIMM909-SRC")
	if os.Getenv("SIMM_NTFS_MODE") != "mixed" {
		t.Skip("requires mixed workload")
	}
	checkNTFS(t)
	v := openSource(t)
	waitDisarmed(t, v)
	shapes := []infoShape{{16, 56}, {16, 88}}
	var before []infoReply
	for _, shape := range shapes {
		before = append(before, shape.read(t, v))
	}
	v.close()
	v, b := prepareNTFSMode(t, epoch, armPoints)
	in := beginNTFS(t, epoch, "points", b.at, b.data, b.digest)
	for i, shape := range shapes {
		before[i].same(t, shape.read(t, v))
		if r := v.do(t, query, 0); r.mode != active || r.identity != v.key {
			t.Fatalf("storage query interrupted capture %s", r)
		}
	}
	finishMixedPoint(t, epoch, v, b, in)
}
