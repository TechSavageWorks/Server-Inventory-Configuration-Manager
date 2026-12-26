package main

import (
	"context"
	"errors"
	"io"
	"time"
)

// Measurements do not authorize a handoff, a resume, or a future read.
type vmFinalMeasure struct {
	Source        *vmSweepStats `json:"source,omitempty"`
	Target        *vmSweepStats `json:"target,omitempty"`
	Concurrent    bool          `json:"concurrent"`
	Checked       int           `json:"checked"`
	Rechecked     int           `json:"rechecked"`
	ScanSeconds   float64       `json:"scanSeconds"`
	FinishSeconds float64       `json:"finishSeconds"`
}

type vmFinalTiming struct {
	Measure       vmFinalMeasure `json:"measure"`
	Read          int64          `json:"read"`
	Sent          int64          `json:"sent"`
	Changed       int            `json:"changed"`
	CopySeconds   float64        `json:"copySeconds"`
	VerifySeconds float64        `json:"verifySeconds"`
}

// Only a single-writer, offline device is eligible. Its handle remains open
// from before the first read until after every write has been flushed and
// checked. Other devices always get the full post-flush check.
type vmGuardedRead interface {
	guardedRead() bool
	checkReadGuard() error
}

type vmRawReview struct {
	scanStats *vmSweepStats // scanner only until done is closed
	dirty     []bool        // used only under the receiver session lock
	stopped   bool
	cancel    context.CancelFunc
	done      chan struct{}
	// Only the scanner writes these. Read them after joining it.
	got     []string
	failed  error
	seconds float64
}

func (s *vmRawSink) beginFinalRead(ctx context.Context, prior *vmCopyState) error {
	if prior == nil || prior.Size <= 0 || prior.ChunkSize <= 0 || int64(len(prior.Hashes)) != 1+(prior.Size-1)/prior.ChunkSize ||
		s.review != nil || s.device == nil || s.record == nil || s.record.Complete || !prior.Complete || prior.Passes < 1 ||
		prior.Size != s.device.Size() || prior.Size != s.record.Size || prior.ChunkSize != s.record.ChunkSize ||
		prior.Source != s.record.Source || prior.Passes != s.record.Passes || len(prior.Hashes) != len(s.record.Hashes) ||
		s.record.Device != s.device.Identity() || len(prior.Hashes) == 0 {
		return errors.New("the final read needs an uninterrupted copy on this disk")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, h := range prior.Hashes {
		if h == "" || h != s.record.Hashes[i] {
			return errors.New("incomplete previous copy at final read")
		}
	}
	v := &vmRawReview{dirty: make([]bool, len(prior.Hashes))}
	g, ok := s.device.(vmGuardedRead)
	if !ok || !g.guardedRead() {
		s.review = v
		return nil
	}
	if err := g.checkReadGuard(); err != nil {
		return err
	}
	// The record is mutable. Do not let the reader see it, even at checkpoints.
	shape := &vmCopyState{Size: prior.Size, ChunkSize: prior.ChunkSize, Hashes: make([]string, len(prior.Hashes))}
	readCtx, cancel := context.WithCancel(ctx)
	v.done, v.cancel = make(chan struct{}), cancel
	s.review = v
	go v.scan(readCtx, s.device, shape)
	return nil
}

func (v *vmRawReview) scan(ctx context.Context, disk io.ReaderAt, shape *vmCopyState) {
	defer close(v.done)
	start := time.Now()
	stream, stop := vmSweepTarget(ctx, disk, shape, v)
	defer stop()
	v.got = make([]string, len(shape.Hashes))
	for i := range v.got {
		item, ok := <-stream
		if err := ctx.Err(); err != nil {
			v.failed = err
			return
		}
		if !ok || item.index != i {
			v.failed = errors.New("incomplete final disk scan")
			return
		}
		item.release()
		if item.err != nil {
			v.failed = item.err
			return
		}
		v.got[i] = item.hash
	}
	v.seconds = time.Since(start).Seconds()
}

func (v *vmRawReview) stop() {
	if v != nil && v.cancel != nil {
		v.cancel()
		<-v.done
	}
}

func (v *vmRawReview) touch(i int) error {
	if v.stopped || i < 0 || i >= len(v.dirty) || v.dirty[i] {
		v.stopped = true
		return errors.New("a final disk write cannot be repeated")
	}
	if v.done != nil {
		select {
		case <-v.done:
			if v.failed != nil {
				return v.failed
			}
		default:
		}
	}
	v.dirty[i] = true
	return nil
}

func (s *vmRawSink) verifyFinalRead(ctx context.Context, measure *vmFinalMeasure) error {
	start := time.Now()
	state := &s.record.vmCopyState
	v := s.review
	if v == nil {
		return vmVerifyCopy(ctx, s.device, state)
	}
	if v.stopped || len(v.dirty) != len(state.Hashes) {
		return errors.New("the final disk session was interrupted")
	}
	v.stopped = true
	measure.Checked = len(state.Hashes)
	if v.done == nil {
		err := vmVerifyCopy(ctx, s.device, state)
		measure.FinishSeconds = time.Since(start).Seconds()
		measure.ScanSeconds = measure.FinishSeconds
		return err
	}
	select {
	case <-ctx.Done():
		v.stop()
		return ctx.Err()
	case <-v.done:
	}
	if v.failed != nil {
		return v.failed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	g, ok := s.device.(vmGuardedRead)
	if !ok || !g.guardedRead() || len(v.got) != len(state.Hashes) {
		return errors.New("the exclusive guard or completed read for this disk was lost")
	}
	if err := g.checkReadGuard(); err != nil {
		return err
	}
	measure.Concurrent, measure.ScanSeconds = true, v.seconds
	measure.Target = v.scanStats
	// Dirty is set before submission, even for a zero or a skipped write.
	// Ignore all speculative bytes for those chunks, irrespective of when
	// the reader passed them. Read them again after the final flush.
	buf := make([]byte, state.ChunkSize)
	err := vmCompareAll(ctx, state, func(index int) (string, error) {
		if !v.dirty[index] {
			return v.got[index], nil
		}
		b := buf[:vmChunkLength(state, index)]
		n, e := s.device.ReadAt(b, int64(index)*state.ChunkSize)
		if e != nil && e != io.EOF {
			return "", e
		}
		if n != len(b) {
			return "", io.ErrUnexpectedEOF
		}
		measure.Rechecked++
		return vmOrderedHash(b), nil
	})
	if err != nil {
		return err
	}
	if err = g.checkReadGuard(); err != nil {
		return err
	}
	measure.FinishSeconds = time.Since(start).Seconds()
	return ctx.Err()
}
