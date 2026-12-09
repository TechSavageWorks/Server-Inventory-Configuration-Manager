package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

// replPassRecord is one disk's unfinished full pass.
type replPassRecord struct {
	Disk    string                     `json:"disk"`
	Started time.Time                  `json:"started"`
	Offset  int64                      `json:"offset"` // disk bytes copied in order
	Rounds  int                        `json:"rounds"` // rounds that resumed it
	Volumes map[string]replVolumeTrack `json:"volumes"`
}

var replPassDisk = regexp.MustCompile(`^[0-9]{1,3}$`)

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
