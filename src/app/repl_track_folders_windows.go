//go:build windows

package main

import (
	"context"
	"fmt"
	"sync"

	"golang.org/x/sys/windows"
)

const (
	replFolderReaders = 8
	replFolderBatch   = 1 << 20  // the most read at once
	replFolderGap     = 64 << 10 // read through a gap this small
)

// replReadFolders reads and hashes every folder list of a shadow copy. They
// are small and lie all over the volume, so several readers share the work,
// each with a handle of its own (Windows runs one read at a time on one).
func replReadFolders(ctx context.Context, device string, clusterSize int64, runs []replRun) ([]replFolderSum, error) {
	pieces := replFolderPieces(runs)
	sums := make([]replFolderSum, len(pieces))
	batches := make(chan [2]int)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wait sync.WaitGroup
	var once sync.Once
	var failure error
	fail := func(err error) { once.Do(func() { failure = err; cancel() }) }
	for i := 0; i < replFolderReaders; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			volume, err := replOpenVolume(device)
			if err != nil {
				fail(err)
				return
			}
			defer windows.CloseHandle(volume)
			buffer := []byte{}
			for batch := range batches {
				list := pieces[batch[0]:batch[1]]
				start, end := list[0].Start, int64(0)
				for _, piece := range list {
					if piece.Start+piece.Count > end {
						end = piece.Start + piece.Count
					}
				}
				size := (end - start) * clusterSize
				if int64(len(buffer)) < size {
					buffer = make([]byte, size)
				}
				at := start * clusterSize
				var read uint32
				overlapped := windows.Overlapped{Offset: uint32(at), OffsetHigh: uint32(at >> 32)}
				if err := windows.ReadFile(volume, buffer[:size], &read, &overlapped); err != nil || int64(read) != size {
					fail(fmt.Errorf("reading folder lists at cluster %d: %d of %d bytes, %v", start, read, size, err))
					return
				}
				for i, piece := range list {
					from := (piece.Start - start) * clusterSize
					sums[batch[0]+i] = replFolderSum{Start: piece.Start, Sum: replFolderHash(piece.Count, buffer[from:from+piece.Count*clusterSize]), count: piece.Count}
				}
			}
		}()
	}
	for from := 0; from < len(pieces) && ctx.Err() == nil; {
		to := from + 1
		for ; to < len(pieces); to++ {
			last, next := pieces[to-1], pieces[to]
			if (next.Start-last.Start-last.Count)*clusterSize > replFolderGap || (next.Start+next.Count-pieces[from].Start)*clusterSize > replFolderBatch {
				break
			}
		}
		select {
		case batches <- [2]int{from, to}:
		case <-ctx.Done():
		}
		from = to
	}
	close(batches)
	wait.Wait()
	if failure != nil {
		return nil, failure
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return sums, nil
}
