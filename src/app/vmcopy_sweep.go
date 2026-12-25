package main

// The isolated cutover reads one stable shadow view and one exclusively
// guarded receiver. Do not carry a result, a bitmap or a buffer to another
// pass. Eligibility is checked only after this receiver has opened the disk.

import (
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"sync"
	"time"
)

type vmSweepStats struct {
	Free        int     `json:"free"`
	Read        int     `json:"read"`
	Workers     int     `json:"workers"`
	ReadSeconds float64 `json:"readSeconds"`
	WaitSeconds float64 `json:"waitSeconds"`
}

func vmSweepEligible(src vmCopySource, dst vmCopySink, state *vmCopyState, opt vmCopyOptions) bool {
	disk, ok := src.(*vmCompositeSource)
	r, isRemote := dst.(*vmRemoteSink)
	return state != nil && ok && disk != nil && isRemote && r != nil &&
		r.name == "disk-0" && r.expected == state && r.size == disk.size && r.openChunk == vmCopyChunkSize && r.singleAttempt && r.retries == 1 && r.measuredFinal && r.finalDevice != "" && r.Owner != "" && r.session != "" &&
		!r.Live && !r.Rescan && !r.Fixed && r.Forward == nil && r.held == nil &&
		opt.Verify && opt.VerifyWritten && opt.resume == nil && opt.Ranges == nil && !opt.ZeroOutside && opt.Round != "" &&
		state.Passes >= 2 && state.Size > 0 && state.Version == vmCopyStateVersion && state.Size == disk.size && state.Source == disk.Describe() &&
		state.ChunkSize == vmCopyChunkSize && int64(len(state.Hashes)) == (disk.size+vmCopyChunkSize-1)/vmCopyChunkSize
}

// A free cluster in vmFreeZeroReader is defined to contain zeros. Prove a
// *whole* aligned chunk using that same bitmap on this pass. No proof for
// mapped, partial, mixed, unaligned, raw, or out-of-volume reads. No earlier
// copy record, journal, range hint or file length can establish emptiness.
func vmSweepFree(disk *vmCompositeSource, offset int64, length int) bool {
	const cluster = 4096
	const count = vmCopyChunkSize / cluster
	if disk == nil || length != vmCopyChunkSize || offset < 0 || offset%vmCopyChunkSize != 0 || offset > disk.size-vmCopyChunkSize {
		return false
	}
	for i := range disk.overlays {
		o := &disk.overlays[i]
		if offset < o.Start {
			return false
		}
		delta := offset - o.Start
		if delta >= o.Length {
			continue
		}
		if o.Map != nil || o.VolumeLength != 0 || o.Length < vmCopyChunkSize || delta > o.Length-vmCopyChunkSize || delta%(8*cluster) != 0 {
			return false
		}
		c, ok := o.Reader.(*replClusterSums)
		if !ok || c == nil || !c.batch || c.ClusterSize != cluster {
			return false
		}
		z, ok := c.Reader.(*vmFreeZeroReader)
		if !ok || z == nil || z.Reader == nil || z.ClusterSize != cluster || z.Clusters != c.Clusters ||
			z.Clusters < count || z.Clusters > o.Length/cluster || (z.Clusters+7)/8 > int64(len(z.Bitmap)) {
			return false
		}
		first := delta / cluster
		if first > z.Clusters-count {
			return false
		}
		page := z.Bitmap[first/8 : (first+count)/8]
		if !bytes.Equal(page, vmEmptyPage[:count/8]) {
			return false
		}
		// Preserve the diagnostic sums, in source read order, without walking
		// four MiB of zeros per chunk. keep copies the bytes into its batch.
		c.keep(first, vmSweepEmptySums[:])
		return true
	}
	return false
}

var vmSweepEmptySums = func() [vmCopyChunkSize / 4096]byte {
	var out [vmCopyChunkSize / 4096]byte
	sum := byte(crc32.Checksum(vmEmptyPage[:4096], replSumTable)%255) + 1
	for i := range out {
		out[i] = sum
	}
	return out
}()

func vmSweepSource(ctx context.Context, src vmCopySource, dst vmCopySink, state *vmCopyState, selected []bool, opt vmCopyOptions) (<-chan vmCopyChunk, func(), *vmSweepStats) {
	if vmSweepEligible(src, dst, state, opt) && len(selected) == len(state.Hashes) {
		full := true
		for _, take := range selected {
			if !take {
				full = false
				break
			}
		}
		if full {
			stats := new(vmSweepStats)
			stream, stop := vmSweepChunks(ctx, src, state, src.(*vmCompositeSource), stats)
			return stream, stop, stats
		}
	}
	stream, stop := vmCopyReadChunks(ctx, src, state, selected, opt)
	return stream, stop, nil
}

func vmSweepTarget(ctx context.Context, disk io.ReaderAt, state *vmCopyState, v *vmRawReview) (<-chan vmCopyChunk, func()) {
	if state.ChunkSize == vmCopyChunkSize {
		if g, ok := disk.(vmGuardedRead); ok && g.guardedRead() {
			v.scanStats = new(vmSweepStats)
			return vmSweepChunks(ctx, disk, state, nil, v.scanStats)
		}
	}
	return vmOrderedChunks(ctx, disk, state, nil, 0)
}

// A single ordered reader feeds two checksum workers. Each buffer has
// exactly one owner. The original copy loop alone issues writes, updates
// hashes and checkpoints. The receiver always reads every block, even a
// source-proven zero. Its existing post-flush dirty check is unchanged.
type vmSweepSlot struct {
	buf   []byte
	item  vmCopyChunk
	ready chan struct{}
}

func vmSweepChunks(parent context.Context, disk io.ReaderAt, state *vmCopyState, source *vmCompositeSource, stats *vmSweepStats) (<-chan vmCopyChunk, func()) {
	ctx, cancel := context.WithCancel(parent)
	const capacity = vmCopyReadAhead + 1
	free := make(chan *vmSweepSlot, capacity)
	work := make(chan *vmSweepSlot, capacity)
	order := make(chan *vmSweepSlot, capacity)
	out := make(chan vmCopyChunk, capacity-1)
	for n := 0; n < capacity; n++ {
		slot := &vmSweepSlot{buf: make([]byte, state.ChunkSize), ready: make(chan struct{}, 1)}
		slot.item.release = func() { free <- slot }
		free <- slot
	}
	const workers = 2
	stats.Workers = workers
	var all sync.WaitGroup
	all.Add(workers + 2)
	for i := 0; i < workers; i++ {
		go func() {
			defer all.Done()
			for s := range work {
				if ctx.Err() != nil {
					return
				}
				if s.item.err == nil && s.item.hash == "" {
					s.item.hash = vmOrderedHash(s.item.data)
				}
				s.ready <- struct{}{}
			}
		}()
	}
	go func() {
		defer all.Done()
		defer close(order)
		defer close(work)
		var zeros []byte
		for i := range state.Hashes {
			var s *vmSweepSlot
			started := time.Now()
			select {
			case <-ctx.Done():
				return
			case s = <-free:
			}
			if ctx.Err() != nil {
				return
			}
			stats.WaitSeconds += time.Since(started).Seconds()
			off := int64(i) * state.ChunkSize
			buf := s.buf[:vmChunkLength(state, i)]
			item := vmCopyChunk{index: i, data: buf, release: s.item.release}
			began := time.Now()
			if source == nil {
				n, e := disk.ReadAt(buf, off)
				if n != len(buf) && (e == nil || e == io.EOF) {
					e = io.ErrUnexpectedEOF
				}
				if e != nil && !(e == io.EOF && n == len(buf)) {
					item.err = fmt.Errorf("checking the copy at %s: %w", vmFormatBytes(off), e)
				}
				stats.Read++
			} else if vmSweepFree(source, off, len(buf)) {
				if zeros == nil {
					zeros = make([]byte, state.ChunkSize)
				}
				item.data = zeros
				item.hash = vmCopyZeroHash
				stats.Free++
			} else {
				n, e := source.ReadAt(buf, off)
				if n != len(buf) && (e == nil || e == io.EOF) {
					e = io.ErrUnexpectedEOF
				}
				if e != nil && !(e == io.EOF && n == len(buf)) {
					item.err = fmt.Errorf("reading the source at %s: %w", vmFormatBytes(off), e)
				}
				stats.Read++
			}
			stats.ReadSeconds += time.Since(began).Seconds()
			if ctx.Err() != nil {
				return
			}
			s.item = item
			select {
			case <-ctx.Done():
				return
			case work <- s:
			}
			select {
			case <-ctx.Done():
				return
			case order <- s:
			}
			if item.err != nil {
				return
			}
		}
	}()
	go func() {
		defer all.Done()
		defer close(out)
		for s := range order {
			select {
			case <-ctx.Done():
				return
			case <-s.ready:
			}
			if ctx.Err() != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case out <- s.item:
			}
		}
	}()
	return out, func() { cancel(); all.Wait() }
}
