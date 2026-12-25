//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func sweepFixture(t *testing.T, n int, base io.ReaderAt) (*vmCompositeSource, *vmFreeZeroReader, *replClusterSums) {
	t.Helper()
	size := int64(n * vmCopyChunkSize)
	z := &vmFreeZeroReader{Reader: base, Bitmap: make([]byte, n*128), ClusterSize: 4096, Clusters: size / 4096}
	sums := &replClusterSums{batch: true, Reader: z, ClusterSize: 4096, Clusters: z.Clusters, Path: filepath.Join(t.TempDir(), "current.sums")}
	src, err := newVMCompositeSource("sweep", base, size, []vmOverlay{{Start: 0, Length: size, Reader: sums}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return src, z, sums
}
func sweepShape(n int) *vmCopyState {
	return &vmCopyState{Source: "sweep", Version: vmCopyStateVersion, Size: int64(n * vmCopyChunkSize), ChunkSize: vmCopyChunkSize, Passes: 2, Hashes: make([]string, n)}
}
func TestP7SweepProof(t *testing.T) {
	const n = vmCopyChunkSize
	src, z, c := sweepFixture(t, 3, bytes.NewReader(nil))
	for _, i := range []int64{-n, 1, n / 2, 3 * n} {
		if vmSweepFree(src, i, n) {
			t.Fatal("accepted offset", i)
		}
	}
	if vmSweepFree(src, n, n-512) {
		t.Fatal("partial tail accepted")
	}
	for _, bit := range []int{1024, 1025, 1032, 1408, 2047} {
		z.Bitmap[bit>>3] = 1 << uint(bit&7)
		if vmSweepFree(src, n, n) {
			t.Fatal("allocated cluster", bit)
		}
		z.Bitmap[bit>>3] = 0
	}
	z.Bitmap[127] = 128
	z.Bitmap[256] = 1
	o := &src.overlays[0]
	old := *o
	o.Map = func(off int64) (int64, int64) { return off, n }
	if vmSweepFree(src, n, n) {
		t.Fatal("mapped volume")
	}
	*o = old
	o.Length = 2*n - 512
	if vmSweepFree(src, n, n) {
		t.Fatal("cross-volume read")
	}
	*o = old
	o.Start = 4096
	if vmSweepFree(src, n, n) {
		t.Fatal("partial allocation byte")
	}
	*o = old
	o.Reader = z
	if vmSweepFree(src, n, n) {
		t.Fatal("unknown overlay")
	}
	*o = old
	c.batch = false
	if vmSweepFree(src, n, n) {
		t.Fatal("ordinary copy opted in")
	}
	c.batch = true
	saved := z.Bitmap
	z.Bitmap = saved[:255]
	if vmSweepFree(src, n, n) {
		t.Fatal("truncated allocation map")
	}
	z.Bitmap = saved
	z.Clusters--
	if vmSweepFree(src, n, n) {
		t.Fatal("inconsistent cluster counts")
	}
	z.Clusters++
	if len(c.pending) != 0 || !vmSweepFree(src, n, n) || c.start != 1024 || len(c.pending) != 1024 {
		t.Fatal("proof missing")
	}
	ref, _, r := sweepFixture(t, 3, bytes.NewReader(nil))
	if m, e := ref.ReadAt(make([]byte, n), n); m != n || e != nil || !bytes.Equal(c.pending, r.pending) {
		t.Fatal("diagnostic sums changed", e)
	}
}

func TestP7SweepScope(t *testing.T) {
	s, _, _ := sweepFixture(t, 3, bytes.NewReader(nil))
	v := sweepShape(3)
	makeSink := func() *vmRemoteSink {
		return &vmRemoteSink{name: "disk-0", size: s.size, expected: v, session: "in-memory", Owner: "one", finalDevice: "reviewed", singleAttempt: true, retries: 1, measuredFinal: true, openChunk: vmCopyChunkSize}
	}
	opts := vmCopyOptions{Round: "round2", Verify: true, VerifyWritten: true}
	if !vmSweepEligible(s, makeSink(), v, opts) {
		t.Fatal("isolated full check not recognized")
	}
	for mode := 0; mode <= 17; mode++ {
		r, o, w := makeSink(), opts, *v
		r.expected = &w
		switch mode {
		case 0:
			r.Live = true
		case 1:
			r.Rescan = true
		case 2:
			r.measuredFinal = false
		case 3:
			r.retries = 2
		case 4:
			r.session = ""
		case 5:
			r.held = v
		case 6:
			o.Ranges = []vmCopyRange{}
		case 7:
			o.resume = &replPassWriter{}
		case 8:
			o.Verify = false
		case 9:
			o.ZeroOutside = true
		case 10:
			r.Forward = &vmReceiverForward{}
		case 11:
			w.ChunkSize /= 2
		case 12:
			r.finalDevice = ""
		case 13:
			w.Passes = 1
		case 14:
			r.name = "disk-1"
		case 15:
			w.Source = "other"
		case 16:
			r.expected = v
		case 17:
			w.Hashes = w.Hashes[:1]
		}
		if vmSweepEligible(s, r, &w, o) {
			t.Fatal("accepted unrelated mode", mode)
		}
	}
}

type sweepLogReader struct {
	mu     sync.Mutex
	seen   []int64
	stopAt int
	signal chan struct{}
}

func (r *sweepLogReader) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, off)
	if len(r.seen) == vmCopyReadAhead+1 && r.signal != nil {
		close(r.signal)
	}
	if len(r.seen) == r.stopAt {
		return len(p) - 1, io.EOF
	}
	p[len(p)-1] = byte(1 + off/vmCopyChunkSize)
	return len(p), nil
}
func TestP7SweepOrder(t *testing.T) {
	rd := &sweepLogReader{signal: make(chan struct{})}
	var stats vmSweepStats
	flow, stop := vmSweepChunks(context.Background(), rd, sweepShape(15), nil, &stats)
	defer stop()
	select {
	case <-rd.signal:
	case <-time.After(15 * time.Second):
		t.Fatal("not reading ahead")
	}
	rd.mu.Lock()
	n := len(rd.seen)
	rd.mu.Unlock()
	if n != vmCopyReadAhead+1 {
		t.Fatal("window", n)
	}
	count := 0
	for it := range flow {
		if it.err != nil || it.index != count || it.hash != vmOrderedHash(it.data) || it.data[len(it.data)-1] != byte(count+1) {
			t.Fatal("order or stale buffer", count, it.err)
		}
		it.release()
		count++
	}
	stop()
	if count != 15 || stats.Workers != 2 || stats.Free != 0 || stats.Read != 15 || len(rd.seen) != 15 {
		t.Fatal("read accounting", count, stats)
	}
	for i, v := range rd.seen {
		if v != int64(i)*vmCopyChunkSize {
			t.Fatal("unexpected read", v)
		}
	}
}
func TestP7SweepReadFailure(t *testing.T) {
	for _, source := range []bool{false, true} {
		rd := &sweepLogReader{stopAt: 3}
		var disk *vmCompositeSource
		if source {
			disk = &vmCompositeSource{base: rd, size: 8 * vmCopyChunkSize}
		}
		var stats vmSweepStats
		stream, stop := vmSweepChunks(context.Background(), rd, sweepShape(8), disk, &stats)
		count := 0
		for item := range stream {
			if item.index != count || count < 2 && item.err != nil || count == 2 && !errors.Is(item.err, io.ErrUnexpectedEOF) {
				t.Fatal("wrong failure", count, item.err)
			}
			count++
			item.release()
		}
		stop()
		if count != 3 || len(rd.seen) != 3 {
			t.Fatal("read repeated or continued", count)
		}
	}
}
func TestP7SweepCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rd := &sweepLogReader{signal: make(chan struct{})}
	stream, stop := vmSweepChunks(ctx, rd, sweepShape(64), nil, new(vmSweepStats))
	select {
	case <-rd.signal:
	case <-time.After(15 * time.Second):
		t.Fatal("no progress")
	}
	cancel()
	joined := make(chan struct{})
	go func() { stop(); close(joined) }()
	select {
	case <-joined:
	case <-time.After(15 * time.Second):
		t.Fatal("blocked on held buffers")
	}
	for item := range stream {
		item.release()
	}
	stop()
	if len(rd.seen) != vmCopyReadAhead+1 {
		t.Fatal("reader escaped stop")
	}
}

func TestP7SweepReceiver(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(strconv.FormatBool(bad), func(t *testing.T) { sweepReceiver(t, bad) })
	}
}
func sweepReceiver(t *testing.T, damage bool) {
	const m = vmCopyChunkSize
	size := 4*m + 512
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	old := bytes.Repeat([]byte{19}, size)
	for i := 3 * m; i < 4*m; i++ {
		old[i] = 0
	}
	d := &tripGuardedBlock{vmMemoryDevice: &vmMemoryDevice{data: make([]byte, size), id: "sweep"}, reads: map[int64]int{}}
	open := func() (vmBlockDevice, error) { d.closed = false; return d, nil }
	disk := vmReceiverDisk{Device: "unit", Name: "disk-0", Label: "test", Size: int64(size), SectorSize: 512, open: open, openForCheck: open}
	tmp := t.TempDir()
	cfg := vmReceiverConfig{Records: tmp, Disks: []vmReceiverDisk{disk}, LeavePE: func() error { return errors.New("no power request") }}
	r, err := startVMReceiverWith("127.0.0.1:0", cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	client := func(id string) *vmRemoteSink {
		s, e := newVMRemoteSink(ctx, "127.0.0.1:"+strconv.Itoa(r.Port()), r.Thumbprint(), r.Code(), "disk-0")
		if e != nil {
			t.Fatal(e)
		}
		s.singleAttempt = true
		s.retries = 1
		s.Owner = "one"
		s.finalDevice = id
		s.Compress = true
		return s
	}
	if _, err = vmCopyTo(ctx, &vmBytesSource{name: "sweep", data: old}, client(""), vmCopyOptions{Round: "one"}); err != nil {
		t.Fatal(err)
	}
	d.reads = map[int64]int{}
	if damage {
		d.data[3*m+13] = 89
	} // receiver corruption in a source-free, unchanged block
	writes := d.writes
	backing := append([]byte(nil), old...)
	backing[len(backing)-1]++
	src, z, c := sweepFixture(t, 4, bytes.NewReader(backing))
	src.size = int64(size)
	z.Bitmap[255] = 128 // last cluster of the second block remains allocated
	for i := 256; i < 384; i++ {
		z.Bitmap[i] = 255
	}
	want := append([]byte(nil), backing...)
	for i := 0; i < 2*m-4096; i++ {
		want[i] = 0
	}
	result, err := vmCopyTo(ctx, src, client("unit"), vmCopyOptions{Round: "two", Verify: true, VerifyWritten: true})
	c.flush()
	if d.writes-writes != 3 {
		t.Fatal("lost or repeated write", d.writes-writes)
	}
	if damage {
		if err == nil || result != nil {
			t.Fatal("corrupt target passed")
		}
		saved, e := loadVMRawRecord(vmRawRecordPath(tmp, d.Identity()))
		if e != nil || saved.Complete || saved.Verified {
			t.Fatal("failed comparison published", e)
		}
		return
	}
	if err != nil || !bytes.Equal(want, d.data) || !result.State.Verified || !result.State.Complete {
		t.Fatal("copy mismatch", err)
	}
	evidence := result.State.RawRead
	if evidence == nil || !evidence.Concurrent || evidence.Source == nil || evidence.Target == nil || evidence.Checked != 5 || evidence.Rechecked != 3 ||
		evidence.Source.Free != 2 || evidence.Source.Read != 3 || evidence.Target.Free != 0 || evidence.Target.Read != 5 ||
		result.Progress.Changed != 3 || result.Progress.BytesRead != int64(size) {
		t.Fatal("wrong comparison evidence", evidence)
	}
	for index, n := range []int{2, 2, 1, 1, 2} {
		if d.reads[int64(index)*m] != n {
			t.Fatal("wrong post-flush count", index, d.reads)
		}
	}
	saved, e := loadVMRawRecord(vmRawRecordPath(tmp, d.Identity()))
	if e != nil || !saved.Complete || !saved.Verified || saved.RawRead != nil {
		t.Fatal("measurements leaked into next pass", e)
	}
}

func TestP7SweepComparison(t *testing.T) {
	const n = 128
	start := time.Now()
	a, _, first := sweepFixture(t, n, bytes.NewReader(nil))
	shape := sweepShape(n)
	stream, closeOld := vmOrderedChunks(context.Background(), a, shape, vmCopySelected(shape, nil), 0)
	count := 0
	for item := range stream {
		if item.index != count || item.hash != vmCopyZeroHash || item.err != nil {
			t.Fatal("baseline hash", count, item.err)
		}
		item.release()
		count++
	}
	closeOld()
	first.flush()
	old := time.Since(start)
	if count != n || first.failed {
		t.Fatal("baseline completeness")
	}
	start = time.Now()
	b, _, second := sweepFixture(t, n, bytes.NewReader(nil))
	var stats vmSweepStats
	stream, closeNew := vmSweepChunks(context.Background(), b, shape, b, &stats)
	count = 0
	for item := range stream {
		if item.index != count || item.hash != vmCopyZeroHash || item.err != nil || len(item.data) != vmCopyChunkSize {
			t.Fatal("shortcut hash", count, item.err)
		}
		item.release()
		count++
	}
	closeNew()
	second.flush()
	current := time.Since(start)
	if count != n || stats.Read != 0 || stats.Free != n || second.failed {
		t.Fatal("shortcut completeness")
	}
	x, err := os.ReadFile(first.Path)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.ReadFile(second.Path)
	if err != nil || !bytes.Equal(x, y) || len(x) != n*1024 {
		t.Fatal("diagnostic bytes", err)
	}
	t.Logf("512 MiB zero view, identical source and cluster records. Original %v, new %v", old, current)
}
