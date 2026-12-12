package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestResumeRangesReadChangesBeforeTheOffsetAndEverythingAfter(t *testing.T) {
	got := replResumeRanges(100, 900, 600, []vmCopyRange{{Start: 50, Length: 100}, {Start: 300, Length: 50}, {Start: 650, Length: 10}})
	want := []vmCopyRange{{Start: 100, Length: 50}, {Start: 300, Length: 50}, {Start: 600, Length: 400}}
	if len(got) != len(want) {
		t.Fatalf("ranges %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ranges %+v, want %+v", got, want)
		}
	}
	if got := replResumeRanges(100, 900, 0, nil); len(got) != 1 || got[0] != (vmCopyRange{Start: 100, Length: 900}) {
		t.Fatalf("an offset before the volume reads all of it: %+v", got)
	}
}

func TestPassRecordsAreKeptUntilRemoved(t *testing.T) {
	store, err := newReplTrackStore(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	record := &replPassRecord{Disk: "0", Started: time.Now().UTC(), Offset: 8 << 20, Volumes: map[string]replVolumeTrack{"abc": {JournalID: 7, Mark: 99, ClusterSize: 4096, Clusters: 10}}}
	if err := store.SavePass(record); err != nil {
		t.Fatal(err)
	}
	store.SaveBitmap(replPassKey("abc"), []byte{1, 2})
	got := store.LoadPass("0")
	if got == nil || got.Offset != 8<<20 || got.Volumes["abc"].Mark != 99 {
		t.Fatalf("pass after a restart: %+v", got)
	}
	if store.LoadPass("../x") != nil || store.SavePass(&replPassRecord{Disk: "a/b"}) == nil {
		t.Fatal("a disk name that is not a number was accepted")
	}
	store.RemovePass("0")
	if store.LoadPass("0") != nil {
		t.Fatal("the pass was not removed")
	}
	if _, err := store.LoadBitmap(replPassKey("abc"), 2); err == nil {
		t.Fatal("the pass's base bitmap was left behind")
	}
}

// vmStopAfterReads stops the round after a number of reads, as an agent
// update or a network drop does.
type vmStopAfterReads struct {
	vmCopySource
	reads  int
	cancel func()
	mu     sync.Mutex
}

func (s *vmStopAfterReads) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	s.reads--
	if s.reads == 0 {
		s.cancel()
	}
	s.mu.Unlock()
	time.Sleep(time.Millisecond)
	return s.vmCopySource.ReadAt(p, off)
}

func TestAnInterruptedCopyResumesFromWhereTheReceiverSavedIt(t *testing.T) {
	folder := t.TempDir()
	receiver, err := startVMReceiver("127.0.0.1:0", folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	size := int64(40 << 20)
	data := vmTestDiskBytes(size)
	open := func() *vmRemoteSink {
		sink, err := newVMRemoteSink(context.Background(), address, receiver.Thumbprint(), receiver.Code(), "app01-disk0.vhdx")
		if err != nil {
			t.Fatal(err)
		}
		sink.Owner = "job-1"
		return sink
	}
	ctx, cancel := context.WithCancel(context.Background())
	source := &vmStopAfterReads{vmCopySource: &vmBytesSource{data: data, name: "disk0"}, reads: 25, cancel: cancel}
	var saved int64
	sink := open()
	_, err = vmCopyTo(ctx, source, sink, vmCopyOptions{ChunkSize: 1 << 20, checkpointEvery: time.Nanosecond, Progress: func(p vmCopyProgress) {
		if p.SavedBytes > saved {
			saved = p.SavedBytes
		}
	}})
	sink.Close()
	if err == nil {
		t.Fatal("the first round was not stopped")
	}
	if saved <= 0 || saved >= size {
		t.Fatalf("saved offset %d", saved)
	}
	// The next round reads only from the saved offset (nothing changed
	// before it since the pass began) and finishes a whole copy.
	reader := &vmCountingSource{vmCopySource: &vmBytesSource{data: data, name: "disk0"}}
	sink = open()
	result, err := vmCopyTo(context.Background(), reader, sink, vmCopyOptions{ChunkSize: 1 << 20, Verify: true, Ranges: replResumeRanges(0, size, saved, nil)})
	sink.Close()
	if err != nil {
		t.Fatalf("the resumed round failed: %v", err)
	}
	if reader.read > size-saved {
		t.Fatalf("the resumed round read %d bytes, more than the %d after the offset", reader.read, size-saved)
	}
	if !result.State.Verified || !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "app01-disk0.vhdx")), data) {
		t.Fatal("the resumed copy differs from the source")
	}
}

type vmCountingSource struct {
	vmCopySource
	mu   sync.Mutex
	read int64
}

func (s *vmCountingSource) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.vmCopySource.ReadAt(p, off)
	s.mu.Lock()
	s.read += int64(n)
	s.mu.Unlock()
	return n, err
}

func TestAReopenedCopyThatLostChunksHoldsTheResumePointBackToThem(t *testing.T) {
	sink := &vmRemoteSink{unconfirmed: map[int]string{4: "aa", 7: "bb", 9: "cc"}}
	if sink.ResumeFloor() != -1 {
		t.Fatal("a floor before any reopen")
	}
	held := &vmCopyState{Hashes: make([]string, 12)}
	held.Hashes[4], held.Hashes[9] = "aa", "zz"
	sink.noteLost(held)
	if sink.ResumeFloor() != 7 {
		t.Fatalf("floor %d, want 7 (the first chunk the receiver did not keep)", sink.ResumeFloor())
	}
}
