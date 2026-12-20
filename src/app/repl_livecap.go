package main

// Live capture between rounds (rule 343). With the live capture driver
// (simmcap.sys, rule 342) loaded, a Replicate servers job whose spec asks
// for it streams every write its disks take to the receiver every
// replLiveEvery, up to one crash marker at a time, instead of waiting for
// the next snapshot round. It is an ADDITIONAL method: rounds stay the
// base. The first copy, every cutover and every fallback is a round, and
// anything the stream cannot carry exactly (a full ring, a write too large
// for the journal, a volume that grew or went away, a gap, a receiver
// error) ends the stream and starts a round at once.
//
// Correctness does not depend on knowing exactly which writes the round's
// snapshot held. Before the round's snapshot the agent places marker P0
// and throws away everything before it; after the round it replays every
// write from P0 on, in order. For each sector the copy then ends with the
// last write after P0, or the snapshot's bytes when none came after it,
// which is the volume at the marker.
//
// Until the driver is Microsoft-signed it is not installed by anything
// the app ships, the spec switch has no control in the interface, and a
// job asks for it only through its saved spec (a lab).

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"serverinventory/src/livecap"
)

// replLiveEvery is how often the stream places a crash marker and sends.
var replLiveEvery = 5 * time.Second

// replLiveBatchLimit ends the stream for a round when one disk's batch is
// larger than a live batch should carry.
const replLiveBatchLimit = vmLiveBatchMax - 1<<20

// replLiveVolume is one captured volume and where it sits on its disk.
type replLiveVolume struct {
	ID         uint32
	Name       string
	Disk       string // the job's disk ID
	DiskOffset int64
	Length     int64
}

// replLiveDriver is the agent's view of simmcap.sys.
type replLiveDriver interface {
	// Start starts capture on every simple volume of the disks and lists
	// them. A volume on several disks, or part of one, is an error.
	Start(disks []string) ([]replLiveVolume, error)
	// Marker places a crash-consistent marker and returns its sequence.
	Marker(tag uint64) (uint64, error)
	// Read returns the next records in sequence order, waiting at most
	// about a second when there are none.
	Read(ctx context.Context) ([]livecap.Record, error)
	// Ack frees every record up to seq.
	Ack(seq uint64) error
	Close() error
}

// replOpenLiveDriver opens the driver; nil on systems without it.
var replOpenLiveDriver func() (replLiveDriver, error)

// errReplLiveRound ends the stream; the job runs a round next.
type errReplLiveRound struct{ reason string }

func (e errReplLiveRound) Error() string { return e.reason }

func replLiveNeedsRound(format string, a ...interface{}) error {
	return errReplLiveRound{fmt.Sprintf(format, a...)}
}

// replLiveStream turns driver records into per-disk batches.
type replLiveStream struct {
	driver  replLiveDriver
	volumes map[uint32]replLiveVolume
	// from is the first sequence the copy needs (P0); earlier records
	// were in the round's snapshot.
	from uint64
	// held are records read past the last marker, for the next batch.
	held []livecap.Record
	// last is the newest sequence read, for the gap check.
	last uint64
	tag  uint64
}

// replLiveBatch is what one marker carries.
type replLiveBatch struct {
	Marker uint64
	At     time.Time
	Disks  map[string][]vmLiveRange
	Bytes  int64
}

// begin starts capture and places P0. Everything before P0 is freed: the
// coming round's snapshot holds it.
func (s *replLiveStream) begin(ctx context.Context, disks []string) error {
	volumes, err := s.driver.Start(disks)
	if err != nil {
		return err
	}
	s.volumes = map[uint32]replLiveVolume{}
	for _, v := range volumes {
		s.volumes[v.ID] = v
	}
	s.tag++
	p0, err := s.driver.Marker(s.tag)
	if err != nil {
		// The ring is full of records nobody acknowledged (a stream that
		// ended for a round under heavy writes): they all come before P0,
		// which the coming round's snapshot holds, so free them and try
		// once more (live2 lab: without this the job stayed on rounds).
		if derr := s.drain(ctx); derr != nil {
			return derr
		}
		if p0, err = s.driver.Marker(s.tag); err != nil {
			return err
		}
	}
	if err := s.readTo(ctx, p0); err != nil {
		return err
	}
	keep := s.held[:0]
	for _, r := range s.held {
		if r.Sequence > p0 {
			keep = append(keep, r)
		}
	}
	s.held = keep
	s.from = p0
	return s.driver.Ack(p0)
}

// drain reads and acknowledges every record the driver holds, without
// keeping them. Only for before P0.
func (s *replLiveStream) drain(ctx context.Context) error {
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		records, err := s.driver.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if len(records) == 0 {
			break
		}
		for _, r := range records {
			if s.last != 0 && r.Sequence != s.last+1 {
				return replLiveNeedsRound("the driver skipped from record %d to %d", s.last, r.Sequence)
			}
			s.last = r.Sequence
		}
		if err := s.driver.Ack(s.last); err != nil {
			return err
		}
	}
	s.held = s.held[:0]
	return nil
}

// readTo reads until the record with sequence seq has arrived.
func (s *replLiveStream) readTo(ctx context.Context, seq uint64) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if s.last >= seq && s.last != 0 {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return replLiveNeedsRound("the driver did not return its marker within 30 seconds")
		}
		records, err := s.driver.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return replLiveNeedsRound("reading the live capture driver: %v", err)
		}
		for _, r := range records {
			if r.Data != nil {
				r.Data = append([]byte(nil), r.Data...)
			}
			if s.last != 0 && r.Sequence != s.last+1 {
				return replLiveNeedsRound("the driver skipped from record %d to %d", s.last, r.Sequence)
			}
			s.held, s.last = append(s.held, r), r.Sequence
		}
	}
}

// next places a marker and returns the writes up to it, by disk. It does
// not acknowledge them: the caller does once the receiver has them.
func (s *replLiveStream) next(ctx context.Context, now time.Time) (*replLiveBatch, error) {
	s.tag++
	marker, err := s.driver.Marker(s.tag)
	if err != nil {
		return nil, replLiveNeedsRound("placing a live capture marker: %v", err)
	}
	if err := s.readTo(ctx, marker); err != nil {
		return nil, err
	}
	batch := &replLiveBatch{Marker: marker, At: now, Disks: map[string][]vmLiveRange{}}
	cut := 0
	for i, r := range s.held {
		if r.Sequence > marker {
			break
		}
		cut = i + 1
		if r.Sequence <= s.from {
			continue
		}
		v, ours := s.volumes[r.VolumeID]
		switch r.Type {
		case livecap.RecordWrite:
			if !ours {
				continue
			}
			if r.Length == 0 || int64(r.Offset+r.Length) > v.Length || int64(len(r.Data)) != int64(r.Length) {
				return nil, replLiveNeedsRound("a write on %s lies outside the volume", v.Name)
			}
			batch.Disks[v.Disk] = append(batch.Disks[v.Disk], vmLiveRange{Offset: v.DiskOffset + int64(r.Offset), Data: r.Data})
			batch.Bytes += int64(r.Length)
		case livecap.RecordDirty:
			if ours {
				return nil, replLiveNeedsRound("%s took a write the live journal could not hold (%s)", v.Name, livecap.DirtyReason(r.Tag))
			}
		case livecap.RecordOverflow:
			if ours || r.VolumeID == 0 {
				return nil, replLiveNeedsRound("the live capture journal filled up")
			}
		case livecap.RecordReset:
			if ours {
				return nil, replLiveNeedsRound("%s changed size or went offline", v.Name)
			}
		}
	}
	s.held = s.held[cut:]
	for disk, ranges := range batch.Disks {
		size := int64(0)
		for _, r := range ranges {
			size += int64(len(r.Data)) + 12
		}
		if size > replLiveBatchLimit {
			return nil, replLiveNeedsRound("disk %s took %s of writes in %s, more than a live batch carries", disk, vmFormatBytes(size), replLiveEvery)
		}
	}
	s.from = marker
	return batch, nil
}

// replLiveHub shares the driver's single control handle: one job streams
// at a time.
type replLiveHub struct {
	mu     sync.Mutex
	owner  string
	stream *replLiveStream
}

var replLive replLiveHub

// replLiveWanted says whether a job asks for live capture and this
// computer can give it.
func replLiveWanted(spec replJobSpec) bool {
	return spec.LiveCapture && replOpenLiveDriver != nil && len(spec.Disks) > 0 && !spec.FilesOnly
}

// beginRound, before a round's snapshot, starts capture for the job and
// places P0. It returns false (and logs why) when the job copies by rounds
// only this time.
func (h *replLiveHub) beginRound(ctx context.Context, spec replJobSpec, log func(string)) bool {
	if !replLiveWanted(spec) {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.owner != "" && h.owner != spec.ID {
		log("Live capture is in use by another job on this server; this job copies by rounds.")
		return false
	}
	if h.stream == nil {
		driver, err := replOpenLiveDriver()
		if err != nil {
			log("Live capture is not available (" + err.Error() + "); this job copies by rounds.")
			return false
		}
		h.stream = &replLiveStream{driver: driver}
	}
	disks := make([]string, 0, len(spec.Disks))
	for _, d := range spec.Disks {
		disks = append(disks, d.Source)
	}
	if err := h.stream.begin(ctx, disks); err != nil {
		h.stream.driver.Close()
		h.stream, h.owner = nil, ""
		log("Live capture could not start (" + err.Error() + "); this job copies by rounds.")
		return false
	}
	h.owner = spec.ID
	return true
}

// release gives up the driver (the job stopped, was cut over or dropped
// live capture).
func (h *replLiveHub) release(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.owner != id {
		return
	}
	if h.stream != nil {
		h.stream.driver.Close()
	}
	h.stream, h.owner = nil, ""
}

// replLiveSend sends one batch: every disk of the job gets a live session
// (open, ranges, finish), so all copies name the same marker.
type replLiveSender func(ctx context.Context, disk replDiskMap, ranges []vmLiveRange, batch *replLiveBatch) (sent int64, err error)

// run streams until ctx ends or the stream needs a round. It returns the
// reason a round is needed (nil when ctx ended).
func (h *replLiveHub) run(ctx context.Context, spec replJobSpec, send replLiveSender, now func() time.Time, done func(*replLiveBatch, int64)) error {
	h.mu.Lock()
	stream := h.stream
	owned := h.owner == spec.ID
	h.mu.Unlock()
	if stream == nil || !owned {
		return replLiveNeedsRound("live capture did not start with the last round")
	}
	ticker := time.NewTicker(replLiveEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		batch, err := stream.next(ctx, now().UTC())
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		var sent int64
		if len(batch.Disks) > 0 {
			disks := append([]replDiskMap(nil), spec.Disks...)
			sort.Slice(disks, func(a, b int) bool { return disks[a].Source < disks[b].Source })
			for _, disk := range disks {
				n, err := send(ctx, disk, batch.Disks[disk.Source], batch)
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return replLiveNeedsRound("sending live writes of disk %s: %v", disk.Source, err)
				}
				sent += n
			}
		}
		if err := stream.driver.Ack(batch.Marker); err != nil {
			return replLiveNeedsRound("acknowledging live capture records: %v", err)
		}
		done(batch, sent)
	}
}

// replLiveRoundText says why the stream stopped, for the job log.
func replLiveRoundText(err error) string {
	var round errReplLiveRound
	if errors.As(err, &round) {
		return "Live capture paused for a round: " + strings.TrimSuffix(round.reason, ".") + "."
	}
	return "Live capture paused for a round: " + err.Error()
}

// replLiveRoundEvery is the longest a streaming job goes without a round,
// which also checks the copy against a snapshot.
var replLiveRoundEvery = time.Hour

// startLiveLocked starts the stream after a round that began capture.
// Caller holds a.mu.
func (a *replAgent) startLiveLocked(job *replJob) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	job.liveCancel, job.liveDone = cancel, done
	spec := job.spec
	spec.Disks = append([]replDiskMap(nil), job.spec.Disks...)
	if next := a.now().Add(replLiveRoundEvery).UTC(); job.status.NextRun.Before(next) {
		job.status.NextRun = next
	}
	a.logLocked(job, "Live capture started: writes are sent every %s between rounds.", replLiveEvery)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer close(done)
		send := func(ctx context.Context, disk replDiskMap, ranges []vmLiveRange, batch *replLiveBatch) (int64, error) {
			return a.liveSend(ctx, job, spec, disk, ranges, batch)
		}
		err := replLive.run(ctx, spec, send, a.now, func(batch *replLiveBatch, sent int64) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.jobs[spec.ID] != job {
				cancel()
				return
			}
			job.status.RecoveryPoint, job.status.Consistent = batch.At, true
			job.status.LastSent = sent
			job.status.TotalSent += sent
			job.status.LiveAt = batch.At
			job.status.Message = fmt.Sprintf("Live: up to date as of %s. Next round at %s.", uiClockSec(batch.At), uiClock(job.status.NextRun))
		})
		a.mu.Lock()
		defer a.mu.Unlock()
		job.liveCancel, job.liveDone, job.liveReady = nil, nil, false
		job.status.LiveAt = time.Time{}
		if err != nil {
			replLive.release(spec.ID)
			a.logLocked(job, "%s", replLiveRoundText(err))
			if a.jobs[spec.ID] == job && job.status.State == replStateIdle {
				job.status.NextRun = a.now().UTC()
			}
		}
		if a.jobs[spec.ID] != job || !replLiveWanted(job.spec) {
			replLive.release(spec.ID)
		}
		a.saveLocked()
	}()
}

// liveSend gives one disk one live batch: a live session on the receiver
// that applies the ranges and finishes at the batch's marker.
func (a *replAgent) liveSend(ctx context.Context, job *replJob, spec replJobSpec, disk replDiskMap, ranges []vmLiveRange, batch *replLiveBatch) (int64, error) {
	a.mu.Lock()
	job.status.Consistent = false
	size := int64(0)
	for _, d := range job.status.Disks {
		if d.Source == disk.Source {
			size = d.Size
		}
	}
	throttle := job.throttle
	name := job.liveNames[disk.Source]
	a.mu.Unlock()
	if size <= 0 || name == "" {
		return 0, errors.New("the disk's copy is not known yet")
	}
	sink, err := a.newSink(ctx, spec.Receiver, disk.Target)
	if err != nil {
		return 0, err
	}
	remote, ok := sink.(*vmRemoteSink)
	if !ok {
		sink.Close()
		return 0, errors.New("live capture sends to a receiver only")
	}
	sink.Configure(spec.Compress, throttle, false)
	remote.Owner, remote.Live = spec.ID, true
	remote.Forward = replForwardFor(spec.Receiver.Then)
	state, _, err := sink.Open(name, size, vmCopyChunkSize)
	if err != nil {
		sink.Close()
		return 0, err
	}
	defer sink.Close()
	if !state.Complete {
		return 0, errors.New("the copy on the receiver is not finished")
	}
	if len(ranges) > 0 {
		hashes, err := remote.SendRanges(ranges)
		if err != nil {
			return 0, err
		}
		for index, hash := range hashes {
			if index < 0 || index >= len(state.Hashes) {
				return 0, errors.New("the receiver answered for a chunk outside the disk")
			}
			state.Hashes[index] = hash
		}
	}
	machine := replMachineInfo()
	state.Round, state.PointAt, state.Machine = spec.ID+"@"+batch.At.Format(time.RFC3339), batch.At, &machine
	finished, err := sink.Finish(ctx, state, false)
	if err == nil && (finished == nil || !finished.Complete) {
		err = errors.New("the receiver did not confirm the live batch")
	}
	return remote.SentBytes(), err
}
