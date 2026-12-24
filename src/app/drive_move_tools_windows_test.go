//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMoveDynamicDisksAreNeverOffered(t *testing.T) {
	list, letter := os.Getenv("DRIVE_TOOLKIT_DYNAMIC"), os.Getenv("DRIVE_TOOLKIT_LETTER")
	if list == "" {
		t.Skip("only on a throwaway machine")
	}
	m := mvLabApp(t)
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range strings.Split(list, ",") {
		n, err := strconv.Atoi(text)
		if err != nil {
			t.Fatal(err)
		}
		d := f.disk(n)
		if d == nil {
			t.Fatalf("disk %d is not listed", n)
		}
		t.Logf("%+v", *d)
		if d.Style != "Dynamic" || !strings.HasPrefix(mvHolds(*d), letter+": Striped (") || len(ptBlocksOf(*d)) != 0 {
			t.Errorf("disk %d looks like %s with %s", n, d.Style, mvHolds(*d))
		}
		if !strings.Contains(d.Block, "dynamic volume") {
			t.Errorf("disk %d can be chosen: %q", n, d.Block)
		}
		ptRefused(t, m, f, *d)
	}
}

// ptRefused asks for every change on a drive of the test's own that must be
// left alone: the rules must refuse it, and so must the script that would
// make the change when it is asked past the rules.
func ptRefused(t *testing.T, m *mvWindows, f mvFacts, d mvDisk) {
	t.Helper()
	part := mvPart{Kind: "data", Offset: growMiB, Bytes: 100 * growMiB, FS: ptNTFS}
	if p := ptData(d); len(p) > 0 {
		part = p[0]
	}
	for do := 0; do < ptCount; do++ {
		c := ptChange{Do: do, Disk: d, Part: part, Bytes: 50 * growMiB, FS: ptNTFS, Label: "X"}
		if do == ptCreate {
			c.Part = mvPart{Kind: "free", Offset: growMiB, Bytes: 100 * growMiB}
		}
		if why := ptBlock(f, d, c.Part, do); why == "" {
			t.Errorf("%s is offered for disk %d", ptNames[do], d.Number)
		}
		if ptKeys[do] == "" {
			continue
		}
		if st := m.change(c); st.Error == "" {
			t.Fatalf("%s was done on disk %d: %+v", ptNames[do], d.Number, st)
		}
		switch do {
		case ptErase, ptSetUp, ptFormat, ptDelete, ptCreate, ptLetter:
			c.Key = ptKeys[do]
			out, err := m.script(context.Background(), "Change", c)
			if err == nil {
				t.Fatalf("the script did %q on disk %d: %+v", c.Key, d.Number, out)
			}
			t.Logf("disk %d, %s: %v", d.Number, c.Key, err)
		}
	}
	out, err := m.script(context.Background(), "Prepare", mvPlan{Target: d, Parts: []mvNewPart{{Kind: "start", Offset: growMiB, Bytes: 100 * growMiB}}})
	if err == nil {
		t.Fatalf("disk %d was erased: %+v", d.Number, out)
	}
	t.Logf("disk %d, new drive: %v", d.Number, err)
}

// TestMoveStorageSpacesAreNeverOffered runs with a pool of the test's own
// virtual disks. The drives in the pool and the drive made of it are both
// left alone.
func TestMoveStorageSpacesAreNeverOffered(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_POOL") == "" {
		t.Skip("only on a throwaway machine")
	}
	m, space := mvLabApp(t), mvLabNumber(t, "DRIVE_TOOLKIT_POOL")
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	d := f.disk(space)
	if d == nil || d.Bus != "Spaces" || d.inUse() || d.Block == "" || len(ptData(*d)) != 1 {
		t.Fatalf("%+v", d)
	}
	t.Log(d.Block)
	ptRefused(t, m, f, *d)
	for _, text := range strings.Split(os.Getenv("DRIVE_TOOLKIT_POOLED"), ",") {
		n, err := strconv.Atoi(text)
		if err != nil {
			t.Fatal(err)
		}
		if d := f.disk(n); d != nil {
			t.Logf("disk %d is listed as %s: %s", n, d.Bus, d.Block)
			if d.Block == "" {
				t.Errorf("disk %d can be chosen", n)
			}
			ptRefused(t, m, f, *d)
		} else {
			t.Logf("disk %d in the pool is not listed", n)
		}
	}
}

// TestMoveWindowsAndPageFileAreProtected only reads the machine's own drives
// and asks the rules; no change is ever requested for them.
func TestMoveWindowsAndPageFileAreProtected(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_POOL") == "" {
		t.Skip("only on a throwaway machine")
	}
	f, err := mvLabApp(t).Read()
	if err != nil {
		t.Fatal(err)
	}
	system, page := 0, 0
	for _, d := range f.Disks {
		for _, p := range d.Parts {
			if !p.PageFile && p.Letter != f.Letter {
				continue
			}
			if p.PageFile {
				page++
			}
			if p.Letter == f.Letter {
				system++
			}
			for _, do := range []int{ptErase, ptFormat, ptDelete, ptLetter, ptSetUp} {
				why := ptBlock(f, d, p, do)
				if t.Logf("%s: Windows %t, page file %t, %s: %s", p.Letter, p.Letter == f.Letter, p.PageFile, ptNames[do], why); why == "" {
					t.Error("it is offered")
				}
			}
			if d.Block == "" {
				t.Errorf("%s can be chosen as the new drive", p.Letter)
			}
		}
	}
	if system != 1 || page != 1 {
		t.Errorf("%d Windows and %d page file partitions", system, page)
	}
}

// ptBlocksOf gives what the drawing of a drive calls free.
func ptBlocksOf(d mvDisk) (free []mvBlock) {
	for _, b := range mvLayoutOf(d, "").blocks {
		if b.kind == "free" {
			free = append(free, b)
		}
	}
	return free
}

// ptLab makes one change on the test's own virtual disk as the window does,
// and reads the drives again.
type ptLab struct {
	t    *testing.T
	m    *mvWindows
	disk int
	f    mvFacts
}

func (l *ptLab) read() mvDisk {
	l.t.Helper()
	f, err := l.m.Read()
	if err != nil {
		l.t.Fatal(err)
	}
	l.f = f
	d := f.disk(l.disk)
	if d == nil || d.Bus != "File Backed Virtual" || d.inUse() {
		l.t.Fatalf("not the test's virtual disk: %+v", d)
	}
	return *d
}

func (l *ptLab) try(c ptChange) ptStatus {
	l.t.Helper()
	if c.Disk.Number != l.disk || c.Disk.Bus != "File Backed Virtual" {
		l.t.Fatal("only the test's virtual disk may be changed")
	}
	start := time.Now()
	if err := l.m.Part(c); err != nil {
		l.t.Fatal(err)
	}
	for l.m.PartStatus().Running {
		time.Sleep(50 * time.Millisecond)
	}
	st := l.m.PartStatus()
	l.t.Logf("%s in %.1f s: %s%s", ptNames[c.Do], time.Since(start).Seconds(), st.Done, st.Error)
	return st
}

func (l *ptLab) do(c ptChange) mvDisk {
	l.t.Helper()
	if st := l.try(c); st.Error != "" || st.Done == "" {
		l.t.Fatalf("%s: %+v", ptNames[c.Do], st)
	}
	return l.read()
}

// ptData gives the data partitions, without Windows' own reserved one.
func ptData(d mvDisk) (out []mvPart) {
	for _, p := range d.Parts {
		if p.Kind == "data" {
			out = append(out, p)
		}
	}
	return out
}

// TestMovePartitionToolsForReal uses every tool on an empty virtual disk.
func TestMovePartitionToolsForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_PART") != "all" {
		t.Skip("only on a throwaway machine")
	}
	l := &ptLab{t: t, m: mvLabApp(t), disk: mvLabNumber(t, "DRIVE_TOOLKIT_TARGET")}
	d := l.read()
	if !d.empty() {
		t.Fatalf("not empty: %+v", d)
	}
	d = l.do(ptChange{Do: ptSetUp, Disk: d})
	if d.Style != "GPT" || len(ptFree(d)) != 1 {
		t.Fatalf("%+v %+v", d, ptFree(d))
	}
	letters := ptLetters(l.f, nil)
	one, two, other := letters[len(letters)-1], letters[len(letters)-2], letters[len(letters)-3]
	d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: 1500 * growMiB, Letter: one, Label: "First one", FS: ptNTFS})
	d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: ptFree(d)[0].Bytes, Letter: two, Label: "Two", FS: ptExFAT})
	p := ptData(d)
	if len(p) != 2 || p[0].Letter != one || p[0].Label != "First one" || p[0].FS != ptNTFS || p[0].Bytes != 1500*growMiB || p[1].FS != ptExFAT || p[1].Letter != two || len(ptFree(d)) != 0 {
		t.Fatalf("%+v free %+v", p, ptFree(d))
	}
	big := bytes.Repeat([]byte("Drive Toolkit "), 5<<20/14)
	name := func(root string, i int) string { return fmt.Sprintf(`%s:\file%d.bin`, root, i) }
	for i := 0; i < 60; i++ {
		if err := os.WriteFile(name(one, i), append(big[:len(big):len(big)], byte(i)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 60; i++ {
		if i%3 != 0 {
			_ = os.Remove(name(one, i))
		}
	}
	same := func(root string) {
		t.Helper()
		for i := 0; i < 60; i += 3 {
			raw, err := os.ReadFile(name(root, i))
			if err != nil || !bytes.Equal(raw, append(big[:len(big):len(big)], byte(i))) {
				t.Fatalf("file %d changed: %v", i, err)
			}
		}
	}

	d = l.read()
	shrink := ptChange{Do: ptShrink, Disk: d, Part: ptData(d)[0]}
	limits, err := l.m.Limits(shrink)
	if err != nil || limits.Least <= 0 || limits.Least >= shrink.Part.Bytes {
		t.Fatalf("%+v %v", limits, err)
	}
	t.Logf("can shrink to %d MB", limits.Least/growMiB)
	if shrink.Bytes = 1000 * growMiB; limits.Least > shrink.Bytes {
		shrink.Bytes = mvRoundUp(limits.Least)
	}
	d = l.do(shrink)
	if p := ptData(d)[0]; p.Bytes != shrink.Bytes || len(ptFree(d)) != 1 {
		t.Fatalf("%+v %+v", p, ptFree(d))
	}
	same(one)
	// The same review a second time: the partition has changed since.
	if st := l.try(shrink); st.Error == "" {
		t.Fatal("an outdated review was carried out")
	}

	d = l.do(ptChange{Do: ptRename, Disk: d, Part: ptData(d)[0], Label: "Größe 1"})
	d = l.do(ptChange{Do: ptLetter, Disk: d, Part: ptData(d)[0], Letter: other})
	if p := ptData(d)[0]; p.Label != "Größe 1" || p.Letter != other {
		t.Fatalf("%+v", p)
	}
	same(other)
	d = l.do(ptChange{Do: ptLetter, Disk: d, Part: ptData(d)[0]})
	if p := ptData(d)[0]; p.Letter != "" || p.Volume == "" {
		t.Fatalf("%+v", p)
	}
	d = l.do(ptChange{Do: ptLetter, Disk: d, Part: ptData(d)[0], Letter: one})
	same(one)
	if st := l.try(ptChange{Do: ptLetter, Disk: d, Part: ptData(d)[0], Letter: "C"}); st.Error == "" {
		t.Fatal("took a letter in use")
	}
	for _, do := range []int{ptCheck, ptRepair} {
		d = l.do(ptChange{Do: do, Disk: d, Part: ptData(d)[0]})
		if st := l.m.PartStatus(); st.Found {
			t.Fatal(st.Done)
		}
	}
	same(one)

	// The second one is formatted as NTFS, and one more comes and goes.
	d = l.do(ptChange{Do: ptFormat, Disk: d, Part: ptData(d)[1], FS: ptNTFS})
	if p := ptData(d)[1]; p.FS != ptNTFS || p.Label != "" || p.Letter != two {
		t.Fatalf("%+v", p)
	}
	d = l.do(ptChange{Do: ptCreate, Disk: d, Part: ptFree(d)[0], Bytes: 100 * growMiB, FS: ptNTFS, Label: "Short"})
	if p := ptData(d); len(p) != 3 || p[1].Label != "Short" || p[1].Letter != "" {
		t.Fatalf("%+v", p)
	}
	d = l.do(ptChange{Do: ptDelete, Disk: d, Part: ptData(d)[1]})
	if len(ptData(d)) != 2 {
		t.Fatalf("%+v", d.Parts)
	}
	same(one)

	// The rules for the drive Windows runs from; nothing is started here.
	source, system := l.f.source()
	for _, do := range []int{ptMove, ptLetter, ptRepair, ptFormat, ptDelete, ptErase} {
		if why := ptBlock(l.f, *source, *system, do); why == "" {
			t.Errorf("%s is offered for Windows' own drive", ptNames[do])
		}
	}

	d = l.do(ptChange{Do: ptErase, Disk: l.read()})
	if d.Style != "GPT" || len(ptData(d)) != 0 || len(ptFree(d)) != 1 {
		t.Fatalf("%+v", d)
	}
}

// TestMovePartitionShrinkForReal shrinks the test's virtual disk as far as it
// goes; the script around it ends this program halfway.
func TestMovePartitionShrinkForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_PART") != "shrink" {
		t.Skip("only on a throwaway machine")
	}
	l := &ptLab{t: t, m: mvLabApp(t), disk: mvLabNumber(t, "DRIVE_TOOLKIT_TARGET")}
	d := l.read()
	c := ptChange{Do: ptShrink, Disk: d, Part: ptData(d)[0]}
	limits, err := l.m.Limits(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Bytes = mvRoundUp(limits.Least)
	t.Logf("from %d to %d MB", c.Part.Bytes/growMiB, c.Bytes/growMiB)
	if err := os.WriteFile(os.Getenv("DRIVE_TOOLKIT_SIGN"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if st := l.try(c); st.Error != "" {
		t.Fatal(st.Error)
	}
}
