//go:build drivetoolkit

package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"
)

// ntMade builds a file table as NTFS writes it.
type ntMade struct {
	disk    []byte
	cluster int64
	where   func(record int64) int64
	seq     uint16
}

func ntU16(b []byte, at, v int)       { binary.LittleEndian.PutUint16(b[at:], uint16(v)) }
func ntU32(b []byte, at, v int)       { binary.LittleEndian.PutUint32(b[at:], uint32(v)) }
func ntU64(b []byte, at int, v int64) { binary.LittleEndian.PutUint64(b[at:], uint64(v)) }

func ntHeld(kind int, content []byte) []byte {
	a := make([]byte, (24+len(content)+7)/8*8)
	ntU32(a, 0, kind)
	ntU32(a, 4, len(a))
	ntU32(a, 16, len(content))
	ntU16(a, 20, 24)
	copy(a[24:], content)
	return a
}

// ntSpread is an attribute outside of its record. packed is the room of one
// with holes, or -1.
func ntSpread(kind int, from, room, packed int64, runs []byte) []byte {
	head := 64
	if packed >= 0 {
		head = 72
	}
	a := make([]byte, (head+len(runs)+8)/8*8)
	ntU32(a, 0, kind)
	ntU32(a, 4, len(a))
	a[8] = 1
	ntU64(a, 16, from)
	ntU16(a, 32, head)
	if from == 0 {
		ntU64(a, 40, room)
		ntU64(a, 48, room)
	}
	if packed >= 0 {
		ntU16(a, 12, 0x8000)
		ntU64(a, 64, packed)
	}
	copy(a[head:], runs)
	return a
}

func ntRunOf(length, move int) []byte {
	b := []byte{0x32, byte(length), byte(length >> 8), 0, 0, 0}
	b[3], b[4], b[5] = byte(move), byte(move>>8), byte(move>>16)
	return b
}

func ntStamp(t time.Time) []byte {
	c := make([]byte, 48)
	ntU64(c, 8, (t.Unix()+11644473600)*1e7)
	return ntHeld(0x10, c)
}

func ntNamed(up int64, space byte, name string) []byte {
	u := utf16.Encode([]rune(name))
	c := make([]byte, 66+2*len(u))
	ntU64(c, 0, up|1<<48)
	c[64], c[65] = byte(len(u)), space
	for i, v := range u {
		ntU16(c, 66+2*i, int(v))
	}
	return ntHeld(0x30, c)
}

func (m *ntMade) put(number int64, flags int, base int64, attributes ...[]byte) {
	r := make([]byte, 1024)
	copy(r, "FILE")
	ntU16(r, 4, 48)
	ntU16(r, 6, 3)
	ntU16(r, 20, 56)
	ntU16(r, 22, flags)
	if base >= 0 {
		ntU64(r, 32, base|1<<48)
	}
	at := 56
	for _, a := range attributes {
		at += copy(r[at:], a)
	}
	ntU32(r, at, 0xFFFFFFFF)
	if at > 1000 {
		panic("too much for a record")
	}
	m.seq++
	ntU16(r, 48, int(m.seq))
	for i := 1; i < 3; i++ {
		copy(r[48+2*i:], r[i*512-2:i*512])
		ntU16(r, i*512-2, int(m.seq))
	}
	copy(m.disk[m.where(number):], r)
}

const (
	ntFile = 1
	ntDir  = 3
	ntGone = 0
)

// ntExample is a volume whose table lies in two places. The second is only
// known from a further record, which the table's list of attributes names.
func ntExample(listOutside bool) (*ntMade, ntVolume) {
	const cluster, first, second = 4096, 100, 40 // in clusters
	v := ntVolume{Cluster: cluster, Record: 1024, Table: first * cluster, Length: 128 * 1024}
	m := &ntMade{disk: make([]byte, 200*cluster), cluster: cluster}
	m.where = func(n int64) int64 {
		if n < 64 {
			return first*cluster + n*1024
		}
		return second*cluster + (n-64)*1024
	}
	list := make([]byte, 64)
	for i, e := range []struct{ kind, record, from int64 }{{0x80, 0, 0}, {0x80, 30, 16}} {
		b := list[32*i:]
		ntU32(b, 0, int(e.kind))
		ntU16(b, 4, 32)
		ntU64(b, 8, e.from)
		ntU64(b, 16, e.record|1<<48)
	}
	names := ntHeld(0x20, list)
	if listOutside {
		copy(m.disk[7*cluster:], list)
		names = ntSpread(0x20, 0, 4096, -1, ntRunOf(1, 7))
		ntU64(names, 48, 64)
	}
	m.put(0, ntFile, -1, ntNamed(5, 3, "$MFT"), names, ntSpread(0x80, 0, 32*cluster, -1, ntRunOf(16, first)))
	m.put(30, ntFile, 0, ntSpread(0x80, 16, 0, -1, ntRunOf(16, second)))
	when := time.Unix(1700000000, 0)
	m.put(5, ntDir, -1, ntStamp(when), ntNamed(5, 3, "."))
	m.put(8, ntFile, -1, ntNamed(5, 3, "$BadClus"), ntSpread(0x80, 0, 1<<40, -1, ntRunOf(16, 1)))
	m.put(11, ntDir, -1, ntNamed(5, 3, "$Extend"))
	m.put(16, ntFile, -1) // kept free by NTFS, without a name
	m.put(25, ntFile, -1, ntNamed(11, 3, "$UsnJrnl"), ntSpread(0x80, 0, 1<<34, 3*cluster, ntRunOf(3, 9)))

	m.put(40, ntDir, -1, ntStamp(when), ntNamed(5, 3, "Windows"))
	m.put(41, ntDir, -1, ntStamp(when), ntNamed(40, 3, "WinSxS"))
	m.put(42, ntDir, -1, ntStamp(when), ntNamed(41, 3, "amd64_part"))
	m.put(70, ntDir, -1, ntStamp(when), ntNamed(40, 3, "System32"), ntSpread(0xA0, 0, 2*cluster, -1, ntRunOf(2, 1)))
	// One file with a name in the store and one in System32.
	m.put(71, ntFile, -1, ntStamp(when), ntNamed(42, 0, "shared.dll"), ntNamed(70, 0, "shared.dll"), ntSpread(0x80, 0, 5*cluster, -1, ntRunOf(5, 1)))
	// A packed file: the content takes nothing, a second stream holds it.
	m.put(72, ntFile, -1, ntStamp(when), ntNamed(70, 2, "PACKED~1.EXE"), ntNamed(70, 1, "Packed ünit 🙂.exe"),
		ntSpread(0x80, 0, 64*cluster, 0, nil), ntSpread(0x80, 0, 20*cluster, -1, ntRunOf(20, 1)))
	// A file whose content is told of in two further records.
	m.put(73, ntFile, -1, ntStamp(when.Add(24*time.Hour)), ntNamed(5, 3, "large.iso"))
	m.put(74, ntFile, 73, ntSpread(0x80, 0, 700*cluster, -1, ntRunOf(9, 1)))
	m.put(20+64, ntFile, 73, ntSpread(0x80, 300, 0, -1, ntRunOf(9, 1)))
	m.put(75, ntFile, -1, ntStamp(when), ntNamed(5, 3, "small.txt"), ntHeld(0x80, []byte("kept in the table")))
	m.put(76, ntGone, -1, ntStamp(when), ntNamed(5, 3, "deleted.iso"), ntSpread(0x80, 0, 900*cluster, -1, ntRunOf(9, 1)))
	m.put(77, ntFile, -1, ntStamp(when), ntNamed(99999, 3, "orphan.txt"), ntSpread(0x80, 0, cluster, -1, ntRunOf(1, 1)))
	return m, v
}

func TestMoveSpaceReadsTheFileTable(t *testing.T) {
	for _, outside := range []bool{false, true} {
		m, v := ntExample(outside)
		var bytesFound, filesFound atomic.Int64
		x, err := ntScan(bytes.NewReader(m.disk), v, `C:\`, &atomic.Bool{}, func(b, f int64) { bytesFound.Add(b); filesFound.Add(f) })
		if err != nil {
			t.Fatal(err)
		}
		x.finish(0)
		const c = 4096
		list := int64(0) // the room of the table's list of attributes
		if outside {
			list = c
		}
		own := `C:\` + spRecordsName
		for path, want := range map[string]int64{
			`C:\`: (32+3+2+5+20+700+1)*c + list, `C:\Windows`: 27 * c, `C:\Windows\WinSxS\amd64_part`: 0,
			`C:\Windows\System32`: 27 * c, `C:\Windows\System32\shared.dll`: 5 * c, `C:\Windows\System32\Packed ünit 🙂.exe`: 20 * c,
			`C:\large.iso`: 700 * c, `C:\small.txt`: 0, own: 35*c + list, own + `\$MFT`: 32*c + list, own + `\$Extend\$UsnJrnl`: 3 * c, own + `\$BadClus`: 0,
		} {
			id := x.find(path)
			if id < 0 {
				t.Fatalf("%s is missing", path)
			}
			if got := x.nodes[id].Bytes; got != want {
				t.Errorf("%s takes %d clusters, not %d", path, got/c, want/c)
			}
			if x.real(id) != !bytes.HasPrefix([]byte(path), []byte(own)) {
				t.Errorf("%s: real is %t", path, x.real(id))
			}
		}
		for _, path := range []string{`C:\deleted.iso`, `C:\Windows\System32\PACKED~1.EXE`, `C:\Windows\WinSxS\amd64_part\shared.dll`} {
			if x.find(path) >= 0 {
				t.Errorf("%s is shown", path)
			}
		}
		// The dll has a second name; the text is kept in the table.
		if x.again != 5*c || x.sizes[x.find(`C:\large.iso`)] != 700*c || x.sizes[x.find(`C:\small.txt`)] != 17 || x.nodes[x.find(`C:\Windows`)].Dirs != 3 {
			t.Errorf("again %d, %+v", x.again, x.nodes[x.find(`C:\Windows`)])
		}
		// With every name counted the store has it too, and nothing else changes.
		y, dll, part := x.every(), x.find(`C:\Windows\System32\shared.dll`), x.find(`C:\Windows\WinSxS\amd64_part`)
		if x.further(part) != 5*c || x.further(x.find(`C:\Windows`)) != 5*c || x.further(x.find(`C:\Windows\System32`)) != 0 {
			t.Error("further names:", x.further(part))
		}
		if got := x.also(dll); len(got) != 1 || got[0] != `C:\Windows\WinSxS\amd64_part\shared.dll` {
			t.Error(got)
		}
		twin := y.find(`C:\Windows\WinSxS\amd64_part\shared.dll`)
		if twin < 0 || y.nodes[twin].Bytes != 5*c || y.nodes[part].Bytes != 5*c || y.nodes[part].Files != 1 || y.find(`C:\Windows\System32\shared.dll`) != dll {
			t.Fatalf("every name: %d, %+v", twin, y.nodes[part])
		}
		if got := y.also(twin); len(got) != 1 || got[0] != `C:\Windows\System32\shared.dll` {
			t.Error(got)
		}
		if y.nodes[y.root].Bytes != x.nodes[x.root].Bytes+5*c || y.nodes[y.root].Files != 9 || y.nodes[y.root].Dirs != x.nodes[x.root].Dirs || y.base() != x {
			t.Errorf("%+v", y.nodes[y.root])
		}
		if n := x.nodes[x.find(`C:\large.iso`)]; n.When != 1700086400 || n.Files != 1 {
			t.Errorf("%+v", n)
		}
		if got := x.nodes[x.root].Files; got != 8 || filesFound.Load() < 8 || bytesFound.Load() < 700*c {
			t.Errorf("%d files, %d and %d found on the way", got, filesFound.Load(), bytesFound.Load())
		}
		if n := x.nodes[x.find(own)]; !x.has(x.find(own), spGroup) || n.Files != 3 {
			t.Errorf("%+v", n)
		}
	}
}

// Whatever is damaged, the reader says so or shows less; it never crashes and
// the sums still add up.
func TestMoveSpaceSurvivesADamagedFileTable(t *testing.T) {
	good, v := ntExample(true)
	dice := rand.New(rand.NewSource(7))
	read := 0
	for i := 0; i < 4000; i++ {
		disk := append([]byte(nil), good.disk...)
		for n := dice.Intn(12); n >= 0; n-- {
			at := good.where(int64(dice.Intn(90))) + int64(dice.Intn(300))
			disk[at] = byte(dice.Intn(256))
		}
		x, err := ntScan(bytes.NewReader(disk), v, `C:\`, &atomic.Bool{}, func(_, _ int64) {})
		if err != nil {
			continue
		}
		read++
		x.finish(0)
		sum := int64(0)
		for _, id := range append([]int32{x.root}, x.under(x.root)...) {
			own := x.nodes[id].Bytes
			for _, k := range x.items(id) {
				own -= x.nodes[k].Bytes
			}
			sum += own
			_ = x.path(id)
		}
		if sum != x.nodes[x.root].Bytes {
			t.Fatalf("round %d: %d is not %d", i, sum, x.nodes[x.root].Bytes)
		}
	}
	if read < 1000 {
		t.Fatalf("only %d of 4000 could be read", read)
	}
	for _, bad := range []ntVolume{{}, {Cluster: 4096, Record: 1024, Table: v.Table, Length: 1 << 50}, {Cluster: 4096, Record: 1024, Table: 1 << 40, Length: v.Length}, {Cluster: 4096, Record: 1024, Table: 0, Length: v.Length}} {
		if _, err := ntScan(bytes.NewReader(good.disk), bad, `C:\`, &atomic.Bool{}, func(_, _ int64) {}); err == nil {
			t.Fatalf("%+v was read", bad)
		}
	}
	quit := &atomic.Bool{}
	quit.Store(true)
	if _, err := ntScan(bytes.NewReader(good.disk), v, `C:\`, quit, nil); err != errSpaceStopped {
		t.Fatal(err)
	}
}

func BenchmarkMoveSpaceIndex(b *testing.B) {
	dice := rand.New(rand.NewSource(1))
	base := newSpIndex(`C:\`)
	folders := []int32{0}
	for i := 0; i < 1300000; i++ {
		up := folders[dice.Intn(len(folders))]
		if i%8 == 0 {
			folders = append(folders, base.add(up, fmt.Sprintf("folder %d", i), spDir, 0, 0))
		} else {
			base.add(up, fmt.Sprintf("file %d.txt", i), 0, dice.Int63n(1<<22), 1700000000)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := &spIndex{nodes: append([]spNode(nil), base.nodes...), names: base.names}
		at := time.Now()
		x.finish(0)
		b.ReportMetric(float64(time.Since(at).Milliseconds()), "finish-ms")
		at = time.Now()
		x.types(0)
		b.ReportMetric(float64(time.Since(at).Milliseconds()), "types-ms")
		at = time.Now()
		x.search(0, spFilter{Text: "99 *.txt"}, spMostFiles, at)
		b.ReportMetric(float64(time.Since(at).Milliseconds()), "search-ms")
	}
}
