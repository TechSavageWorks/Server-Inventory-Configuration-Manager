package continuousrepl

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
)

const (
	headerSize     = 4096
	journalVersion = 4 // Older readers must reject bounded target journals.
	sourceRole     = "source"
	bufferedRole   = "buffered"
	inputRole      = "capture"
	targetRole     = "target"
)

// One checksummed page followed by frames [length | chain digest | payload].
// Source frames form a fixed ring. Target frames grow linearly. Only the
// committed range counts, even when an interrupted write left a full frame.
type diskState struct {
	Paused          bool
	PauseGeneration uint64
	Version         int
	Role            string
	ID              Stream
	Checkpoint
	Capacity, Start, Used int64
	Before, Tail          [32]byte
	Pending               *intent
	Deferred              *frontier
}

// The target stores its verified baseline between the header and frames.
// Source space is independent of the size of the frozen snapshot.
func (s diskState) dataOffset() int64 {
	if s.Role == targetRole {
		return headerSize + s.ID.Seed.Bytes
	}
	return headerSize
}

// A full queue can owe more than one change to the externally retained log.
// Remember the verified end so a shorter or rewritten retry cannot pass.
type frontier struct {
	Cursor uint64
	Digest [32]byte
}

type intent struct {
	Bytes  int64
	Digest [32]byte
}

// The small interface lets tests interrupt real temporary files at individual
// writes and flushes without filling the host disk.
type journalFile interface {
	io.ReaderAt
	io.WriterAt
	io.Closer
	Sync() error
}

type journal struct {
	mu     sync.Mutex
	file   journalFile
	state  diskState
	failed error
	recent *recentFrames
}

func initialState(id Stream, role string, capacity int64) diskState {
	c, _ := NewCheckpoint(id.Epoch)
	if role == inputRole {
		// This ring tracks producer input, independently of seed delivery.
		c.Phase = Streaming
	}
	root := id.genesis()
	return diskState{Version: journalVersion, Role: role, ID: id, Checkpoint: c, Capacity: capacity, Before: root, Tail: root}
}

func (s diskState) initialSize() int64 {
	if s.Role == targetRole {
		return s.dataOffset()
	}
	return headerSize + s.Capacity
}

func openJournal(dir string, id Stream, role string, capacity int64, create bool) (*journal, error) {
	if err := id.validate(); err != nil {
		return nil, err
	}
	name := role
	if role == bufferedRole {
		// The two source modes must never coexist or bypass each other's
		// recovery checks by opening a different queue in the same directory.
		name = sourceRole
	}
	f, err := openExclusive(filepath.Join(dir, name+".crq"), create)
	if err != nil {
		return nil, err
	}
	j := &journal{file: f}
	if role == targetRole {
		j.recent = new(recentFrames)
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	if create {
		s := initialState(id, role, capacity)
		if err = f.Truncate(s.initialSize()); err != nil {
			return nil, err
		}
		err = j.commit(s)
		if err != nil {
			return nil, err
		}
	} else {
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, ErrCheckpoint
		}
		if err = j.restore(id, role, info.Size()); err != nil {
			return nil, err
		}
		// A previous Sync may have failed after writing a complete page.
		// Make the validated state durable before even a duplicate can ack.
		if err = f.Sync(); err != nil {
			return nil, err
		}
	}
	if err = syncDirectory(dir); err != nil {
		return nil, err
	}
	ok = true
	return j, nil
}

func (j *journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == nil {
		return nil
	}
	err := j.file.Close()
	j.file = nil
	return err
}

// Progress reports committed positions separately from a pending retry.
// These are protocol counters, never a recovery-point assertion.
type Progress struct {
	Paused          bool
	PauseGeneration uint64
	Checkpoint
	Pending                       bool
	StoredBytes                   int64
	CapacityBytes                 int64
	CapturedCursor, AppliedCursor uint64
	DeferredThrough               uint64
}

func (j *journal) Progress() (Progress, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == nil {
		return Progress{}, os.ErrClosed
	}
	if j.failed != nil {
		return Progress{}, j.failed
	}
	s := j.state
	p := Progress{
		Checkpoint: s.Checkpoint, Pending: s.Pending != nil, StoredBytes: s.Used, CapacityBytes: s.Capacity,
		Paused: s.Paused, PauseGeneration: s.PauseGeneration,
		CapturedCursor: s.ID.Seed.Cursor + s.Captured,
	}
	if s.Phase == Streaming {
		p.AppliedCursor = s.ID.Seed.Cursor + s.Applied
	}
	if s.Deferred != nil {
		p.DeferredThrough = s.Deferred.Cursor
	}
	return p, nil
}

func (j *journal) check(id Stream) error {
	if j.file == nil {
		return os.ErrClosed
	}
	if j.failed != nil {
		return j.failed
	}
	if err := j.state.ID.check(id); err != nil {
		return err
	}
	if j.state.Phase == ReconcileRequired {
		return errors.Join(ErrReconcile, ErrPhase)
	}
	return nil
}

func (j *journal) streaming(id Stream) error {
	if err := j.check(id); err != nil {
		return err
	}
	if j.state.Paused {
		return ErrPaused
	}
	if j.state.Phase != Streaming {
		return ErrPhase
	}
	return nil
}

func (j *journal) reconcile(cause error) error {
	s := j.state
	s.Checkpoint, _ = s.MarkCaptureLost(s.Epoch)
	if cause != nil {
		cause = errors.Join(ErrReconcile, cause)
	}
	return errors.Join(cause, j.commit(s))
}

func (s diskState) page() ([]byte, error) {
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > headerSize-sha256.Size {
		return nil, ErrCheckpoint
	}
	page := make([]byte, headerSize)
	copy(page[sha256.Size:], raw)
	hash := sha256.Sum256(page[sha256.Size:])
	copy(page, hash[:])
	return page, nil
}

// Never fall back to an older header on a torn write. Its source head may
// refer to reused space or its target position may omit acknowledged data.
func (j *journal) commit(s diskState) error {
	page, err := s.page()
	if err != nil {
		return err
	}
	if err = j.writeAndSync(0, page, nil); err != nil {
		return err
	}
	j.state = s
	return nil
}

func (j *journal) restore(id Stream, role string, size int64) error {
	var page [headerSize]byte
	if _, err := j.file.ReadAt(page[:], 0); err != nil {
		return errors.Join(ErrReconcile, err)
	}
	raw := page[sha256.Size:]
	sum := sha256.Sum256(raw)
	s := &j.state
	if !bytes.Equal(page[:sha256.Size], sum[:]) || json.Unmarshal(bytes.TrimRight(raw, "\x00"), s) != nil ||
		s.Version != journalVersion || s.Role != role || s.ID.validate() != nil || s.ID.Epoch != s.Epoch || s.Validate() != nil {
		return errors.Join(ErrReconcile, ErrCheckpoint)
	}
	if err := s.ID.check(id); err != nil {
		return err
	}
	if !s.validRange(size) {
		return errors.Join(ErrReconcile, ErrCheckpoint)
	}
	if s.Role == targetRole && s.Phase == Streaming {
		if err := j.verifySeed(); err != nil {
			return err
		}
	}
	_, _, err := j.prefix(s.Captured)
	return err
}

func (s diskState) validRange(size int64) bool {
	if s.Paused != (s.PauseGeneration%2 == 1) {
		return false
	}
	if s.Used < 0 || s.Start < 0 || s.Captured > math.MaxUint64-s.ID.Seed.Cursor {
		return false
	}
	if s.Deferred != nil && ((s.Role != sourceRole && s.Role != bufferedRole) || s.Deferred.Cursor <= s.ID.Seed.Cursor+s.Captured) {
		return false
	}
	var pending int64
	if s.Pending != nil {
		pending = s.Pending.Bytes
		if pending <= frameHeader || pending > frameHeader+maxPayload || s.Captured == math.MaxUint64-s.ID.Seed.Cursor {
			return false
		}
	}
	if s.Capacity <= frameHeader || s.Capacity > maxCapacity || s.Used > s.Capacity-pending {
		return false
	}
	if s.Role == inputRole && (s.Phase == Seeding || s.PauseGeneration != 0) {
		return false
	}
	if s.Role != targetRole {
		return size == headerSize+s.Capacity && s.Start < s.Capacity &&
			(s.Applied > 0 || s.Before == s.ID.genesis())
	}
	return s.Start == 0 && s.Applied == s.Captured && s.Before == s.ID.genesis() &&
		size >= s.dataOffset()+s.Used && size <= s.dataOffset()+s.Used+pending &&
		(s.Phase != Seeding || s.Pending == nil)
}

// prefix verifies a range from its retained chain anchor. Decode one bounded
// frame at a time, including split headers or payloads at the end of the ring.
func (j *journal) prefix(through uint64) (Record, int64, error) {
	return j.scan(through, nil)
}

// scan optionally visits verified frames under the caller's exclusive access.
// The visitor must discard its results if the final chain check fails.
func (j *journal) scan(through uint64, visit func(Record) error) (Record, int64, error) {
	s := j.state
	seq := s.Applied
	first := s.Capacity - s.Start
	if s.Role == targetRole {
		seq = 0
		first = s.Used
	}
	reader := io.MultiReader(io.NewSectionReader(j.file, s.dataOffset()+s.Start, first),
		io.NewSectionReader(j.file, s.dataOffset(), s.Start))
	// Coalesce reads only when verifying a long target history with small
	// frames. Its section ends at Used, before any pending append. Keep
	// prefix lookups, visitors and ring reads on demand.
	const block = 32 << 10
	if s.Role == targetRole && visit == nil && through == s.Captured &&
		through > recentCount && uint64(s.Used)/through < block {
		reader = bufio.NewReaderSize(reader, block)
	}
	previous := s.Before
	var n int64
	var r Record
	for seq < through {
		seq++
		var hdr [frameHeader]byte
		if s.Used-n < frameHeader {
			return Record{}, 0, j.corrupt(seq)
		}
		if _, err := io.ReadFull(reader, hdr[:]); err != nil {
			return Record{}, 0, j.corrupt(seq)
		}
		length := int64(binary.BigEndian.Uint32(hdr[:4]))
		if length < 1 || length > maxPayload || length > s.Used-n-frameHeader {
			return Record{}, 0, j.corrupt(seq)
		}
		r = Record{Stream: s.ID, Sequence: seq, Previous: previous, Payload: make([]byte, length)}
		copy(r.Digest[:], hdr[4:])
		if _, err := io.ReadFull(reader, r.Payload); err != nil || !r.valid() {
			return Record{}, 0, j.corrupt(seq)
		}
		if j.recent != nil && through == s.Captured && through-seq < recentCount {
			j.recent.remember(r, s.dataOffset()+n)
		}
		if visit != nil {
			if err := visit(r); err != nil {
				return Record{}, 0, err
			}
		}
		previous = r.Digest
		n += frameHeader + length
	}
	if through == s.Captured && (n != s.Used || previous != s.Tail) {
		return Record{}, 0, j.corrupt(through)
	}
	return r, n, nil
}

func (j *journal) corrupt(seq uint64) error {
	j.failed = fmt.Errorf("%w: invalid frame at sequence %d", ErrReconcile, seq)
	return j.failed
}

// Persist an intent first so a crash after writing some or all data can
// only be retried with the identical input. Sync data before publishing the
// new contiguous range. A pending frame never overwrites a retained frame.
func (j *journal) append(r Record, next Checkpoint) error {
	s := j.state
	count := int64(frameHeader + len(r.Payload))
	wanted := intent{count, r.Digest}
	if s.Pending != nil && *s.Pending != wanted {
		return j.reconcile(ErrPayload)
	}
	limit := s.Capacity
	if count > limit-s.Used {
		if s.Role == targetRole {
			return ErrTargetFull
		}
		return ErrFull
	}
	if s.Pending == nil {
		s.Pending = &wanted
		if err := j.commit(s); err != nil {
			return err
		}
	}
	frame := r.frame()
	pos := (s.Start + s.Used) % limit
	first := count
	if first > limit-pos {
		first = limit - pos
	}
	if err := j.writeAndSync(s.dataOffset()+pos, frame[:first], frame[first:]); err != nil {
		return err
	}
	s.Checkpoint = next
	s.Used += count
	s.Tail = r.Digest
	s.Pending = nil
	if s.Deferred != nil && s.ID.Seed.Cursor+s.Captured == s.Deferred.Cursor {
		s.Deferred = nil
	}
	if err := j.commit(s); err != nil {
		return err
	}
	if j.recent != nil {
		j.recent.remember(r, s.dataOffset()+pos)
	}
	return nil
}

func (r Record) frame() []byte {
	frame := make([]byte, frameHeader+len(r.Payload))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(r.Payload)))
	copy(frame[4:frameHeader], r.Digest[:])
	copy(frame[frameHeader:], r.Payload)
	return frame
}

// On any uncertain write or sync, stop using this handle. Reopening requires
// a valid page, the complete committed chain and another successful flush.
func (j *journal) writeAndSync(offset int64, first, wrapped []byte) error {
	err := writeAt(j.file, first, offset)
	if err == nil && len(wrapped) > 0 {
		err = writeAt(j.file, wrapped, headerSize)
	}
	if err == nil {
		err = j.file.Sync()
	}
	if err == nil {
		err = verifyWrite(j.file, first, offset)
	}
	if err == nil && len(wrapped) > 0 {
		err = verifyWrite(j.file, wrapped, headerSize)
	}
	if err != nil {
		j.failed = fmt.Errorf("reopen replication journal: %w", err)
	}
	return j.failed
}

func writeAt(f io.WriterAt, b []byte, off int64) error {
	n, err := f.WriteAt(b, off)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

// Read back the bytes before exposing a position or receipt. This checks
// the file view, not whether the device honors flushes across power loss.
func verifyWrite(f io.ReaderAt, want []byte, off int64) error {
	got := make([]byte, len(want))
	if _, err := f.ReadAt(got, off); err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("%w: journal readback mismatch", ErrReconcile)
	}
	return nil
}
