package main

import (
	"context"
	"os"
	"sort"
	"time"
)

// The read-back of a cutover's last round (rule 400). Reading a whole copy
// back while the services are stopped was most of the downtime. The copy is
// now read back whole while the old server still works. From then on the
// record lists every chunk that is written, and the last round reads back
// exactly those: each chunk of the copy has then been read from the target's
// disk after it was last written, and matched the hash of what the source
// sent.
//
// The proof holds only while nothing else touched the file. It is taken off
// the saved record before the first write of a round and put back when the
// round has finished, so a round that stops part way, a crash or an older
// version leaves none. It names the file's size and time as they were after
// the round closed it: a VM that was started from the copy, a repair or any
// other write changes them. Without a proof the whole copy is read back.

// vmCopyProof says what of a copy was read back.
type vmCopyProof struct {
	// Whole is when the whole copy was read back and matched.
	Whole time.Time `json:"whole"`
	// Unproven are the chunks written since and not read back yet.
	Unproven []int `json:"unproven,omitempty"`
	// Checked is how many chunks the last read-back read.
	Checked int `json:"checked,omitempty"`
	// FileAt and FileSize are the file's when the round closed it.
	FileAt   time.Time `json:"fileAt"`
	FileSize int64     `json:"fileSize"`
}

// vmProofFor is how long the read-back of a whole copy counts.
const vmProofFor = 24 * time.Hour

type vmProofKey struct{}

// vmWithProof lets a Finish that verifies accept the copy's proof.
func vmWithProof(ctx context.Context) context.Context {
	return context.WithValue(ctx, vmProofKey{}, true)
}

func vmProofAccepted(ctx context.Context) bool {
	ok, _ := ctx.Value(vmProofKey{}).(bool)
	return ok
}

// vmProofStands says whether the proof describes the file as it is now.
func vmProofStands(p *vmCopyProof, info os.FileInfo, chunks int) bool {
	if p == nil || info == nil || p.Whole.IsZero() || p.FileAt.IsZero() || !info.ModTime().Equal(p.FileAt) || info.Size() != p.FileSize {
		return false
	}
	for _, index := range p.Unproven {
		if index < 0 || index >= chunks {
			return false
		}
	}
	return true
}

// takeProof moves the record's proof into the sink. The caller has not
// opened the file yet.
func (s *vmLocalSink) takeProof(state *vmCopyState) {
	s.proof, s.unproven = nil, map[int]bool{}
	info, err := os.Stat(s.target)
	if err == nil && state.Complete && vmProofStands(state.Proof, info, len(state.Hashes)) {
		s.proof = state.Proof
		for _, index := range state.Proof.Unproven {
			s.unproven[index] = true
		}
	} else {
		state.Proof = nil
	}
}

// markUnproven notes a chunk that is about to be written. The first one takes
// the proof off the saved record.
func (s *vmLocalSink) markUnproven(index int) error {
	if s.state.Proof != nil {
		s.state.Proof = nil
		if err := saveVMCopyState(s.state); err != nil {
			return err
		}
	}
	if s.unproven == nil {
		s.unproven = map[int]bool{}
	}
	s.unproven[index] = true
	return nil
}

// readBack reads the copy back: what was written since the last whole
// read-back when the caller accepts that and it stands, everything otherwise.
func (s *vmLocalSink) readBack(ctx context.Context) error {
	now := time.Now().UTC()
	s.state.Proof = nil // a read-back that ends early proves nothing
	if p := s.proof; p != nil && vmProofAccepted(ctx) && now.Sub(p.Whole) < vmProofFor && !p.Whole.After(now) {
		chunks := s.unprovenList()
		s.proof = nil
		if err := vmVerifyChunks(ctx, s.disk, s.state, chunks); err != nil {
			return err
		}
		s.proof, s.unproven = &vmCopyProof{Whole: p.Whole, Checked: len(chunks)}, map[int]bool{}
		return nil
	}
	s.proof = nil
	if err := vmVerifyCopy(ctx, s.disk, s.state); err != nil {
		return err
	}
	s.proof, s.unproven = &vmCopyProof{Whole: now, Checked: len(s.state.Hashes)}, map[int]bool{}
	return nil
}

func (s *vmLocalSink) unprovenList() []int {
	chunks := make([]int, 0, len(s.unproven))
	for index := range s.unproven {
		chunks = append(chunks, index)
	}
	sort.Ints(chunks)
	return chunks
}

// keepProof puts the proof into the record of a finished round whose file is
// closed. The caller saves the record.
func (s *vmLocalSink) keepProof() {
	s.state.Proof = nil
	if s.proof == nil {
		return
	}
	info, err := os.Stat(s.target)
	if err != nil {
		return
	}
	proof := *s.proof
	proof.Unproven, proof.FileAt, proof.FileSize = s.unprovenList(), info.ModTime(), info.Size()
	s.state.Proof = &proof
}
