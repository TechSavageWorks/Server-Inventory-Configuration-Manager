package continuousrepl

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// A pause stops delivery, seed transitions and receipts. Capture continues
// against the bounded queue and retained input. Serialize pause locally first
// and resume at the target first. After uncertain I/O reopen both endpoints
// and repeat the same generation before sending anything.
var ErrPaused = errors.New("continuous replication delivery paused")

// SetPaused persists an ordered command. A delayed resume must never clear
// a later pause. An exact retry is safe even after losing the reply.
func (j *journal) SetPaused(id Stream, generation uint64, paused bool) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.check(id); err != nil {
		return err
	}
	s := j.state
	if generation == 0 {
		return ErrSequence
	}
	if generation == s.PauseGeneration && paused == s.Paused {
		return nil
	}
	if generation <= s.PauseGeneration || generation-s.PauseGeneration != 1 || paused == s.Paused {
		return ErrSequence
	}
	s.PauseGeneration = generation
	s.Paused = paused
	return j.commit(s)
}

// These compact replies are for use inside an authenticated, pinned channel.
// A digest alone does not identify the endpoint. Distinct tags and exact
// lengths prevent confusing seed confirmation with data acknowledgment.
func (a SeedReceipt) MarshalBinary() ([]byte, error) {
	if err := a.id.validate(); err != nil {
		return nil, err
	}
	root := a.id.genesis()
	return append([]byte("CRS1"), root[:]...), nil
}

// VerifySeedReply checks a trusted peer's reply against the requested seed.
func (id Stream) VerifySeedReply(raw []byte) (SeedReceipt, error) {
	proof := SeedReceipt{id}
	expected, err := proof.MarshalBinary()
	if err != nil {
		return SeedReceipt{}, err
	}
	if !bytes.Equal(raw, expected) {
		return SeedReceipt{}, ErrSeed
	}
	return proof, nil
}

func (a Receipt) MarshalBinary() ([]byte, error) {
	if err := a.Stream.validate(); err != nil {
		return nil, err
	}
	if a.Sequence == 0 {
		return nil, ErrSequence
	}
	root := a.Stream.genesis()
	raw := append([]byte("CRA1"), root[:]...)
	raw = binary.BigEndian.AppendUint64(raw, a.Sequence)
	return append(raw, a.digest[:]...), nil
}

// VerifyReply accepts only the exact record sent. Source.Acknowledge must
// still validate its retained prefix and flush before recycling any space.
func (r Record) VerifyReply(raw []byte) (Receipt, error) {
	if !r.valid() {
		return Receipt{}, ErrPayload
	}
	a := r.receipt()
	expected, err := a.MarshalBinary()
	if err != nil {
		return Receipt{}, err
	}
	if !bytes.Equal(raw, expected) {
		return Receipt{}, ErrPayload
	}
	return a, nil
}
