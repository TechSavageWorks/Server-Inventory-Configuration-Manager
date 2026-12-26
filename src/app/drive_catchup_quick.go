//go:build drivetoolkit

package main

// Finds what may have changed since the last copy, so that a Catch up reads
// only that (rule 492). NTFS gives each change of a file a number (USN) and
// keeps the last one in the file's own record in the file table (MFT). With
// every copy goes a short summary of all those records, as the snapshot had
// them. Later the table of a new snapshot and that of the copy are each
// compared with it: a file whose record is the same in both was changed on
// neither side. This does not depend on how far the change journal goes back.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

const (
	mvBaseFile    = "copied.bin"
	mvBaseVersion = 1
	// A record that was not in use, and one of a file that can change without
	// a new number, because it was open when the snapshot was taken.
	mvUnused, mvAlways = uint64(0), uint64(1)
)

// mvTable is what the file table of one volume says of every record.
type mvTable struct {
	marks []uint64
	first []int // where the runs of a record begin; the next one's end them
	runs  []replRun
	owner map[int]int // a record that continues another file's
}

// take adds the next record. Records come in their order.
func (t *mvTable) take(index int64, record []byte) error {
	if index != int64(len(t.marks)) {
		return errNtfs
	}
	mark := mvUnused
	t.first = append(t.first, len(t.runs))
	if len(record) >= 4 && string(record[:4]) == "FILE" {
		fixed, err := replMFTFixed(record)
		if err != nil {
			return fmt.Errorf("file record %d: %w", index, err)
		}
		if binary.LittleEndian.Uint16(fixed[22:])&1 != 0 {
			if mark = mvMark(fixed); mark <= mvAlways {
				mark = 2
			}
			if _, err := replMFTEachRun(record, true, func(_ uint32, run replRun) { t.runs = append(t.runs, run) }); err != nil {
				return fmt.Errorf("file record %d: %w", index, err)
			}
			if base := int64(binary.LittleEndian.Uint64(fixed[32:]) & ntNumbers); base != 0 && base != index {
				if t.owner == nil {
					t.owner = map[int]int{}
				}
				t.owner[int(index)] = int(base)
			}
		}
	}
	t.marks = append(t.marks, mark)
	return nil
}

func (t *mvTable) runsOf(i int) []replRun {
	end := len(t.runs)
	if i+1 < len(t.first) {
		end = t.first[i+1]
	}
	return t.runs[t.first[i]:end]
}

// mvMark sums up a record: which file it is, its last change and where its
// data lies. What the record holds itself is not part of it, because the
// table is always compared whole.
func mvMark(fixed []byte) uint64 {
	hash := uint64(14695981039346656037)
	mix := func(b []byte) {
		for _, c := range b {
			hash = (hash ^ uint64(c)) * 1099511628211
		}
	}
	mix(fixed[16:18]) // how often the record was used
	mix(fixed[32:40]) // the file it continues
	ntEach(fixed, func(kind uint32, a []byte) {
		mix(a[:4])
		if a[8] != 0 {
			mix(a[16:])
			return
		}
		if in := ntInside(a); kind == 0x10 && len(in) >= 24 {
			mix(in[:24]) // created, written and changed; not when it was read
			if len(in) >= 72 {
				mix(in[64:72]) // the number of its last change
			}
		}
	})
	return hash
}

// mvAligned reads any stretch of a volume that answers whole sectors only.
type mvAligned struct{ io.ReaderAt }

func (r mvAligned) ReadAt(p []byte, off int64) (int, error) {
	from := off / mvAlign * mvAlign
	buf := mvBuffer((off + int64(len(p)) - from + mvAlign - 1) / mvAlign * mvAlign)
	n, err := r.ReaderAt.ReadAt(buf, from)
	if int64(n) < off-from+int64(len(p)) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	return copy(p, buf[off-from:]), nil
}

// mvReadTable reads the file table of an NTFS volume that is not in use.
func mvReadTable(ctx context.Context, r io.ReaderAt, stalled func()) (*mvTable, error) {
	boot := make([]byte, 512)
	if _, err := (mvAligned{r}).ReadAt(boot, 0); err != nil {
		return nil, err
	}
	sector, per := int64(binary.LittleEndian.Uint16(boot[11:])), int64(boot[13])
	if per > 128 {
		per = 1 << uint(256-per)
	}
	v := ntVolume{Cluster: sector * per}
	if string(boot[3:11]) != "NTFS    " || sector < 512 || v.Cluster < 512 || v.Cluster > 2<<20 {
		return nil, errNtfs
	}
	v.Table = int64(binary.LittleEndian.Uint64(boot[48:])) * v.Cluster
	if n := int64(int8(boot[64])); n > 0 {
		v.Record = n * v.Cluster
	} else if n > -31 {
		v.Record = 1 << uint(-n)
	}
	if v.Record < 1024 || v.Record > 65536 || v.Table <= 0 {
		return nil, errNtfs
	}
	own := make([]byte, v.Record)
	if _, err := (mvAligned{r}).ReadAt(own, v.Table); err != nil {
		return nil, err
	}
	if !ntFix(own) {
		return nil, errNtfs
	}
	ntEach(own, func(kind uint32, a []byte) {
		if kind == 0x80 && a[8] != 0 && a[9] == 0 && len(a) >= 64 && binary.LittleEndian.Uint64(a[16:]) == 0 {
			v.Length = int64(binary.LittleEndian.Uint64(a[56:])) // what was ever written of it
		}
	})
	if v.Length < 16*v.Record {
		return nil, errNtfs
	}
	parts, err := ntTable(mvAligned{r}, v)
	if err != nil {
		return nil, err
	}
	var pieces []mvPiece
	left := (v.Length + v.Cluster - 1) / v.Cluster * v.Cluster
	for _, p := range parts {
		if p.at < 0 {
			return nil, errNtfs
		}
		for at, end := p.at, p.at+p.bytes; at < end && left > 0; {
			n := int64(mvChunk) / v.Cluster * v.Cluster
			if n > end-at {
				n = end - at
			}
			if n > left {
				n = left
			}
			pieces = append(pieces, mvPiece{vmCopyRange{Start: at, Length: n}, nil})
			at, left = at+n, left-n
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	q := mvReadAhead(ctx, r, pieces, "reading the new drive", nil, stalled)
	defer func() {
		cancel()
		q.done.Wait()
	}()
	t, rest, count := &mvTable{}, []byte{}, v.Length/v.Record
	for range pieces {
		b, ok := q.next(ctx)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !ok {
			return nil, errNtfs
		}
		if b.err != nil {
			return nil, b.err
		}
		rest = append(rest, b.buf[:b.Length]...)
		q.free <- b.buf
		used := int64(0)
		for ; int64(len(rest))-used >= v.Record && int64(len(t.marks)) < count; used += v.Record {
			if err := t.take(int64(len(t.marks)), rest[used:used+v.Record]); err != nil {
				return nil, err
			}
		}
		rest = append(rest[:0], rest[used:]...)
	}
	if int64(len(t.marks)) != count {
		return nil, errNtfs
	}
	return t, nil
}

// mvBase is what one partition held when it was last copied.
type mvBase struct {
	Journal  uint64 // the change journal that gives the numbers
	Next     int64  // its position just before the snapshot
	Cluster  int64
	Clusters int64
	Marks    []uint64
	Bitmap   []byte
}

func (b *mvBase) mark(i int) uint64 {
	if i < len(b.Marks) {
		return b.Marks[i]
	}
	return mvUnused
}

func (t *mvTable) mark(i int) uint64 {
	if i < len(t.marks) {
		return t.marks[i]
	}
	return mvUnused
}

// changed says of each record in t whether its file may differ from what was
// copied. other is the table of the copy, or nil to look at one side only;
// named are records that the change journal names.
func (b *mvBase) changed(t, other *mvTable, named map[int64]bool) []bool {
	out := make([]bool, len(t.marks))
	for i, mark := range t.marks {
		was := b.mark(i)
		out[i] = was == mvAlways || mark != was || other != nil && other.mark(i) != was || named[int64(i)]
	}
	// A file with many parts has several records: any of them counts for all.
	for i, of := range t.owner {
		if out[i] && of < len(out) {
			out[of] = true
		}
	}
	for i, of := range t.owner {
		if of < len(out) && out[of] {
			out[i] = true
		}
	}
	return out
}

// mvMayDiffer is the part of used that a Catch up has to compare. always are
// the places that change without a trace in the file's record.
func mvMayDiffer(b *mvBase, src, dst *mvTable, named map[int64]bool, always []replRun, bitmap []byte, used []vmCopyRange) []vmCopyRange {
	runs := append(append([]replRun{}, always...), replNewlyAllocated(b.Bitmap, bitmap, b.Clusters)...)
	for i, yes := range b.changed(src, dst, named) {
		if yes {
			runs = append(runs, src.runsOf(i)...)
		}
	}
	return mvOverlap(replVolumeToDisk(0, b.Cluster, runs), used)
}

// mvOverlap is what two lists of ranges have in common.
func mvOverlap(a, b []vmCopyRange) []vmCopyRange {
	a, b = replMergeRanges(a), replMergeRanges(b)
	out := []vmCopyRange{}
	for i, j := 0, 0; i < len(a) && j < len(b); {
		from, endA, endB := a[i].Start, a[i].Start+a[i].Length, b[j].Start+b[j].Length
		if b[j].Start > from {
			from = b[j].Start
		}
		end := endA
		if endB < end {
			end = endB
		}
		if end > from {
			out = append(out, vmCopyRange{Start: from, Length: end - from})
		}
		if endA <= endB {
			i++
		} else {
			j++
		}
	}
	return out
}

// mvWithout is a without what is also in b.
func mvWithout(a, b []vmCopyRange) []vmCopyRange {
	if len(a) == 0 {
		return nil
	}
	a = replMergeRanges(a)
	last := a[len(a)-1]
	return mvOverlap(a, replOutside(last.Start+last.Length, b))
}

// mvExact narrows ranges that mvDiffer found down to the pieces of size bytes
// that really differ: a block that differs may do so in one place only.
func mvExact(ctx context.Context, src, dst io.ReaderAt, ranges []vmCopyRange, size int64) ([]vmCopyRange, error) {
	a, b := mvBuffer(mvCompare), mvBuffer(mvCompare)
	var out []vmCopyRange
	for _, r := range ranges {
		for at := r.Start; at < r.Start+r.Length; at += mvCompare {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := r.Start + r.Length - at
			if n > mvCompare {
				n = mvCompare
			}
			if _, err := (mvAligned{src}).ReadAt(a[:n], at); err != nil {
				return nil, fmt.Errorf("reading the Windows drive: %w", err)
			}
			if _, err := (mvAligned{dst}).ReadAt(b[:n], at); err != nil {
				return nil, fmt.Errorf("reading the new drive: %w", err)
			}
			for i := int64(0); i < n; i += size {
				end := i + size
				if end > n {
					end = n
				}
				if !bytes.Equal(a[i:end], b[i:end]) {
					out = append(out, vmCopyRange{Start: at + i, Length: end - i})
				}
			}
		}
	}
	return replMergeRanges(out), nil
}

// mvBases is the file that lies on the copy, by the partition's own ID.
type mvBases struct {
	Version int
	Parts   map[string]*mvBase
}

// pack gives the file and its checksum. The record of the copy (mvMoved)
// names the checksum, so an old or damaged file is never used.
func (b mvBases) pack() ([]byte, string, error) {
	b.Version = mvBaseVersion
	out := bytes.Buffer{}
	if err := gob.NewEncoder(&out).Encode(b); err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(out.Bytes())
	return out.Bytes(), hex.EncodeToString(sum[:]), nil
}

func mvUnpack(raw []byte, want string) (mvBases, error) {
	var b mvBases
	sum := sha256.Sum256(raw)
	if want == "" || hex.EncodeToString(sum[:]) != want {
		return b, errors.New("the list on the new drive is damaged")
	}
	if err := gob.NewDecoder(bytes.NewReader(raw)).Decode(&b); err != nil || b.Version != mvBaseVersion {
		return mvBases{}, errors.New("the list on the new drive is from another version")
	}
	return b, nil
}
