package continuousrepl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
)

// VolumeSnapshot is one frozen, read-only view of a live volume.
type VolumeSnapshot interface {
	// Boundary is read from inside the snapshot.
	Boundary() Boundary
	// Changed lists every byte range that may differ from the volume as it
	// was at the boundary the snapshot was asked about. Extra ranges are
	// allowed; a missing range is a data loss bug in the provider.
	Changed() ([]Extent, error)
	ReadAt(p []byte, off int64) (int, error)
	Close() error
}

// Extent is a byte range on the volume.
type Extent struct{ Offset, Length int64 }

// VolumeSource freezes the volume and lists the changes since a durable
// boundary. It returns ErrContinuity when it cannot prove the list is
// complete (CheckContinuity), and any other error for a retryable failure.
type VolumeSource interface {
	Snapshot(ctx context.Context, since Boundary) (VolumeSnapshot, error)
}

// RoundProgress is what a job row shows while capture runs.
type RoundProgress struct {
	Round        uint64 // the round being captured, or the last complete one
	Running      bool
	ExtentsDone  int
	ExtentsTotal int
	BytesDone    int64
	BytesTotal   int64
	Boundary     Boundary // last complete, crash-consistent point
	Resumed      bool     // reopened after an interruption; the open round restarts from Boundary
	WaitingSpace bool     // input log full: deliver and acknowledge, then Step again
}

// LiveCapture turns repeated volume snapshots into ordered change records.
// Each round reads only the ranges listed since the last complete round and
// ends with a round marker. Every round's state is durable, so after any
// interruption (process exit, power loss, update) the next Step captures
// again from the last complete boundary: nothing is read twice beyond the
// unfinished round, and nothing restarts from the beginning of the volume.
type LiveCapture struct {
	src   *BufferedSource
	vol   VolumeSource
	state *roundFile
	cur   roundState
	chunk int

	snap      VolumeSnapshot
	plan      []Extent
	next      int
	bytesDone int64
	total     int64
	resumed   bool
	waiting   bool
}

type roundState struct {
	Generation uint64
	Round      uint64
	Boundary   Boundary
	Cursor     uint64
	Digest     [32]byte
}

// CreateLiveCapture starts a stream whose seed is the snapshot taken at
// start. The directory must be private and empty of capture files.
func CreateLiveCapture(dir string, id Stream, queue, input int64, vol VolumeSource, start Boundary) (*LiveCapture, error) {
	if vol == nil || !start.valid() {
		return nil, ErrPayload
	}
	src, err := CreateBufferedSource(dir, id, queue, input)
	if err != nil {
		return nil, err
	}
	head := id.Boundary()
	f, err := createRoundFile(dir, roundState{Generation: 1, Boundary: start, Cursor: head.Cursor, Digest: head.Digest})
	if err != nil {
		return nil, errors.Join(err, src.Close())
	}
	return &LiveCapture{src: src, vol: vol, state: f, cur: f.state, chunk: 1 << 20}, nil
}

// OpenLiveCapture reopens after any stop. An interrupted capture (process
// exit or power loss mid-round) is resumed instead of forcing a new seed:
// the unfinished round's input is kept up to the last fully written record
// and the next round lists again everything after the last durable round.
func OpenLiveCapture(dir string, id Stream, vol VolumeSource) (*LiveCapture, error) {
	if vol == nil {
		return nil, ErrPayload
	}
	f, err := openRoundFile(dir)
	if err != nil {
		return nil, err
	}
	src, resumed, err := resumeBufferedSource(dir, id)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	head, err := src.InputHead()
	if err == nil {
		s := f.state
		switch {
		case s.Cursor < id.Seed.Cursor || s.Cursor > head.Cursor:
			// The input log lost records of a round that was complete.
			err = fmt.Errorf("%w: capture state is ahead of the input log", ErrReconcile)
		case s.Cursor == head.Cursor && s.Digest != head.Digest:
			err = fmt.Errorf("%w: capture state does not match the input log", ErrReconcile)
		}
		if err == nil && s.Cursor < head.Cursor {
			// Records after the last durable round belong to a round that
			// may have finished or not; capture it again either way.
			resumed = true
		}
	}
	if err != nil {
		return nil, errors.Join(err, src.Close(), f.Close())
	}
	return &LiveCapture{src: src, vol: vol, state: f, cur: f.state, chunk: 1 << 20, resumed: resumed}, nil
}

// Source gives delivery access (ConfirmSeed, CatchUp, Next, Acknowledge,
// SetPaused). It is owned by the LiveCapture.
func (l *LiveCapture) Source() *BufferedSource { return l.src }

// Close releases an open snapshot. The durable state is already on disk.
func (l *LiveCapture) Close() error {
	return errors.Join(l.dropRound(), l.src.Close(), l.state.Close())
}

func (l *LiveCapture) dropRound() error {
	var err error
	if l.snap != nil {
		err = l.snap.Close()
	}
	l.snap, l.plan, l.next, l.bytesDone, l.total, l.waiting = nil, nil, 0, 0, 0, false
	return err
}

// Progress never claims a newer point than the last durable round.
func (l *LiveCapture) Progress() RoundProgress {
	p := RoundProgress{Round: l.cur.Round, Boundary: l.cur.Boundary, Resumed: l.resumed, WaitingSpace: l.waiting}
	if l.snap != nil {
		p.Round++
		p.Running = true
		p.ExtentsDone, p.ExtentsTotal, p.BytesDone, p.BytesTotal = l.next, len(l.plan), l.bytesDone, l.total
	}
	return p
}

// Step captures one round, or continues the open one. ErrInputFull keeps the
// snapshot open: deliver and acknowledge, CatchUp, then Step again. Any
// other error drops the round; the next Step starts again from the durable
// boundary. After an error from the source itself, Close and reopen.
func (l *LiveCapture) Step(ctx context.Context) (RoundProgress, error) {
	if l.snap == nil {
		snap, err := l.vol.Snapshot(ctx, l.cur.Boundary)
		if err != nil {
			return l.Progress(), err
		}
		plan, total, err := planExtents(snap, l.cur.Boundary, l.chunk)
		if err != nil {
			return l.Progress(), errors.Join(err, snap.Close())
		}
		l.snap, l.plan, l.total = snap, plan, total
	}
	buf := make([]byte, l.chunk)
	for l.next < len(l.plan) {
		if err := ctx.Err(); err != nil {
			return l.Progress(), errors.Join(err, l.dropRound())
		}
		e := l.plan[l.next]
		data := buf[:e.Length]
		// Read before admission: a failed read changes nothing in the logs.
		if n, err := l.snap.ReadAt(data, e.Offset); n != len(data) {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return l.Progress(), errors.Join(fmt.Errorf("read volume at %d: %w", e.Offset, err), l.dropRound())
		}
		payload, err := EncodeExtent(e.Offset, data)
		if err != nil {
			return l.Progress(), errors.Join(err, l.dropRound())
		}
		if err = l.capture(payload); err != nil {
			return l.Progress(), err
		}
		l.next++
		l.bytesDone += e.Length
	}
	b := l.snap.Boundary()
	head, err := l.src.InputHead()
	if err != nil {
		return l.Progress(), errors.Join(err, l.dropRound())
	}
	round := l.cur.Round
	if len(l.plan) > 0 || head.Cursor != l.cur.Cursor {
		// A round also ends any records left by an interrupted one.
		round++
		marker, err := EncodeRoundEnd(round, b)
		if err != nil {
			return l.Progress(), errors.Join(err, l.dropRound())
		}
		if err = l.capture(marker); err != nil {
			return l.Progress(), err
		}
		if head, err = l.src.InputHead(); err != nil {
			return l.Progress(), errors.Join(err, l.dropRound())
		}
	}
	next := roundState{Generation: l.cur.Generation + 1, Round: round, Boundary: b, Cursor: head.Cursor, Digest: head.Digest}
	if err = l.state.save(next); err != nil {
		// The record stays in the log; the old boundary is still safe
		// because extents are idempotent. Reopen before continuing.
		return l.Progress(), errors.Join(err, l.dropRound())
	}
	l.cur = next
	l.resumed = false
	err = l.dropRound()
	return l.Progress(), err
}

func (l *LiveCapture) capture(payload []byte) error {
	head, err := l.src.InputHead()
	if err == nil {
		_, err = l.src.Capture(head, len(payload), func() ([]byte, error) { return payload, nil })
	}
	if errors.Is(err, ErrInputFull) {
		l.waiting = true
		return err
	}
	l.waiting = false
	if err != nil {
		return errors.Join(err, l.dropRound())
	}
	return nil
}

// planExtents sorts, merges and splits the listed ranges into records.
func planExtents(snap VolumeSnapshot, since Boundary, chunk int) ([]Extent, int64, error) {
	b := snap.Boundary()
	if !b.valid() || b.Volume != since.Volume || b.Journal != since.Journal || b.Next < since.Next {
		return nil, 0, fmt.Errorf("%w: snapshot boundary does not follow the last round", ErrContinuity)
	}
	list, err := snap.Changed()
	if err != nil {
		return nil, 0, err
	}
	ranges := make([]Extent, 0, len(list))
	for _, e := range list {
		if e.Offset < 0 || e.Length < 0 || e.Offset > (1<<62)-e.Length {
			return nil, 0, ErrPayload
		}
		if e.Length > 0 {
			ranges = append(ranges, e)
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].Offset < ranges[j].Offset })
	var merged []Extent
	for _, e := range ranges {
		if n := len(merged); n > 0 && e.Offset <= merged[n-1].Offset+merged[n-1].Length {
			if end := e.Offset + e.Length; end > merged[n-1].Offset+merged[n-1].Length {
				merged[n-1].Length = end - merged[n-1].Offset
			}
			continue
		}
		merged = append(merged, e)
	}
	var plan []Extent
	var total int64
	for _, e := range merged {
		total += e.Length
		for e.Length > 0 {
			n := e.Length
			if n > int64(chunk) {
				n = int64(chunk)
			}
			plan = append(plan, Extent{e.Offset, n})
			e.Offset += n
			e.Length -= n
		}
	}
	return plan, total, nil
}

// roundFile keeps two checksummed slots. A save writes the slot holding the
// older generation, so a torn write leaves the previous state readable. A
// lost save only moves the restart point back, which is always safe.
type roundFile struct {
	j     *journal
	state roundState
}

const roundSlot = 512

func createRoundFile(dir string, s roundState) (*roundFile, error) {
	return createSlotFile(filepath.Join(dir, "capture.round"), dir, s)
}

func openRoundFile(dir string) (*roundFile, error) {
	return openSlotFile(filepath.Join(dir, "capture.round"))
}

func createSlotFile(path, dir string, s roundState) (*roundFile, error) {
	f, err := openExclusive(path, true)
	if err != nil {
		return nil, err
	}
	r := &roundFile{j: &journal{file: f}}
	if err = f.Truncate(2 * roundSlot); err == nil {
		err = r.save(s)
	}
	if err == nil {
		err = syncDirectory(dir)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return r, nil
}

func openSlotFile(path string) (*roundFile, error) {
	f, err := openExclusive(path, false)
	if err != nil {
		return nil, err
	}
	r := &roundFile{j: &journal{file: f}}
	var best *roundState
	page := make([]byte, 2*roundSlot)
	if info, statErr := f.Stat(); statErr != nil || info.Size() != 2*roundSlot {
		return nil, errors.Join(fmt.Errorf("%w: capture state size", ErrReconcile), statErr, f.Close())
	}
	if _, err = f.ReadAt(page, 0); err != nil {
		return nil, errors.Join(ErrReconcile, err, f.Close())
	}
	for i := 0; i < 2; i++ {
		if s, ok := decodeRoundSlot(page[i*roundSlot : (i+1)*roundSlot]); ok && s.Generation%2 == uint64(i) && (best == nil || s.Generation > best.Generation) {
			best = &s
		}
	}
	if best == nil {
		return nil, errors.Join(fmt.Errorf("%w: no readable capture state", ErrReconcile), f.Close())
	}
	r.state = *best
	return r, nil
}

func decodeRoundSlot(slot []byte) (roundState, bool) {
	var s roundState
	sum := sha256.Sum256(slot[sha256.Size:])
	if !bytes.Equal(sum[:], slot[:sha256.Size]) || json.Unmarshal(bytes.TrimRight(slot[sha256.Size:], "\x00"), &s) != nil {
		return s, false
	}
	return s, s.Generation > 0 && s.Boundary.valid()
}

func (r *roundFile) save(s roundState) error {
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > roundSlot-sha256.Size || s.Generation == 0 {
		return ErrCheckpoint
	}
	slot := make([]byte, roundSlot)
	copy(slot[sha256.Size:], raw)
	sum := sha256.Sum256(slot[sha256.Size:])
	copy(slot, sum[:])
	r.j.failed = nil
	if err = r.j.writeAndSync(int64(s.Generation%2)*roundSlot, slot, nil); err != nil {
		return err
	}
	r.state = s
	return nil
}

func (r *roundFile) Close() error { return r.j.file.Close() }
