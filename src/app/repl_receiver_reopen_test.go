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

// vmDropAfter drops every receiver session after a number of reads, as a
// receiver restart during an update does.
type vmDropAfter struct {
	vmCopySource
	receiver *vmReceiver
	reads    int
	mu       sync.Mutex
	done     bool
}

func (s *vmDropAfter) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	s.reads--
	if s.reads == 0 && !s.done {
		s.done = true
		s.receiver.mu.Lock()
		for id, session := range s.receiver.sessions {
			session.mu.Lock()
			session.sink.Close()
			session.mu.Unlock()
			delete(s.receiver.sessions, id)
			delete(s.receiver.names, session.name)
		}
		s.receiver.mu.Unlock()
	}
	s.mu.Unlock()
	return s.vmCopySource.ReadAt(p, off)
}

func TestSenderOpensTheCopyAgainWhenTheReceiverDropsIt(t *testing.T) {
	folder := t.TempDir()
	receiver, err := startVMReceiver("127.0.0.1:0", folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Stop()
	address := "127.0.0.1:" + strconv.Itoa(receiver.Port())
	size := int64(40 << 20)
	data := vmTestDiskBytes(size)
	source := &vmDropAfter{vmCopySource: &vmBytesSource{data: data, name: "disk0"}, receiver: receiver, reads: 10}
	sink, err := newVMRemoteSink(context.Background(), address, receiver.Thumbprint(), receiver.Code(), "app01-disk0.vhdx")
	if err != nil {
		t.Fatal(err)
	}
	sink.Owner = "job-1"
	reopened := 0
	sink.Reopened = func() { reopened++ }
	result, err := vmCopyTo(context.Background(), source, sink, vmCopyOptions{ChunkSize: 1 << 20, Verify: true})
	if err != nil {
		t.Fatalf("the round failed instead of opening the copy again: %v", err)
	}
	if reopened != 1 || !result.State.Verified {
		t.Fatalf("reopened %d, verified %t", reopened, result.State.Verified)
	}
	if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "app01-disk0.vhdx")), data) {
		t.Fatal("the copy differs from the source after the receiver dropped it")
	}
}

func TestReceiverHistoryKeepsFinishedCopiesAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), vmReceiverHistoryName)
	now := time.Now()
	vmSaveReceiverHistory(path, []vmTransfer{
		{Target: "a.vhdx", State: "done", Finished: now.Add(-time.Hour)},
		{Target: "b.vhdx", State: "running"},
		{Target: "c.vhdx", State: "stopped", Finished: now.Add(-48 * time.Hour)},
	})
	got := vmLoadReceiverHistory(path, now)
	if len(got) != 1 || got[0].Target != "a.vhdx" {
		t.Fatalf("history after a restart: %+v", got)
	}
}
