//go:build windows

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
	"testing"
	"time"
)

type p7BadWrite struct {
	calls int
	err   error
}

func (w *p7BadWrite) Write(p []byte) (int, error) { w.calls++; return len(p) - 1, w.err }

type p7ReadCounter struct {
	b       []byte
	offsets []int64
	short   bool
	lastEOF bool
}

func (v *p7ReadCounter) ReadAt(out []byte, n int64) (int, error) {
	v.offsets = append(v.offsets, n)
	k := copy(out, v.b[n:])
	if v.short {
		return k - 1, io.EOF
	}
	if v.lastEOF && int(n)+k == len(v.b) {
		return k, io.EOF
	}
	return k, nil
}
func p7sha(data []byte) string { v := sha256.Sum256(data); return hex.EncodeToString(v[:]) }
func TestP7ZeroAndTail(t *testing.T) {
	for _, size := range []int{1, 7, 8, 31, 32767, 32768, 32769, (4 << 20) + 3} {
		p := make([]byte, size)
		if vmOrderedHash(p) != vmCopyZeroHash {
			t.Fatal(size)
		}
		for _, at := range []int{0, size / 2, size - 1} {
			p[at] = 1
			if vmOrderedHash(p) != p7sha(p) {
				t.Fatal(size, at)
			}
			p[at] = 0
		}
	}
}
func TestP7VerifyReadback(t *testing.T) {
	data := []byte("abcdefghijk")
	state := vmCopyState{Size: 11, ChunkSize: 4, Complete: true, Verified: true, Hashes: []string{p7sha(data[:4]), p7sha(data[4:8]), p7sha(data[8:])}}
	r := &p7ReadCounter{b: data, lastEOF: true}
	if err := vmVerifyCopy(context.Background(), r, &state); err != nil {
		t.Fatal(err)
	}
	if len(r.offsets) != 3 || r.offsets[0] != 0 || r.offsets[1] != 4 || r.offsets[2] != 8 {
		t.Fatal(r.offsets)
	}
	r.short = true
	if err := vmVerifyCopy(context.Background(), r, &state); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	r.short = false
	data[3]++
	data[10]++
	if vmVerifyCopy(context.Background(), r, &state) == nil || state.Complete || state.Verified || state.Hashes[0] != "" || state.Hashes[2] != "" || state.Hashes[1] != p7sha(data[4:8]) {
		t.Fatal(state)
	}
}
func TestP7SelectedOrder(t *testing.T) {
	r := &p7ReadCounter{b: []byte("0123456789ABCDE")}
	s := &vmCopyState{Size: 15, ChunkSize: 4, Hashes: make([]string, 4)}
	ch, stop := vmCopyReadChunks(context.Background(), r, s, []bool{true, false, true, true}, vmCopyOptions{Verify: true})
	defer stop()
	for _, n := range []int{0, 2, 3} {
		got := <-ch
		if got.index != n || got.err != nil || got.hash != p7sha(got.data) {
			t.Fatal(n, got)
		}
		got.release()
	}
	if _, ok := <-ch; ok {
		t.Fatal("extra read")
	}
	if len(r.offsets) != 3 || r.offsets[1] != 8 || r.offsets[2] != 12 {
		t.Fatal(r.offsets)
	}
}
func TestP7CancellationJoins(t *testing.T) {
	c, stop := context.WithCancel(context.Background())
	r := &p7ReadCounter{b: make([]byte, 1<<20)}
	s := &vmCopyState{Size: 1 << 20, ChunkSize: 1024, Hashes: make([]string, 1024)}
	ch, join := vmOrderedChunks(c, r, s, nil, 0)
	if _, ok := <-ch; !ok {
		t.Fatal("missing page")
	}
	stop()
	wait := make(chan struct{})
	go func() { join(); close(wait) }()
	select {
	case <-wait:
	case <-time.After(5 * time.Second):
		t.Fatal("reader left running")
	}
	if len(r.offsets) > 2 {
		t.Fatal("unbounded read", len(r.offsets))
	}
	if !errors.Is(vmVerifyCopy(c, r, s), context.Canceled) {
		t.Fatal("cancelled verification succeeded")
	}
}
func TestP7StreamFailureNoReplay(t *testing.T) {
	p := bytes.Repeat([]byte{0x91}, (4<<20)+53)
	for _, err := range []error{nil, io.ErrClosedPipe} {
		w := &p7BadWrite{err: err}
		_, e := tripStream(context.Background(), bytes.NewReader(p), int64(len(p)), w)
		if e == nil || w.calls != 1 {
			t.Fatal(e, w.calls)
		}
	}
	if _, e := tripStream(context.Background(), bytes.NewReader(p), int64(len(p)+1), nil); !errors.Is(e, io.ErrUnexpectedEOF) {
		t.Fatal(e)
	}
	c, cancel := context.WithCancel(context.Background())
	cancel()
	w := &p7BadWrite{}
	if _, e := tripStream(c, bytes.NewReader(p), int64(len(p)), w); !errors.Is(e, context.Canceled) || w.calls != 0 {
		t.Fatal(e)
	}
}
func TestP7FallbackLockAndReadback(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "A.bin"), filepath.Join(dir, "B.bin")
	p := bytes.Repeat([]byte{23, 42, 0}, (4<<20)+9)
	if err := os.WriteFile(a, p, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	digest, e := tripFallback(ctx, a, b)
	if e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(b, 0600)
	if digest != p7sha(p) {
		t.Fatal("digest")
	}
	// Also check write denial on a writable source so this covers the
	// Windows share lock independently of the read-only attribute.
	f, e := tripReadDisk(a, false)
	if e != nil {
		t.Fatal(e)
	}
	defer f.file.Close()
	if w, e := os.OpenFile(a, os.O_WRONLY, 0); e == nil {
		w.Close()
		t.Fatal("write open succeeded")
	}
	if e = tripRequireDisk(ctx, b, digest, func(context.Context) error { return io.ErrClosedPipe }); !errors.Is(e, io.ErrClosedPipe) {
		t.Fatal(e)
	}
	if e = tripRequireDisk(ctx, b, digest, nil); e != nil {
		t.Fatal(e)
	}
	if e = tripRequireDisk(ctx, b, p7sha(nil), nil); e == nil {
		t.Fatal("accepted other file")
	}
	copy, e := os.ReadFile(b)
	if e != nil || !bytes.Equal(p, copy) {
		t.Fatal(e)
	}
	if e = os.Chmod(b, 0600); e != nil {
		t.Fatal(e)
	}
	if tripRequireDisk(ctx, b, digest, nil) == nil {
		t.Fatal("writable fallback accepted")
	}
	p[len(p)-1]++
	if e = os.WriteFile(b, p, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(b, 0400); e != nil {
		t.Fatal(e)
	}
	if tripRequireDisk(ctx, b, digest, nil) == nil {
		t.Fatal("corrupted final byte accepted")
	}
	if _, e = tripFallback(ctx, a, b); e == nil {
		t.Fatal("reused path")
	}
}
