package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"time"
)

// Read the requested bytes once. A short read must never turn the rest
// of an old buffer into evidence about this disk.
func vmReadTargetAt(disk io.ReaderAt, p []byte, offset int64) error {
	n, err := disk.ReadAt(p, offset)
	if err != nil && err != io.EOF {
		return err
	}
	if n != len(p) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// One ordered reader per disk. It can fill the next buffer while one
// checksum is running. The caller alone updates the record and submits
// writes. It returns each buffer to the reader only after the write.
func vmOrderedChunks(ctx context.Context, src io.ReaderAt, state *vmCopyState, selected []bool, delay time.Duration) (<-chan vmCopyChunk, func()) {
	readCtx, cancel := context.WithCancel(ctx)
	// A nil selection is a complete destination readback, with no retries.
	// Source passes have an explicit selection, including full-source reads.
	buffers := vmCopyReadAhead + 1
	if selected == nil {
		buffers = 2
		if state.ChunkSize > vmCopyChunkSize {
			buffers = 1
		}
	}
	free := make(chan []byte, buffers)
	for i := 0; i < buffers; i++ {
		free <- make([]byte, state.ChunkSize)
	}
	raw := make(chan vmCopyChunk, 1)
	out := make(chan vmCopyChunk, buffers-1)
	readerDone := make(chan struct{})
	checked := make(chan struct{})
	go func() {
		defer close(readerDone)
		defer close(raw)
		for index := range state.Hashes {
			if selected != nil && !selected[index] {
				continue
			}
			var buf []byte
			select {
			case <-readCtx.Done():
				return
			case buf = <-free:
			}
			if readCtx.Err() != nil {
				return
			}
			piece := buf[:vmChunkLength(state, index)]
			offset := int64(index) * state.ChunkSize
			item := vmCopyChunk{index: index, data: piece, release: func() { free <- buf }}
			if selected == nil {
				if err := vmReadTargetAt(src, piece, offset); err != nil {
					item.err = fmt.Errorf("checking the copy at %s: %w", vmFormatBytes(offset), err)
				}
			} else if err := vmReadFull(readCtx, src, piece, offset, delay); err != nil {
				item.err = fmt.Errorf("reading the source at %s: %w", vmFormatBytes(offset), err)
			}
			select {
			case <-readCtx.Done():
				return
			case raw <- item:
			}
			if item.err != nil {
				return
			}
		}
	}()
	go func() {
		defer close(checked)
		defer close(out)
		for item := range raw {
			if readCtx.Err() != nil {
				return
			}
			if item.err == nil {
				item.hash = vmOrderedHash(item.data)
			}
			select {
			case <-readCtx.Done():
				return
			case out <- item:
			}
		}
	}()
	return out, func() { cancel(); <-readerDone; <-checked }
}

// Reuse a cache-sized zero page. Compare the entire extent, including a
// partial tail. Nonzero data retains the normal SHA-256 record format.
var vmEmptyPage [32768]byte

func vmOrderedHash(chunk []byte) string {
	for left := chunk; len(left) > 0; {
		n := len(vmEmptyPage)
		if n > len(left) {
			n = len(left)
		}
		if !bytes.Equal(left[:n], vmEmptyPage[:n]) {
			sum := sha256.Sum256(chunk)
			return hex.EncodeToString(sum[:])
		}
		left = left[n:]
	}
	return vmCopyZeroHash
}
