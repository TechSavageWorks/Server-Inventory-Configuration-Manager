package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// The disk copy engine copies a source disk into a dynamic VHDX in fixed
// chunks and records each chunk's SHA-256 in a state file beside the target.
// A stopped copy resumes where it stopped; a repeat run over a finished copy
// is a delta pass that rewrites only the chunks whose hash changed, so a
// final pass after the source VM is shut down is short. Zero chunks are not
// written, which keeps the VHDX sparse.

const (
	vmCopyChunkSize    = 4 << 20
	vmCopyStateVersion = 1
	vmCopyZeroHash     = "zero"
	vmCopyReadRetries  = 4
)

type vmCopyState struct {
	Version   int      `json:"version"`
	Source    string   `json:"source"`
	Target    string   `json:"target"`
	Size      int64    `json:"size"`
	ChunkSize int64    `json:"chunkSize"`
	Hashes    []string `json:"hashes"`
	Passes    int      `json:"passes"`
	// ChangeID is the vSphere changed-block tracking ID the copy matches,
	// so the next round asks only for blocks changed since then.
	ChangeID string `json:"changeId,omitempty"`
	// Round names the replication round (job and recovery point) the
	// finished copy holds, so copies of several disks can be checked to
	// come from the same moment before a VM is started from them.
	Round string `json:"round,omitempty"`
	// Machine describes the computer the copy came from (replication).
	Machine *vmSourceMachine `json:"machine,omitempty"`
	// PointAt is when the round that made the finished copy began (its
	// snapshot), the same for every disk of the round: the recovery point
	// the copy holds (vmpoints.go).
	PointAt time.Time `json:"pointAt,omitempty"`
	// Writer names the sender (a replication job's ID) whose rounds last
	// wrote the copy through a receiver, so the receiver can trust its own
	// record when that sender asks to compare again (vmReceiverTrustsRecord).
	Writer string `json:"writer,omitempty"`
	// Compared names the rescan (vmReceiverOpen.RescanID) that last compared
	// the whole copy with its record, so an interrupted round of the same
	// rescan doesn't compare it again and a new rescan always does.
	Compared string `json:"compared,omitempty"`
	// Seed says the copy started from a restored copy already on this side
	// (vmseed.go): its hashes are what that file holds, and the first round
	// that opens it adopts its source and sends only chunks that differ.
	Seed     *vmSeedOrigin `json:"seed,omitempty"`
	Complete bool          `json:"complete"`
	Verified bool          `json:"verified"`
	Updated  time.Time     `json:"updated"`
	// LiveSince is when live capture batches (vmcopy_live.go, rule 343)
	// began changing the copy since its last recovery point; zero when
	// none did. Their journal stays open until it is sealed.
	LiveSince time.Time `json:"liveSince,omitempty"`
	// Proof is what was read back of the copy (vmcopy_proof.go).
	Proof *vmCopyProof `json:"proof,omitempty"`
	// Present only on the reply to a measured raw final round. Never a verification proof.
	RawRead *vmFinalMeasure `json:"rawRead,omitempty"`
}

type vmCopyProgress struct {
	// PlannedRead counts selected chunk bytes, including any missing hashes.
	// SavedRead counts only selected bytes confirmed in disk order.
	ExtraRead     int64 `json:"extraRead,omitempty"`
	PlannedRead   int64 `json:"plannedRead,omitempty"`
	SavedRead     int64 `json:"savedRead,omitempty"`
	ResumeAt      int64 `json:"resumeAt,omitempty"`
	ResumeSaved   bool  `json:"resumeSaved,omitempty"`
	ResumeFailed  bool  `json:"resumeFailed,omitempty"`
	TrackedResume bool  `json:"trackedResume,omitempty"`
	Pass          int   `json:"pass"`
	Chunks        int   `json:"chunks"`
	Done          int   `json:"done"`
	BytesRead     int64 `json:"bytesRead"`
	BytesWritten  int64 `json:"bytesWritten"`
	Changed       int   `json:"changed"`
	Zero          int   `json:"zero"`
	// BytesSent is what crossed the network after compression, when the
	// sink sends over a network.
	BytesSent int64 `json:"bytesSent,omitempty"`
	// VerifyDone and VerifyTotal count the chunks read back while a
	// finished copy is verified; VerifyTotal is 0 until verify starts.
	VerifyDone  int `json:"verifyDone,omitempty"`
	VerifyTotal int `json:"verifyTotal,omitempty"`
	// VerifyBytes and VerifyTotalBytes are the same in bytes, and
	// VerifyStarted is when the read-back began, so a verify shows the
	// same bar, speed and time left as the copy before it.
	VerifyBytes      int64     `json:"verifyBytes,omitempty"`
	VerifyTotalBytes int64     `json:"verifyTotalBytes,omitempty"`
	VerifyStarted    time.Time `json:"verifyStarted,omitempty"`
	// WorkTotal is how many bytes of this pass hold data in use (the
	// chunks it reads that overlap Work, or every chunk it reads when Work
	// is nil), and WorkDone how many of those are done, so a progress bar
	// of a large, mostly empty disk moves with the data, not its size.
	WorkTotal int64 `json:"workTotal,omitempty"`
	WorkDone  int64 `json:"workDone,omitempty"`
	// Saved is how many chunks from the start of the disk the target had
	// saved at the last checkpoint, so an interrupted pass can resume
	// there (rule 213). It never counts a chunk the target may have lost.
	Saved      int   `json:"saved,omitempty"`
	SavedBytes int64 `json:"savedBytes,omitempty"`
}

// vmResumeFloor is a sink that can lose chunks it acknowledged (a receiver
// that restarted before saving them): ResumeFloor is the lowest chunk it
// may have lost in this pass, or -1.
type vmResumeFloor interface {
	ResumeFloor() int
}

// vmVerifyBytesOf is how many bytes of a copy of size bytes in chunks of
// chunk bytes the first done chunks hold.
func vmVerifyBytesOf(done int, chunk, size int64) int64 {
	n := int64(done) * chunk
	if n > size {
		n = size
	}
	if n < 0 {
		n = 0
	}
	return n
}

type vmVerifyProgressKey struct{}

// vmWithVerifyProgress gives vmVerifyCopy a function to report how many
// chunks it has read back, so a long verify is not a silent 100%.
func vmWithVerifyProgress(ctx context.Context, progress func(done, total int)) context.Context {
	return context.WithValue(ctx, vmVerifyProgressKey{}, progress)
}

// vmSentCounter is a sink that counts the bytes it sent over the network.
type vmSentCounter interface {
	SentBytes() int64
}

type vmCopyOptions struct {
	// resume is used only by a replication source with a tracking base.
	resume       *replPassWriter
	keepFinished bool
	ChunkSize    int64
	// Verify reads the finished VHDX back and compares every chunk hash.
	Verify bool
	// VerifyWritten lets Verify read back only what was written since the
	// whole copy was last read back and matched (vmcopy_proof.go).
	VerifyWritten bool
	Progress      func(vmCopyProgress)
	// Ranges limits a delta pass to these byte ranges (from changed block
	// tracking); nil means read the whole disk.
	Ranges []vmCopyRange
	// ZeroOutside says that, on a first pass with Ranges, everything outside
	// the ranges is known to be unallocated (zero) on the source.
	ZeroOutside bool
	// Work, when set, names the areas that hold data in use; it only
	// shapes WorkTotal and WorkDone in the progress, never what is read.
	Work []vmCopyRange
	// ChangeID is recorded when the pass completes.
	ChangeID string
	// Round is recorded when the pass completes (see vmCopyState.Round).
	Round string
	// KnownRounds are the rounds the copy may hold for Ranges to count from.
	// A copy that holds another one comes from a time the source does not
	// remember, or the source from one before it (either was restored from a
	// checkpoint or a backup), so the whole disk is compared (rule 412).
	KnownRounds []string
	// Machine is recorded with the round (see vmCopyState.Machine).
	Machine *vmSourceMachine
	// PointAt is recorded when the pass completes (vmCopyState.PointAt);
	// zero is when this pass began.
	PointAt time.Time
	// Activity, when set, is called after every chunk ("copying") and
	// before the receiver finishes the copy ("finishing"), so a watchdog
	// can tell a stalled pass from a slow one.
	Activity func(phase string)
	// retryDelay is shortened by tests.
	retryDelay time.Duration
	// Tests interrupt at a deterministic chunk boundary. Windows may return
	// the same clock reading for multiple writes, even one nanosecond apart.
	checkpointEachChunk bool
}

type vmCopyRange struct {
	Start  int64 `json:"start"`
	Length int64 `json:"length"`
}

type vmCopyResult struct {
	State    vmCopyState    `json:"state"`
	Progress vmCopyProgress `json:"progress"`
	Resumed  bool           `json:"resumed"`
	// Unfamiliar: the copy held a round the source does not know, so the
	// whole disk was compared (vmCopyOptions.KnownRounds).
	Unfamiliar bool `json:"unfamiliar,omitempty"`
	// ChangedChunks lists the chunks whose content changed in this pass
	// (not those copied for the first time).
	ChangedChunks   []int     `json:"-"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	DurationSeconds float64   `json:"durationSeconds,omitempty"`
	VerifySeconds   float64   `json:"verifySeconds,omitempty"`
}

func vmCopyKnowsRound(round string, known []string) bool {
	if round == "" || len(known) == 0 {
		return true
	}
	for _, k := range known {
		if k == round {
			return true
		}
	}
	return false
}

func vmCopyStatePath(target string) string { return target + ".copy.json" }

func loadVMCopyState(target string) (*vmCopyState, error) {
	raw, err := vmReadRecordFile(vmCopyStatePath(target))
	if err != nil {
		return nil, err
	}
	state := &vmCopyState{}
	if err := json.Unmarshal(raw, state); err != nil {
		return nil, fmt.Errorf("the copy record %s is damaged: %w", vmCopyStatePath(target), err)
	}
	if state.Version != vmCopyStateVersion || state.ChunkSize <= 0 || int64(len(state.Hashes)) != (state.Size+state.ChunkSize-1)/state.ChunkSize {
		return nil, fmt.Errorf("the copy record %s does not match this version", vmCopyStatePath(target))
	}
	return state, nil
}

func saveVMCopyState(state *vmCopyState) error {
	state.Updated = time.Now().UTC()
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	name := vmCopyStatePath(state.Target)
	vmRemoveStaleRecordTemps(name)
	return vmReplaceRecord(name, raw)
}

// vmCopySink is where copied chunks go: a VHDX on this computer, or one on
// a receiver across the network. The sink keeps the authoritative copy
// record; the engine works on the copy Open returns.
type vmCopySink interface {
	// Open creates or resumes the target for this source.
	Open(source string, size, chunkSize int64) (state *vmCopyState, resumed bool, err error)
	// Write stores one chunk whose hash changed. A zero chunk overwrites
	// earlier data only where some was written. It returns bytes written.
	Write(index int, data []byte, hash string) (int64, error)
	// Checkpoint saves progress so a stopped copy resumes here.
	Checkpoint(state *vmCopyState) error
	// Finish flushes, optionally verifies every chunk and saves the record.
	Finish(ctx context.Context, state *vmCopyState, verify bool) (*vmCopyState, error)
	Close() error
}

// vmLocalSink writes a VHDX file and its copy record on this computer.
type vmLocalSink struct {
	target string
	// fixed makes a new target a fixed VHDX (every block allocated up front)
	// instead of a dynamic one (rule 277). An existing target keeps its type.
	fixed bool
	disk  *vhdxFile
	state *vmCopyState
	// points keeps recovery points (vmpoints.go); nil or Keep 0 keeps none
	// and removes any left from earlier rounds, which a round without its
	// journal would make wrong.
	points *vmPointOptions
	// pointAt replaces the finished copy's PointAt (going back to a point).
	pointAt time.Time
	// keepAtLeast journals survive pruning (going back keeps its own).
	keepAtLeast int
	journal     *vmUndoJournal
	// prior is the whole copy this round started from, the point the
	// round's journal restores; nil when there is none to keep.
	prior     *vmPointMark
	noPoints  bool
	sinceFree int64
	// live takes live capture batches (vmcopy_live.go): they keep one
	// journal open across batches instead of a point each.
	live bool
	// proof is the record's proof while the copy is open, and unproven the
	// chunks written since (vmcopy_proof.go).
	proof    *vmCopyProof
	unproven map[int]bool
}

// startPoints decides, once a copy is open, whether this round keeps the
// point it starts from.
func (s *vmLocalSink) startPoints(state *vmCopyState) error {
	if !s.points.enabled() {
		return vmDropCopyPoints(s.target)
	}
	open := filepath.Join(vmPointsDir(s.target), vmPointsOpenName)
	if state.Complete {
		if handled, err := s.liveOpen(state); handled {
			return err
		}
		os.Remove(open) // a leftover of a round whose record was saved after
		at := state.PointAt
		if at.IsZero() {
			at = state.Updated
		}
		s.prior = &vmPointMark{At: at, Round: state.Round, Verified: state.Verified}
		return nil
	}
	if _, err := os.Stat(open); err == nil {
		journal, err := vmOpenUndoJournal(open, true)
		if err != nil {
			// Without it the earlier points no longer match the copy.
			s.points.log(fmt.Sprintf("%s: the recovery points were removed because the open journal could not be read: %v", filepath.Base(s.target), err))
			return vmDropCopyPoints(s.target)
		}
		s.journal = journal
		mark := journal.header.Restores
		s.prior = &mark
		return nil
	}
	// Part way through a round that kept nothing: older points no longer
	// match what the copy will hold.
	return vmDropCopyPoints(s.target)
}

// keepOriginal saves a chunk's content before Write replaces it.
func (s *vmLocalSink) keepOriginal(index int, offset int64, length int64, hash string) error {
	if s.prior == nil || s.noPoints {
		return nil
	}
	previous := s.state.Hashes[index]
	if previous == "" || previous == hash {
		return nil
	}
	if s.journal == nil {
		journal, err := vmCreateUndoJournal(s.target, vmPointHeader{Source: s.state.Source, Size: s.state.Size, ChunkSize: s.state.ChunkSize, Restores: *s.prior, Created: s.points.clock().UTC()})
		if err != nil {
			return fmt.Errorf("keeping the recovery point: %w", err)
		}
		s.journal = journal
	}
	if _, saved := s.journal.records[index]; saved {
		return nil
	}
	s.sinceFree += length
	if s.sinceFree >= vmPointsCheckFree {
		s.sinceFree = 0
		folder := filepath.Dir(s.target)
		if s.points.short(folder) {
			vmPruneCopyPoints(s.target, &vmPointOptions{Policy: vmPointPolicy{Keep: 0, MinFreePercent: s.points.Policy.MinFreePercent, MinFreeGB: s.points.Policy.MinFreeGB}, Free: s.points.Free, Log: s.points.Log, now: s.points.now}, 0)
			if s.points.short(folder) {
				// No room even without the older points: stop keeping
				// points rather than fill the volume. The copy goes on.
				s.journal.Close()
				s.journal, s.noPoints = nil, true
				vmDropCopyPoints(s.target)
				s.points.log(fmt.Sprintf("%s: recovery points were turned off for this round and removed, because the volume of %s is short of free space.", filepath.Base(s.target), folder))
				return nil
			}
		}
	}
	data := make([]byte, length)
	actual := vmCopyZeroHash
	if previous != vmCopyZeroHash {
		if err := vmReadTargetAt(s.disk, data, offset); err != nil {
			return fmt.Errorf("reading %s to keep its recovery point: %w", s.target, err)
		}
		if !vmIsZero(data) {
			sum := sha256.Sum256(data)
			actual = hex.EncodeToString(sum[:])
		}
	}
	if err := s.journal.save(index, data, actual); err != nil {
		return fmt.Errorf("keeping the recovery point: %w", err)
	}
	return nil
}

// finishPoints seals the round's journal (an empty one when nothing
// changed, so every disk of the VM has the point) and prunes.
func (s *vmLocalSink) finishPoints() {
	if s.prior == nil || s.noPoints {
		return
	}
	if s.journal == nil {
		journal, err := vmCreateUndoJournal(s.target, vmPointHeader{Source: s.state.Source, Size: s.state.Size, ChunkSize: s.state.ChunkSize, Restores: *s.prior, Created: s.points.clock().UTC()})
		if err != nil {
			s.points.log(fmt.Sprintf("%s: the recovery point before this round was not kept: %v", filepath.Base(s.target), err))
			vmDropCopyPoints(s.target)
			return
		}
		s.journal = journal
	}
	if err := s.journal.seal(); err != nil {
		s.points.log(fmt.Sprintf("%s: the recovery point before this round was not kept: %v", filepath.Base(s.target), err))
		vmDropCopyPoints(s.target)
	}
	s.journal = nil
	vmPruneCopyPoints(s.target, s.points, s.keepAtLeast)
}

func (s *vmLocalSink) Open(source string, size, chunkSize int64) (*vmCopyState, bool, error) {
	target, err := filepath.Abs(s.target)
	if err != nil {
		return nil, false, err
	}
	s.target = target
	state, stateErr := loadVMCopyState(target)
	_, targetErr := os.Stat(target)
	switch {
	case targetErr == nil && stateErr == nil:
		s.takeProof(state) // before opening, which changes the file's time
		rehash := false
		if vmIsSeedRecord(state) {
			if rehash, err = vmSeedAdoptSource(state, source, size, chunkSize); err != nil {
				return nil, false, err
			}
		}
		if state.Size != size || state.ChunkSize != chunkSize {
			return nil, false, fmt.Errorf("%s was copied from a %s disk; this source is %s. Choose a new target file", target, vmFormatBytes(state.Size), vmFormatBytes(size))
		}
		if state.Source != source {
			return nil, false, fmt.Errorf("%s was copied from %s, not %s. Choose a new target file", target, state.Source, source)
		}
		disk, err := openVHDX(target, false)
		if err != nil {
			return nil, false, err
		}
		if disk.Size() != size {
			disk.Close()
			return nil, false, fmt.Errorf("%s does not match its copy record", target)
		}
		if rehash {
			if err := vmRescanHashes(context.Background(), disk, state, nil); err != nil {
				disk.Close()
				return nil, false, err
			}
			s.proof, s.unproven = nil, nil
		}
		if state.Seed != nil && state.Passes == 0 {
			if err := saveVMCopyState(state); err != nil {
				disk.Close()
				return nil, false, err
			}
		}
		s.disk, s.state = disk, state
		if err := s.startPoints(state); err != nil {
			disk.Close()
			s.disk = nil
			return nil, false, err
		}
		return vmCopyStateClone(state), true, nil
	case targetErr == nil:
		return nil, false, fmt.Errorf("%s already exists and was not created by this copy; choose a new file name so nothing is overwritten", target)
	case !os.IsNotExist(targetErr):
		return nil, false, targetErr
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return nil, false, err
	}
	if s.fixed {
		if why := vmFixedSpaceProblem(filepath.Dir(target), size); why != "" {
			return nil, false, errors.New(why)
		}
	}
	disk, err := createVHDXWithBlockSize(target, size, vhdxBlockSizeForChunk(chunkSize), s.fixed)
	if err != nil {
		return nil, false, err
	}
	chunks := (size + chunkSize - 1) / chunkSize
	state = &vmCopyState{Version: vmCopyStateVersion, Source: source, Target: target, Size: size, ChunkSize: chunkSize, Hashes: make([]string, chunks)}
	if err := saveVMCopyState(state); err != nil {
		disk.Close()
		os.Remove(target)
		return nil, false, err
	}
	s.disk, s.state = disk, state
	vmDropCopyPoints(target) // never left by a copy of another disk
	return vmCopyStateClone(state), false, nil
}

func vmCopyStateClone(state *vmCopyState) *vmCopyState {
	clone := *state
	clone.Hashes = append([]string(nil), state.Hashes...)
	return &clone
}

func (s *vmLocalSink) Write(index int, data []byte, hash string) (int64, error) {
	if index < 0 || index >= len(s.state.Hashes) {
		return 0, fmt.Errorf("chunk %d is outside the disk", index)
	}
	offset := int64(index) * s.state.ChunkSize
	want := s.state.ChunkSize
	if want > s.state.Size-offset {
		want = s.state.Size - offset
	}
	if int64(len(data)) != want {
		return 0, fmt.Errorf("chunk %d is %d bytes, not %d", index, len(data), want)
	}
	if err := s.markUnproven(index); err != nil {
		return 0, err
	}
	if err := s.keepOriginal(index, offset, want, hash); err != nil {
		return 0, err
	}
	written := int64(0)
	if hash != vmCopyZeroHash || s.disk.blockOffset(offset/s.disk.blockSize) != 0 {
		if _, err := s.disk.WriteAt(data, offset); err != nil {
			return 0, fmt.Errorf("writing %s: %w", s.target, err)
		}
		written = int64(len(data))
	}
	s.state.Hashes[index] = hash
	return written, nil
}

func (s *vmLocalSink) Checkpoint(state *vmCopyState) error {
	if err := s.disk.Flush(); err != nil {
		return err
	}
	s.state.Passes, s.state.Complete, s.state.Verified = state.Passes, false, false
	return saveVMCopyState(s.state)
}

func (s *vmLocalSink) Finish(ctx context.Context, state *vmCopyState, verify bool) (*vmCopyState, error) {
	if err := s.disk.Flush(); err != nil {
		return nil, err
	}
	for index, hash := range s.state.Hashes {
		if hash == "" || hash != state.Hashes[index] {
			s.Checkpoint(state)
			return nil, errors.New("some chunks were never copied; run a full pass without changed-block ranges first")
		}
	}
	s.state.Passes, s.state.ChangeID, s.state.Round, s.state.Complete, s.state.Verified = state.Passes, state.ChangeID, state.Round, true, false
	s.state.Machine = state.Machine
	s.state.PointAt = state.PointAt
	if !s.pointAt.IsZero() {
		s.state.PointAt = s.pointAt
	}
	if s.state.PointAt.IsZero() {
		s.state.PointAt = time.Now().UTC()
	}
	if verify {
		if err := s.readBack(ctx); err != nil {
			saveVMCopyState(s.state)
			return nil, err
		}
		s.state.Verified = true
	}
	seal := s.liveFinish(time.Now().UTC())
	err := s.disk.Close()
	s.disk = nil
	if err != nil {
		return nil, err
	}
	s.keepProof()
	if err := saveVMCopyState(s.state); err != nil {
		return nil, err
	}
	if seal {
		s.finishPoints()
	} else if s.journal != nil {
		// Live batches carry on with this journal; it is sealed later.
		s.journal.file.Sync()
		s.journal.Close()
		s.journal = nil
	}
	return vmCopyStateClone(s.state), nil
}

func (s *vmLocalSink) Close() error {
	if s.disk == nil {
		return nil
	}
	// A failed or stopped comparison already has a durable hold. Close
	// only the handles, including when saving the result was uncertain.
	if s.state != nil && s.state.Writer != vmReceiverComparing {
		saveVMCopyState(s.state)
	}
	s.journal.Close()
	s.journal = nil
	err := s.disk.Close()
	s.disk = nil
	return err
}

// vmCopyDisk copies source into the VHDX at target, creating it or resuming
// and updating an earlier copy of the same source.
func vmCopyDisk(ctx context.Context, source vmCopySource, target string, options vmCopyOptions) (*vmCopyResult, error) {
	return vmCopyTo(ctx, source, &vmLocalSink{target: target}, options)
}

// vmCopyTo copies source into a sink in hashed chunks.
func vmCopyTo(ctx context.Context, source vmCopySource, sink vmCopySink, options vmCopyOptions) (*vmCopyResult, error) {
	if options.ChunkSize <= 0 {
		options.ChunkSize = vmCopyChunkSize
	}
	if options.ChunkSize%vhdxLogicalSector != 0 {
		return nil, errors.New("the chunk size must be a whole number of sectors")
	}
	if options.retryDelay == 0 {
		options.retryDelay = 2 * time.Second
	}
	size := source.Size()
	if size <= 0 {
		return nil, errors.New("the source disk is empty")
	}
	if size%vhdxLogicalSector != 0 {
		return nil, fmt.Errorf("the source is %d bytes, not a whole number of 512-byte sectors", size)
	}
	passStarted := time.Now().UTC()
	state, resumed, err := sink.Open(source.Describe(), size, options.ChunkSize)
	if err != nil {
		return nil, err
	}
	defer sink.Close()
	result := &vmCopyResult{Resumed: resumed}

	progress := vmCopyProgress{Pass: state.Passes + 1, Chunks: len(state.Hashes)}
	if options.Ranges != nil && !options.resume.proven() && !vmCopyKnowsRound(state.Round, options.KnownRounds) {
		result.Unfamiliar = true
		options.resume.drop(replUnfamiliarText)
	}
	if result.Unfamiliar || !options.resume.check(state, resumed) {
		options.Ranges = nil
		options.ZeroOutside = false
		progress.ResumeFailed = true
	} else if options.resume != nil && options.resume.pass.Offset > 0 {
		progress.ResumeAt = options.resume.pass.Offset
		progress.TrackedResume = options.resume.pass.Incremental
	}
	state.Passes++
	state.Complete, state.Verified = false, false
	selected := vmCopySelected(state, options.Ranges)
	if options.ZeroOutside && options.Ranges != nil {
		inRanges := vmCopyInRanges(state, options.Ranges)
		for index, hash := range state.Hashes {
			if hash == "" && !inRanges[index] {
				// Never allocated on the source: the new VHDX already
				// reads zeros here, so record it without sending anything.
				if _, err := sink.Write(index, make([]byte, vmChunkLength(state, index)), vmCopyZeroHash); err != nil {
					return nil, err
				}
				state.Hashes[index] = vmCopyZeroHash
			}
		}
		selected = vmCopySelected(state, options.Ranges)
	}
	for index, read := range selected {
		if read {
			progress.PlannedRead += vmChunkLength(state, index)
		}
	}
	work := selected
	if options.Work != nil {
		inWork := vmCopyInRanges(state, options.Work)
		work = make([]bool, len(selected))
		for index := range selected {
			work[index] = selected[index] && inWork[index]
		}
	}
	// Only a pass told what is in use reports it: without Work the total
	// would be the whole disk, which the job row showed as "2.2 TB in use"
	// for a disk with 250 GB of data (James, 2026-12-09).
	if options.Work != nil {
		for index, w := range work {
			if w {
				progress.WorkTotal += vmChunkLength(state, index)
			}
		}
	}
	lastSave := time.Now()
	sentBase := int64(0)
	counter, counts := sink.(vmSentCounter)
	if counts {
		sentBase = counter.SentBytes()
	}
	report := func() {
		if counts {
			progress.BytesSent = counter.SentBytes() - sentBase
		}
		if options.Progress != nil {
			options.Progress(progress)
		}
	}
	lastProgress := time.Now()
	confirmed := 0
	checkpoint := func() error {
		if err := sink.Checkpoint(state); err != nil {
			return err
		}
		lastSave = time.Now()
		lastProgress = lastSave
		progress.Saved = progress.Done
		if floor, ok := sink.(vmResumeFloor); ok {
			if lost := floor.ResumeFloor(); lost >= 0 && lost < progress.Saved {
				progress.Saved = lost
			}
		}
		if progress.Saved < confirmed {
			confirmed = 0
			progress.SavedRead = 0
		}
		for ; confirmed < progress.Saved; confirmed++ {
			if selected[confirmed] {
				progress.SavedRead += vmChunkLength(state, confirmed)
			}
		}
		progress.SavedBytes = replPassOffset(progress.Saved, state.ChunkSize, state.Size)
		if w := options.resume; w != nil {
			progress.ResumeSaved = w.save(state, progress.SavedBytes)
			progress.ResumeFailed = w.failed
		}
		report()
		return nil
	}
	// Report the size of the pass before any chunk, so a progress bar
	// starts at zero with its total known.
	report()
	// The next chunks are read and hashed while the current one is written
	// (vmCopyReadAhead), so a slow source and a slow target overlap instead
	// of taking turns. Chunks are still written one at a time, in order, and
	// only this loop changes the record.
	chunks, stopReading, sweep := vmSweepSource(ctx, source, sink, state, selected, options)
	defer stopReading()
	for index := range state.Hashes {
		if !selected[index] {
			progress.Done++
			continue
		}
		if err := ctx.Err(); err != nil {
			_ = checkpoint()
			return nil, err
		}
		var item vmCopyChunk
		select {
		case item = <-chunks:
			if ctx.Err() != nil {
				_ = checkpoint()
				return nil, ctx.Err()
			}
		case <-ctx.Done():
			_ = checkpoint()
			return nil, ctx.Err()
		}
		if item.err != nil {
			_ = checkpoint()
			return nil, item.err
		}
		if item.index != index {
			_ = checkpoint()
			return nil, fmt.Errorf("internal error: chunk %d arrived for %d", item.index, index)
		}
		chunk, hash := item.data, item.hash
		if hash == vmCopyZeroHash {
			progress.Zero++
		}
		previous := state.Hashes[index]
		if hash != previous {
			written, err := sink.Write(index, chunk, hash)
			if err != nil {
				item.release()
				_ = checkpoint()
				return nil, err
			}
			progress.BytesWritten += written
			if previous != "" {
				progress.Changed++
				result.ChangedChunks = append(result.ChangedChunks, index)
			}
			state.Hashes[index] = hash
		}
		progress.BytesRead += int64(len(chunk))
		item.release()
		progress.Done++
		if work[index] {
			progress.WorkDone += vmChunkLength(state, index)
		}
		if options.Activity != nil {
			options.Activity("copying")
		}
		if options.checkpointEachChunk || time.Since(lastSave) >= 5*time.Second {
			if err := checkpoint(); err != nil {
				return nil, err
			}
		} else if time.Since(lastProgress) >= time.Second {
			report()
			lastProgress = time.Now()
		}
	}
	// Reopening can reveal writes the receiver acknowledged but did not
	// save. Repair just those chunks from this same snapshot. Never publish
	// a new point with gaps, even on a round without read-back verification.
	if remote, ok := sink.(*vmRemoteSink); ok && remote.held != nil {
		for remote.held != nil {
			session := remote.session
			if err := vmRepairDropped(ctx, source, state, remote.held, sink, &progress, options); err != nil {
				_ = checkpoint()
				return nil, err
			}
			if session != remote.session {
				continue
			}
			remote.lostSet = false
			if err := checkpoint(); err != nil {
				return nil, err
			}
			if session == remote.session {
				remote.held = nil
			}
		}
	}
	for _, hash := range state.Hashes {
		if hash == "" {
			_ = checkpoint()
			return nil, errors.New("some chunks were never copied; run a full pass without changed-block ranges first")
		}
	}
	// The final write or its checkpoint can trigger Pause. There may be
	// no more selected chunks on which to observe it before finishing.
	if err := ctx.Err(); err != nil {
		_ = checkpoint()
		return nil, err
	}
	state.Complete = true
	state.ChangeID, state.Round = options.ChangeID, options.Round
	state.PointAt = options.PointAt
	if state.PointAt.IsZero() {
		state.PointAt = passStarted
	}
	if options.Machine != nil {
		state.Machine = options.Machine
	}
	report()
	if options.Activity != nil {
		options.Activity("finishing")
	}
	finishCtx := ctx
	if options.Verify {
		if options.VerifyWritten {
			ctx = vmWithProof(ctx)
		}
		lastReport := time.Time{}
		finishCtx = vmWithVerifyProgress(ctx, func(done, total int) {
			if options.Activity != nil {
				options.Activity("verifying")
			}
			if done < total && time.Since(lastReport) < time.Second {
				return
			}
			lastReport = time.Now()
			if progress.VerifyStarted.IsZero() {
				progress.VerifyStarted = lastReport
			}
			progress.VerifyDone, progress.VerifyTotal = done, total
			progress.VerifyBytes = vmVerifyBytesOf(done, state.ChunkSize, state.Size)
			progress.VerifyTotalBytes = state.Size
			report()
		})
	}
	finishStarted := time.Now().UTC()
	final, err := sink.Finish(finishCtx, state, options.Verify)
	if err != nil {
		return nil, err
	}
	finished := time.Now().UTC()
	progress.Saved, progress.SavedBytes, progress.SavedRead = progress.Chunks, state.Size, progress.PlannedRead
	// On a multi-disk job a later disk can still fail. Retain the last
	// confirmed position for this disk until the job commits all disks.
	if w := options.resume; w != nil && (progress.ResumeSaved || options.keepFinished) {
		progress.ResumeSaved = w.save(final, state.Size)
		progress.ResumeFailed = w.failed
	}
	result.State, result.Progress = *final, progress
	if sweep != nil {
		stopReading()
		// Publish timing only on the returned, verified result. Do not change
		// the disk record, a future comparison or the receiver's evidence.
		if final.RawRead != nil && final.Verified && final.Complete {
			measured := *final.RawRead
			measured.Source = sweep
			result.State.RawRead = &measured
		}
	}
	result.StartedAt, result.FinishedAt = passStarted, finished
	if d := finished.Sub(passStarted).Seconds(); d > 0 {
		result.DurationSeconds = d
	}
	if options.Verify {
		vStart := progress.VerifyStarted
		if vStart.IsZero() {
			vStart = finishStarted
		}
		if vd := finished.Sub(vStart).Seconds(); vd > 0 {
			result.VerifySeconds = vd
		}
	}
	return result, nil
}

// Read the missing chunks only. A changed source is unsafe to mix into
// an existing snapshot, so stop and let the next round compare it.
func vmRepairDropped(ctx context.Context, source vmCopySource, expected, held *vmCopyState, sink vmCopySink, progress *vmCopyProgress, options vmCopyOptions) error {
	if held == nil || expected == nil || len(held.Hashes) != len(expected.Hashes) || held.Source != expected.Source || held.Size != expected.Size || held.ChunkSize != expected.ChunkSize {
		return errors.New("the reopened receiver does not match this disk")
	}
	var buf []byte
	for index, want := range expected.Hashes {
		if held.Hashes[index] == want {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if want == "" {
			return errors.New("a source chunk is unconfirmed")
		}
		offset := int64(index) * expected.ChunkSize
		length := vmChunkLength(expected, index)
		if int64(cap(buf)) < length {
			buf = make([]byte, length)
		}
		chunk := buf[:length]
		if err := vmReadFull(ctx, source, chunk, offset, options.retryDelay); err != nil {
			return fmt.Errorf("rechecking a missing chunk at %s: %w", vmFormatBytes(offset), err)
		}
		progress.ExtraRead += length
		got := vmCopyZeroHash
		if !vmIsZero(chunk) {
			sum := sha256.Sum256(chunk)
			got = hex.EncodeToString(sum[:])
		}
		if got != want {
			return fmt.Errorf("the source changed at %s while reconnecting. Run another comparison", vmFormatBytes(offset))
		}
		written, err := sink.Write(index, chunk, got)
		if err != nil {
			return err
		}
		progress.BytesWritten += written
		if options.Activity != nil {
			options.Activity("restoring missing chunks")
		}
	}
	return nil
}

// vmCopyReadAhead is how many chunks are read and hashed ahead of the one
// being written.
const vmCopyReadAhead = 3

// vmCopyChunk is one chunk read and hashed ahead of the writer.
type vmCopyChunk struct {
	index   int
	data    []byte
	hash    string
	err     error
	release func()
}

// vmCopyReadChunks reads the selected chunks in order on its own goroutine,
// at most vmCopyReadAhead ahead of the writer. stop ends the reader and
// waits for it, so the source is never read after vmCopyTo returns.
func vmCopyReadChunks(ctx context.Context, source io.ReaderAt, state *vmCopyState, selected []bool, options vmCopyOptions) (<-chan vmCopyChunk, func()) {
	if options.Verify && selected != nil {
		return vmOrderedChunks(ctx, source, state, selected, options.retryDelay)
	}
	readCtx, cancel := context.WithCancel(ctx)
	out := make(chan vmCopyChunk, vmCopyReadAhead)
	free := make(chan []byte, vmCopyReadAhead+1)
	for i := 0; i < vmCopyReadAhead+1; i++ {
		free <- make([]byte, state.ChunkSize)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := range state.Hashes {
			if !selected[index] {
				continue
			}
			var buffer []byte
			select {
			case buffer = <-free:
			case <-readCtx.Done():
				return
			}
			offset := int64(index) * state.ChunkSize
			chunk := buffer[:vmChunkLength(state, index)]
			item := vmCopyChunk{index: index, data: chunk, release: func() { free <- buffer }}
			if err := vmReadFull(readCtx, source, chunk, offset, options.retryDelay); err != nil {
				if readCtx.Err() != nil && ctx.Err() == nil {
					return // stopped by the writer
				}
				item.err = fmt.Errorf("reading the source at %s: %w", vmFormatBytes(offset), err)
			} else if vmIsZero(chunk) {
				item.hash = vmCopyZeroHash
			} else {
				sum := sha256.Sum256(chunk)
				item.hash = hex.EncodeToString(sum[:])
			}
			select {
			case out <- item:
			case <-readCtx.Done():
				return
			}
			if item.err != nil {
				return
			}
		}
	}()
	return out, func() {
		cancel()
		<-done
	}
}

func vmChunkLength(state *vmCopyState, index int) int64 {
	offset := int64(index) * state.ChunkSize
	if state.ChunkSize > state.Size-offset {
		return state.Size - offset
	}
	return state.ChunkSize
}

// vmCopyInRanges marks the chunks that overlap the given byte ranges.
func vmCopyInRanges(state *vmCopyState, ranges []vmCopyRange) []bool {
	marked := make([]bool, len(state.Hashes))
	for _, r := range ranges {
		if r.Length <= 0 || r.Start < 0 || r.Start >= state.Size {
			continue
		}
		last := r.Start + r.Length - 1
		if last >= state.Size {
			last = state.Size - 1
		}
		for index := r.Start / state.ChunkSize; index <= last/state.ChunkSize; index++ {
			marked[index] = true
		}
	}
	return marked
}

// vmCopySelected marks the chunks a pass reads: all of them, or the chunks
// that overlap the changed ranges plus any never copied.
func vmCopySelected(state *vmCopyState, ranges []vmCopyRange) []bool {
	selected := vmCopyInRanges(state, ranges)
	for index, hash := range state.Hashes {
		selected[index] = selected[index] || ranges == nil || hash == ""
	}
	return selected
}

func vmReadFull(ctx context.Context, source io.ReaderAt, p []byte, offset int64, delay time.Duration) error {
	var err error
	for attempt := 0; attempt < vmCopyReadRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay * time.Duration(attempt)):
			}
		}
		var n int
		n, err = source.ReadAt(p, offset)
		if n == len(p) {
			return nil
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return err
}

// vmVerifyCopy reads the copy (a VHDX or a raw disk) back and checks every
// chunk against the hash recorded when it was copied. A chunk that differs
// loses its hash and the record is marked unfinished, so the next pass reads
// it from the source again even when change tracking reports no change.
func vmVerifyCopy(ctx context.Context, disk io.ReaderAt, state *vmCopyState) error {
	chunks, stop := vmOrderedChunks(ctx, disk, state, nil, 0)
	defer stop()
	return vmCompareAll(ctx, state, func(index int) (string, error) {
		item, ok := <-chunks
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !ok || item.index != index {
			return "", errors.New("incomplete or out-of-order copy readback")
		}
		item.release()
		return item.hash, item.err
	})
}

func vmCompareAll(ctx context.Context, state *vmCopyState, read func(int) (string, error)) error {
	report, _ := ctx.Value(vmVerifyProgressKey{}).(func(done, total int))
	total := len(state.Hashes)
	if report != nil {
		report(0, total)
	}
	bad, first := 0, int64(0)
	for index, want := range state.Hashes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if report != nil && index > 0 && index%16 == 0 {
			report(index, total)
		}
		offset := int64(index) * state.ChunkSize
		got, err := read(index)
		if err != nil {
			return err
		}
		if got != want {
			// Forget what the record says this chunk holds, so the next pass
			// reads it from the source again whatever changed-block tracking
			// reports (something wrote to the copy outside this application,
			// and the source has not changed there).
			state.Hashes[index] = ""
			if bad == 0 {
				first = offset
			}
			bad++
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if bad > 0 {
		state.Complete, state.Verified = false, false
		return fmt.Errorf("verification failed at %s: the copy does not match the source (%d of %d chunks differ; the next copy reads them again)", vmFormatBytes(first), bad, total)
	}
	if report != nil {
		report(total, total)
	}
	return nil
}

// vmVerifyChunks does it for the given chunks only.
func vmVerifyChunks(ctx context.Context, disk io.ReaderAt, state *vmCopyState, chunks []int) error {
	buffer := make([]byte, state.ChunkSize)
	report, _ := ctx.Value(vmVerifyProgressKey{}).(func(done, total int))
	total := len(chunks)
	if report != nil {
		report(0, total)
	}
	bad, first := 0, int64(0)
	for done, index := range chunks {
		want := state.Hashes[index]
		if err := ctx.Err(); err != nil {
			return err
		}
		if report != nil && done > 0 && done%16 == 0 {
			report(done, total)
		}
		offset := int64(index) * state.ChunkSize
		length := state.ChunkSize
		if length > state.Size-offset {
			length = state.Size - offset
		}
		chunk := buffer[:length]
		if err := vmReadTargetAt(disk, chunk, offset); err != nil {
			return err
		}
		got := vmOrderedHash(chunk)
		if got != want {
			// Forget what the record says this chunk holds, so the next pass
			// reads it from the source again whatever changed-block tracking
			// reports (something wrote to the copy outside this application,
			// and the source has not changed there).
			state.Hashes[index] = ""
			if bad == 0 {
				first = offset
			}
			bad++
		}
	}
	if bad > 0 {
		state.Complete, state.Verified = false, false
		return fmt.Errorf("verification failed at %s: the copy does not match the source (%d of %d chunks differ; the next copy reads them again)", vmFormatBytes(first), bad, total)
	}
	if report != nil {
		report(total, total)
	}
	return nil
}

// vmRescanHashes replaces a copy record's hashes with hashes of what the
// target holds now. It is used when the target may have changed outside the
// copy (a test failover booted it, or a failback copies back onto the
// original disk): the next pass then sends exactly the chunks that differ.
func vmRescanHashes(ctx context.Context, disk io.ReaderAt, state *vmCopyState, progress func(done, total int)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if disk == nil || state == nil || state.Size <= 0 || state.ChunkSize <= 0 || state.ChunkSize > vhdxMaxBlockSize ||
		int64(len(state.Hashes)) != 1+(state.Size-1)/state.ChunkSize {
		return errors.New("the disk size and chunk count do not match. Check the copy record before rescanning")
	}
	// Close may save the record even after a failed read. Keep all the
	// previous hashes until the complete ordered read and final callback
	// have succeeded. Use the same bounded reader as full verification.
	hashes := make([]string, len(state.Hashes))
	chunks, stop := vmOrderedChunks(ctx, disk, state, nil, 0)
	defer stop()
	done := 0
	for item := range chunks {
		item.release()
		if err := ctx.Err(); err != nil {
			return err
		}
		if item.err != nil {
			return item.err
		}
		if item.index != done || done >= len(hashes) || item.hash == "" {
			return errors.New("the disk rescan returned an unexpected chunk. Check the copy before continuing")
		}
		hashes[done] = item.hash
		done++
		if progress != nil && (item.index%64 == 0 || done == len(hashes)) {
			progress(done, len(hashes))
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if done != len(hashes) {
		return io.ErrUnexpectedEOF
	}
	copy(state.Hashes, hashes)
	state.Complete, state.Verified, state.ChangeID = false, false, ""
	state.Proof, state.RawRead = nil, nil
	return nil
}

// vmRescanner is a sink whose record can be rebuilt from the target's content.
type vmRescanner interface {
	Rescan(ctx context.Context, progress func(done, total int)) error
}

func (s *vmLocalSink) Rescan(ctx context.Context, progress func(done, total int)) error {
	if s.disk == nil || s.state == nil {
		return errors.New("the copy is not open")
	}
	// Even a stopped rescan means the old comparison is no longer evidence.
	s.proof, s.unproven, s.state.Proof = nil, nil, nil
	if err := vmRescanHashes(ctx, s.disk, s.state, progress); err != nil {
		return err
	}
	// The record now comes from the disk, not from rounds: older points
	// may not match it.
	s.journal.Close()
	s.journal, s.prior = nil, nil
	vmDropCopyPoints(s.target)
	return saveVMCopyState(s.state)
}

// vmFixedSpaceProblem says why a fixed VHDX of size bytes does not fit in
// dir: it takes its whole size at once, so the drive must hold it and keep
// 10 GB (or 5 %, the smaller) free. "" when it fits or the space is unknown.
func vmFixedSpaceProblem(dir string, size int64) string {
	free, total, ok := pgMountFree(dir)
	if !ok || total == 0 {
		return ""
	}
	keep := uint64(10 << 30)
	if total/20 < keep {
		keep = total / 20
	}
	if uint64(size)+keep <= free {
		return ""
	}
	return fmt.Sprintf("a fixed-size disk takes its whole %s at once, but the receiving drive has %s free; choose Grow as data is written (dynamic) in the job's disk settings, or make room", vmFormatBytes(size), vmFormatBytes(int64(free)))
}
