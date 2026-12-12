package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"serverinventory/internal/continuousrepl"
)

// Continuous capture (docs/CONTINUOUS_REPLICATION_HANDOFF.md) reads a volume's changes from a shadow copy
// in short rounds. A round must not re-read the large NTFS files whole, so
// these three are diffed instead of read in full:
//   - $MFT: only the records whose bytes changed since the last round,
//   - $Bitmap: only the parts of the allocation bitmap that changed,
//   - $UsnJrnl:$J: only the journal written since the last round.
// Everything else the tracked round lists (changed files, allocation
// changes, moved data, the other system files and $LogFile) is read as is.

// crByteRange is a range of bytes inside one file.
type crByteRange struct{ Offset, Length int64 }

// crFileRuns maps byte ranges of a file onto the volume clusters that hold
// them. runs are the file's runs in order (its virtual clusters).
func crFileRuns(runs []replRun, clusterSize int64, ranges []crByteRange) []replRun {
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
			if hi < first || lo > last {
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

// crChangedBytes compares two byte images in pages and lists the pages that
// differ, including any part present in only one of them.
func crChangedBytes(previous, current []byte, page int) []crByteRange {
	out := []crByteRange{}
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
		out = append(out, crByteRange{int64(at), int64(end - at)})
	}
	return out
}

// crChangedRecords lists the MFT records whose hash changed.
func crChangedRecords(previous, current []uint64, recordSize int64) []crByteRange {
	out := []crByteRange{}
	for i, h := range current {
		if i < len(previous) && previous[i] == h {
			continue
		}
		at := int64(i) * recordSize
		if n := len(out); n > 0 && out[n-1].Offset+out[n-1].Length == at {
			out[n-1].Length += recordSize
			continue
		}
		out = append(out, crByteRange{at, recordSize})
	}
	return out
}

// crRecordHash sums up one raw MFT record.
func crRecordHash(record []byte) uint64 {
	sum := sha256.Sum256(record)
	return binary.LittleEndian.Uint64(sum[:])
}

// crSubtractRuns removes every cluster of remove from runs.
func crSubtractRuns(runs, remove []replRun) []replRun {
	remove = crMergeRuns(remove)
	out := []replRun{}
	for _, run := range crMergeRuns(runs) {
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

func crMergeRuns(runs []replRun) []replRun {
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

// crExtents turns cluster runs into volume byte ranges, cut to the volume.
func crExtents(runs []replRun, clusterSize, volumeLength int64) []continuousrepl.Extent {
	out := []continuousrepl.Extent{}
	for _, r := range crMergeRuns(runs) {
		start, length := r.Start*clusterSize, r.Count*clusterSize
		if start >= volumeLength {
			continue
		}
		if start+length > volumeLength {
			length = volumeLength - start
		}
		out = append(out, continuousrepl.Extent{Offset: start, Length: length})
	}
	return out
}

// crRoundBase is what the next round compares with: this round's raw and
// shadow-storage-free bitmaps, where each file lies and each MFT record's
// hash. One file per boundary, so a round that never finishes leaves the
// last finished round's base untouched.
type crRoundBase struct {
	ClusterSize int64
	Clusters    int64
	RecordSize  int64
	Raw         []byte
	Clean       []byte
	Locations   []uint64
	Hashes      []uint64
}

const crBaseMagic = "SIMMCR1\n"

func crBasePath(dir string, b continuousrepl.Boundary) string {
	return filepath.Join(dir, fmt.Sprintf("base-%016x-%016x.bin", b.Journal, uint64(b.Next)))
}

func (r *crRoundBase) encode() []byte {
	var out bytes.Buffer
	out.WriteString(crBaseMagic)
	put := func(v uint64) { binary.Write(&out, binary.LittleEndian, v) }
	put(uint64(r.ClusterSize))
	put(uint64(r.Clusters))
	put(uint64(r.RecordSize))
	for _, b := range [][]byte{r.Raw, r.Clean} {
		put(uint64(len(b)))
		out.Write(b)
	}
	for _, list := range [][]uint64{r.Locations, r.Hashes} {
		put(uint64(len(list)))
		binary.Write(&out, binary.LittleEndian, list)
	}
	sum := sha256.Sum256(out.Bytes())
	out.Write(sum[:])
	return out.Bytes()
}

var errCRBase = errors.New("the last round's record of this volume is missing or damaged")

func crDecodeBase(data []byte) (*crRoundBase, error) {
	if len(data) < len(crBaseMagic)+sha256.Size || !strings.HasPrefix(string(data), crBaseMagic) {
		return nil, errCRBase
	}
	body, sum := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if got := sha256.Sum256(body); !bytes.Equal(got[:], sum) {
		return nil, errCRBase
	}
	rest := body[len(crBaseMagic):]
	get := func() (uint64, bool) {
		if len(rest) < 8 {
			return 0, false
		}
		v := binary.LittleEndian.Uint64(rest)
		rest = rest[8:]
		return v, true
	}
	r := &crRoundBase{}
	for _, p := range []*int64{&r.ClusterSize, &r.Clusters, &r.RecordSize} {
		v, ok := get()
		if !ok || v > 1<<50 {
			return nil, errCRBase
		}
		*p = int64(v)
	}
	for _, p := range []*[]byte{&r.Raw, &r.Clean} {
		n, ok := get()
		if !ok || n > uint64(len(rest)) {
			return nil, errCRBase
		}
		*p, rest = append([]byte(nil), rest[:n]...), rest[n:]
	}
	for _, p := range []*[]uint64{&r.Locations, &r.Hashes} {
		n, ok := get()
		if !ok || n > uint64(len(rest))/8 {
			return nil, errCRBase
		}
		list := make([]uint64, n)
		for i := range list {
			list[i] = binary.LittleEndian.Uint64(rest[i*8:])
		}
		*p, rest = list, rest[n*8:]
	}
	if len(rest) != 0 || int64(len(r.Raw)) != (r.Clusters+7)/8 || len(r.Clean) != len(r.Raw) {
		return nil, errCRBase
	}
	return r, nil
}

// crSaveBase writes and flushes the base of boundary b.
func crSaveBase(dir string, b continuousrepl.Boundary, base *crRoundBase) error {
	path := crBasePath(dir, b)
	temp := path + ".new"
	f, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(base.encode())
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		os.Remove(temp)
	}
	return err
}

func crLoadBase(dir string, b continuousrepl.Boundary) (*crRoundBase, error) {
	data, err := os.ReadFile(crBasePath(dir, b))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errCRBase, err)
	}
	return crDecodeBase(data)
}

// crPruneBases keeps only the bases of the given boundaries.
func crPruneBases(dir string, keep ...continuousrepl.Boundary) {
	names := map[string]bool{}
	for _, b := range keep {
		names[filepath.Base(crBasePath(dir, b))] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "base-") && !names[name] && !strings.HasSuffix(name, ".new") {
			os.Remove(filepath.Join(dir, name))
		}
	}
}

// crFormatBoundary is for logs only.
func crFormatBoundary(b continuousrepl.Boundary) string {
	return b.Volume + " journal " + strconv.FormatUint(b.Journal, 16) + " at " + strconv.FormatInt(b.Next, 10)
}
