//go:build drivetoolkit

package main

import (
	"errors"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

// ptTestFacts adds what people plug in: a drive from a Mac, an empty one and
// one with an old partition table.
func ptTestFacts() mvFacts {
	f := mvTestFacts()
	f.Disks[0].Parts[0].Needed, f.Disks[0].Parts[2].Needed = true, true
	f.Disks[0].Parts[4].GUID = "files"
	f.Disks[1].Parts[0].GUID = "backup"
	f.Disks = append(f.Disks,
		mvDisk{Number: 6, Name: "Example 4 TB", Bus: "USB", Bytes: 4_000_787_030_016, Sector: 512, Style: "GPT", Health: "Healthy", Parts: []mvPart{
			{Number: 1, Kind: "start", Offset: 20480, Bytes: 200 * growMiB, FS: "FAT32", GUID: "s"},
			{Number: 2, Kind: "other", About: "Mac (APFS)", Offset: 20480 + 200*growMiB, Bytes: 3725 * growGiB, GUID: "mac"}}},
		mvDisk{Number: 7, Name: "Example new drive", Bus: "USB", Bytes: 1000 * growGiB, Sector: 512, Style: "RAW", Health: "Healthy"})
	return f
}

func ptOn(f mvFacts, disk int, n int) (mvDisk, mvPart) {
	d := f.disk(disk)
	return *d, d.Parts[n-1]
}

func TestMovePartitionProtects(t *testing.T) {
	f := ptTestFacts()
	may := func(disk, part int, want ...int) {
		t.Helper()
		d, p := ptOn(f, disk, part)
		for do := ptExtend; do < ptCount; do++ {
			if do == ptCreate || do == ptSetUp || do == ptErase || do == ptMove {
				continue
			}
			ok := false
			for _, w := range want {
				ok = ok || w == do
			}
			if why := ptBlock(f, d, p, do); ok != (why == "") {
				t.Errorf("disk %d partition %d, %s: %q", disk, part, ptNames[do], why)
			}
		}
	}
	may(0, 1)
	may(0, 2)
	may(0, 3, ptExtend, ptShrink, ptRename, ptCheck)
	may(0, 4)
	may(0, 5, ptExtend, ptShrink, ptRename, ptLetter, ptCheck, ptRepair, ptFormat, ptDelete)
	may(0, 6)
	may(6, 1, ptDelete)
	may(6, 2, ptDelete)

	erase := func(want bool, disk int) {
		t.Helper()
		if why := ptBlock(f, *f.disk(disk), mvPart{}, ptErase); want != (why == "") {
			t.Errorf("erase disk %d: %q", disk, why)
		}
	}
	erase(false, 0)
	erase(true, 6)
	f.disk(2).Parts[0].PageFile = true
	erase(false, 2)
	may(2, 1, ptExtend, ptShrink, ptRename, ptCheck, ptRepair)
	f.disk(2).Parts[0].PageFile = false
	f.disk(2).Parts[0].BitLocker = true
	may(2, 1, ptExtend, ptShrink, ptRename, ptLetter, ptCheck, ptRepair, ptDelete)

	for name, change := range map[string]func(*mvDisk){
		"offline": func(d *mvDisk) { d.Offline = true }, "read-only": func(d *mvDisk) { d.ReadOnly = true },
		"dynamic": func(d *mvDisk) { d.Style = "Dynamic" }, "cluster": func(d *mvDisk) { d.Clustered = true }, "pool": func(d *mvDisk) { d.Bus = "Spaces" },
	} {
		f := ptTestFacts()
		change(f.disk(6))
		for do := 0; do < ptCount; do++ {
			d, p := ptOn(f, 6, 2)
			if ptBlock(f, d, p, do) == "" {
				t.Errorf("%s drive: %s", name, ptNames[do])
			}
		}
	}
}

func TestMovePartitionFreeRoom(t *testing.T) {
	d := mvDisk{Style: "GPT", Sector: 512, Bytes: 100*growGiB + 5, Parts: []mvPart{
		{Offset: 17 * growMiB, Bytes: 10 * growGiB}, {Offset: 40*growGiB + 1, Bytes: growGiB}}}
	free := ptFree(d)
	if len(free) != 2 || free[0].Offset != 10*growGiB+17*growMiB || free[0].Offset+free[0].Bytes != 40*growGiB {
		t.Fatalf("%+v", free)
	}
	if free[1].Offset != 41*growGiB+growMiB || free[1].Offset+free[1].Bytes != 100*growGiB-growMiB {
		t.Fatalf("%+v", free[1])
	}
	if len(ptFree(mvDisk{Style: "RAW", Bytes: growGiB})) != 0 {
		t.Fatal("a drive without a partition table has no usable room")
	}
	if free = ptFree(mvDisk{Style: "MBR", Sector: 512, Bytes: 4000 * growGiB}); len(free) != 1 || free[0].Offset+free[0].Bytes != 2048*growGiB {
		t.Fatalf("%+v", free)
	}
}

func TestMovePartitionChecksTheReviewedDrive(t *testing.T) {
	good := func() (mvFacts, ptChange) {
		f := ptTestFacts()
		d, p := ptOn(f, 2, 1)
		return f, ptChange{Do: ptShrink, Disk: d, Part: p, Letter: "E", Bytes: 500 * growGiB}
	}
	f, c := good()
	if err := ptChecked(f, c); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*mvFacts, *ptChange){
		"gone":           func(f *mvFacts, c *ptChange) { f.Disks = f.Disks[:1] },
		"other drive":    func(f *mvFacts, c *ptChange) { f.disk(2).UniqueID = "x" },
		"other layout":   func(f *mvFacts, c *ptChange) { f.disk(2).Parts[0].GUID = "x" },
		"below the data": func(f *mvFacts, c *ptChange) { c.Bytes = 100 * growGiB },
		"not smaller":    func(f *mvFacts, c *ptChange) { c.Bytes = 900 * growGiB },
		"odd size":       func(f *mvFacts, c *ptChange) { c.Bytes++ },
		"extend":         func(f *mvFacts, c *ptChange) { c.Do = ptExtend },
		"format as FAT":  func(f *mvFacts, c *ptChange) { c.Do, c.FS = ptFormat, "FAT32" },
		"long name":      func(f *mvFacts, c *ptChange) { c.Do, c.FS, c.Label = ptFormat, ptExFAT, "123456789012" },
		"used letter":    func(f *mvFacts, c *ptChange) { c.Do, c.Letter = ptLetter, "D" },
		"Windows' own":   func(f *mvFacts, c *ptChange) { c.Do, c.Disk = ptDelete, *f.disk(0); c.Part = c.Disk.Parts[2] },
		"erase Windows":  func(f *mvFacts, c *ptChange) { c.Do, c.Disk = ptErase, *f.disk(0) },
	} {
		f, c := good()
		change(&f, &c)
		if ptChecked(f, c) == nil {
			t.Errorf("%s was let through", name)
		}
	}
	free := ptFree(*f.disk(2))[0]
	c = ptChange{Do: ptCreate, Disk: *f.disk(2), Part: free, Bytes: free.Bytes, Letter: "G", FS: ptNTFS, Label: "New"}
	if err := ptChecked(f, c); err != nil {
		t.Fatal(err)
	}
	after := ptAfter(c)
	if len(after.Parts) != 2 || after.Parts[1].Letter != "G" || len(ptFree(after)) != 0 {
		t.Fatalf("%+v", after.Parts)
	}
	if c.Bytes += growMiB; ptChecked(f, c) == nil {
		t.Fatal("larger than the free room")
	}
}

func TestMovePartitionNames(t *testing.T) {
	for fs, name := range map[string]string{ptNTFS: strings.Repeat("a", 32), ptExFAT: "12345678901"} {
		if ptLabel(fs, name) != "" || ptLabel(fs, name+"b") == "" || ptLabel(fs, `a\b`) == "" || ptLabel(fs, "") != "" {
			t.Error(fs)
		}
	}
}

// pick picks what lies at one place of a drive, as a click on the drawing does.
func (m *mvUITest) pick(disk int, at int64) {
	m.t.Helper()
	m.s.part.disk, m.s.part.at = disk, at
	m.s.render()
}

func (m *mvUITest) fill(f *ui.TextField, text string) {
	f.SetValue(text)
	f.OnChange(text)
}

func TestMoveWindowPartitions(t *testing.T) {
	f := ptTestFacts()
	e := &mvFakeEngine{facts: f, limits: ptLimits{Least: 130 * growGiB}}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabParts)
	m.shows("Click a partition or free room", "Example 4 TB", "not set up yet")
	m.pick(0, 401*growGiB)
	m.shows("Recovery partition", "It is protected")

	// A drive from a Mac: everything on it may go.
	m.pick(6, f.disk(6).Parts[1].Offset)
	m.shows("Mac (APFS) partition")
	m.shot("8-mac")
	m.press("Erase the whole drive…")
	m.shows("Everything on this drive is lost for good", "Mac (APFS)")
	if !m.button("Erase the drive").Disabled {
		t.Fatal("erases without the tick")
	}
	m.shot("8-erase")
	m.s.part.agreed = true
	m.s.render()
	m.press("Erase the drive")
	if e.change == nil || e.change.Do != ptErase || e.change.Disk.Number != 6 {
		t.Fatalf("%+v", e.change)
	}
	m.shows("Erase the whole drive: Example 4 TB", "Do not turn the computer off")
	e.finish(ptStatus{Do: ptErase, Done: "Example 4 TB is empty. Now make a partition on it."})
	m.until("the end", func() bool { return !m.s.part.st.Running && !m.s.reading })
	m.shows("Example 4 TB is empty")

	// A new partition.
	free := ptFree(*f.disk(2))[0]
	m.pick(2, free.Offset)
	m.shows("Free room")
	m.press("New partition…")
	m.fill(m.s.part.size, "0")
	m.shows("Type a number from 0.1")
	m.fill(m.s.part.size, "200")
	m.fill(m.s.part.name, "Photos")
	m.shot("8-new")
	m.press("Create")
	if c := e.change; c.Do != ptCreate || c.Bytes != 200*growGiB || c.Label != "Photos" || c.FS != ptNTFS || c.Letter != "G" {
		t.Fatalf("%+v", c)
	}
	e.finish(ptStatus{Do: ptCreate, Error: "Windows said no"})
	m.until("the failure", func() bool { return !m.s.part.st.Running && !m.s.reading })
	m.shows("Windows said no")

	// Shrinking asks Windows first.
	m.pick(2, growMiB)
	m.press("Shrink…")
	m.until("the limits", func() bool { return !m.s.part.asking })
	m.shows("Windows can make it as small as 130")
	m.shot("8-shrink")
	m.fill(m.s.part.size, "129")
	if !m.button("Shrink E:").Disabled {
		t.Fatal("smaller than Windows can")
	}
	m.fill(m.s.part.size, "130")
	m.press("Shrink E:")
	if e.change.Do != ptShrink || e.change.Bytes != 130*growGiB {
		t.Fatalf("%+v", e.change)
	}
	e.finish(ptStatus{Do: ptShrink, Done: "ok"})
	m.until("the end", func() bool { return !m.s.part.st.Running && !m.s.reading })
	e.limErr = errors.New("Access was refused")
	m.press("Shrink…")
	m.until("the refusal", func() bool { return !m.s.part.asking })
	m.shows("Access was refused")
	m.press("Back")

	// Deleting names the drive and the partition, and needs the tick.
	m.press("Delete…")
	m.shows("120 GB of files are lost for good")
	if !m.button("Delete").Disabled {
		t.Fatal("deletes without the tick")
	}
	m.shot("8-delete")
	m.press("Back")
	m.press("Drive letter…")
	m.shows("will not find it anymore")
	if !m.button("Change").Disabled {
		t.Fatal("nothing was changed yet")
	}
	m.press("Back")
	m.press("Check for errors")
	if e.change.Do != ptCheck || !m.s.busy() {
		t.Fatalf("%+v", e.change)
	}
	e.finish(ptStatus{Do: ptCheck, Done: "Windows found errors on E:.", Found: true})
	m.until("the verdict", func() bool { return !m.s.part.st.Running && !m.s.reading })
	m.press("Repair…")
	m.shows("Close everything that uses it")
	m.press("Repair E:")
	if e.change.Do != ptRepair {
		t.Fatalf("%+v", e.change)
	}
	e.finish(ptStatus{})
	m.until("the end", func() bool { return !m.s.part.st.Running && !m.s.reading })
	m.pick(7, growMiB)
	m.shows("Empty drive", "Set up this drive…")
}

func (e *mvFakeEngine) finish(st ptStatus) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.part = st
}
