package continuousrepl

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

var (
	ErrStream     = errors.New("replication job or volume mismatch")
	ErrPayload    = errors.New("invalid replication payload")
	ErrFull       = errors.New("source queue full")
	ErrTargetFull = errors.New("target history full, preserve this copy and seed a new epoch")
	ErrReconcile  = errors.New("replication continuity lost, reconcile with a new epoch")
)

// Stream identifies one externally seeded baseline. IDs never form paths.
type Stream struct {
	Job, Volume, Epoch string
	Seed               Seed
}

func (id Stream) validate() error {
	for _, s := range []string{id.Job, id.Volume} {
		if len(s) > 128 || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
			return ErrStream
		}
	}
	if _, err := NewCheckpoint(id.Epoch); err != nil {
		return err
	}
	if !id.Seed.valid() {
		return ErrSeed
	}
	return nil
}

func (id Stream) check(other Stream) error {
	if id.Epoch != other.Epoch {
		return ErrEpoch
	}
	if id.Job != other.Job || id.Volume != other.Volume {
		return ErrStream
	}
	if id.Seed != other.Seed {
		return ErrSeed
	}
	return nil
}

// The chain binds a cumulative receipt to the entire ordered prefix for this
// job, volume and epoch. It detects damage and forks, not a malicious peer.
func (id Stream) genesis() [32]byte {
	b, _ := json.Marshal(id)
	return sha256.Sum256(b)
}

// Record owns its payload. A queued record is not a target receipt.
type Record struct {
	Stream   Stream
	Sequence uint64
	Digest   [32]byte
	Previous [32]byte
	Payload  []byte
}

// Receipt is issued by Target.Apply after the data and checkpoint syncs.
// A future transport must also authenticate the peer returning it.
type Receipt struct {
	Stream   Stream
	Sequence uint64
	digest   [32]byte
}

func (r Record) receipt() Receipt {
	return Receipt{Stream: r.Stream, Sequence: r.Sequence, digest: r.Digest}
}

const (
	maxCapacity = 1 << 40
	maxPayload  = 4 << 20
	frameHeader = 4 + sha256.Size
)

func (r Record) checksum() [32]byte {
	h := sha256.New()
	h.Write(r.Previous[:])
	var seq [8]byte
	binary.BigEndian.PutUint64(seq[:], r.Sequence)
	h.Write(seq[:])
	h.Write(r.Payload)
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

func (r Record) valid() bool {
	return len(r.Payload) > 0 && len(r.Payload) <= maxPayload && r.Digest == r.checksum()
}

// Source is a bounded append-only FIFO. Only durable cumulative receipts
// free space. The capture owner must retain changes durably through CatchUp.
type Source struct{ *sourceQueue }

// Both intake modes share exactly the same delivery and acknowledgment path.
type sourceQueue struct{ *journal }

// Target is an append-only synthetic data sink. It retains all committed
// bytes to verify duplicate deliveries, including after a restart.
type Target struct{ *journal }

// CreateSource reserves a fixed logical byte capacity for frames, including
// their headers. The separate checkpoint page adds headerSize bytes. Use a
// private, existing directory. A failed open never creates a fresh epoch.
func CreateSource(dir string, id Stream, capacity int64) (*Source, error) {
	if capacity <= frameHeader || capacity > maxCapacity {
		return nil, ErrCheckpoint
	}
	j, err := openJournal(dir, id, sourceRole, capacity, true)
	if err != nil {
		return nil, err
	}
	return &Source{&sourceQueue{j}}, nil
}

func openSource(dir string, id Stream) (*Source, error) {
	j, err := openJournal(dir, id, sourceRole, 0, false)
	if err != nil {
		return nil, err
	}
	return &Source{&sourceQueue{j}}, nil
}

// CreateTarget limits the append-only history, in bytes including frame
// headers. The seed and checkpoint are separate. Exhaustion cannot evict
// acknowledged data or implicitly promote another target.
func CreateTarget(dir string, id Stream, historyCapacity int64) (*Target, error) {
	if historyCapacity <= frameHeader || historyCapacity > maxCapacity {
		return nil, ErrCheckpoint
	}
	j, err := openJournal(dir, id, targetRole, historyCapacity, true)
	if err != nil {
		return nil, err
	}
	return &Target{j}, nil
}

func OpenTarget(dir string, id Stream) (*Target, error) {
	j, err := openJournal(dir, id, targetRole, 0, false)
	if err != nil {
		return nil, err
	}
	return &Target{j}, nil
}

func (q *Source) MarkCaptureLost(id Stream) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.check(id); err != nil {
		return err
	}
	return q.reconcile(nil)
}

func (q *sourceQueue) capture(r Record) error {
	if err := q.check(r.Stream); err != nil {
		return err
	}
	if r.Sequence > math.MaxUint64-r.Stream.Seed.Cursor {
		return q.reconcile(ErrSequence)
	}
	next, err := q.state.RecordCaptured(r.Stream.Epoch, r.Sequence)
	if err != nil {
		return q.reconcile(err)
	}
	if !r.valid() || r.Previous != q.state.Tail {
		return ErrPayload
	}
	return q.append(r, next)
}

// Next reads without consuming. A lost reply always leaves the record
// available to send again. An empty queue returns io.EOF.
func (q *sourceQueue) Next() (Record, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.nextLocked()
}

func (q *sourceQueue) nextLocked() (Record, error) {
	s := q.state
	if err := q.streaming(s.ID); err != nil {
		return Record{}, err
	}
	if s.Applied == s.Captured {
		return Record{}, io.EOF
	}
	r, _, err := q.prefix(s.Applied + 1)
	return r, err
}

// Acknowledge advances the ring head only in a successfully synced
// checkpoint. Bytes beyond that head may then be reused by future appends.
func (q *sourceQueue) Acknowledge(a Receipt) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.acknowledgeLocked(a)
}

func (q *sourceQueue) acknowledgeLocked(a Receipt) error {
	if err := q.streaming(a.Stream); err != nil {
		return err
	}
	s := q.state
	next, err := s.Acknowledge(a.Stream.Epoch, a.Sequence)
	if err != nil {
		return err
	}
	if a.Sequence == 0 {
		return ErrSequence
	}
	if a.Sequence == s.Applied {
		if s.Before != a.digest {
			return ErrPayload
		}
		return nil
	}
	r, n, err := q.prefix(a.Sequence)
	if err != nil {
		return err
	}
	if r.Digest != a.digest {
		return ErrPayload
	}
	s.Checkpoint = next
	s.discard(n, a.digest)
	return q.commit(s)
}

func (s *diskState) discard(n int64, digest [32]byte) {
	s.Start = (s.Start + n) % s.Capacity
	s.Used -= n
	s.Before = digest
}

// Apply accepts only the next contiguous record or an exact committed
// duplicate. A delivery gap can be filled by retrying the missing record.
// A conflicting, internally valid history requires a new baseline.
func (t *Target) Apply(r Record) (Receipt, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.streaming(r.Stream); err != nil {
		return Receipt{}, err
	}
	s := t.state
	if r.Sequence == 0 || r.Sequence > math.MaxUint64-r.Stream.Seed.Cursor {
		return Receipt{}, ErrSequence
	}
	if !r.valid() {
		return Receipt{}, ErrPayload
	}
	if r.Sequence <= s.Applied {
		return t.duplicate(r)
	}
	next, err := s.RecordCaptured(r.Stream.Epoch, r.Sequence)
	if err != nil {
		return Receipt{}, err
	}
	if r.Previous != s.Tail {
		return Receipt{}, t.reconcile(ErrPayload)
	}
	next, err = next.Acknowledge(r.Stream.Epoch, r.Sequence)
	if err != nil {
		return Receipt{}, err
	}
	if err := t.append(r, next); err != nil {
		return Receipt{}, err
	}
	return r.receipt(), nil
}
