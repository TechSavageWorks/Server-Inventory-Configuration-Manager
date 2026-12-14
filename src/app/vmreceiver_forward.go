package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Cascading replication (rule 221): a receiver that keeps its copies as VHDX
// files may pass each finished copy on to another receiver (A to B to C,
// like Double-Take's chained targets). The sender (A's agent) names the next
// receiver in its open request; this receiver (B) notes every chunk written
// into the copy, and once the sender has finished and closed the copy it
// holds the copy, sends only those chunks to the next receiver (C) through
// the same pinned, hashed sender the agent uses, then releases it. A round
// of A that arrives meanwhile is told the copy is held and waits, so C
// always gets one whole recovery point. Nothing is ever deleted; a failed
// pass keeps its chunks and the next one sends them too, and a receiver
// that restarted reads the whole copy once (each chunk is compared by hash,
// so only chunks that differ travel).

// vmReceiverForward is the next receiver a copy is passed on to. The code
// travels only inside the pinned connection and is never logged or saved.
type vmReceiverForward struct {
	Address    string   `json:"address"`
	Thumbprint string   `json:"thumbprint"`
	Code       string   `json:"code"`
	Alternates []string `json:"alternates,omitempty"`
}

// vmForwardStatus is what the sender is told about the last pass on, and
// what this receiver's panel shows.
type vmForwardStatus struct {
	To       string    `json:"to"`
	State    string    `json:"state"` // waiting, running, done, failed
	Started  time.Time `json:"started,omitempty"`
	At       time.Time `json:"at,omitempty"`
	Error    string    `json:"error,omitempty"`
	Chunks   int       `json:"chunks,omitempty"`
	Done     int       `json:"done,omitempty"`
	Sent     int64     `json:"sent,omitempty"`
	Pending  int       `json:"pending,omitempty"`
	Full     bool      `json:"full,omitempty"`
	FullWhy  string    `json:"fullWhy,omitempty"`
	Round    string    `json:"round,omitempty"`
	Verified bool      `json:"verified,omitempty"`
}

// vmForwardState is one copy's pass-on bookkeeping. pending holds chunk
// indices written since the last pass that reached the next receiver.
type vmForwardState struct {
	link    vmReceiverForward
	pending map[int]bool
	full    bool
	fullWhy string
	running bool
	again   bool
	status  vmForwardStatus
}

// vmForwardHoldMarker is in the hold text while a copy is passed on; a
// sender that sees it waits instead of treating the copy as held for a VM.
const vmForwardHoldMarker = "being passed on to the next receiver"

// vmForwardHoldReason is the hold text while a copy is passed on.
func vmForwardHoldReason(to string) string {
	return "it is " + vmForwardHoldMarker + " (" + to + ")"
}

// vmForwardPoll is how often a waiting sender asks again.
var vmForwardPoll = 5 * time.Second

// vmIsForwardHold reports a refusal because the copy is being passed on.
func vmIsForwardHold(err error) bool {
	return err != nil && errors.Is(err, errVMReceiverHeld) && strings.Contains(err.Error(), vmForwardHoldMarker)
}

var errVMForwardRaw = errors.New("only copies kept as VHDX files can be passed on to another receiver; this target is a disk")

// vmCleanForward checks a pass-on link from an open request.
func vmCleanForward(f *vmReceiverForward) error {
	if f == nil {
		return nil
	}
	address, err := vmReceiverAddress(f.Address)
	if err != nil {
		return fmt.Errorf("the next receiver: %w", err)
	}
	f.Address = address
	f.Thumbprint = vmNormalizeThumbprint(f.Thumbprint)
	if f.Thumbprint == "" {
		return errors.New("the next receiver has no certificate thumbprint")
	}
	if len(vmNormalizePairingCode(f.Code)) != 20 {
		return errors.New("the next receiver has no pairing code")
	}
	if len(f.Alternates) > replMaxAlternates {
		f.Alternates = f.Alternates[:replMaxAlternates]
	}
	return nil
}

// vmForwardRanges turns written chunk indices into byte ranges.
func vmForwardRanges(pending map[int]bool, chunkSize, size int64) []vmCopyRange {
	indices := make([]int, 0, len(pending))
	for index := range pending {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	ranges := []vmCopyRange{}
	for _, index := range indices {
		start := int64(index) * chunkSize
		if start >= size {
			continue
		}
		length := chunkSize
		if start+length > size {
			length = size - start
		}
		if n := len(ranges); n > 0 && ranges[n-1].Start+ranges[n-1].Length == start {
			ranges[n-1].Length += length
			continue
		}
		ranges = append(ranges, vmCopyRange{Start: start, Length: length})
	}
	return ranges
}

// forwardFor returns (and creates) a copy's pass-on state. A copy first seen
// in this run of the receiver is passed on in full once: chunks written
// before a restart were not noted. Caller holds r.mu.
func (r *vmReceiver) forwardForLocked(key string, link vmReceiverForward) *vmForwardState {
	if r.forwards == nil {
		r.forwards = map[string]*vmForwardState{}
	}
	f := r.forwards[key]
	if f == nil {
		f = &vmForwardState{pending: map[int]bool{}, full: true, fullWhy: "first pass on since this receiver started: every chunk is compared"}
		f.status = vmForwardStatus{State: "waiting"}
		r.forwards[key] = f
	}
	if f.link.Address != "" && (f.link.Thumbprint != link.Thumbprint || f.link.Address != link.Address) {
		// Another next receiver: compare everything with it once.
		f.full, f.fullWhy = true, "the next receiver changed: every chunk is compared"
	}
	f.link = link
	f.status.To = link.Address
	return f
}

// forwardStatusLocked is the status the sender sees. Caller holds r.mu.
func (r *vmReceiver) forwardStatusLocked(key string) *vmForwardStatus {
	f := r.forwards[key]
	if f == nil {
		return nil
	}
	status := f.status
	status.Pending, status.Full, status.FullWhy = len(f.pending), f.full, ""
	if f.full {
		status.FullWhy = f.fullWhy
	}
	return &status
}

// noteForwardWrite records a chunk written into a copy that is passed on.
func (r *vmReceiver) noteForwardWrite(key string, index int) {
	r.mu.Lock()
	if f := r.forwards[key]; f != nil {
		f.pending[index] = true
	}
	r.mu.Unlock()
}

// startForward passes a finished copy on, unless a pass is already running
// (it then runs once more after it).
func (r *vmReceiver) startForward(key, name string) {
	r.mu.Lock()
	f := r.forwards[key]
	if f == nil || f.link.Address == "" || r.folder == "" || r.stopping.Err() != nil {
		r.mu.Unlock()
		return
	}
	if f.running {
		f.again = true
		r.mu.Unlock()
		return
	}
	if _, busy := r.names[key]; busy {
		// A sender opened the copy again before the pass started: its own
		// close starts the pass.
		r.mu.Unlock()
		return
	}
	if r.holds == nil {
		r.holds = map[string]string{}
	}
	if _, held := r.holds[key]; held {
		// Held for a test or production VM: pass on later.
		r.mu.Unlock()
		return
	}
	reason := vmForwardHoldReason(f.link.Address)
	r.holds[key] = reason
	f.running, f.again = true, false
	link := f.link
	full := f.full
	pending := make(map[int]bool, len(f.pending))
	for index := range f.pending {
		pending[index] = true
	}
	f.status = vmForwardStatus{To: link.Address, State: "running", Started: time.Now().UTC(), At: f.status.At, Round: f.status.Round}
	r.passing.Add(1)
	r.mu.Unlock()
	go r.runForward(key, name, link, pending, full, reason)
}

// vmForwardOpenSource opens a received VHDX for reading; tests replace it.
var vmForwardOpenSource = func(path string) (vmCopySource, error) { return openDiskImage(path) }

// vmForwardNewSink connects to the next receiver; tests replace it.
var vmForwardNewSink = func(ctx context.Context, link vmReceiverForward, name string) (vmCopySink, error) {
	sink, err := newVMRemoteSink(ctx, link.Address, link.Thumbprint, link.Code, name)
	if err != nil {
		return nil, err
	}
	sink.Owner = "pass-on:" + strings.ToLower(name)
	sink.Compress = true
	return sink, nil
}

var vmForwardMu sync.Mutex // one pass on at a time on this receiver

func (r *vmReceiver) runForward(key, name string, link vmReceiverForward, pending map[int]bool, full bool, reason string) {
	defer r.passing.Done()
	vmForwardMu.Lock()
	defer vmForwardMu.Unlock()
	err := r.forwardOnce(key, name, link, pending, full)
	r.mu.Lock()
	f := r.forwards[key]
	if r.holds[key] == reason {
		delete(r.holds, key)
	}
	again := false
	if f != nil {
		f.running = false
		now := time.Now().UTC()
		if err == nil {
			for index := range pending {
				delete(f.pending, index)
			}
			f.full, f.fullWhy = false, ""
			f.status.State, f.status.At, f.status.Error = "done", now, ""
		} else {
			f.status.State, f.status.Error = "failed", err.Error()
		}
		again = f.again
		f.again = false
	}
	r.mu.Unlock()
	if err != nil {
		r.log(fmt.Sprintf("Passing %s on to %s failed; the next round tries again: %s", name, link.Address, err.Error()))
	} else {
		r.log(fmt.Sprintf("Passed %s on to %s.", name, link.Address))
	}
	if again {
		r.startForward(key, name)
	}
}

func (r *vmReceiver) forwardOnce(key, name string, link vmReceiverForward, pending map[int]bool, full bool) error {
	path := filepath.Join(r.folder, name)
	state, err := loadVMCopyState(path)
	if err != nil {
		return fmt.Errorf("its copy record cannot be read: %w", err)
	}
	if !state.Complete {
		return errors.New("the copy is not whole yet; it is passed on after the next finished round")
	}
	source, err := vmForwardOpenSource(path)
	if err != nil {
		return err
	}
	defer source.Close()
	ctx := r.stopping
	sink, err := vmForwardNewSink(ctx, link, name)
	if err != nil {
		return err
	}
	options := vmCopyOptions{Round: state.Round, Machine: state.Machine, PointAt: state.PointAt, Verify: false}
	if !full {
		options.Ranges = vmForwardRanges(pending, state.ChunkSize, state.Size)
	}
	options.Progress = func(p vmCopyProgress) {
		r.mu.Lock()
		if f := r.forwards[key]; f != nil {
			f.status.Chunks, f.status.Done, f.status.Sent = p.Chunks, p.Done, p.BytesSent
		}
		r.mu.Unlock()
	}
	r.log(fmt.Sprintf("Passing %s on to %s (%s).", name, link.Address, map[bool]string{true: "every chunk compared", false: fmt.Sprintf("%d changed chunks", len(pending))}[full]))
	result, err := vmCopyTo(ctx, source, sink, options)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if f := r.forwards[key]; f != nil {
		f.status.Round, f.status.Verified = state.Round, result.State.Verified
	}
	r.mu.Unlock()
	return nil
}

// forwardTransfers lists running and recent passes on for the Receive panel.
func (r *vmReceiver) forwardTransfers() []vmTransfer {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := []vmTransfer{}
	for key, f := range r.forwards {
		if f.status.State == "waiting" {
			continue
		}
		t := vmTransfer{ID: "forward:" + key, Kind: "send", Label: "Passing on " + key + " to " + f.status.To, Source: key, Target: key, Peer: f.status.To,
			Chunks: f.status.Chunks, Done: f.status.Done, BytesSent: f.status.Sent, Started: f.status.Started, State: f.status.State, Error: f.status.Error}
		if f.status.State != "running" {
			t.Finished = f.status.At
		}
		if t.Chunks > 0 {
			t.Percent = float64(t.Done) * 100 / float64(t.Chunks)
		}
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}
