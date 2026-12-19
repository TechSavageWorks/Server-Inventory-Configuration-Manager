//go:build windows && amd64 && simm_volume_lab

package volumelab

import (
	"bytes"
	"os"
	"sync"
	"testing"
)

// Use ordinary file handles only. Release the same workload in both
// modes and check how many flushes actually crossed at the observer.
func TestNTFSStrictFlushes(t *testing.T) {
	flushPairs(t, arm)
}

func TestNTFSParallelFlushes(t *testing.T) {
	flushPairs(t, armParallelFlushes)
}

const flushWorkers, flushWaves = 8, 12

func flushFileConcurrently(t *testing.T, path string) {
	t.Helper()
	var handles [flushWorkers]*os.File
	for i := range handles {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		fail(t, err)
		handles[i] = f
		defer f.Close()
	}
	for wave := 0; wave < flushWaves; wave++ {
		var ready sync.WaitGroup
		ready.Add(flushWorkers)
		start := make(chan struct{})
		results := make(chan error, flushWorkers)
		for _, f := range handles {
			go func(f *os.File) {
				ready.Done()
				<-start
				results <- f.Sync()
			}(f)
		}
		ready.Wait()
		close(start)
		var failed error
		for range handles {
			if err := <-results; err != nil {
				failed = err
			}
		}
		fail(t, failed)
	}
	for _, f := range handles {
		fail(t, f.Close())
	}
}

func flushPairs(t *testing.T, action uint32) {
	t.Helper()
	id := trial(t, "SIMM909-SRC")
	v, b := prepareNTFSMode(t, id, action)
	original := bytes.Clone(b.data[b.at : b.at+fileSize])
	flushFileConcurrently(t, b.path)
	if fileOffset(t, v.h, b.path) != b.at {
		t.Fatal("flush fixture moved")
	}
	lockNTFS(t, v.h)
	state := v.do(t, query, 0)
	if state.identity != v.key || state.pending != 0 || state.ack != 0 {
		t.Fatalf("unexpected flush state %s", state)
	}
	if state.mode == lost {
		v.reject(t, encode(v.key, peek, 0), replyBytes+chunkBytes)
		v.reject(t, encode(v.key, seal, 0), replyBytes)
		v.do(t, reset, 0)
		unlockNTFS(t, v.h)
		got, err := os.ReadFile(b.path)
		fail(t, err)
		if !bytes.Equal(got, original) {
			t.Fatal("flush changed local file")
		}
		if action != arm || state.loss != 3 || state.detail&0xffff != 0x0e02 {
			t.Fatalf("unexpected loss during file flushes %s", state)
		}
		t.Logf("%d local file flushes completed, strict mode rejected a second flush %s", flushWorkers*flushWaves, state)
		return
	}
	end := v.do(t, seal, 0)
	if end.mode != sealed || end.tail != state.tail || end.ack != 0 {
		t.Fatalf("wrong flush seal %s", end)
	}
	var flushes, adjacent uint32
	var last uint64
	for seq := uint64(1); seq <= end.tail; seq++ {
		r := v.receive(t)
		if r.seq != seq || r.detail != end.detail {
			t.Fatal("changed sequence or count")
		}
		if _, err := ntfsPatch(r, seq, seq-1, end.tail, sealed); err != nil {
			t.Fatalf("invalid observed request %s", r)
		}
		if r.flags&flushFlag != 0 {
			if last != 0 && last+1 == seq {
				adjacent++
			}
			last = seq
			flushes++
		} else {
			copy(b.data[r.offset:], r.payload)
		}
	}
	final := scanNTFS(t, v.h, b.data, true)
	r := v.require(t, sealed)
	if r.ack != end.tail || r.detail != end.detail || r.detail > adjacent {
		t.Fatalf("inconsistent count or cursor %s", r)
	}
	v.do(t, reset, 0)
	if v.require(t, off).detail != 0 {
		t.Fatal("flush counter leaked across reset")
	}
	unlockNTFS(t, v.h)
	got, err := os.ReadFile(b.path)
	fail(t, err)
	if !bytes.Equal(got, original) || !bytes.Equal(b.data[b.at:b.at+fileSize], original) {
		t.Fatal("flush replay changed the fixture")
	}
	t.Logf("arm %d, %d file flushes, %d records, %d volume flushes, %d adjacent, %d overlapping, partition SHA256=%x",
		action, flushWorkers*flushWaves, end.tail, flushes, adjacent, end.detail, final)
	if action != armParallelFlushes || end.detail == 0 {
		t.Fatal("trial did not demonstrate overlapping ordinary flushes")
	}
}
