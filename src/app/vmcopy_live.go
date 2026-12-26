package main

// Live capture batches (rule 343). A replication agent with the live
// capture driver (simmcap.sys, rule 342) sends, between rounds, the writes
// its source disks took up to one crash marker: byte ranges at disk
// offsets, not whole chunks. The receiver applies one batch per session
// (open, ranges, finish), so a batch either finishes as a recovery point
// or leaves the copy marked unfinished, exactly like an interrupted round;
// the sender never acknowledges the driver's records until Finish answers,
// so it sends the same batch again and the overlay is idempotent.
//
// Each touched chunk is read, overlaid and written whole through the
// sink's own Write, so the copy record's hashes, the recovery point
// journal and passing copies on all stay as they are for rounds. Live
// batches do not make a recovery point each: one journal stays open across
// them (LiveSince on the copy record) and is sealed as one point every
// vmLivePointEvery, or before the next round opens the copy.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// vmLivePointEvery is how often live batches seal a recovery point.
const vmLivePointEvery = 15 * time.Minute

// vmLiveBatchMax bounds one batch on the wire.
const vmLiveBatchMax = 64 << 20

var vmLiveMagic = []byte("SIMMLIV1")

// vmLiveRange is bytes written at a disk offset.
type vmLiveRange struct {
	Offset int64
	Data   []byte
}

func vmEncodeLiveRanges(ranges []vmLiveRange) []byte {
	size := len(vmLiveMagic) + 4
	for _, r := range ranges {
		size += 12 + len(r.Data)
	}
	out := make([]byte, 0, size)
	out = append(out, vmLiveMagic...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(ranges)))
	for _, r := range ranges {
		out = binary.LittleEndian.AppendUint64(out, uint64(r.Offset))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(r.Data)))
		out = append(out, r.Data...)
	}
	return out
}

// vmDecodeLiveRanges checks every range lies inside a disk of size bytes.
func vmDecodeLiveRanges(b []byte, size int64) ([]vmLiveRange, error) {
	if len(b) < len(vmLiveMagic)+4 || string(b[:len(vmLiveMagic)]) != string(vmLiveMagic) {
		return nil, errors.New("not a live capture batch")
	}
	b = b[len(vmLiveMagic):]
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	ranges := make([]vmLiveRange, 0, count)
	for i := uint32(0); i < count; i++ {
		if len(b) < 12 {
			return nil, fmt.Errorf("range %d is cut short", i)
		}
		off := int64(binary.LittleEndian.Uint64(b))
		n := int64(binary.LittleEndian.Uint32(b[8:]))
		b = b[12:]
		if n == 0 || int64(len(b)) < n {
			return nil, fmt.Errorf("range %d is cut short", i)
		}
		if off < 0 || off+n > size {
			return nil, fmt.Errorf("range %d (%d bytes at %d) is outside the disk", i, n, off)
		}
		ranges = append(ranges, vmLiveRange{Offset: off, Data: b[:n]})
		b = b[n:]
	}
	if len(b) != 0 {
		return nil, errors.New("the batch has bytes after its last range")
	}
	return ranges, nil
}

// vmLiveRangeWriter is a sink that can take a live batch.
type vmLiveRangeWriter interface {
	WriteRanges(ranges []vmLiveRange) (hashes map[int]string, written int64, err error)
}

// vmLiveChunks overlays ranges, in order, onto the chunks they touch; read
// fills a chunk's current content first.
func vmLiveChunks(state *vmCopyState, ranges []vmLiveRange, read func(index int, p []byte) error) (map[int][]byte, error) {
	chunks := map[int][]byte{}
	for _, r := range ranges {
		for at := int64(0); at < int64(len(r.Data)); {
			off := r.Offset + at
			index := int(off / state.ChunkSize)
			start := off - int64(index)*state.ChunkSize
			data, ok := chunks[index]
			if !ok {
				data = make([]byte, vmChunkLength(state, index))
				if err := read(index, data); err != nil {
					return nil, err
				}
				chunks[index] = data
			}
			n := int64(copy(data[start:], r.Data[at:]))
			at += n
		}
	}
	return chunks, nil
}

func vmLiveHash(data []byte) string {
	if vmIsZero(data) {
		return vmCopyZeroHash
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// WriteRanges applies one live batch to the copy.
func (s *vmLocalSink) WriteRanges(ranges []vmLiveRange) (map[int]string, int64, error) {
	if s.disk == nil || s.state == nil {
		return nil, 0, errors.New("the copy is not open")
	}
	chunks, err := vmLiveChunks(s.state, ranges, func(index int, p []byte) error {
		if err := vmReadTargetAt(s.disk, p, int64(index)*s.state.ChunkSize); err != nil {
			return fmt.Errorf("reading %s: %w", s.target, err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	indexes := make([]int, 0, len(chunks))
	for index := range chunks {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	hashes := map[int]string{}
	for _, index := range indexes {
		hashes[index] = vmLiveHash(chunks[index])
		// The recovery point keeps the chunk before the record forgets it.
		if err := s.keepOriginal(index, int64(index)*s.state.ChunkSize, int64(len(chunks[index])), hashes[index]); err != nil {
			return nil, 0, err
		}
	}
	// Until Finish, the copy is unfinished and no round may trust the
	// touched chunks' old hashes.
	for _, index := range indexes {
		s.state.Hashes[index] = ""
	}
	s.state.Complete, s.state.Verified = false, false
	if err := saveVMCopyState(s.state); err != nil {
		return nil, 0, err
	}
	var written int64
	for _, index := range indexes {
		n, err := s.Write(index, chunks[index], hashes[index])
		if err != nil {
			return nil, written, err
		}
		written += n
	}
	return hashes, written, nil
}

// liveOpen runs where startPoints meets a finished copy with live batches
// since its last point: a live batch carries on with the open journal; a
// round seals it first, as one point, so its own journal starts clean.
func (s *vmLocalSink) liveOpen(state *vmCopyState) (handled bool, err error) {
	if state.LiveSince.IsZero() {
		return false, nil
	}
	open := filepath.Join(vmPointsDir(s.target), vmPointsOpenName)
	journal, openErr := vmOpenUndoJournal(open, true)
	if openErr != nil && !errors.Is(openErr, os.ErrNotExist) {
		s.points.log(fmt.Sprintf("%s: the recovery points were removed because the live journal could not be read: %v", filepath.Base(s.target), openErr))
		state.LiveSince = time.Time{}
		saveVMCopyState(state)
		return true, vmDropCopyPoints(s.target)
	}
	if s.live {
		if journal != nil {
			s.journal = journal
			mark := journal.header.Restores
			s.prior = &mark
		} else {
			s.prior = &vmPointMark{At: state.LiveSince}
		}
		return true, nil
	}
	if journal != nil {
		s.journal = journal
		mark := journal.header.Restores
		s.prior = &mark
		s.finishPoints()
	}
	state.LiveSince = time.Time{}
	if err := saveVMCopyState(state); err != nil {
		return true, err
	}
	at := state.PointAt
	if at.IsZero() {
		at = state.Updated
	}
	s.prior = &vmPointMark{At: at, Round: state.Round, Verified: state.Verified}
	return true, nil
}

// liveFinish decides, before Finish saves the record, whether this live
// batch seals the open journal as a point.
func (s *vmLocalSink) liveFinish(now time.Time) (seal bool) {
	if !s.live {
		return true
	}
	if s.state.LiveSince.IsZero() {
		s.state.LiveSince = now
	}
	if now.Sub(s.state.LiveSince) >= vmLivePointEvery {
		s.state.LiveSince = time.Time{}
		return true
	}
	return false
}

// ranges takes one live batch for an open session.
func (r *vmReceiver) ranges(w http.ResponseWriter, request *http.Request) {
	session := r.session(request.URL.Query().Get("session"))
	if request.Method != http.MethodPut {
		vmReceiverError(w, http.StatusBadRequest, "bad request")
		return
	}
	if session == nil {
		vmReceiverError(w, http.StatusNotFound, vmReceiverNotOpenText)
		return
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, vmLiveBatchMax+1))
	if err != nil || len(body) > vmLiveBatchMax {
		vmReceiverError(w, http.StatusBadRequest, "the batch is incomplete or too large")
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.seen = time.Now()
	if session.rescanBlocks(w, false) {
		return
	}
	writer, ok := session.sink.(vmLiveRangeWriter)
	if !ok {
		vmReceiverError(w, http.StatusNotImplemented, "this target takes whole chunks only")
		return
	}
	batch, err := vmDecodeLiveRanges(body, session.sink.State().Size)
	if err != nil {
		vmReceiverError(w, http.StatusBadRequest, err.Error())
		return
	}
	session.finishedKey, session.finishedState = "", nil
	hashes, written, err := writer.WriteRanges(batch)
	if err != nil {
		session.progress.Error = err.Error()
		session.show(session.snapshot(session.seen))
		vmReceiverError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if session.forward {
		for index := range hashes {
			r.noteForwardWrite(session.name, index)
		}
	}
	session.progress.Error = ""
	session.progress.BytesWritten += written
	session.show(session.snapshot(session.seen))
	vmReceiverJSON(w, map[string]interface{}{"hashes": hashes, "written": written})
}

// SendRanges sends one live batch on the open session and returns the
// copy's new hashes for the chunks it touched.
func (s *vmRemoteSink) SendRanges(ranges []vmLiveRange) (map[int]string, error) {
	body := vmEncodeLiveRanges(ranges)
	if err := s.Throttle.Wait(s.ctx, int64(len(body))); err != nil {
		return nil, err
	}
	var answer struct {
		Hashes map[int]string `json:"hashes"`
	}
	query := map[string][]string{"session": {s.session}}
	if err := s.call(http.MethodPut, "ranges", query, body, &answer); err != nil {
		return nil, err
	}
	s.sentMu.Lock()
	s.sent += int64(len(body))
	s.sentMu.Unlock()
	if s.held != nil {
		for index, hash := range answer.Hashes {
			if index >= 0 && index < len(s.held.Hashes) {
				s.held.Hashes[index] = hash
			}
		}
	}
	return answer.Hashes, nil
}
