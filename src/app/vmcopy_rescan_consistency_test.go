package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Never touch a real disk. A short read can leave a byte from a previous
// chunk in the buffer, making two different chunks look identical.
type vmRescanTestDisk struct {
	*vmMemoryDevice
	failAt int64
	short  bool
	err    error
	reads  []int64
}

func (d *vmRescanTestDisk) ReadAt(buf []byte, off int64) (int, error) {
	d.reads = append(d.reads, off)
	if off != d.failAt {
		return d.vmMemoryDevice.ReadAt(buf, off)
	}
	if d.short {
		buf = buf[:len(buf)-1]
	}
	return copy(buf, d.data[off:]), d.err
}

func TestTargetRescanRejectsIncompleteReads(t *testing.T) {
	const chunk = 4096
	failure := errors.New("device read failed")
	for _, tc := range []struct {
		name      string
		off       int64
		short     bool
		err, want error
	}{
		{"first", 0, true, io.EOF, io.ErrUnexpectedEOF},
		{"stale-byte", chunk, true, io.EOF, io.ErrUnexpectedEOF},
		{"missing-error", chunk, true, nil, io.ErrUnexpectedEOF},
		{"partial-tail", 2 * chunk, true, io.EOF, io.ErrUnexpectedEOF},
		{"device-error", chunk, true, failure, failure},
		{"error-with-all-bytes", chunk, false, failure, failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Repeat([]byte{7}, 2*chunk+97)
			data[2*chunk-1] = 8
			d := &vmRescanTestDisk{vmMemoryDevice: &vmMemoryDevice{data: data}, failAt: tc.off, short: tc.short, err: tc.err}
			state := &vmCopyState{Size: int64(len(data)), ChunkSize: chunk, Hashes: []string{"old", "", "last"}, ChangeID: "previous", Complete: true, Verified: true}
			before := vmCopyStateClone(state)
			err := vmRescanHashes(context.Background(), d, state, nil)
			if !errors.Is(err, tc.want) {
				t.Errorf("got %v, want %v", err, tc.want)
			}
			if !reflect.DeepEqual(state, before) {
				t.Error("a failed rescan changed the record")
			}
			if len(d.reads) != int(tc.off/chunk)+1 || d.reads[len(d.reads)-1] != tc.off || d.writes != 0 {
				t.Fatalf("read past the failure, retried or wrote data: %v, %d writes", d.reads, d.writes)
			}
		})
	}
}

func TestTargetRescanCanceledAtProgress(t *testing.T) {
	for _, stop := range []int{0, 1, 65, 66} {
		ctx, cancel := context.WithCancel(context.Background())
		data := bytes.Repeat([]byte{1}, 66*512)
		d := &vmRescanTestDisk{vmMemoryDevice: &vmMemoryDevice{data: data}, failAt: -1}
		state := &vmCopyState{Size: int64(len(data)), ChunkSize: 512, Hashes: make([]string, 66), ChangeID: "original", Complete: true, Verified: true}
		before := vmCopyStateClone(state)
		if stop == 0 {
			cancel()
		}
		err := vmRescanHashes(ctx, d, state, func(done, total int) {
			if done == stop {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(state, before) || stop == 0 && len(d.reads) != 0 {
			t.Errorf("cancellation at %d left a changed record or returned %v", stop, err)
		}
	}
}

func TestTargetRescanChecksTailAndCommitsOnce(t *testing.T) {
	const chunk = 4096
	data := make([]byte, 65*chunk+17)
	data[chunk-1], data[len(data)-1] = 5, 8
	d := &vmRescanTestDisk{vmMemoryDevice: &vmMemoryDevice{data: data}, failAt: 65 * chunk, err: io.EOF}
	s := &vmCopyState{Size: int64(len(data)), ChunkSize: chunk, Hashes: make([]string, 66), ChangeID: "old", Complete: true, Verified: true, Round: "keep", Writer: "sender", Passes: 2}
	before := vmCopyStateClone(s)
	var steps []int
	early := false
	err := vmRescanHashes(context.Background(), d, s, func(done, total int) {
		steps = append(steps, done)
		early = early || total != 66 || !reflect.DeepEqual(s, before)
	})
	if err != nil || early || !reflect.DeepEqual(steps, []int{1, 65, 66}) || len(d.reads) != 66 || d.writes != 0 {
		t.Fatalf("rescan %v, early changes %v, progress %v, reads %d, writes %d", err, early, steps, len(d.reads), d.writes)
	}
	if s.ChangeID != "" || s.Complete || s.Verified || s.Round != "keep" || s.Writer != "sender" || s.Passes != 2 {
		t.Fatal("wrong record after rescan")
	}
	for i, hash := range s.Hashes {
		want := vmCopyZeroHash
		if i == 0 || i == 65 {
			end := (i + 1) * chunk
			if end > len(data) {
				end = len(data)
			}
			sum := sha256.Sum256(data[i*chunk : end])
			want = hex.EncodeToString(sum[:])
		}
		if hash != want || d.reads[i] != int64(i*chunk) {
			t.Fatalf("chunk %d has an unexpected offset or digest", i)
		}
	}
}

func TestTargetRescanDoesNotSaveAPartialRecordOnClose(t *testing.T) {
	const chunk = 4096
	d := &vmRescanTestDisk{vmMemoryDevice: &vmMemoryDevice{id: "synthetic", data: make([]byte, 3*chunk)}, failAt: chunk, short: true, err: io.EOF}
	s := newVMRawSink(d, t.TempDir(), false)
	s.path = vmRawRecordPath(s.records, d.Identity())
	s.record = &vmRawRecord{Device: d.Identity(), vmCopyState: vmCopyState{Version: vmCopyStateVersion, Size: d.Size(), ChunkSize: chunk, Hashes: []string{"a", "b", "c"}, ChangeID: "old"}}
	before := vmCopyStateClone(s.State())
	if err := saveVMRawRecord(s.path, s.record); err != nil {
		t.Fatal(err)
	}
	if err := s.Rescan(context.Background(), nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("rescan accepted incomplete data: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := loadVMRawRecord(s.path)
	if err != nil || !reflect.DeepEqual(got.Hashes, before.Hashes) || got.ChangeID != before.ChangeID || got.Verified || got.Complete || d.writes != 0 {
		t.Fatalf("invalid record after close: %v, %v", got, err)
	}
}

func TestTargetRescanRequiresCompleteBlankDiskProbes(t *testing.T) {
	for _, at := range []int64{0, 2 * vmRawProbeBytes} {
		for _, readErr := range []error{nil, io.EOF} {
			data := make([]byte, 3*vmRawProbeBytes)
			data[at+vmRawProbeBytes-1] = 9 // only the missing byte shows the disk is occupied
			d := &vmRescanTestDisk{vmMemoryDevice: &vmMemoryDevice{id: "synthetic", data: data}, failAt: at, short: true, err: readErr}
			s := newVMRawSink(d, t.TempDir(), false)
			_, _, err := s.Open("test", d.Size(), 4096)
			if !errors.Is(err, io.ErrUnexpectedEOF) || s.record != nil || d.writes != 0 {
				t.Errorf("incomplete probe at %d accepted: %v, %d writes", at, err, d.writes)
			}
			if _, err := os.Stat(vmRawRecordPath(s.records, d.Identity())); !os.IsNotExist(err) {
				t.Errorf("incomplete probe created a record: %v", err)
			}
		}
	}
}

func TestTargetRescanDiscardsThePriorReadbackProof(t *testing.T) {
	const chunk = 1 << 20
	ctx := context.Background()
	s := &vmLocalSink{target: filepath.Join(t.TempDir(), "test.vhdx")}
	data := bytes.Repeat([]byte{3}, 2*chunk)
	_, err := vmCopyTo(ctx, &vmBytesSource{name: "test", data: data}, s, vmCopyOptions{ChunkSize: chunk, Verify: true})
	if err != nil {
		t.Fatal(err)
	}
	s = &vmLocalSink{target: s.target}
	if _, _, err = s.Open("test", int64(len(data)), chunk); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.proof == nil {
		t.Fatal("expected a prior readback proof")
	}
	if err = s.Rescan(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if s.proof != nil || s.state.Proof != nil {
		t.Error("a rescan retained a prior readback proof")
	}
	got, err := s.Finish(vmWithProof(ctx), vmCopyStateClone(s.state), true)
	if err != nil || got.Proof == nil || got.Proof.Checked != len(got.Hashes) {
		t.Fatalf("expected a fresh full check after rescan: %v, %v", got, err)
	}
}
