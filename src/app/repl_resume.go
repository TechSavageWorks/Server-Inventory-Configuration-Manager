package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Resuming an interrupted full pass (rule 213). A round that reads a disk
// in full (the first copy, a tracking check, tracking unavailable) keeps a
// pass record: the change tracking base read before that round's shadow
// copy (journal mark, volume bitmap, file locations) and how far the pass
// got on the disk. Chunks are written in disk order and the offset is
// saved only after the receiver checkpointed them, so every chunk before
// the offset holds the data of the pass's base or later. When a round is
// interrupted (an update, an agent or receiver restart, a network drop),
// the next round reads only what changed since that base before the
// offset, and everything from the offset on. The base never moves until a
// round finishes, so further interruptions keep resuming. A base tracking
// cannot follow (the journal wrapped, the volume changed) starts a new pass.

// replPassRecord is one disk's unfinished full or incremental pass.
// The tracking base is frozen at the first snapshot. For an incremental
// pass, also retain the ranges that were owed before that snapshot.
type replPassRecord struct {
	Disk        string                     `json:"disk"`
	Started     time.Time                  `json:"started"`
	Offset      int64                      `json:"offset"` // disk bytes copied in order
	Rounds      int                        `json:"rounds"` // rounds that resumed it
	Volumes     map[string]replVolumeTrack `json:"volumes"`
	Layout      map[string]replPassVolume  `json:"layout,omitempty"`
	Incremental bool                       `json:"incremental,omitempty"`
	Owed        []vmCopyRange              `json:"owed,omitempty"`
	Proof       string                     `json:"proof,omitempty"`
}

type replPassVolume struct {
	Start  int64  `json:"start"`
	Length int64  `json:"length"`
	Digest string `json:"digest"`
}

func replVolumeProof(bitmap []byte, locations []uint64) string {
	h := sha256.New()
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(len(bitmap)))
	h.Write(b[:])
	h.Write(bitmap)
	for _, v := range locations {
		binary.LittleEndian.PutUint64(b[:], v)
		h.Write(b[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Store no connection details or pairing codes. A restarted job may skip
// data only when its mapping, tracking base, and the receiver's chunk
// hashes still agree. An incremental pass also relies on unchanged chunks
// past the cursor, so the proof covers the entire target in that case.
func replResumeIdentity(spec replJobSpec, disk replDiskMap) string {
	data, _ := json.Marshal([]any{spec.ID, disk, strings.ToLower(spec.Receiver.Address), strings.ToLower(spec.Receiver.Thumbprint)})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (p replPassRecord) proof(identity string, state *vmCopyState) string {
	return p.proofAs("pass-v3", identity, state)
}

// proves says whether the copy is still what the pass left. Versions up to
// 3.6.53 saved the older form.
func (p replPassRecord) proves(identity string, state *vmCopyState) bool {
	return p.Proof != "" && (p.proof(identity, state) == p.Proof || p.proofAs("pass-v2", identity, state) == p.Proof)
}

// proofAs leaves the chunks a resumed pass reads again anyway out of pass-v3:
// a stop can cut off a write the receiver already made, and its hash then
// differs from the saved one without anything being wrong (rule 427).
func (p replPassRecord) proofAs(version, identity string, state *vmCopyState) string {
	if identity == "" || state == nil || state.ChunkSize <= 0 || state.Size <= 0 || p.Offset <= 0 || p.Offset > state.Size ||
		(p.Offset != state.Size && p.Offset%state.ChunkSize != 0) || int64(len(state.Hashes)) != (state.Size-1)/state.ChunkSize+1 {
		return ""
	}
	p.Proof, p.Rounds = "", 0
	h := sha256.New()
	if err := json.NewEncoder(h).Encode([]any{version, identity, state.Source, state.Size, state.ChunkSize, p}); err != nil {
		return ""
	}
	limit := (p.Offset-1)/state.ChunkSize + 1
	if p.Incremental {
		limit = int64(len(state.Hashes))
	}
	pending, next := []vmCopyRange(nil), 0
	if p.Incremental && version != "pass-v2" {
		pending = replMergeRanges(p.pending())
	}
	for i, hash := range state.Hashes[:limit] {
		start := int64(i) * state.ChunkSize
		for next < len(pending) && pending[next].Start+pending[next].Length <= start {
			next++
		}
		if next < len(pending) && pending[next].Start < start+state.ChunkSize && start >= p.Offset {
			h.Write([]byte{1})
			continue
		}
		if hash == "" && int64(i)*state.ChunkSize < p.Offset {
			return ""
		}
		h.Write([]byte(hash))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p *replPassRecord) valid(size int64) bool {
	if p == nil || p.Offset <= 0 || p.Offset > size || len(p.Proof) != sha256.Size*2 || len(p.Volumes) == 0 || len(p.Layout) != len(p.Volumes) {
		return false
	}
	for key := range p.Volumes {
		v := p.Layout[key]
		if v.Start < 0 || v.Start >= size || v.Length <= 0 || v.Length > size-v.Start || len(v.Digest) != sha256.Size*2 {
			return false
		}
	}
	for _, r := range p.Owed {
		if r.Start < 0 || r.Start >= size || r.Length <= 0 || r.Length > size-r.Start {
			return false
		}
	}
	return true
}

// Re-read all changes since the frozen snapshot, including writes before
// the cursor. Only the *old* pending work is clipped to the saved offset.
func (p *replPassRecord) pending() []vmCopyRange {
	var tail []vmCopyRange
	for _, r := range p.Owed {
		end := r.Start + r.Length
		if r.Start < p.Offset {
			r.Start = p.Offset
		}
		if end > r.Start {
			tail = append(tail, vmCopyRange{Start: r.Start, Length: end - r.Start})
		}
	}
	return tail
}

// A copy receives one of these only for a Windows disk with usable tracking.
// Its methods run on the single ordered writer, after the sink has opened
// or successfully saved a checkpoint. Reading ahead is never confirmation.
type replPassWriter struct {
	pass     *replPassRecord
	identity string
	store    *replTrackStore
	prepare  func() error
	log      func(string)
	failed   bool
}

// wholeCompare reports a pass that began by reading the whole disk, so its
// checkpoint says that everything before it was compared.
func (w *replPassWriter) wholeCompare() bool { return w != nil && !w.pass.Incremental }

// replRescanStarter is a platform whose rescans can resume (rule 406).
type replRescanStarter interface{ StartRescan(job string) error }

// StartRescan forgets what earlier rounds knew, so the next round reads every
// disk whole and its checkpoints belong to this rescan alone. A volume whose
// tracking was turned off stays that way.
func (s *replTrackStore) StartRescan() error {
	old := s.Load()
	if err := s.Forget(); err != nil {
		return err
	}
	kept := replTrackState{Volumes: map[string]replVolumeTrack{}}
	for key, volume := range old.Volumes {
		if volume.Disabled != "" {
			kept.Volumes[key] = volume
		}
	}
	if len(kept.Volumes) == 0 {
		return nil
	}
	return s.Save(kept)
}

const replUnfamiliarText = "the copy on the target is not from a round this server remembers, so one of them was probably restored from a checkpoint or a backup"

// proven reports a pass that check compares with every hash of the copy, which
// says more than the name of its round.
func (w *replPassWriter) proven() bool { return w != nil && w.pass.Offset > 0 }

// drop ends a pass whose base no longer fits, so nothing resumes from it.
func (w *replPassWriter) drop(why string) {
	if w == nil {
		return
	}
	w.log(fmt.Sprintf("Disk %s: %s. Comparing the whole disk.", w.pass.Disk, why))
	w.failed = true
	w.store.RemovePass(w.pass.Disk)
}

func (w *replPassWriter) check(state *vmCopyState, resumed bool) bool {
	if w == nil || w.pass.Offset == 0 {
		return true
	}
	if resumed && w.pass.valid(state.Size) && w.pass.proves(w.identity, state) {
		w.log(fmt.Sprintf("Disk %s: matched the receiver checkpoint at %s. Checking newer changes.", w.pass.Disk, vmFormatBytes(w.pass.Offset)))
		return true
	}
	w.log(fmt.Sprintf("Disk %s: the receiver copy or mapping changed. Comparing the whole disk.", w.pass.Disk))
	w.failed = true
	w.store.RemovePass(w.pass.Disk)
	return false
}

func (w *replPassWriter) save(state *vmCopyState, offset int64) bool {
	if w == nil || w.failed || offset <= 0 {
		return false
	}
	if offset < w.pass.Offset {
		return false
	}
	next := *w.pass
	next.Offset = offset
	var err error
	if w.prepare != nil {
		err = w.prepare()
		w.prepare = nil
	}
	if err == nil {
		next.Proof = next.proof(w.identity, state)
		if !next.valid(state.Size) {
			err = fmt.Errorf("the checkpoint is incomplete")
		} else {
			err = w.store.SavePass(&next)
		}
	}
	if err != nil {
		w.failed = true
		w.log(fmt.Sprintf("Disk %s: could not save resume information (%v). The next round will compare again.", next.Disk, err))
		w.store.RemovePass(next.Disk)
		return false
	}
	*w.pass = next
	return true
}

var replPassDisk = regexp.MustCompile(`^[0-9]{1,3}$`)
var replPassVolumeKey = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func (s *replTrackStore) passPath(disk string) string {
	return filepath.Join(s.dir, "pass-"+disk+".json")
}

// passKey names a volume's base files of a pass beside its tracking files.
func replPassKey(volume string) string { return volume + ".pass" }

func (s *replTrackStore) LoadPass(disk string) *replPassRecord {
	if !replPassDisk.MatchString(disk) {
		return nil
	}
	raw, err := os.ReadFile(s.passPath(disk))
	if err != nil {
		return nil
	}
	var record replPassRecord
	if json.Unmarshal(raw, &record) != nil || record.Disk != disk || record.Volumes == nil || record.Offset < 0 {
		return nil
	}
	for key := range record.Volumes {
		if !replPassVolumeKey.MatchString(key) {
			return nil
		}
	}
	return &record
}

func (s *replTrackStore) SavePass(record *replPassRecord) error {
	if record == nil || !replPassDisk.MatchString(record.Disk) {
		return fmt.Errorf("not a disk pass record")
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	return replWriteFileAtomic(s.passPath(record.Disk), raw)
}

// RemovePass drops a disk's pass record and its base files once a round
// finished the pass.
func (s *replTrackStore) RemovePass(disk string) {
	record := s.LoadPass(disk)
	if record != nil {
		for key := range record.Volumes {
			os.Remove(s.bitmapPath(replPassKey(key)))
			os.Remove(s.locationsPath(replPassKey(key)))
			s.RemoveFolders(replPassKey(key))
		}
	}
	os.Remove(s.passPath(disk))
}

// replResumeRanges is what a resumed round reads of one volume: what
// changed since the pass's base anywhere in the volume, and the whole of
// the volume from the offset on.
func replResumeRanges(start, length, offset int64, changed []vmCopyRange) []vmCopyRange {
	end := start + length
	out := []vmCopyRange{}
	for _, r := range changed {
		s, e := r.Start, r.Start+r.Length
		if s < start {
			s = start
		}
		if e > end {
			e = end
		}
		if e > s {
			out = append(out, vmCopyRange{Start: s, Length: e - s})
		}
	}
	from := offset
	if from < start {
		from = start
	}
	if from < end {
		out = append(out, vmCopyRange{Start: from, Length: end - from})
	}
	return replMergeRanges(out)
}

// replPassOffset is how far a round got on a disk, from its progress: the
// chunks before Done were each read and either matched the receiver or
// were written and checkpointed.
func replPassOffset(done int, chunkSize, size int64) int64 {
	offset := int64(done) * chunkSize
	if offset > size {
		offset = size
	}
	if offset < 0 {
		offset = 0
	}
	return offset
}
