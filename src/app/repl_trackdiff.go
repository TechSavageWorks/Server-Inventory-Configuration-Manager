package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sort"
)

// Lighter tracked rounds (rule 267). A tracked round used to read three
// NTFS system files whole every round. On a large volume they dominate a
// short round, so each is diffed against the last round instead:
//   - $MFT: only the records whose bytes changed (a hash per record),
//   - $Bitmap: only the parts of the allocation bitmap that changed,
//   - $UsnJrnl:$J: only the journal written since the last round.
// Everything else the round lists is read as before. A round without the
// last round's hashes or bitmap reads the three files whole, as before.

// replByteRange is a range of bytes inside one file.
type replByteRange struct{ Offset, Length int64 }

// replHole is the Start of a part of a file that holds no clusters. The
// change journal begins with one as soon as Windows has cut off its oldest
// records, so its later clusters are found only by counting it (rule 418).
const replHole = -1

func replWithoutHoles(runs []replRun) []replRun {
	out := make([]replRun, 0, len(runs))
	for _, run := range runs {
		if run.Start >= 0 {
			out = append(out, run)
		}
	}
	return out
}

// replFileRuns maps byte ranges of a file onto the volume clusters that hold
// them. runs are the file's runs in order (its virtual clusters), holes
// included.
func replFileRuns(runs []replRun, clusterSize int64, ranges []replByteRange) []replRun {
	out := []replRun{}
	for _, r := range ranges {
		if r.Length <= 0 || r.Offset < 0 {
			continue
		}
		first, last := r.Offset/clusterSize, (r.Offset+r.Length-1)/clusterSize
		vcn := int64(0)
		for _, run := range runs {
			lo, hi := vcn, vcn+run.Count-1
			vcn += run.Count
			if hi < first || lo > last || run.Start < 0 {
				continue
			}
			from, to := first, last
			if from < lo {
				from = lo
			}
			if to > hi {
				to = hi
			}
			out = append(out, replRun{Start: run.Start + from - lo, Count: to - from + 1})
		}
	}
	return out
}

// replFileStart keeps the runs that hold the first length bytes of a file. An
// MFT record lists the runs of all its attributes one after the other: after
// the data come $MFT's own bitmap and other streams, which no comparison
// covers, so they stay in the round (rule 416).
func replFileStart(runs []replRun, clusterSize, length int64) []replRun {
	left, out := (length+clusterSize-1)/clusterSize, []replRun{}
	for _, run := range runs {
		if left <= 0 {
			break
		}
		if run.Count > left {
			run.Count = left
		}
		left -= run.Count
		out = append(out, run)
	}
	return out
}

// replFileFrom keeps the runs from a place in a file up to the last cluster it
// has, also those behind its end.
func replFileFrom(runs []replRun, clusterSize, from int64) []replRun {
	total := int64(0)
	for _, run := range runs {
		total += run.Count
	}
	return replFileRuns(runs, clusterSize, []replByteRange{{from, total*clusterSize - from}})
}

// replCommonRuns lists the clusters that are in both lists.
func replCommonRuns(a, b []replRun) []replRun {
	return replSubtractRuns(a, replSubtractRuns(a, b))
}

// replChangedBytes compares two byte images in pages and lists the pages that
// differ, including any part present in only one of them.
func replChangedBytes(previous, current []byte, page int) []replByteRange {
	out := []replByteRange{}
	for at := 0; at < len(current); at += page {
		end := at + page
		if end > len(current) {
			end = len(current)
		}
		if end <= len(previous) && bytes.Equal(previous[at:end], current[at:end]) {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Offset+out[n-1].Length == int64(at) {
			out[n-1].Length += int64(end - at)
			continue
		}
		out = append(out, replByteRange{int64(at), int64(end - at)})
	}
	return out
}

// replChangedRecords lists the MFT records whose hash changed.
func replChangedRecords(previous, current []uint64, recordSize int64) []replByteRange {
	out := []replByteRange{}
	for i, h := range current {
		if i < len(previous) && previous[i] == h {
			continue
		}
		at := int64(i) * recordSize
		if n := len(out); n > 0 && out[n-1].Offset+out[n-1].Length == at {
			out[n-1].Length += recordSize
			continue
		}
		out = append(out, replByteRange{at, recordSize})
	}
	return out
}

// replRecordHash sums up one raw MFT record.
func replRecordHash(record []byte) uint64 {
	sum := sha256.Sum256(record)
	return binary.LittleEndian.Uint64(sum[:])
}

// replSubtractRuns removes every cluster of remove from runs.
func replSubtractRuns(runs, remove []replRun) []replRun {
	remove = replMergeRuns(remove)
	out := []replRun{}
	for _, run := range replMergeRuns(runs) {
		start, end := run.Start, run.Start+run.Count
		for _, cut := range remove {
			if cut.Start+cut.Count <= start || cut.Start >= end {
				continue
			}
			if cut.Start > start {
				out = append(out, replRun{Start: start, Count: cut.Start - start})
			}
			start = cut.Start + cut.Count
			if start >= end {
				break
			}
		}
		if start < end {
			out = append(out, replRun{Start: start, Count: end - start})
		}
	}
	return out
}

func replMergeRuns(runs []replRun) []replRun {
	list := make([]replRun, 0, len(runs))
	for _, r := range runs {
		if r.Count > 0 {
			list = append(list, r)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Start < list[j].Start })
	out := []replRun{}
	for _, r := range list {
		if n := len(out); n > 0 && r.Start <= out[n-1].Start+out[n-1].Count {
			if end := r.Start + r.Count; end > out[n-1].Start+out[n-1].Count {
				out[n-1].Count = end - out[n-1].Start
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func (s *replTrackStore) recordsPath(key string) string {
	return filepath.Join(s.dir, key+".records")
}

func (s *replTrackStore) rawBitmapPath(key string) string {
	return filepath.Join(s.dir, key+".rawbitmap")
}

// LoadRecords reads the last round's MFT record hashes and raw bitmap; an
// error when either is missing or does not match the volume.
func (s *replTrackStore) LoadRecords(key string, bitmapLength int) ([]uint64, []byte, error) {
	raw, err := os.ReadFile(s.recordsPath(key))
	if err != nil {
		return nil, nil, err
	}
	if len(raw)%8 != 0 {
		return nil, nil, errors.New("the saved MFT record hashes are damaged")
	}
	hashes := make([]uint64, len(raw)/8)
	for i := range hashes {
		hashes[i] = binary.LittleEndian.Uint64(raw[i*8:])
	}
	bitmap, err := os.ReadFile(s.rawBitmapPath(key))
	if err != nil {
		return nil, nil, err
	}
	if len(bitmap) != bitmapLength {
		return nil, nil, errors.New("the saved raw bitmap has a different size")
	}
	return hashes, bitmap, nil
}

func (s *replTrackStore) SaveRecords(key string, hashes []uint64, rawBitmap []byte) error {
	if hashes == nil || rawBitmap == nil {
		return s.RemoveRecords(key)
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	raw := make([]byte, len(hashes)*8)
	for i, v := range hashes {
		binary.LittleEndian.PutUint64(raw[i*8:], v)
	}
	if err := replWriteFileAtomic(s.rawBitmapPath(key), rawBitmap); err != nil {
		return err
	}
	return replWriteFileAtomic(s.recordsPath(key), raw)
}

func (s *replTrackStore) RemoveRecords(key string) error {
	for _, path := range []string{s.recordsPath(key), s.rawBitmapPath(key)} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
