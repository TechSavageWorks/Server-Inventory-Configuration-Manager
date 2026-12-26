package main

// What changes without a change journal record besides open files (rule 419).
// A folder's list repeats the size and times of each file in it. NTFS brings
// it up to date when it likes, for example when a file with several names is
// next opened through another of them, and writes no record for that. So each
// round reads every folder list and every other attribute that is not a
// file's data, and compares it with the last round's.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// replFolderPiece is the most clusters compared as one piece.
const replFolderPiece = 16

// replFolderSum is one piece of a folder list: where it lies, and a hash of
// its length and content.
type replFolderSum struct {
	Start int64
	Sum   uint64
	count int64 // known in the round that read it
}

// replFolderPieces cuts runs into the pieces that are compared, in the order
// they lie on the volume.
func replFolderPieces(runs []replRun) []replRun {
	out := []replRun{}
	for _, run := range runs {
		for run.Count > 0 {
			piece := run
			if piece.Count > replFolderPiece {
				piece.Count = replFolderPiece
			}
			out = append(out, piece)
			run.Start, run.Count = run.Start+piece.Count, run.Count-piece.Count
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

func replFolderHash(count int64, data []byte) uint64 {
	return replRecordHash(data) ^ uint64(count)*1099511628211
}

// replChangedFolders lists the pieces that were not there, or not the same, in
// the last round. Both lists are in the order of Start.
func replChangedFolders(previous, current []replFolderSum) []replRun {
	out, at := []replRun{}, 0
	for _, piece := range current {
		for at < len(previous) && previous[at].Start < piece.Start {
			at++
		}
		if at < len(previous) && previous[at].Start == piece.Start && previous[at].Sum == piece.Sum {
			continue
		}
		out = append(out, replRun{Start: piece.Start, Count: piece.count})
	}
	return out
}

func (s *replTrackStore) foldersPath(key string) string {
	return filepath.Join(s.dir, key+".folders")
}

func (s *replTrackStore) sumsPath(key string) string {
	return filepath.Join(s.dir, key+".sums")
}

// SaveFolders keeps a round's folder lists; the last 8 bytes prove the rest.
func (s *replTrackStore) SaveFolders(key string, list []replFolderSum) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	raw := make([]byte, len(list)*16+8)
	for i, piece := range list {
		binary.LittleEndian.PutUint64(raw[i*16:], uint64(piece.Start))
		binary.LittleEndian.PutUint64(raw[i*16+8:], piece.Sum)
	}
	binary.LittleEndian.PutUint64(raw[len(list)*16:], replRecordHash(raw[:len(list)*16]))
	return replWriteFileAtomic(s.foldersPath(key), raw)
}

func (s *replTrackStore) LoadFolders(key string) ([]replFolderSum, error) {
	raw, err := os.ReadFile(s.foldersPath(key))
	if err != nil {
		return nil, err
	}
	n := len(raw) - 8
	if n < 0 || n%16 != 0 || binary.LittleEndian.Uint64(raw[n:]) != replRecordHash(raw[:n]) {
		return nil, errors.New("the saved folder lists are damaged")
	}
	list := make([]replFolderSum, n/16)
	for i := range list {
		list[i] = replFolderSum{Start: int64(binary.LittleEndian.Uint64(raw[i*16:])), Sum: binary.LittleEndian.Uint64(raw[i*16+8:])}
	}
	return list, nil
}

func (s *replTrackStore) RemoveFolders(key string) error {
	if err := os.Remove(s.foldersPath(key)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// replSumsMaxClusters bounds the file of cluster sums (one byte each).
const replSumsMaxClusters = 256 << 20

// replClusterSums passes a volume's reads through and keeps one byte for each
// cluster read, so that the log of a miss can name the clusters that differ
// from the last time (one change in 255 looks the same). It only explains: it
// decides nothing, and an error merely ends it.
type replClusterSums struct {
	Reader      io.ReaderAt
	Path        string
	ClusterSize int64
	Clusters    int64

	mu      sync.Mutex
	failed  bool
	changed []replRun
	// Coalesce adjacent bytes only within this volume and round. Never
	// keep the tracking folder open while waiting on the receiver.
	batch   bool
	start   int64
	pending []byte
	groups  int
}

var replSumTable = crc32.MakeTable(crc32.Castagnoli)

func (c *replClusterSums) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.Reader.ReadAt(p, off)
	first := (off + c.ClusterSize - 1) / c.ClusterSize
	last := (off + int64(n)) / c.ClusterSize
	if last > c.Clusters {
		last = c.Clusters
	}
	if last > first {
		now := make([]byte, last-first)
		for i := range now {
			at := (first+int64(i))*c.ClusterSize - off
			now[i] = byte(crc32.Checksum(p[at:at+c.ClusterSize], replSumTable)%255) + 1 // 0 is not known
		}
		c.keep(first, now)
	}
	return n, err
}

const replSumBatch = 128 << 10

func (c *replClusterSums) keep(first int64, now []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failed || len(now) == 0 {
		return
	}
	if !c.batch {
		c.persist(first, now)
		return
	}
	if len(c.pending) > 0 && (first != c.start+int64(len(c.pending)) || len(now) > replSumBatch-len(c.pending)) {
		c.flushLocked()
		if c.failed {
			return
		}
	}
	if len(now) >= replSumBatch {
		c.persist(first, now)
		return
	}
	if len(c.pending) == 0 {
		c.start = first
	}
	c.pending = append(c.pending, now...)
	if len(c.pending) == replSumBatch {
		c.flushLocked()
	}
}
func (c *replClusterSums) flushLocked() {
	if len(c.pending) > 0 && !c.failed {
		c.persist(c.start, c.pending)
	}
	c.pending = c.pending[:0]
}
func (c *replClusterSums) flush() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.flushLocked()
}
func (c *replClusterSums) persist(first int64, now []byte) {
	// Diagnostic only. The data and its SHA-256 follow the normal copy path.
	c.groups++
	file, err := os.OpenFile(c.Path, os.O_RDWR|os.O_CREATE, 0600)
	if os.IsNotExist(err) {
		os.MkdirAll(filepath.Dir(c.Path), 0700)
		file, err = os.OpenFile(c.Path, os.O_RDWR|os.O_CREATE, 0600)
	}
	if err != nil {
		c.failed = true
		return
	}
	defer file.Close()
	was := make([]byte, len(now))
	if _, err := file.ReadAt(was, first); err != nil && err != io.EOF {
		c.failed = true
		return
	}
	if bytes.Equal(was, now) {
		return
	}
	for i := range now {
		if was[i] == 0 || was[i] == now[i] {
			continue
		}
		at := first + int64(i)
		if n := len(c.changed); n > 0 && c.changed[n-1].Start+c.changed[n-1].Count == at {
			c.changed[n-1].Count++
		} else {
			c.changed = append(c.changed, replRun{Start: at, Count: 1})
		}
	}
	if _, err := file.WriteAt(now, first); err != nil {
		c.failed = true
	}
}

// changedIn lists the clusters of a range that differed when this round read
// them; nil when none is known.
func (c *replClusterSums) changedIn(from, to int64) []replRun {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.flushLocked()
	out := []replRun{}
	for _, run := range c.changed {
		start, end := run.Start, run.Start+run.Count
		if start < from {
			start = from
		}
		if end > to {
			end = to
		}
		if start < end {
			out = append(out, replRun{Start: start, Count: end - start})
		}
	}
	return replMergeRuns(out)
}
