//go:build drivetoolkit

package main

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	ui "serverinventory/src/app/nativeui"
)

func hpExampleLog(change func([]byte)) []byte {
	log := make([]byte, 512)
	binary.LittleEndian.PutUint16(log[1:], 273+41)
	log[3], log[4], log[5] = 100, 10, 3
	binary.LittleEndian.PutUint64(log[32:], 40_000_000)
	binary.LittleEndian.PutUint64(log[48:], 85_000_000)
	binary.LittleEndian.PutUint64(log[112:], 812)
	binary.LittleEndian.PutUint64(log[128:], 9400)
	if change != nil {
		change(log)
	}
	return log
}

func hpExampleSMART(values map[byte][2]uint64) []byte {
	data := make([]byte, 512)
	at := 2
	for id, v := range values {
		data[at], data[at+3] = id, byte(v[0])
		var raw [8]byte
		binary.LittleEndian.PutUint64(raw[:], v[1])
		copy(data[at+5:at+11], raw[:6])
		at += 12
	}
	return data
}

func TestMoveReadsTheHealthOfNVMeDrives(t *testing.T) {
	h, ok := hpNVMe(hpExampleLog(nil))
	if !ok || h.Level != hpGood || h.Used != 3 || h.Celsius != 41 || h.Hours != 9400 || h.Starts != 812 || h.Errors != 0 {
		t.Fatalf("%v %+v", ok, h)
	}
	if h.Written != 85_000_000*512_000 || h.Read != 40_000_000*512_000 {
		t.Fatalf("written %d, read %d", h.Written, h.Read)
	}
	for name, c := range map[string]struct {
		change func([]byte)
		level  int
		why    string
	}{
		"read-only":   {func(b []byte) { b[0] = 1 << 3 }, hpBad, "no longer accepts new data"},
		"reserve":     {func(b []byte) { b[0] = 1 }, hpBad, "reserve"},
		"unreliable":  {func(b []byte) { b[0] = 1 << 2 }, hpBad, "no longer reliable"},
		"hot":         {func(b []byte) { b[0] = 1 << 1 }, hpWatch, "very hot"},
		"worn":        {func(b []byte) { b[5] = 93 }, hpWatch, "93%"},
		"over":        {func(b []byte) { b[5] = 140 }, hpWatch, "more than it was made for"},
		"one error":   {func(b []byte) { b[160] = 1 }, hpWatch, "Once the drive"},
		"many errors": {func(b []byte) { b[161] = 8 }, hpWatch, "2,048 times"},
	} {
		h, ok := hpNVMe(hpExampleLog(c.change))
		if !ok || h.Level != c.level || !strings.Contains(strings.Join(h.Why, " "), c.why) {
			t.Errorf("%s: %+v", name, h)
		}
	}
	h, _ = hpNVMe(hpExampleLog(func(b []byte) { b[0], b[5] = 1<<3, 100 }))
	if !strings.Contains(h.Why[0], "no longer accepts") || len(h.Why) != 2 {
		t.Fatalf("the worst does not come first: %q", h.Why)
	}
	for _, empty := range [][]byte{nil, make([]byte, 100), make([]byte, 512)} {
		if h, ok := hpNVMe(empty); ok {
			t.Fatalf("an empty answer counts as a report: %+v", h)
		}
	}
}

func TestMoveReadsTheHealthOfSATADrives(t *testing.T) {
	ssd := map[byte][2]uint64{5: {100, 0}, 9: {95, 21000}, 12: {99, 1500}, 177: {88, 240}, 187: {100, 0}, 190: {66, 34}}
	h, ok := hpSATA(hpExampleSMART(ssd), false)
	if !ok || h.Level != hpGood || h.Used != 12 || h.Celsius != 34 || h.Hours != 21000 || h.Errors != 0 {
		t.Fatalf("%v %+v", ok, h)
	}
	// A hard disk: lowest and highest temperature are packed above today's.
	disk := map[byte][2]uint64{3: {97, 0}, 5: {100, 16}, 9: {60, 35000 | 7<<40}, 194: {36, 36 | 19<<16 | 51<<32}, 197: {100, 0}, 198: {100, 0}, 202: {100, 0}}
	h, _ = hpSATA(hpExampleSMART(disk), false)
	if h.Level != hpWatch || h.Used != hpNone || h.Celsius != 36 || h.Hours != 35000 || !strings.Contains(h.Why[0], "16 places") {
		t.Fatalf("%+v", h)
	}
	disk[197] = [2]uint64{100, 1}
	if h, _ = hpSATA(hpExampleSMART(disk), false); h.Level != hpBad || !strings.HasPrefix(h.Why[0], "1 place on the drive cannot") {
		t.Fatalf("%+v", h)
	}
	if h, ok = hpSATA(nil, true); !ok || h.Level != hpBad {
		t.Fatalf("the drive's own warning is lost: %+v", h)
	}
	if h, ok = hpSATA(make([]byte, 512), false); ok {
		t.Fatalf("no data counts as a report: %+v", h)
	}
	h = hpEmpty()
	if hpWindows(&h, "Healthy"); h.Level != hpUnknown {
		t.Fatal("Windows' word alone became a report")
	}
	if hpWindows(&h, "Unhealthy"); h.Level != hpBad {
		t.Fatal("Windows' warning is lost")
	}
}

func hpExampleFacts() mvFacts {
	f := mvTestFacts()
	for i := range f.Disks {
		check, _ := hpNVMe(hpExampleLog(func(b []byte) { b[5] = byte(4 + 3*i) }))
		f.Disks[i].Check = &check
	}
	return f
}

func TestMoveWindowDriveHealth(t *testing.T) {
	f := hpExampleFacts()
	last := len(f.Disks) - 1
	none := hpEmpty()
	f.Disks[last].Check = &none
	m := mvUI(t, &mvFakeEngine{facts: f})
	m.until("the drive list", func() bool { return m.s.facts != nil })
	if strings.Contains(m.text(), "failing") {
		t.Fatal("a warning about good drives")
	}
	m.s.tabs.Pick(3)
	m.shows("Good", "41 °C / 105 °F", "No report", "39.6 TB")
	m.shot("8-health")
	warm, _ := hpNVMe(hpExampleLog(func(b []byte) { b[5] = 94 }))
	source, _ := m.s.facts.source()
	bad, _ := hpNVMe(hpExampleLog(func(b []byte) { b[0] = 1 << 2; b[160] = 7 }))
	source.Check = &bad
	for i := range m.s.facts.Disks {
		if d := &m.s.facts.Disks[i]; d.Block == "" {
			d.Check = &warm
			m.s.chosen = d.Number
		}
	}
	m.s.render()
	m.shows("Failing", "Needs watching")
	m.shot("8-health-bad")
	m.s.tabs.Pick(0)
	m.shows("is failing.", "First save the files", "needs watching. 94%")
	m.press("Review")
	m.shows("is failing.", "needs watching. 94%")
	m.shot("8-health-review")
	if m.s.agreed = true; !m.button("Erase and copy").Disabled {
		t.Fatal("no tick needed")
	}
}

func spExample() *spItem {
	dir := func(name string, kids ...*spItem) *spItem {
		d := &spItem{Name: name, Dir: true, Kids: kids}
		for _, k := range kids {
			k.Up = d
		}
		return d
	}
	file := func(name string, mb int64) *spItem { return &spItem{Name: name, Bytes: mb * growMiB, Files: 1} }
	tiny := func(n, mb int64) *spItem { return &spItem{Rest: true, Files: n, Bytes: mb * growMiB} }
	root := dir(`C:\`,
		dir("Users", dir("Alex", dir("Videos", file("Holiday 2025.mp4", 48210), file("Garden.mp4", 9120)), dir("Downloads", file("setup.iso", 5800), file("photos.zip", 14100)), dir("AppData", dir("Local", tiny(210000, 38000)))),
			dir("Public", tiny(20, 1))),
		dir("Windows", dir("WinSxS", tiny(90000, 9800)), dir("System32", tiny(16000, 7400), file("large.dll", 160)), dir("Installer", tiny(300, 11200)), dir("Temp", tiny(900, 3100))),
		dir("Program Files", dir("Example Studio", tiny(18000, 42000)), dir("Example Office", tiny(9000, 5200))),
		dir("Program Files (x86)", dir("Games", file("world.pak", 61000), file("sound.pak", 22000), tiny(400, 900))),
		dir("Example Data", file("archive.vhdx", 92000)),
		dir("Locked"),
		file("hiberfil.sys", 13000), file("pagefile.sys", 9700))
	root.Kids[5].Shut = true
	return root
}

func TestMoveSpaceAddsUp(t *testing.T) {
	root := spExample()
	spFinish(root, 454*growGiB)
	if root.Bytes != 454*growGiB {
		t.Fatalf("the drive's sizes do not add up: %d", root.Bytes)
	}
	var check func(*spItem)
	check = func(i *spItem) {
		sum, files := int64(0), int64(0)
		for n, k := range i.Kids {
			if n > 0 && i.Kids[n-1].Bytes < k.Bytes {
				t.Fatalf("%s: not the largest first", i.Name)
			}
			if k.Up != i {
				t.Fatalf("%s lost its folder", k.Name)
			}
			sum, files = sum+k.Bytes, files+k.Files
			check(k)
		}
		if len(i.Kids) > 0 && (sum != i.Bytes || files != i.Files) {
			t.Fatalf("%s: %d of %d bytes, %d of %d files", i.Name, sum, i.Bytes, files, i.Files)
		}
	}
	check(root)
	last := root.Kids[len(root.Kids)-1]
	if !last.Shut || last.Name != "Locked" {
		t.Fatalf("a folder Windows kept shut is not shown: %+v", last)
	}
	small := &spItem{Name: `D:\`, Dir: true, Kids: []*spItem{{Name: "a", Dir: true, Kids: []*spItem{{Rest: true, Bytes: 5, Files: 2}}}}}
	small.sum()
	if small.Bytes != 5 || small.Files != 2 || len(small.Kids) != 1 || !small.Kids[0].Rest {
		t.Fatalf("a tiny folder is not counted with the small files: %+v", small)
	}
}

func TestMoveSpaceMapFillsItsArea(t *testing.T) {
	r := ui.Rect{X: 10, Y: 20, W: 900, H: 270}
	for _, sizes := range [][]float64{{5}, {6, 6, 4, 3, 2, 2, 1}, {1000, 1, 1, 0, 0}, {3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3}} {
		sum, area := 0.0, 0.0
		for _, s := range sizes {
			sum += s
		}
		boxes := spMap(sizes, r)
		for i, b := range boxes {
			want := sizes[i] / sum * r.W * r.H
			if math.Abs(b.W*b.H-want) > 0.01 {
				t.Fatalf("%v: %d gets %f, not %f", sizes, i, b.W*b.H, want)
			}
			if want == 0 {
				continue
			}
			if b.X < r.X-0.01 || b.Y < r.Y-0.01 || b.Right() > r.Right()+0.01 || b.Bottom() > r.Bottom()+0.01 {
				t.Fatalf("%v: %d lies outside: %+v", sizes, i, b)
			}
			for _, o := range boxes[:i] {
				if w, h := math.Min(b.Right(), o.Right())-math.Max(b.X, o.X), math.Min(b.Bottom(), o.Bottom())-math.Max(b.Y, o.Y); w > 0.01 && h > 0.01 {
					t.Fatalf("%v: two overlap", sizes)
				}
			}
			area += b.W * b.H
		}
		if math.Abs(area-r.W*r.H) > 0.1 {
			t.Fatalf("%v: fills %f", sizes, area)
		}
	}
	if len(spMap(nil, r)) != 0 {
		t.Fatal("boxes for nothing")
	}
}

func (m *mvUITest) link(name string) {
	m.t.Helper()
	var found *ui.LinkButton
	mvWalk(m.s, func(w ui.Widget) {
		if b, ok := w.(*ui.LinkButton); ok && b.Text == name && found == nil {
			found = b
		}
	})
	if found == nil {
		m.t.Fatalf("no link %q in:\n%s", name, m.text())
	}
	found.OnClick()
}

func TestMoveWindowSpace(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(4)
	m.until("the scan", func() bool { return m.s.space.scan.Files > 0 })
	m.shows("Looking through C:", "412,034 files so far")
	m.shot("9-space-reading")
	root := spExample()
	spFinish(root, 454*growGiB)
	e.with(func() {
		e.scan = spScan{Letter: "C", Root: root, Bytes: root.Bytes, Files: root.Files, Used: root.Bytes}
	})
	m.until("the map", func() bool { return m.s.space.at != nil })
	m.shows("454 GB in", "hiberfil.sys", "Kept by Windows, not in any folder", "could not be opened")
	m.shot("9-space")
	var tree *spTree
	mvWalk(m.s, func(w ui.Widget) {
		if v, ok := w.(*spTree); ok {
			tree = v
		}
	})
	if box := tree.boxes[0]; !tree.items[0].Dir || !tree.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Pos: ui.Point{X: box.X + 9, Y: box.Y + 9}}) || m.s.space.at != tree.items[0] {
		t.Fatal("a click on the map did not open the folder")
	}
	m.link("C: Windows")
	m.link("Users")
	m.link("Alex")
	m.link("Videos")
	m.shows("Holiday 2025.mp4")
	m.link("Show in Explorer")
	if e.shown != strings.Join([]string{`C:\`, "Users", "Alex", "Videos", "Holiday 2025.mp4"}, "/") && e.shown != `C:\Users\Alex\Videos\Holiday 2025.mp4` {
		t.Fatalf("shows %q", e.shown)
	}
	var parts *ui.SegSwitch
	mvWalk(m.s, func(w ui.Widget) {
		if v, ok := w.(*ui.SegSwitch); ok && v != m.s.tabs {
			parts = v
		}
	})
	parts.Pick(1)
	m.shows("Finding out how much")
	e.with(func() {
		for i, mb := range []int64{6200, 21400, 1900, 3300, 0, 0, 2100, 0, 0, 12, 0, 640, 90} {
			e.clean.Items[i].State, e.clean.Items[i].Bytes = spSized, mb*growMiB
		}
		e.clean.Items[13].State = spSizing
	})
	m.until("the sizes", func() bool { return strings.Contains(m.text(), "Older versions of drivers") })
	e.with(func() {
		e.clean.Running = false
		e.clean.Items[13].State, e.clean.Items[14].State = spSized, spSized
	})
	m.until("all sizes", func() bool { return !m.s.space.clean.Running })
	m.shows("no longer go back to that version", "Nothing is ticked")
	if !m.button("Clean up").Disabled {
		t.Fatal("something can be removed without a tick")
	}
	if m.s.cleanNow(); e.cleaned != nil {
		t.Fatal("cleaned without a tick")
	}
	ticks := 0
	mvWalk(m.s, func(w ui.Widget) {
		if b, ok := w.(*ui.Checkbox); ok {
			if b.Checked {
				t.Fatalf("%s is ticked in advance", b.Text)
			}
			if ticks++; b.Text == "Old Windows updates" || b.Text == "Temporary files" {
				b.Checked = true
				b.OnChange(true)
			}
		}
	})
	if ticks != 8 {
		t.Fatalf("%d choices, not the 8 with something in them", ticks)
	}
	m.shows("Frees about 7.9 GB")
	m.shot("9-clean")
	m.press("Clean up")
	if strings.Join(e.cleaned, "|") != "Update Cleanup|Temporary Files" {
		t.Fatalf("removes %q", e.cleaned)
	}
	if !m.s.busy() || mvInstallBlock(e, "") == nil || m.s.mayClose("") {
		t.Fatal("an update or closing can interrupt the clean-up")
	}
	m.s.shell.asking.Close()
	e.with(func() {
		c := &e.clean
		c.Running, c.Cleaning, c.Done, c.Freed, c.Free = false, false, true, 8*growGiB, 30*growGiB
		c.Items[0].State, c.Items[2].State = spCleaned, spCleaned
	})
	m.until("the end", func() bool { return !m.s.busy() })
	m.shows("C: has 8.0 GB more free space, 30 GB in all", "Cleaned", "Nothing is ticked")
	m.shot("9-cleaned")
}
