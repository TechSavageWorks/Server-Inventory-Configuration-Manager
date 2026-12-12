package continuousrepl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// ErrContinuity means the volume's change record cannot prove that every
// change after the last durable round boundary is still listed (journal
// deleted, recreated or wrapped). Only a new verified baseline can repair it.
var ErrContinuity = errors.New("volume change record no longer covers the last captured point")

const (
	changeExtent byte = 1
	changeRound  byte = 2
	extentHeader      = 1 + 8
	// MaxExtentData keeps every extent record inside one journal frame.
	MaxExtentData = maxPayload - extentHeader
)

// Boundary is the volume change position frozen inside one snapshot: the
// change journal identity and the next change number read from the snapshot
// itself, so it marks exactly what the snapshot contains.
type Boundary struct {
	Volume  string
	Journal uint64
	Next    int64
}

func (b Boundary) valid() bool {
	return b.Volume != "" && len(b.Volume) <= 256 && utf8.ValidString(b.Volume) && b.Next >= 0
}

// CheckContinuity compares a durable boundary with the journal as it is
// now: same volume and journal, the oldest kept change no newer than the
// boundary and no rewind. Anything else returns ErrContinuity.
func CheckContinuity(since Boundary, volume string, journal uint64, lowest, next int64) error {
	switch {
	case !since.valid():
		return fmt.Errorf("%w: invalid boundary", ErrContinuity)
	case volume != since.Volume:
		return fmt.Errorf("%w: volume changed", ErrContinuity)
	case journal != since.Journal:
		return fmt.Errorf("%w: change journal was recreated", ErrContinuity)
	case lowest > since.Next:
		return fmt.Errorf("%w: change journal wrapped past %d (oldest kept %d)", ErrContinuity, since.Next, lowest)
	case next < since.Next:
		return fmt.Errorf("%w: change journal moved backwards", ErrContinuity)
	}
	return nil
}

// Change is one decoded record payload: a volume extent written with the
// snapshot's bytes, or the end of a round, which is a crash-consistent point.
type Change struct {
	Round    bool
	Offset   int64
	Data     []byte
	Number   uint64
	Boundary Boundary
}

// EncodeExtent stores data at a volume byte offset.
func EncodeExtent(offset int64, data []byte) ([]byte, error) {
	if offset < 0 || len(data) < 1 || len(data) > MaxExtentData || offset > math.MaxInt64-int64(len(data)) {
		return nil, ErrPayload
	}
	out := make([]byte, extentHeader+len(data))
	out[0] = changeExtent
	binary.BigEndian.PutUint64(out[1:], uint64(offset))
	copy(out[extentHeader:], data)
	return out, nil
}

// EncodeRoundEnd marks that every extent changed up to b has been captured.
func EncodeRoundEnd(number uint64, b Boundary) ([]byte, error) {
	if number == 0 || !b.valid() {
		return nil, ErrPayload
	}
	out := make([]byte, 1+8+8+8+2, 1+8+8+8+2+len(b.Volume))
	out[0] = changeRound
	binary.BigEndian.PutUint64(out[1:], number)
	binary.BigEndian.PutUint64(out[9:], b.Journal)
	binary.BigEndian.PutUint64(out[17:], uint64(b.Next))
	binary.BigEndian.PutUint16(out[25:], uint16(len(b.Volume)))
	return append(out, b.Volume...), nil
}

// DecodeChange refuses unknown kinds and any trailing or missing bytes.
func DecodeChange(payload []byte) (Change, error) {
	if len(payload) == 0 {
		return Change{}, ErrPayload
	}
	switch payload[0] {
	case changeExtent:
		if len(payload) <= extentHeader {
			return Change{}, ErrPayload
		}
		off := binary.BigEndian.Uint64(payload[1:])
		if off > math.MaxInt64-uint64(len(payload)) {
			return Change{}, ErrPayload
		}
		return Change{Offset: int64(off), Data: payload[extentHeader:]}, nil
	case changeRound:
		if len(payload) < 27 {
			return Change{}, ErrPayload
		}
		n := int(binary.BigEndian.Uint16(payload[25:]))
		next := binary.BigEndian.Uint64(payload[17:])
		c := Change{Round: true, Number: binary.BigEndian.Uint64(payload[1:]),
			Boundary: Boundary{Volume: string(payload[27:]), Journal: binary.BigEndian.Uint64(payload[9:]), Next: int64(next)}}
		if len(payload) != 27+n || next > math.MaxInt64 || c.Number == 0 || !c.Boundary.valid() {
			return Change{}, ErrPayload
		}
		return c, nil
	}
	return Change{}, ErrPayload
}

// RoundTracker follows applied records on the receiving side. Only a
// sequence ending a round is a point the copy can be started from; extents
// after it belong to a round that is still arriving or was interrupted and
// will be captured again from a newer snapshot.
type RoundTracker struct {
	Consistent uint64 // stream sequence of the last complete round, 0 = the baseline
	Round      uint64
	Boundary   Boundary
	Pending    int // extents applied after the last complete round
	last       uint64
}

// Observe takes each applied record in order.
func (t *RoundTracker) Observe(r Record) (Change, error) {
	if r.Sequence != t.last+1 {
		return Change{}, ErrSequence
	}
	c, err := DecodeChange(r.Payload)
	if err != nil {
		return Change{}, err
	}
	if c.Round {
		// A round repeated after an interruption keeps its number with a
		// newer boundary. Older numbers, a rewind or another journal would
		// mean a stale or forked producer.
		if t.Round != 0 && (c.Number < t.Round || c.Boundary.Next < t.Boundary.Next ||
			c.Boundary.Volume != t.Boundary.Volume || c.Boundary.Journal != t.Boundary.Journal) {
			return Change{}, ErrSequence
		}
		t.Consistent, t.Round, t.Boundary, t.Pending = r.Sequence, c.Number, c.Boundary, 0
	} else {
		t.Pending++
	}
	t.last = r.Sequence
	return c, nil
}
