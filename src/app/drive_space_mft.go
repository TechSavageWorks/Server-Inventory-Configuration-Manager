//go:build drivetoolkit

package main

// Reads NTFS's own table of all files (the MFT) instead of opening every
// folder (rule 448). Each file has a record there with its names, its folder,
// its times and the room it takes. The table is one long stretch of the
// drive, so it is read in seconds. It is only ever read.

import (
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unicode/utf8"
)

// ntVolume is what Windows says about an NTFS volume.
type ntVolume struct {
	Cluster int64
	Record  int64 // the size of a file's record
	Table   int64 // where the table starts, in bytes
	Length  int64 // how much of the table is in use, in bytes
}

type ntRun struct{ at, bytes int64 } // at is -1 for a hole

var errNtfs = errors.New("the drive's file table could not be understood")

const (
	ntRoot    = 5
	ntBad     = 8 // its stream is as large as the drive and holds nothing
	ntSystem  = 24
	ntNumbers = 1<<48 - 1
)

// ntRuns reads where the parts of an attribute are.
func ntRuns(b []byte, cluster int64) ([]ntRun, error) {
	var out []ntRun
	at := int64(0)
	for len(b) > 0 && b[0] != 0 {
		n, o := int(b[0]&15), int(b[0]>>4)
		if n == 0 || n > 8 || o > 8 || 1+n+o > len(b) {
			return nil, errNtfs
		}
		length, move := int64(0), int64(0)
		for i := n - 1; i >= 0; i-- {
			length = length<<8 | int64(b[1+i])
		}
		for i := o - 1; i >= 0; i-- {
			move = move<<8 | int64(b[1+n+i])
		}
		if o > 0 && o < 8 && b[n+o]&0x80 != 0 {
			move -= 1 << (8 * uint(o))
		}
		run := ntRun{at: -1, bytes: length * cluster}
		if o > 0 {
			at += move
			run.at = at * cluster
		}
		if length <= 0 || at < 0 {
			return nil, errNtfs
		}
		out = append(out, run)
		b = b[1+n+o:]
	}
	return out, nil
}

// ntFix puts back the last two bytes of every 512, which NTFS replaces to
// notice a record that was only half written.
func ntFix(rec []byte) bool {
	if len(rec) < 48 || string(rec[:4]) != "FILE" {
		return false
	}
	at, n := int(binary.LittleEndian.Uint16(rec[4:])), int(binary.LittleEndian.Uint16(rec[6:]))
	if n < 1 || at+2*n > len(rec) || (n-1)*512 > len(rec) {
		return false
	}
	for i := 1; i < n; i++ {
		end := i*512 - 2
		if rec[end] != rec[at] || rec[end+1] != rec[at+1] {
			return false
		}
		rec[end], rec[end+1] = rec[at+2*i], rec[at+2*i+1]
	}
	return true
}

// ntEach calls do for every attribute of a record.
func ntEach(rec []byte, do func(kind uint32, a []byte)) {
	for at := int(binary.LittleEndian.Uint16(rec[20:])); at+24 <= len(rec); {
		kind, long := binary.LittleEndian.Uint32(rec[at:]), int(binary.LittleEndian.Uint32(rec[at+4:]))
		if kind == 0xFFFFFFFF || long < 24 || long > len(rec)-at {
			return
		}
		do(kind, rec[at:at+long])
		at += long
	}
}

// ntInside is the content of an attribute that is kept in the record.
func ntInside(a []byte) []byte {
	n, at := int(binary.LittleEndian.Uint32(a[16:])), int(binary.LittleEndian.Uint16(a[20:]))
	if a[8] != 0 || at > len(a) || n > len(a)-at || n < 0 {
		return nil
	}
	return a[at : at+n]
}

// ntRead reads a stretch of something that is spread over runs.
func ntRead(r io.ReaderAt, runs []ntRun, p []byte, off int64) error {
	for _, run := range runs {
		if len(p) == 0 {
			return nil
		}
		if off >= run.bytes {
			off -= run.bytes
			continue
		}
		n := run.bytes - off
		if n > int64(len(p)) {
			n = int64(len(p))
		}
		if run.at < 0 {
			return errNtfs
		}
		if got, err := r.ReadAt(p[:n], run.at+off); int64(got) < n {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
		p, off = p[n:], 0
	}
	if len(p) > 0 {
		return errNtfs
	}
	return nil
}

// ntTable finds all parts of the file table. Its own first record lists them;
// in a table with very many parts, further records do.
func ntTable(r io.ReaderAt, v ntVolume) ([]ntRun, error) {
	rec := make([]byte, v.Record)
	if _, err := r.ReadAt(rec, v.Table); err != nil {
		return nil, err
	}
	if !ntFix(rec) {
		return nil, errNtfs
	}
	type part struct {
		from int64
		runs []ntRun
	}
	var parts []part
	var bad error
	take := func(rec []byte) {
		ntEach(rec, func(kind uint32, a []byte) {
			if kind != 0x80 || a[8] == 0 || a[9] != 0 || len(a) < 64 {
				return
			}
			at := int(binary.LittleEndian.Uint16(a[32:]))
			if at > len(a) {
				bad = errNtfs
				return
			}
			runs, err := ntRuns(a[at:], v.Cluster)
			if err != nil {
				bad = err
			}
			parts = append(parts, part{int64(binary.LittleEndian.Uint64(a[16:])), runs})
		})
	}
	all := func() (out []ntRun) {
		sort.Slice(parts, func(a, b int) bool { return parts[a].from < parts[b].from })
		for _, p := range parts {
			out = append(out, p.runs...)
		}
		return out
	}
	take(rec)
	var list []byte
	ntEach(rec, func(kind uint32, a []byte) {
		if kind != 0x20 {
			return
		}
		if a[8] == 0 {
			list = append([]byte(nil), ntInside(a)...)
			return
		}
		at := int(binary.LittleEndian.Uint16(a[32:]))
		if len(a) < 64 || at > len(a) {
			bad = errNtfs
			return
		}
		runs, err := ntRuns(a[at:], v.Cluster)
		size := int64(binary.LittleEndian.Uint64(a[48:]))
		if err != nil || size > 1<<20 {
			bad = errNtfs
			return
		}
		// Only whole sectors can be read from a volume.
		whole := make([]byte, (size+v.Cluster-1)/v.Cluster*v.Cluster)
		if err := ntRead(r, runs, whole, 0); err != nil {
			bad = err
			return
		}
		list = whole[:size]
	})
	done := map[int64]bool{0: true}
	for len(list) >= 26 && bad == nil {
		long := int(binary.LittleEndian.Uint16(list[4:]))
		if long < 26 || long > len(list) {
			break
		}
		number := int64(binary.LittleEndian.Uint64(list[16:]) & ntNumbers)
		if binary.LittleEndian.Uint32(list) == 0x80 && list[6] == 0 && !done[number] {
			done[number] = true
			more := make([]byte, v.Record)
			if err := ntRead(r, all(), more, number*v.Record); err != nil {
				return nil, err
			}
			if !ntFix(more) {
				return nil, errNtfs
			}
			take(more)
		}
		list = list[long:]
	}
	runs := all()
	total := int64(0)
	for _, run := range runs {
		total += run.bytes
	}
	if bad == nil && total < v.Length {
		bad = errNtfs
	}
	return runs, bad
}

// ntOut is what a stretch of records gives besides their own entries.
type ntOut struct {
	names []byte
	from  int // its first record
	to    int
	links []ntLink
	adds  []ntAdd
	bytes int64
	files int64
}

// ntLink is a further name of a file; ntAdd is room a file's extra records
// tell of.
type ntLink struct {
	id, up int32
	name   string
}
type ntAdd struct {
	id    int32
	bytes int64
	long  int64 // the file's length, when this record tells it
}

const spMaxRecords = 1<<31 - 1024

// ntScan reads the whole table with several workers.
func ntScan(r io.ReaderAt, v ntVolume, root string, quit *atomic.Bool, found func(bytes, files int64)) (*spIndex, error) {
	if v.Record < 512 || v.Record > 16384 || v.Cluster < 512 || v.Length < ntSystem*v.Record || v.Length/v.Record > spMaxRecords {
		return nil, errNtfs
	}
	runs, err := ntTable(r, v)
	if err != nil {
		return nil, err
	}
	x := &spIndex{root: ntRoot, nodes: make([]spNode, v.Length/v.Record), sizes: make([]int64, v.Length/v.Record)}
	step := int(4 << 20 / v.Record)
	outs := make([]ntOut, (len(x.nodes)+step-1)/step)
	var (
		next   atomic.Int64
		failed atomic.Pointer[error]
		wait   sync.WaitGroup
	)
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	for w := 0; w < workers; w++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			buffer := make([]byte, int64(step)*v.Record)
			for failed.Load() == nil && !quit.Load() {
				n := int(next.Add(1)) - 1
				if n >= len(outs) {
					return
				}
				o := &outs[n]
				o.from, o.to = n*step, (n+1)*step
				if o.to > len(x.nodes) {
					o.to = len(x.nodes)
				}
				p := buffer[:int64(o.to-o.from)*v.Record]
				if err := ntRead(r, runs, p, int64(o.from)*v.Record); err != nil {
					failed.Store(&err)
					return
				}
				for i := o.from; i < o.to; i++ {
					at := int64(i-o.from) * v.Record
					ntRecord(p[at:at+v.Record], int32(i), x, o)
				}
				found(o.bytes, o.files)
			}
		}()
	}
	wait.Wait()
	if quit.Load() {
		return nil, errSpaceStopped
	}
	if e := failed.Load(); e != nil {
		return nil, *e
	}
	if x.nodes[ntRoot].Flags&(spUsed|spDir) != spUsed|spDir {
		return nil, errNtfs
	}

	total := 0
	for i := range outs {
		total += len(outs[i].names)
	}
	if int64(total) > 1<<32-1<<20 {
		return nil, errNtfs
	}
	x.names = make([]byte, 0, total+4096)
	var links []ntLink
	for i := range outs {
		o := &outs[i]
		base := uint32(len(x.names))
		x.names = append(x.names, o.names...)
		for n := o.from; n < o.to; n++ {
			x.nodes[n].name += base
		}
		o.names = nil
		for _, a := range o.adds {
			if int(a.id) < len(x.nodes) && x.nodes[a.id].Flags&spUsed != 0 && a.id != ntBad {
				x.nodes[a.id].Bytes += a.bytes
				x.sizes[a.id] += a.long
			}
		}
		links = append(links, o.links...)
	}
	x.firstNames(links)
	x.rename(ntRoot, root)
	x.nodes[ntRoot].Up = ntRoot
	// NTFS keeps its own records as files of the first folder, whose names
	// mean nothing to people.
	own := x.add(ntRoot, spRecordsName, spDir|spGroup, 0, 0)
	for i := int32(0); i < ntSystem; i++ {
		if n := &x.nodes[i]; i != ntRoot && n.Flags&spUsed != 0 {
			if n.long == 0 {
				n.Flags = 0
				continue
			}
			n.Up = own
			n.When = 0
		}
	}
	for i := range x.nodes {
		if n := &x.nodes[i]; n.Flags&spUsed != 0 && n.long == 0 {
			n.Flags = 0 // no name, so nobody can see it
		}
	}
	return x, nil
}

// firstNames gives files with several names the one people know: not the one in
// Windows' store of its own files.
func (x *spIndex) firstNames(links []ntLink) {
	store := map[int32]bool{}
	inStore := func(up int32) bool {
		var way []int32
		in := false
		for n := 0; n < 200 && up >= 0 && int(up) < len(x.nodes) && up != ntRoot; n++ {
			if known, ok := store[up]; ok {
				in = known
				break
			}
			way = append(way, up)
			if strings.EqualFold(x.name(up), "WinSxS") {
				in = true
				break
			}
			up = x.nodes[up].Up
		}
		for _, w := range way {
			store[w] = in
		}
		return in
	}
	for _, l := range links {
		if l.id < 0 || int(l.id) >= len(x.nodes) || x.nodes[l.id].Flags&spUsed == 0 {
			continue
		}
		n := &x.nodes[l.id]
		if n.long == 0 || inStore(n.Up) && !inStore(l.up) {
			was := *n
			x.rename(l.id, l.name)
			if n.Up = l.up; was.long != 0 && n.Flags&spDir == 0 {
				x.link(l.id, was.Up, was.name, was.long)
			}
		} else if n.Flags&spDir == 0 {
			x.link(l.id, l.up, uint32(len(x.names)), uint16(len(l.name)))
			x.names = append(x.names, l.name...)
		}
	}
}

// ntRecord reads one record of the table into its entry.
func ntRecord(rec []byte, number int32, x *spIndex, o *ntOut) {
	nodes := x.nodes
	if !ntFix(rec) {
		return
	}
	flags := binary.LittleEndian.Uint16(rec[22:])
	if flags&1 == 0 {
		return // a deleted file
	}
	// The table's own first record has number 0, so only an empty reference
	// means that this is a file's first record.
	owner := binary.LittleEndian.Uint64(rec[32:])
	base := owner & ntNumbers
	var n *spNode
	if owner == 0 {
		n = &nodes[number]
		n.Flags = spUsed
		if flags&2 != 0 {
			n.Flags |= spDir
		} else {
			o.files++
		}
	} else if base >= uint64(len(nodes)) {
		return
	}
	room, long := int64(0), int64(0)
	ntEach(rec, func(kind uint32, a []byte) {
		if a[8] != 0 { // outside of the record
			// Later parts of the same attribute repeat no size.
			if len(a) < 64 || binary.LittleEndian.Uint64(a[16:]) != 0 {
				return
			}
			if whole := binary.LittleEndian.Uint64(a[48:]); kind == 0x80 && a[9] == 0 && whole < 1<<60 {
				long = int64(whole)
			}
			size := binary.LittleEndian.Uint64(a[40:])
			if binary.LittleEndian.Uint16(a[12:])&0x80FF != 0 && len(a) >= 72 && binary.LittleEndian.Uint16(a[32:]) >= 72 {
				size = binary.LittleEndian.Uint64(a[64:]) // packed, or with holes
			}
			if size < 1<<60 {
				room += int64(size)
			}
			return
		}
		c := ntInside(a)
		switch {
		case kind == 0x80 && a[9] == 0:
			long = int64(len(c))
		case kind == 0x10 && n != nil && len(c) >= 32:
			n.When = ntTime(binary.LittleEndian.Uint64(c[8:]))
		case kind == 0x30 && len(c) >= 66 && c[65] != 2 && len(c) >= 66+2*int(c[64]):
			up := binary.LittleEndian.Uint64(c) & ntNumbers
			if up >= uint64(len(nodes)) {
				up = ntRoot // a folder made since the scan began
			}
			from := len(o.names)
			o.names = ntName(o.names, c[66:66+2*int(c[64])])
			if n != nil && n.long == 0 {
				n.Up, n.name, n.long = int32(up), uint32(from), uint16(len(o.names)-from)
				return
			}
			id := number
			if n == nil {
				id = int32(base)
			}
			o.links = append(o.links, ntLink{id, int32(up), string(o.names[from:])})
			o.names = o.names[:from]
		}
	})
	if number == ntBad {
		return
	}
	if n != nil {
		n.Bytes = room
		x.sizes[number] = long
	} else if room > 0 || long > 0 {
		o.adds = append(o.adds, ntAdd{int32(base), room, long})
	}
	o.bytes += room
}

// ntName appends a name of the table as UTF-8.
func ntName(out, name []byte) []byte {
	for i := 0; i+1 < len(name); i += 2 {
		c := rune(binary.LittleEndian.Uint16(name[i:]))
		if c < 0x80 {
			out = append(out, byte(c))
			continue
		}
		if utf16.IsSurrogate(c) && i+3 < len(name) {
			if both := utf16.DecodeRune(c, rune(binary.LittleEndian.Uint16(name[i+2:]))); both != utf8.RuneError {
				c, i = both, i+2
			}
		}
		out = utf8.AppendRune(out, c)
	}
	return out
}

// ntTime turns Windows' file time into Unix time, 0 when it is not usable.
func ntTime(t uint64) uint32 {
	if s := t/1e7 - 11644473600; t/1e7 > 11644473600 && s < 1<<32 {
		return uint32(s)
	}
	return 0
}
