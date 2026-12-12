package continuousrepl

import (
	"fmt"
	"io"
	"path/filepath"
)

// ImageFile is the copy being kept current: a disk, a VHDX's volume or a
// plain file. Sync must make written data durable.
type ImageFile interface {
	io.WriterAt
	Sync() error
}

// ImageApplier moves a copy from one complete round to the next. Extents of
// a round are written only once its round end has been received, so the
// copy is always the volume as it was at one snapshot (crash-consistent),
// never part of a round. Its own state (image.round) is the last sequence
// written and flushed; after any interruption the same records are written
// again, which is safe because they only overwrite ranges.
type ImageApplier struct {
	state *roundFile
	cur   roundState
	image ImageFile
}

// ApplyProgress is what the receiving side shows.
type ApplyProgress struct {
	Round      uint64
	Boundary   Boundary
	Sequence   uint64 // last stream sequence in the copy
	Waiting    uint64 // received records after it, from a round still arriving
	BytesWrote int64
}

// CreateImageApplier writes the verified seed into the image and records
// it. The target must have a confirmed seed.
func CreateImageApplier(dir string, t *Target, image ImageFile, start Boundary) (*ImageApplier, error) {
	if image == nil || !start.valid() {
		return nil, ErrPayload
	}
	t.mu.Lock()
	err := t.check(t.state.ID)
	if err == nil && t.state.Phase != Streaming {
		err = ErrPhase
	}
	if err == nil {
		err = t.verifySeed()
	}
	var seed Seed
	if err == nil {
		seed = t.state.ID.Seed
		_, err = io.Copy(&offsetWriter{w: image}, io.NewSectionReader(t.file, headerSize, seed.Bytes))
	}
	t.mu.Unlock()
	if err == nil {
		err = image.Sync()
	}
	if err != nil {
		return nil, err
	}
	f, err := createRoundFileNamed(dir, "image.round", roundState{Generation: 1, Boundary: start, Cursor: 0, Digest: t.state.ID.genesis()})
	if err != nil {
		return nil, err
	}
	return &ImageApplier{state: f, cur: f.state, image: image}, nil
}

// OpenImageApplier reopens the copy's state after any stop.
func OpenImageApplier(dir string, image ImageFile) (*ImageApplier, error) {
	if image == nil {
		return nil, ErrPayload
	}
	f, err := openRoundFileNamed(dir, "image.round")
	if err != nil {
		return nil, err
	}
	return &ImageApplier{state: f, cur: f.state, image: image}, nil
}

func (a *ImageApplier) Close() error { return a.state.Close() }

// Catch writes every complete round the target holds that the image lacks.
// It reads the target's verified history and stops at the last round end.
func (a *ImageApplier) Catch(t *Target) (ApplyProgress, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := ApplyProgress{Round: a.cur.Round, Boundary: a.cur.Boundary, Sequence: a.cur.Cursor}
	if err := t.check(t.state.ID); err != nil {
		return p, err
	}
	s := t.state
	if a.cur.Cursor > s.Captured {
		return p, fmt.Errorf("%w: the copy is ahead of the received history", ErrReconcile)
	}
	// Find the last round end and check the image's own position.
	var tracker RoundTracker
	var anchor [32]byte
	_, _, err := t.scan(s.Captured, func(r Record) error {
		if r.Sequence == a.cur.Cursor {
			anchor = r.Digest
		}
		if r.Sequence <= a.cur.Cursor {
			// Positions at or before the image only need decoding checks.
			c, err := DecodeChange(r.Payload)
			if err != nil {
				return err
			}
			if c.Round {
				tracker.Round, tracker.Boundary = c.Number, c.Boundary
			}
			tracker.last = r.Sequence
			return nil
		}
		_, err := tracker.Observe(r)
		return err
	})
	if err != nil {
		return p, err
	}
	if a.cur.Cursor == 0 {
		anchor = s.ID.genesis()
	}
	if anchor != a.cur.Digest {
		return p, fmt.Errorf("%w: the copy's position is not in the received history", ErrReconcile)
	}
	through := tracker.Consistent
	p.Waiting = s.Captured - a.cur.Cursor
	if through <= a.cur.Cursor {
		return p, nil
	}
	var digest [32]byte
	var wrote int64
	_, _, err = t.scan(through, func(r Record) error {
		if r.Sequence <= a.cur.Cursor {
			return nil
		}
		c, err := DecodeChange(r.Payload)
		if err != nil {
			return err
		}
		if !c.Round {
			if err := writeFull(a.image, c.Data, c.Offset); err != nil {
				return err
			}
			wrote += int64(len(c.Data))
		}
		digest = r.Digest
		return nil
	})
	if err == nil {
		err = a.image.Sync()
	}
	if err != nil {
		return p, err
	}
	next := roundState{Generation: a.cur.Generation + 1, Round: tracker.Round, Boundary: tracker.Boundary, Cursor: through, Digest: digest}
	if err = a.state.save(next); err != nil {
		return p, err
	}
	a.cur = next
	return ApplyProgress{Round: next.Round, Boundary: next.Boundary, Sequence: through, Waiting: s.Captured - through, BytesWrote: wrote}, nil
}

func writeFull(w io.WriterAt, b []byte, off int64) error {
	n, err := w.WriteAt(b, off)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	return err
}

type offsetWriter struct {
	w   io.WriterAt
	off int64
}

func (o *offsetWriter) Write(b []byte) (int, error) {
	if err := writeFull(o.w, b, o.off); err != nil {
		return 0, err
	}
	o.off += int64(len(b))
	return len(b), nil
}

func createRoundFileNamed(dir, name string, s roundState) (*roundFile, error) {
	if name == "capture.round" {
		return createRoundFile(dir, s)
	}
	return createSlotFile(filepath.Join(dir, name), dir, s)
}

func openRoundFileNamed(dir, name string) (*roundFile, error) {
	return openSlotFile(filepath.Join(dir, name))
}
