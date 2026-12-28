package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestTargetRescanRejectsInvalidRecords(t *testing.T) {
	d := &vmRescanTestDisk{vmMemoryDevice: &vmMemoryDevice{data: make([]byte, 4096)}, failAt: -1}
	for _, shape := range []*vmCopyState{
		nil,
		{ChunkSize: 512},
		{Size: 512, ChunkSize: 0},
		{Size: 513, ChunkSize: 512, Hashes: []string{"old"}},
		{Size: 512, ChunkSize: 512, Hashes: []string{"old", "extra"}},
		{Size: 512, ChunkSize: 1 << 40, Hashes: []string{"old"}},
	} {
		if vmRescanHashes(context.Background(), d, shape, nil) == nil || len(d.reads) > 0 {
			t.Fatal("an invalid record reached the disk")
		}
	}
	if _, err := vmDeviceIsBlank(&vmMemoryDevice{}); err == nil {
		t.Fatal("accepted an unknown size as blank")
	}
}

// The tail of a truncated allocated block must never become zero padding
// in a live update or in a saved recovery point.
func TestTargetRescanTruncatedVHDX(t *testing.T) {
	const chunk = 1 << 20
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "partial.vhdx")
	data := bytes.Repeat([]byte{5}, 2*chunk)
	if _, err := vmCopyDisk(ctx, &vmBytesSource{name: "test", data: data}, path, vmCopyOptions{ChunkSize: chunk, Verify: true}); err != nil {
		t.Fatal(err)
	}
	s := &vmLocalSink{target: path, points: &vmPointOptions{Policy: vmPointPolicy{Keep: 2}}}
	if _, _, err := s.Open("test", int64(len(data)), chunk); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	offset := s.disk.blockOffset(chunk / s.disk.blockSize)
	if offset == 0 {
		t.Fatal("missing allocated block")
	}
	end := offset + chunk%s.disk.blockSize + chunk - 1
	if err := s.disk.file.Truncate(end); err != nil {
		t.Fatal(err)
	}
	before := vmCopyStateClone(s.state)
	if _, n, err := s.WriteRanges([]vmLiveRange{{Offset: chunk, Data: []byte{9}}}); !errors.Is(err, io.ErrUnexpectedEOF) || n != 0 {
		t.Fatalf("read before live write: %d bytes, %v", n, err)
	}
	if err := s.keepOriginal(1, chunk, chunk, vmCopyZeroHash); !errors.Is(err, io.ErrUnexpectedEOF) || s.journal == nil || len(s.journal.records) != 0 {
		t.Fatalf("recovery copy of truncated block: %v", err)
	}
	if err := s.Rescan(ctx, nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("rescan of truncated block: %v", err)
	}
	stat, err := os.Stat(path)
	if err != nil || stat.Size() != end || !reflect.DeepEqual(s.state.Hashes, before.Hashes) || s.state.Proof != nil || s.proof != nil {
		t.Fatal("failed comparison changed the disk or its hashes, or kept a stale proof")
	}
}

type vmRescanBusyDisk struct {
	*vmMemoryDevice
	entered chan struct{}
	resume  chan struct{}
	short   bool
	closes  int
}

func (d *vmRescanBusyDisk) ReadAt(b []byte, off int64) (int, error) {
	if off == 0 {
		close(d.entered)
		<-d.resume
		if d.short {
			return 0, io.EOF
		}
	}
	return d.vmMemoryDevice.ReadAt(b, off)
}

func (d *vmRescanBusyDisk) Close() error {
	d.closes++
	return d.vmMemoryDevice.Close()
}

// Exercise the receiver handlers in memory, without a listener or a real
// disk. Hold the read open until polling and conflicting requests finish.
func TestTargetRescanOwnsDiskUntilItEnds(t *testing.T) {
	for _, end := range []string{"success", "failure", "shutdown"} {
		t.Run(end, func(t *testing.T) {
			d := &vmRescanBusyDisk{
				vmMemoryDevice: &vmMemoryDevice{data: make([]byte, 8192), id: "memory"},
				entered:        make(chan struct{}),
				resume:         make(chan struct{}),
				short:          end == "failure",
			}
			defer func() {
				select {
				case <-d.resume:
				default:
					close(d.resume)
				}
			}()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			r := &vmReceiver{
				stopping: ctx, stopAll: stop, records: t.TempDir(), log: func(string) {}, server: &http.Server{},
				disks:    map[string]vmReceiverDisk{"disk-0": {open: func() (vmBlockDevice, error) { return d, nil }}},
				sessions: map[string]*vmReceiverSession{}, names: map[string]string{},
			}
			old := vmCopyState{Version: vmCopyStateVersion, Size: d.Size(), ChunkSize: 4096, Source: "source", Hashes: []string{"a", "b"}, Passes: 1, Complete: true}
			path := vmRawRecordPath(r.records, d.Identity())
			if err := saveVMRawRecord(path, &vmRawRecord{vmCopyState: old, Device: d.Identity()}); err != nil {
				t.Fatal(err)
			}
			open, _ := json.Marshal(vmReceiverOpen{Name: "disk-0", Source: "source", Size: d.Size(), ChunkSize: 4096, Rescan: true})
			out := httptest.NewRecorder()
			r.open(out, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(open)))
			var opened vmReceiverOpened
			if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &opened) != nil || opened.Session == "" {
				t.Fatalf("open: %s", out.Body)
			}
			if opened.State == nil || opened.State.Complete || opened.State.Proof != nil || !reflect.DeepEqual(opened.State.Hashes, []string{"", ""}) {
				t.Fatal("the open response exposed the old comparison")
			}
			s := r.session(opened.Session)
			wait := func(c <-chan struct{}) {
				t.Helper()
				select {
				case <-c:
				case <-time.After(5 * time.Second):
					t.Fatal("receiver timed out")
				}
			}
			wait(d.entered)
			url := "/?session=" + opened.Session
			poll := func(busy bool) {
				t.Helper()
				w := httptest.NewRecorder()
				r.rescan(w, httptest.NewRequest(http.MethodGet, url, nil))
				var result struct {
					Rescanning bool
					State      *vmCopyState
					Total      int
					Error      string
				}
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Total != 2 || result.Rescanning != busy ||
					(result.State != nil) != (!busy && end == "success") || (result.Error != "") != (!busy && end == "failure") {
					t.Fatalf("unexpected rescan state: %s", w.Body)
				}
			}
			send := func(action string, expected int) {
				t.Helper()
				w := httptest.NewRecorder()
				buf, _ := json.Marshal(vmReceiverFinish{Session: opened.Session, State: &old})
				switch action {
				case "chunk":
					r.chunk(w, httptest.NewRequest(http.MethodPut, url+"&index=0&hash=zero", nil))
				case "ranges":
					r.ranges(w, httptest.NewRequest(http.MethodPut, url, nil))
				default:
					r.lifecycle(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(buf)), action)
				}
				if w.Code != expected {
					t.Fatalf("%s gave %d: %s", action, w.Code, w.Body)
				}
			}
			block := func() {
				for _, name := range []string{"chunk", "ranges", "checkpoint", "finish"} {
					send(name, http.StatusConflict)
				}
			}
			poll(true)
			block()
			send("close", http.StatusConflict)
			if transfers := r.Transfers(); len(transfers) != 1 || transfers[0].Covered != 0 {
				t.Fatal("counted old hashes during a compare")
			}
			if end == "shutdown" {
				if err := r.Stop(); err != nil || d.closed {
					t.Fatalf("shutdown closed a busy disk: %v", err)
				}
			}
			close(d.resume)
			wait(s.rescanEnded)
			if end != "shutdown" {
				poll(false)
				if end == "failure" {
					block()
				}
				send("close", http.StatusOK)
			}
			record, err := loadVMRawRecord(path)
			want := old.Hashes
			if end == "success" {
				want = []string{vmCopyZeroHash, vmCopyZeroHash}
			}
			if err != nil || !reflect.DeepEqual(record.Hashes, want) || record.Complete || d.writes != 0 || d.closes != 1 ||
				(record.Writer == vmReceiverComparing) != (end != "success") {
				t.Fatalf("saved a mixed record or released the disk incorrectly: %v, %v", record, err)
			}
			if end != "success" {
				// A new receiver has only the saved record. It must refuse
				// an ordinary open, even when the old hashes look complete.
				reopened := &vmMemoryDevice{data: d.data, id: d.id}
				next := &vmReceiver{
					stopping: context.Background(), records: r.records, log: func(string) {},
					disks:    map[string]vmReceiverDisk{"disk-0": {open: func() (vmBlockDevice, error) { return reopened, nil }}},
					sessions: map[string]*vmReceiverSession{}, names: map[string]string{},
				}
				msg, _ := json.Marshal(vmReceiverOpen{Name: "disk-0", Source: old.Source, Size: old.Size, ChunkSize: old.ChunkSize})
				w := httptest.NewRecorder()
				next.open(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(msg)))
				if w.Code != http.StatusConflict || !reopened.closed || reopened.writes != 0 || next.Busy("disk-0") {
					t.Fatalf("reopened without a complete comparison: %d", w.Code)
				}
			}
		})
	}
}

// A stopped compare is not equivalent to a copy that was simply paused.
// A fresh comparison with no named owner must also clear the marker.
func TestTargetRescanRestartRequiresComparison(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "copy.vhdx")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const chunk = 1 << 20
	result, err := vmCopyDisk(ctx, &vmBytesSource{name: "test", data: make([]byte, chunk)}, path, vmCopyOptions{ChunkSize: chunk, Verify: true})
	if err != nil {
		t.Fatal(err)
	}
	st := result.State
	st.Writer = vmReceiverComparing
	st.Complete = false
	if st.Passes == 0 || vmReceiverTrustsRecord(st.Updated, &st, vmReceiverComparing) {
		t.Fatal("an incomplete comparison must not be trusted")
	}
	if err = saveVMCopyState(&st); err != nil {
		t.Fatal(err)
	}
	r := &vmReceiver{
		stopping: ctx, folder: root, log: func(string) {},
		sessions: map[string]*vmReceiverSession{}, names: map[string]string{},
	}
	open := func(owner string, compare bool, status int) string {
		t.Helper()
		msg, _ := json.Marshal(vmReceiverOpen{Name: "copy.vhdx", Source: "test", Size: chunk, ChunkSize: chunk, Owner: owner, Rescan: compare})
		w := httptest.NewRecorder()
		r.open(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(msg)))
		var result vmReceiverOpened
		if w.Code != status || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatalf("open returned %d: %s", w.Code, w.Body)
		}
		return result.Session
	}
	open(vmReceiverComparing, true, http.StatusBadRequest)
	open("sender", false, http.StatusConflict)
	if r.Busy("copy.vhdx") {
		t.Fatal("failed open leaked a reservation")
	}
	id := open("", true, http.StatusOK)
	s := r.session(id)
	if s == nil || s.rescanEnded == nil {
		t.Fatal("the receiver skipped the fresh comparison")
	}
	select {
	case <-s.rescanEnded:
	case <-time.After(5 * time.Second):
		t.Fatal("receiver timed out")
	}
	msg, _ := json.Marshal(vmReceiverFinish{Session: id})
	w := httptest.NewRecorder()
	r.lifecycle(w, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(msg)), "close")
	got, err := loadVMCopyState(path)
	if err != nil || w.Code != http.StatusOK || got.Writer != "" || got.Proof != nil || got.Hashes[0] != vmCopyZeroHash || !s.rescanned {
		t.Fatalf("record after fresh compare: %v, %v", got, err)
	}
}
