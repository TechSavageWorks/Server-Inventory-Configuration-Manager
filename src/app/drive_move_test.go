package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mvExample() mvFacts {
	return mvFacts{Computer: "DESK-01", Letter: "C", UEFI: true, Recovery: true, Disks: []mvDisk{
		{Number: 0, Name: "Example NVMe 500 GB", Serial: "EX-0001", Bus: "NVMe", Bytes: 500_107_862_016, Sector: 512, Style: "GPT", Health: "Healthy", Boot: true, System: true, Parts: []mvPart{
			{Number: 1, Offset: growMiB, Bytes: 100 * growMiB, Kind: "start", FS: "FAT32"},
			{Number: 2, Offset: 101 * growMiB, Bytes: 16 * growMiB, Kind: "reserved"},
			{Number: 3, Offset: 117 * growMiB, Bytes: 400*growGiB + 512, Kind: "data", Letter: "C", FS: "NTFS", Used: 200 * growGiB, Cluster: 4096, Volume: "v3"},
			{Number: 4, Offset: 401 * growGiB, Bytes: 700 * growMiB, Kind: "recovery", FS: "NTFS", Volume: "v4"},
			{Number: 5, Offset: 402 * growGiB, Bytes: 40 * growGiB, Kind: "data", Letter: "D", Label: "Files", FS: "NTFS", Used: 10 * growGiB, Volume: "v5"},
			{Number: 6, Offset: 442 * growGiB, Bytes: 10 * growGiB, Kind: "other"},
		}},
		{Number: 2, Name: "Example NVMe 2 TB", Serial: "EX-0002", Bus: "USB", Bytes: 2_000_398_934_016, Sector: 512, Style: "RAW", Health: "Healthy"},
	}}
}

func TestMovePlanGivesWindowsTheExtraRoom(t *testing.T) {
	f := mvExample()
	p, err := mvMakePlan(f, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	kinds, at := "", int64(growMiB)
	for _, part := range p.Parts {
		kinds += part.Kind + " "
		if part.Offset != at || part.Offset%growMiB != 0 || part.Bytes%growMiB != 0 {
			t.Fatalf("gap or odd size: %+v", part)
		}
		at += part.Bytes
	}
	if kinds != "start reserved recovery data windows " {
		t.Fatal(kinds)
	}
	if at > p.Target.Bytes-growMiB || p.Unused != 0 || p.Target.Bytes-at >= 2*growMiB {
		t.Fatalf("the drive is not filled: ends at %d of %d, unused %d", at, p.Target.Bytes, p.Unused)
	}
	if w := p.windows(); w.Bytes < 1700*growGiB || w.From != 3 || w.Letter != "C" {
		t.Fatalf("%+v", w)
	}
	if len(p.LeftOut) != 1 || p.LeftOut[0].Number != 6 || p.CopyBytes != 210*growGiB {
		t.Fatalf("%+v", p)
	}
}

func TestMovePlanFitsExactlyAndCapsHugeDrives(t *testing.T) {
	f := mvExample()
	need := mvNeed(f.Disks[0])
	f.Disks[1].Bytes = need
	p, err := mvMakePlan(f, 2, 0)
	if err != nil || p.windows().Bytes != 400*growGiB+growMiB {
		t.Fatalf("%+v %v", p.windows(), err)
	}
	f.Disks[1].Bytes = need - 1
	if _, err := mvMakePlan(f, 2, 0); err == nil || !strings.Contains(err.Error(), "Too small") {
		t.Fatal(err)
	}
	f.Disks[1].Bytes = 24 << 40
	p, err = mvMakePlan(f, 2, 0)
	if err != nil || p.windows().Bytes/4096 > 1<<32-1 || p.Unused < 7<<40 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestMovePlanLeavesRoomBehindWindows(t *testing.T) {
	f := mvExample()
	all, err := mvMakePlan(f, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{all.Least, 700 * growGiB, all.Most} {
		p, err := mvMakePlan(f, 2, want)
		if err != nil {
			t.Fatal(err)
		}
		last := p.Parts[len(p.Parts)-1]
		if last.Kind != "windows" || last.Bytes != want || p.Unused != all.Unused+all.Most-want {
			t.Fatalf("%d: %+v, unused %d", want, last, p.Unused)
		}
	}
	for _, want := range []int64{all.Least - growMiB, all.Most + 1} {
		if _, err := mvMakePlan(f, 2, want); err == nil {
			t.Fatalf("%d was accepted", want)
		}
	}
}

func TestMoveRefusals(t *testing.T) {
	for name, change := range map[string]func(*mvFacts){
		"the Windows drive":   func(f *mvFacts) { f.Disks[1].Number = 0; f.Disks = f.Disks[:1] },
		"a start drive":       func(f *mvFacts) { f.Disks[1].System = true },
		"a page file":         func(f *mvFacts) { f.Disks[1].PageFile = true },
		"read only":           func(f *mvFacts) { f.Disks[1].ReadOnly = true },
		"other sectors":       func(f *mvFacts) { f.Disks[1].Sector = 4096 },
		"failing":             func(f *mvFacts) { f.Disks[1].Health = "Warning" },
		"network storage":     func(f *mvFacts) { f.Disks[1].Bus = "iSCSI" },
		"BIOS":                func(f *mvFacts) { f.UEFI = false },
		"MBR":                 func(f *mvFacts) { f.Disks[0].Style = "MBR" },
		"not NTFS":            func(f *mvFacts) { f.Disks[0].Parts[2].FS = "ReFS" },
		"a virtual disk file": func(f *mvFacts) { f.Disks[0].Bus = "File Backed Virtual" },
		"no Windows drive":    func(f *mvFacts) { f.Letter = "" },
	} {
		f := mvExample()
		change(&f)
		target := 2
		if name == "the Windows drive" {
			target = 0
		}
		if _, err := mvMakePlan(f, target, 0); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A swapped or repartitioned drive is not the reviewed one.
	a, b := mvExample().Disks[1], mvExample().Disks[1]
	b.Parts = []mvPart{{Number: 1, Bytes: growGiB}}
	if a.identity() == b.identity() {
		t.Fatal("new content was not noticed")
	}
}

type mvMemory struct {
	data    []byte
	writes  []int64
	flaky   int
	damage  int64
	flushes int
}

func (m *mvMemory) ReadAt(p []byte, off int64) (int, error) {
	if m.flaky > 0 {
		m.flaky--
		return 0, errors.New("the device is not ready")
	}
	n := copy(p, m.data[off:])
	if m.damage >= off && m.damage < off+int64(n) && m.damage > 0 {
		p[m.damage-off] ^= 1
	}
	return n, nil
}
func (m *mvMemory) WriteAt(p []byte, off int64) (int, error) {
	m.writes = append(m.writes, off)
	return copy(m.data[off:], p), nil
}
func (m *mvMemory) Flush() error { m.flushes++; return nil }

func TestMoveCopyWritesTheStartLastAndReadsBack(t *testing.T) {
	mvRetryWait = 0
	size := 3*mvChunk + 8192
	src := &mvMemory{data: make([]byte, size), flaky: 2}
	rand.New(rand.NewSource(1)).Read(src.data)
	ranges := []vmCopyRange{{Start: 0, Length: 8192}, {Start: 32768, Length: 2 * mvChunk}, {Start: size - 4096, Length: 4096}}
	run := func(ctx context.Context, dst *mvMemory) (map[string]int64, error) {
		done := map[string]int64{}
		err := mvCopyVolume(ctx, src, dst, ranges, func(half string, n int64) { done[half] += n })
		return done, err
	}
	dst := &mvMemory{data: make([]byte, size)}
	done, err := run(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, size)
	for _, r := range ranges {
		copy(want[r.Start:r.Start+r.Length], src.data[r.Start:])
	}
	if !bytes.Equal(dst.data, want) {
		t.Fatal("the copy differs")
	}
	if last := dst.writes[len(dst.writes)-1]; last != 0 || dst.flushes < 2 {
		t.Fatalf("last write at %d, %d flushes", last, dst.flushes)
	}
	if total := replRangeBytes(ranges); done["copy"] != total || done["check"] != total {
		t.Fatalf("%v of %d", done, total)
	}

	bad := &mvMemory{data: make([]byte, size), damage: mvChunk + 5}
	if _, err := run(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "different data") {
		t.Fatal(err)
	}
	if !bytes.Equal(bad.data[:8192], make([]byte, 8192)) {
		t.Fatal("a copy that failed its check looks finished")
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := run(stopped, &mvMemory{data: make([]byte, size)}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestMoveIdentifiers(t *testing.T) {
	id, err := mvMountedID("{00112233-4455-6677-8899-AABBCCDDEEFF}")
	if err != nil || !bytes.Equal(id, append([]byte("DMIO:ID:"), 0x33, 0x22, 0x11, 0, 0x55, 0x44, 0x77, 0x66, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff)) {
		t.Fatalf("%x %v", id, err)
	}
	if _, err := mvMountedID("C:"); err == nil {
		t.Fatal("not a partition ID")
	}
	start := mvNewPart{GUID: "00112233-4455-6677-8899-aabbccddeeff", Offset: 1 << 20, Bytes: 300 << 20}
	entry, err := mvBootOption("AB", start, 1, 512)
	want := append([]byte{1, 0, 0, 0, 0, 0, 'A', 0, 'B', 0, 0, 0,
		4, 1, 42, 0, 1, 0, 0, 0, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0x60, 9, 0, 0, 0, 0, 0}, id[8:]...)
	want = append(want, 2, 2, 4, 4, 70, 0)
	for _, c := range `\EFI\Microsoft\Boot\bootmgfw.efi` + "\x00" {
		want = append(want, byte(c), 0)
	}
	want = append(want, 0x7f, 0xff, 4, 0)
	want[4] = byte(len(want) - 12)
	if err != nil || !bytes.Equal(entry, want) {
		t.Fatalf("%v\n%x\n%x", err, entry, want)
	}
	if got := mvBootFirst([]byte{0, 0, 5, 0, 1, 0x20}, 5); !bytes.Equal(got, []byte{5, 0, 0, 0, 1, 0x20}) {
		t.Fatalf("%x", got)
	}
}

func TestMoveNeedsRoomForTheSnapshot(t *testing.T) {
	f := mvExample()
	_, c := f.source()
	c.Used = c.Bytes - 22*growGiB // nearly full, with room enough
	if why := mvSourceBlock(f); why != "" {
		t.Fatal(why)
	}
	c.Used = c.Bytes - 2*growGiB
	if why := mvSourceBlock(f); !strings.Contains(why, "Free at least") {
		t.Fatal(why)
	}
	f = mvExample()
	f.Disks[1].Style = "Dynamic"
	if why := mvTargetBlock(f, f.Disks[1]); !strings.Contains(why, "dynamic volume") {
		t.Fatal(why)
	}
}

// mvSlowMemory counts how many requests it is asked at the same time.
type mvSlowMemory struct {
	data        []byte
	reads       *atomic.Int64
	busy, most  *atomic.Int64
	failsAcross int64 // a request over this place fails
}

func (m mvSlowMemory) ReadAt(p []byte, off int64) (int, error) {
	n := m.busy.Add(1)
	defer m.busy.Add(-1)
	for old := m.most.Load(); n > old && !m.most.CompareAndSwap(old, n); old = m.most.Load() {
	}
	m.reads.Add(1)
	time.Sleep(time.Millisecond)
	if m.failsAcross > 0 && off < m.failsAcross && off+int64(len(p)) > m.failsAcross {
		return 0, errors.New("not in one go")
	}
	return copy(p, m.data[off:]), nil
}

func TestMoveReadsASnapshotWide(t *testing.T) {
	const cluster, clusters = 4096, 8192 // 8 pieces
	data := make([]byte, cluster*clusters)
	rand.New(rand.NewSource(2)).Read(data)
	bitmap := make([]byte, clusters/8)
	var ranges []vmCopyRange
	want := make([]byte, len(data))
	for c := 0; c < clusters; c++ {
		// Scattered at first, then a part that is almost free.
		if c < clusters/2 && c%3 != 0 || c == 0 || c >= clusters/2 && c%64 == 0 {
			bitmap[c/8] |= 1 << (c % 8)
			ranges = append(ranges, vmCopyRange{Start: int64(c) * cluster, Length: cluster})
			copy(want[c*cluster:(c+1)*cluster], data[c*cluster:])
		}
	}
	reads, busy, most := &atomic.Int64{}, &atomic.Int64{}, &atomic.Int64{}
	one := mvSlowMemory{data: data, reads: reads, busy: busy, most: most, failsAcross: 2559 * cluster}
	handles := []io.ReaderAt{one, one, one, one}
	src := mvNewWide(handles, &vmFreeZeroReader{Bitmap: bitmap, ClusterSize: cluster, Clusters: clusters})
	dst := &mvMemory{data: make([]byte, len(data))}
	total := int64(0)
	if err := mvCopyVolume(context.Background(), src, dst, ranges, func(half string, n int64) { total += n }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dst.data, want) {
		t.Fatal("the copy differs, or free room was not written as zeros")
	}
	if total != 2*replRangeBytes(ranges) {
		t.Fatalf("%d of %d", total, 2*replRangeBytes(ranges))
	}
	if most.Load() < 2 || most.Load() > 4 {
		t.Errorf("%d requests at a time", most.Load())
	}
	if writes := len(dst.writes); writes > 300 {
		t.Errorf("%d writes for %d scattered parts", writes, len(ranges))
	}
	// Room that is free now may hold anything on the copy: no difference.
	for c := 3; c < clusters/2; c += 3 {
		dst.data[c*cluster] = 7
	}
	dst.data[4*cluster+1] ^= 1 // 4 and 5 are one part
	differ, err := mvDiffer(context.Background(), src, dst, ranges, func(string, int64) {})
	if err != nil || len(differ) != 1 || differ[0].Start != 4*cluster || differ[0].Length != 2*cluster {
		t.Fatal(differ, err)
	}
}

func TestMoveKeepsTheFastestPace(t *testing.T) {
	now := time.Unix(0, 0)
	a, b, single := &mvReader{most: 8}, &mvReader{most: 8}, &mvReader{most: 1}
	for _, r := range []*mvReader{a, b, single} {
		r.allow, r.ready.L = r.most, &r.mu
	}
	p := mvNewPace(func() time.Time { return now }, a, single, b)
	best := [2]int{8, 1} // this pair moves twice as much
	run := func(d time.Duration) (good time.Duration) {
		for end := now.Add(d); now.Before(end); {
			now = now.Add(100 * time.Millisecond)
			bytes := int64(growMiB)
			if [2]int{a.allow, b.allow} == best {
				bytes *= 2
				good += 100 * time.Millisecond
			}
			p.moved(bytes)
		}
		return good
	}
	if good := run(13 * time.Second); a.allow != 8 || b.allow != 1 || single.allow != 1 || good < 3*time.Second {
		t.Fatal(a.allow, b.allow, single.allow, good)
	}
	run(50 * time.Second)
	best = [2]int{1, 1} // other places of the drives are different
	if good := run(30 * time.Second); a.allow != 1 || b.allow != 1 || good < 10*time.Second {
		t.Fatal(a.allow, b.allow, good)
	}
	if one := mvNewPace(time.Now, single); len(one.readers) != 0 {
		t.Fatal("nothing to choose")
	}
}
