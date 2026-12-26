//go:build drivetoolkit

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

func TestMoveCatchUpCopiesOnlyWhatChanged(t *testing.T) {
	mvRetryWait = 0
	rnd := rand.New(rand.NewSource(3))
	size := 5*mvChunk + 8192
	src, dst := &mvMemory{data: make([]byte, size)}, &mvMemory{data: make([]byte, size)}
	rnd.Read(src.data)
	first := []vmCopyRange{{Start: 0, Length: 16384}, {Start: 65536, Length: 3 * mvChunk}, {Start: size - 4096, Length: 4096}}
	none := func(string, int64) {}
	if err := mvCopyVolume(context.Background(), src, dst, first, none); err != nil {
		t.Fatal(err)
	}
	same, err := mvDiffer(context.Background(), src, dst, first, none)
	if err != nil || len(same) != 0 {
		t.Fatalf("%v %v", same, err)
	}
	// Windows writes to both: files here, letters and start files there. New
	// data also lands where the first snapshot had nothing.
	for _, at := range []int64{9000, 70000, mvChunk + 5, 2*mvChunk - 1, 2 * mvChunk, size - 1} {
		src.data[at] ^= 0x55
	}
	for _, at := range []int64{12000, 200000, 3 * mvChunk} {
		dst.data[at] ^= 0xAA
	}
	now := []vmCopyRange{{Start: 0, Length: 16384}, {Start: 65536, Length: 4 * mvChunk}, {Start: size - 4096, Length: 4096}}
	read := int64(0)
	dst.writes = nil
	differ, err := mvDiffer(context.Background(), src, dst, now, func(_ string, n int64) { read += n })
	if err != nil || read != replRangeBytes(now) || len(dst.writes) != 0 {
		t.Fatalf("%v, %d read, %d writes", err, read, len(dst.writes))
	}
	bytesChanged := replRangeBytes(mvWithHead(now, differ))
	if bytesChanged > mvChunk+12*mvCompare {
		t.Fatalf("%d bytes for a handful of changes", bytesChanged)
	}
	done := map[string]int64{}
	if err := mvUpdateVolume(context.Background(), src, dst, now, differ, func(half string, n int64) { done[half] += n }); err != nil {
		t.Fatal(err)
	}
	for _, r := range now {
		if !bytes.Equal(src.data[r.Start:r.Start+r.Length], dst.data[r.Start:r.Start+r.Length]) {
			t.Fatalf("%+v differs after the catch-up", r)
		}
	}
	if done["copy"] != bytesChanged || done["check"] != bytesChanged || dst.writes[0] != 0 || dst.writes[len(dst.writes)-1] != 0 {
		t.Fatalf("%v of %d, writes %v", done, bytesChanged, dst.writes)
	}

	// Stopped or damaged half-way, it has no boot sector.
	src.data[mvChunk+100] ^= 1
	differ, _ = mvDiffer(context.Background(), src, dst, now, none)
	dst.damage = mvChunk + 100
	if err := mvUpdateVolume(context.Background(), src, dst, now, differ, none); err == nil || !strings.Contains(err.Error(), "different data") {
		t.Fatal(err)
	}
	if !bytes.Equal(dst.data[:mvAlign], make([]byte, mvAlign)) {
		t.Fatal("a half-updated copy looks finished")
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := mvDiffer(stopped, src, dst, now, none); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func mvCopiedFacts() mvFacts {
	f := mvTestFacts()
	target := 0
	for _, d := range mvCheckDisks(f).Disks {
		if d.Block == "" {
			target = d.Number
		}
	}
	plan, err := mvMakePlan(mvCheckDisks(f), target, 0)
	if err != nil {
		panic(err)
	}
	source, win := f.source()
	for i := range source.Parts {
		source.Parts[i].GUID = "old-" + string(rune('a'+i))
	}
	d := f.disk(target)
	d.Parts = nil
	c := &mvMoved{Old: source.Name, OldGUID: win.GUID, At: time.Date(2026, 12, 24, 3, 4, 0, 0, time.UTC)}
	for i, p := range plan.Parts {
		p.GUID = "new-" + string(rune('a'+i))
		kind := p.Kind
		if kind == "windows" {
			c.NewGUID, kind = p.GUID, "data"
		}
		for _, from := range source.Parts {
			if from.Number == p.From && p.From != 0 {
				p.FromGUID = from.GUID
			}
		}
		c.Parts = append(c.Parts, p)
		d.Parts = append(d.Parts, mvPart{Number: i + 1, Offset: p.Offset, Bytes: p.Bytes, Kind: kind, FS: "NTFS", GUID: p.GUID, Volume: `\\?\Volume{` + p.GUID + `}\`})
	}
	d.Copy = c
	return f
}

func TestMoveCatchUpRefusesWhatItCannotBringOver(t *testing.T) {
	target := func(f *mvFacts) *mvDisk {
		for i := range f.Disks {
			if f.Disks[i].Copy != nil {
				return &f.Disks[i]
			}
		}
		t.Fatal("no copy")
		return nil
	}
	f := mvCopiedFacts()
	number := target(&f).Number
	plan, err := mvCopyPlan(f, number)
	if err != nil || plan.windows() == nil || plan.windows().Volume == "" || len(plan.Parts) != len(target(&f).Copy.Parts) || plan.CopyBytes == 0 {
		t.Fatalf("%v %+v", err, plan)
	}
	for name, c := range map[string]struct {
		change func(*mvFacts)
		why    string
	}{
		"gone":          {func(f *mvFacts) { target(f).Copy = nil }, "no longer connected"},
		"used":          {func(f *mvFacts) { target(f).Copy.Used = true }, "already run"},
		"other Windows": {func(f *mvFacts) { target(f).Copy.OldGUID = "x" }, "not made from this Windows"},
		"older version": {func(f *mvFacts) { target(f).Copy.Parts = nil }, "not made from this Windows"},
		"new drive":     {func(f *mvFacts) { d := target(f); d.Parts = d.Parts[:len(d.Parts)-1] }, "new drive were changed"},
		"grown": {func(f *mvFacts) {
			s, _ := f.source()
			s.Parts = append([]mvPart{}, s.Parts...)
			for i := range s.Parts {
				s.Parts[i].Bytes *= 100
			}
		}, "Windows drive were changed"},
		"new partition": {func(f *mvFacts) {
			s, w := f.source()
			p := *w
			p.Number, p.GUID, p.Letter = 99, "x", "X"
			s.Parts = append(s.Parts, p)
		}, "new partition"},
	} {
		f := mvCopiedFacts()
		c.change(&f)
		if _, err := mvCopyPlan(f, number); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMoveWindowCatchUp(t *testing.T) {
	f := mvCopiedFacts()
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.shows("Windows was copied to it on")
	m.shot("10-found")
	// Chosen like any other drive it still leads with the earlier copy, and
	// whoever goes on to the page that erases is told once more.
	m.shows("[Erase and start over…]", "[Catch up…]")
	if strings.Contains(m.text(), "[Review]") {
		t.Fatal("the drive with the copy leads to erasing it")
	}
	m.press("Erase and start over…")
	m.shows("You do not have to erase it", "[Catch up…]", "[Erase and copy]")
	m.shot("10-review")
	m.press("Catch up…")
	m.press("Catch up only")
	if len(e.caught) != 1 || !m.s.stay {
		t.Fatalf("%v", e.caught)
	}
	e.set(mvStatus{Catching: true, Done: true, Erased: true, Step: mvCatchBoot, Changed: 5 * growMiB})
	m.until("the end", func() bool { return !m.s.st.Running })
	m.shows("is up to date", "[Catch up only]")
	if e.keep != nil || m.s.leaving {
		t.Fatal("Catch up only started from the new drive")
	}
	e.caught = nil
	m.s.useCopy(m.s.target)
	m.shows("Catch up and turn off") // it still hangs on a USB cable
	m.s.target.Bus = "NVMe"
	m.s.render()
	m.shows("Bring the latest changes over first", "Restart without the changes")
	m.shot("10-start")
	m.press("Catch up and restart")
	if len(e.caught) != 1 || m.s.target.Number != e.caught[0] {
		t.Fatalf("%v", e.caught)
	}
	e.set(mvStatus{Running: true, Catching: true, Step: mvCatchCompare, Total: 210 * growGiB, Copied: 63 * growGiB, Rate: 2.1e9})
	m.until("the comparison", func() bool { return m.s.bar != nil && m.s.bar.Part > 0.29 })
	m.shows("30%", "Compared 63 GB of 210 GB", "Leave the computer alone")
	m.shot("10-catching")
	if m.s.mayClose("") {
		t.Fatal("closes without a word")
	}
	m.s.shell.asking.Close()

	// Stopped while comparing: the earlier copy still counts.
	e.set(mvStatus{Catching: true, Step: mvCatchCompare, Canceled: true, Error: "context canceled"})
	m.until("the stop", func() bool { return !m.s.st.Running })
	m.shows("You stopped the catch-up.", "as it was before", "Restart without the changes")
	if e.keep != nil {
		t.Fatal("restarted after a stop")
	}

	// Stopped while writing: the new drive cannot be started.
	m.press("Catch up and restart")
	if m.s.stay {
		t.Fatal("it would not restart")
	}
	e.set(mvStatus{Catching: true, Step: mvCatchCopy, Erased: true, Error: "The new drive is gone"})
	m.until("the failure", func() bool { return !m.s.st.Running })
	m.shows("The new drive is gone", "cannot start until the catch-up is finished", "Copy everything again")
	m.shot("10-failed")
	m.press("Try the catch-up again")
	e.set(mvStatus{Catching: true, Step: mvCatchBoot, Erased: true, Done: true, Changed: 900 * growMiB})
	m.until("the restart", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.keep != nil })
	if !*e.keep || e.from != m.s.target.Number {
		t.Fatalf("%t from %d", *e.keep, e.from)
	}
	m.shows("900 MB had changed")
	m.shot("10-done")
}

// mvHalfFacts is a computer with a copy that stopped at its last step: all
// partitions are there, the start partition is still an ordinary one.
func mvHalfFacts() mvFacts {
	f := mvCopiedFacts()
	d := mvHalfDisk(&f)
	d.Copy = nil
	for i := range d.Parts {
		if d.Parts[i].Kind != "reserved" {
			d.Parts[i].Kind = "data"
		}
	}
	return f
}

func mvHalfDisk(f *mvFacts) *mvDisk {
	source, _ := f.source()
	for i := range f.Disks {
		if d := &f.Disks[i]; d.Number != source.Number && len(d.Parts) > 0 && strings.HasPrefix(d.Parts[0].GUID, "new-") {
			return d
		}
	}
	panic("no copy")
}

func TestMoveFindsAnUnfinishedCopy(t *testing.T) {
	f := mvHalfFacts()
	d := mvHalfDisk(&f)
	plan, err := mvHalfPlan(f, d.Number)
	if err != nil || plan.windows() == nil || plan.windows().GUID != d.Parts[len(d.Parts)-1].GUID || plan.windows().Volume == "" {
		t.Fatalf("%v %+v", err, plan)
	}
	for i, p := range plan.Parts {
		if p.GUID != d.Parts[i].GUID || p.Offset != d.Parts[i].Offset || p.Bytes != d.Parts[i].Bytes {
			t.Fatalf("%+v is not %+v", p, d.Parts[i])
		}
	}
	// A slot inside gives it another number, name, serial and bus, and
	// Windows may give it a letter.
	d.Name, d.Serial, d.UniqueID, d.Bus, d.Number = "The same SSD", "real serial", "eui.1", "NVMe", 42
	d.Parts[len(d.Parts)-1].Letter = "Q"
	if _, err := mvHalfPlan(f, 42); err != nil {
		t.Fatal(err)
	}
	// Gone for a moment, it is followed by its partitions.
	d.Parts[len(d.Parts)-1].Volume = `\\?\Volume{another}\`
	found, ok := mvFollow(f, plan)
	if !ok || found.Target.Number != 42 || found.windows().Volume != `\\?\Volume{another}\` || plan.windows().Volume == found.windows().Volume {
		t.Fatalf("%t %+v", ok, found)
	}
	d.Offline = true
	if _, ok := mvFollow(f, plan); ok {
		t.Fatal("an offline drive was used")
	}
	for name, change := range map[string]func(f *mvFacts, d *mvDisk){
		"finished":        func(f *mvFacts, d *mvDisk) { d.Parts[0].Kind = "start" },
		"offline":         func(f *mvFacts, d *mvDisk) { d.Offline = true },
		"a partition out": func(f *mvFacts, d *mvDisk) { d.Parts = d.Parts[:len(d.Parts)-1] },
		"one more":        func(f *mvFacts, d *mvDisk) { d.Parts = append(d.Parts, mvPart{Kind: "data", GUID: "x"}) },
		"moved":           func(f *mvFacts, d *mvDisk) { d.Parts[2].Offset += growMiB },
		"resized":         func(f *mvFacts, d *mvDisk) { d.Parts[2].Bytes += growMiB },
		"too small":       func(f *mvFacts, d *mvDisk) { d.Parts[len(d.Parts)-1].Bytes = growGiB },
		"MBR":             func(f *mvFacts, d *mvDisk) { d.Style = "MBR" },
		"another purpose": func(f *mvFacts, d *mvDisk) { d.Parts[len(d.Parts)-1].Kind = "other" },
		"page file":       func(f *mvFacts, d *mvDisk) { d.PageFile = true },
		"other sectors":   func(f *mvFacts, d *mvDisk) { d.Sector = 4096 },
	} {
		f := mvHalfFacts()
		d := mvHalfDisk(&f)
		change(&f, d)
		if _, err := mvHalfPlan(f, d.Number); err == nil {
			t.Errorf("%s: taken for an unfinished copy", name)
		}
	}
	f = mvTestFacts()
	for _, d := range f.Disks {
		if _, err := mvHalfPlan(f, d.Number); err == nil {
			t.Errorf("%s has no copy", d.Name)
		}
	}
}

// frozen answers nothing for a while, as a USB drive that Windows resets.
type mvFrozen struct {
	io.ReaderAt
	busy, most *atomic.Int64
	freeze     func(at int64)
	longest    *atomic.Int64
}

func (f mvFrozen) Lanes() int { return 8 }

func (f mvFrozen) ReadAt(p []byte, off int64) (int, error) {
	n := f.busy.Add(1)
	defer f.busy.Add(-1)
	for was := f.most.Load(); n > was && !f.most.CompareAndSwap(was, n); was = f.most.Load() {
	}
	f.freeze(off)
	if n := int64(len(p)); n > f.longest.Load() {
		f.longest.Store(n)
	}
	return f.ReaderAt.ReadAt(p, off)
}

func TestMoveFreezingDrive(t *testing.T) {
	var clock atomic.Int64
	mvNow = func() time.Time { return time.Unix(clock.Load(), 0) }
	defer func() { mvNow = time.Now }()
	data := make([]byte, 40*mvChunk)
	ranges := []vmCopyRange{{Start: 0, Length: int64(len(data))}}
	busy, most := &atomic.Int64{}, &atomic.Int64{}
	longest := &atomic.Int64{}
	calm := int64(20 * mvChunk) // by here the requests from before the freeze are answered
	dst := mvFrozen{&mvMemory{data: append([]byte{}, data...)}, busy, most, func(at int64) {
		if at == 2*mvChunk {
			clock.Add(21)
		}
		if at == calm {
			most.Store(1)
			longest.Store(0)
		}
	}, longest}
	j := &mvJob{}
	differ, err := mvDiffer(context.Background(), &mvMemory{data: data}, dst, ranges, func(half string, n int64) { j.moved(half, n) })
	if err != nil || len(differ) != 0 {
		t.Fatal(differ, err)
	}
	if st := j.status(); st.Stalls != 1 || st.Copied != int64(len(data)) {
		t.Errorf("%d freezes, %d bytes", st.Stalls, st.Copied)
	}
	if longest.Load() != mvGentle {
		t.Errorf("%d bytes at a time after the freeze", longest.Load())
	}
	if most.Load() != 1 {
		t.Errorf("%d requests at a time after the freeze", most.Load())
	}
}

func TestMoveWindowSaysTheDriveFreezes(t *testing.T) {
	s := &mvScreen{target: mvDisk{Name: "Example USB 4 TB", Bus: "USB"}}
	s.st = mvStatus{Running: true, Catching: true, Stalls: 1}
	if got := s.freezes(); got != "" {
		t.Error(got)
	}
	s.st.Stalls = 3
	if got := s.freezes(); !strings.Contains(got, "Example USB 4 TB stopped answering 3 times") || !strings.Contains(got, "USB hub") {
		t.Error(got)
	}
	s.target.Bus = "NVMe"
	if got := s.freezes(); !strings.Contains(got, "the drive itself may be failing") || strings.Contains(got, "USB hub") {
		t.Error(got)
	}
}
