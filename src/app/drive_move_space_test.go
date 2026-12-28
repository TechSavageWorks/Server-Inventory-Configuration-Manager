//go:build drivetoolkit

package main

import (
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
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
	if got := hpLine(h); got != "errors of its own 0, temperature 41 °C, life used 3%, hours on 9,400, starts 812" {
		t.Error(got)
	}
	bad, _ := hpNVMe(hpExampleLog(func(b []byte) { b[160] = 2 }))
	if got := hpLine(bad); !strings.Contains(got, "errors of its own 2,") || !strings.HasSuffix(got, "812. 2 times the drive could not read or write data correctly") {
		t.Error(got)
	}
	if got := hpLine(hpEmpty()); got != "no report" {
		t.Error(got)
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
	m.s.tabs.Pick(mvTabHealth)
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

// spExample is a drive with believable files. Every path is a file and its
// size in MB; n more small ones share a folder's size.
func spExample() *spIndex { return spExampleOf(false) }

// spExampleOf can have a folder that Windows keeps closed.
func spExampleOf(closed bool) *spIndex {
	x := newSpIndex(`C:\`)
	folders := map[string]int32{"": x.root}
	var dir func(path string) int32
	dir = func(path string) int32 {
		if id, ok := folders[path]; ok {
			return id
		}
		up, name := "", path
		if i := strings.LastIndex(path, `\`); i >= 0 {
			up, name = path[:i], path[i+1:]
		}
		id := x.add(dir(up), name, spDir, 0, 0)
		folders[path] = id
		return id
	}
	now := time.Now()
	day := func(ago int) uint32 { return uint32(now.Add(-time.Duration(ago) * 24 * time.Hour).Unix()) }
	file := func(path string, mb int64, ago int) {
		i := strings.LastIndex(path, `\`)
		up := ""
		if i > 0 {
			up = path[:i]
		}
		x.add(dir(up), path[i+1:], 0, mb*growMiB, day(ago))
	}
	many := func(folder, name string, n int, mb int64, ago int) {
		// Halving sizes look like a real folder.
		left := mb * growMiB
		for i := 0; i < n; i++ {
			size := left / int64(5)
			if i == n-1 {
				size = left
			}
			left -= size
			x.add(dir(folder), fmt.Sprintf(name, i+1), 0, size, day(ago+i*9))
		}
	}
	file(`Users\Alex\Videos\Holiday 2025.mp4`, 48210, 140)
	file(`Users\Alex\Videos\Garden.mp4`, 9120, 420)
	file(`Users\Alex\Downloads\setup.iso`, 5800, 900)
	file(`Users\Alex\Downloads\photos.zip`, 14100, 2100)
	many(`Users\Alex\Pictures\2024`, "IMG_%04d.jpg", 60, 9800, 300)
	many(`Users\Alex\Pictures\2025`, "IMG_%04d.jpg", 80, 7100, 20)
	many(`Users\Alex\Music`, "Track %02d.flac", 40, 5200, 1000)
	many(`Users\Alex\Documents`, "Report %d.docx", 30, 900, 60)
	many(`Users\Alex\AppData\Local\Example Browser`, "data_%d", 50, 11000, 0)
	many(`Users\Alex\AppData\Local\Example Chat`, "cache%d.bin", 50, 6000, 3)
	many(`Windows\WinSxS\amd64_example`, "part%d.dll", 60, 9800, 200)
	many(`Windows\System32`, "library%d.dll", 90, 7400, 100)
	many(`Windows\Installer`, "%x.msi", 40, 11200, 500)
	many(`Windows\Temp`, "tmp%d.tmp", 30, 3100, 40)
	many(`Program Files\Example Studio`, "module%d.dll", 60, 22000, 250)
	file(`Program Files\Example Studio\library.pak`, 20000, 250)
	many(`Program Files\Example Office`, "office%d.dll", 40, 5200, 80)
	file(`Program Files (x86)\Games\world.pak`, 61000, 800)
	file(`Program Files (x86)\Games\sound.pak`, 22000, 800)
	file(`Example Data\archive.vhdx`, 92000, 1500)
	file(`hiberfil.sys`, 13000, 0)
	file(`pagefile.sys`, 9700, 0)
	if locked := dir("Locked"); closed {
		x.nodes[locked].Flags |= spShut
	}
	x.finish(454 * growGiB)
	return x
}

func TestMoveSpaceAddsUp(t *testing.T) {
	x := spExample()
	if x.nodes[x.root].Bytes != 454*growGiB {
		t.Fatalf("the drive's sizes do not add up: %d", x.nodes[x.root].Bytes)
	}
	seen := 0
	var check func(int32)
	check = func(id int32) {
		seen++
		sum, files, in := int64(0), int32(0), int32(1)
		kids := x.items(id)
		for n, k := range kids {
			if n > 0 && x.nodes[kids[n-1]].Bytes < x.nodes[k].Bytes {
				t.Fatalf("%s: not the largest first", x.path(id))
			}
			if x.nodes[k].Up != id {
				t.Fatalf("%s lost its folder", x.path(k))
			}
			sum, files, in = sum+x.nodes[k].Bytes, files+x.nodes[k].Files, in+x.in[k]
			check(k)
		}
		if len(kids) > 0 && (sum != x.nodes[id].Bytes || files != x.nodes[id].Files) || in != x.in[id] || len(x.under(id)) != int(in)-1 {
			t.Fatalf("%s: %d of %d bytes, %d of %d files", x.path(id), sum, x.nodes[id].Bytes, files, x.nodes[id].Files)
		}
		for _, u := range x.under(id) {
			if !strings.HasPrefix(x.path(u), x.path(id)) {
				t.Fatalf("%s is counted in %s", x.path(u), x.path(id))
			}
		}
		if x.find(x.path(id)) != id {
			t.Fatalf("%s is not found", x.path(id))
		}
	}
	check(x.root)
	if seen != len(x.nodes) {
		t.Fatalf("%d of %d entries are shown", seen, len(x.nodes))
	}
	if x.find(`c:\USERS\alex`) < 0 || x.find(`C:\Users\Nobody`) >= 0 || x.find(`D:\Users`) >= 0 {
		t.Fatal("finds the wrong folders")
	}
	// A file whose folder is gone, and one in a file, land in the first folder.
	x = newSpIndex(`D:\`)
	a := x.add(77, "lost", 0, 5, 9)
	x.add(a, "odd", 0, 7, 3)
	x.finish(0)
	if n := x.nodes[x.root]; n.Bytes != 12 || n.Files != 2 || n.When != 9 || len(x.items(x.root)) != 2 {
		t.Fatalf("%+v", n)
	}
}

func TestMoveSpaceSearchTypesAndAge(t *testing.T) {
	x, now := spExample(), time.Now()
	names := func(f spFilter, at string, most int) string {
		var out []string
		for _, id := range x.search(x.find(at), f, most, now).IDs {
			out = append(out, x.name(id))
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		f    spFilter
		at   string
		most int
		want string
	}{
		{spFilter{}, `C:\`, 3, "archive.vhdx,world.pak,Holiday 2025.mp4"},
		{spFilter{Text: "*.MP4"}, `C:\`, 9, "Holiday 2025.mp4,Garden.mp4"},
		{spFilter{Text: "2025 hol"}, `C:\`, 9, "Holiday 2025.mp4"},
		{spFilter{Text: "games"}, `C:\`, 9, "Games"},
		{spFilter{Kind: spVideo + 1}, `C:\Users\Alex`, 1, "Holiday 2025.mp4"},
		{spFilter{Kind: spVideo + 1}, `C:\Windows`, 9, ""},
		{spFilter{Age: 6}, `C:\Users\Alex\Downloads`, 9, "photos.zip"},
		{spFilter{Text: "garden", Age: 1}, `C:\`, 9, ""},
	} {
		if got := names(c.f, c.at, c.most); got != c.want {
			t.Errorf("%+v in %s: %s, not %s", c.f, c.at, got, c.want)
		}
	}
	if f := x.search(x.root, spFilter{Text: "*.mp4"}, 1, now); f.Files != 2 || f.Bytes != 57330*growMiB {
		t.Fatalf("counts only what it lists: %+v", f)
	}
	if !spNamed([]byte("Überweisung.PDF"), []string{"überw", ".pdf"}) || spNamed([]byte("Überweisung"), []string{"xber"}) {
		t.Fatal("letters beyond a to z")
	}
	types := x.types(x.root)
	kinds, ends, ages := spSum{}, spSum{}, spSum{}
	for _, k := range types.Kinds {
		kinds.Bytes, kinds.Files = kinds.Bytes+k.Bytes, kinds.Files+k.Files
	}
	for _, k := range types.Extensions {
		ends.Bytes, ends.Files = ends.Bytes+k.Bytes, ends.Files+k.Files
	}
	for _, k := range x.ages(x.root, now) {
		ages.Bytes, ages.Files = ages.Bytes+k.Bytes, ages.Files+k.Files
	}
	if kinds != ends || ages != ends || kinds.Files != int64(x.nodes[x.root].Files) {
		t.Fatalf("kinds %+v, endings %+v, ages %+v", kinds, ends, ages)
	}
	if types.Extensions[0].Name != "pak" || types.Kinds[spVideo].Bytes != 57330*growMiB || types.Kinds[spImage].Files != 2 {
		t.Fatalf("%+v %+v", types.Extensions[0], types.Kinds)
	}
	for name, kind := range map[string]uint8{"a.JPG": spPicture, "a.b.docx": spDocument, ".gitignore": spOther, "README": spOther, "x.averylongendingindeed": spOther, "k.ZIP": spArchive} {
		if got := spKindOf([]byte(name)); got != kind {
			t.Errorf("%s is %s", name, spKindNames[got])
		}
	}
}

func TestMoveSpaceSaysWhatGrew(t *testing.T) {
	was, now := spExample(), spExample()
	old := was.past(time.Now().Add(-48 * time.Hour))
	if old.Used != 454*growGiB || old.Items[`C:\Users\Alex\Videos\Garden.mp4`] != 9120*growMiB {
		t.Fatalf("%+v", old.Used)
	}
	if c := now.changes(now.root, old); len(c) != 0 {
		t.Fatalf("nothing changed, but %+v", c)
	}
	now = newSpIndex(`C:\`)
	users := now.add(now.root, "Users", spDir, 0, 0)
	now.add(users, "new.mp4", 0, 9*growGiB, 5)
	now.add(users, "small.txt", 0, growMiB, 5)
	now.add(now.root, "pagefile.sys", 0, 9690*growMiB, 5)
	now.finish(0)
	var got []string
	for _, c := range now.changes(now.root, spPast{Items: map[string]int64{`C:\Users`: 20 * growMiB, `C:\pagefile.sys`: 9700 * growMiB, `C:\Old`: 4 * growGiB, `C:\Old\big.iso`: 4 * growGiB}}) {
		got = append(got, fmt.Sprintf("%s %s %t", c.Path, spMore(c.by()), c.ID < 0))
	}
	if want := []string{`C:\Users\new.mp4 +9.0 GB false`, `C:\Old\big.iso −4.0 GB true`}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
	// A scan that could not open every folder must not count as an earlier
	// one, or all it missed looks new (scans of 0.8.2 did not say so).
	part := spPast{Used: 453 * growGiB, Items: map[string]int64{`C:\Users`: 165 * growGiB, `C:\Users\Alex`: 165 * growGiB, `C:\Program Files`: 123 * growGiB, `C:\Windows`: 112 * growGiB}}
	full := spPast{Used: 454 * growGiB, Items: map[string]int64{`C:\Users`: 168 * growGiB, `C:\Program Files`: 164 * growGiB, `C:\Windows`: 112 * growGiB}}
	if told := now.past(time.Now()); !part.partly() || full.partly() || !told.Told || told.partly() {
		t.Fatal("scans with closed folders are not told apart")
	}
	var all []spPast
	at := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		all, _ = spRemember(all, spPast{When: at.Add(time.Duration(i) * 40 * time.Minute)})
	}
	if len(all) != spPastKeep || all[1].When.Sub(all[0].When) < spPastPause {
		t.Fatalf("%d kept", len(all))
	}
}

func TestMoveSpaceSavesATable(t *testing.T) {
	x := spExample()
	var b strings.Builder
	if err := x.export(&b, x.find(`C:\Users`), nil); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(b.String(), "\ufeff"))).ReadAll()
	if err != nil || rows[1][0] != `C:\Users` || rows[1][1] != "Folder" {
		t.Fatalf("%v %q", err, rows[:2])
	}
	for _, r := range rows[1:] {
		if n, err := strconv.ParseInt(r[2], 10, 64); err != nil || n < growMiB || !strings.HasPrefix(r[0], `C:\Users`) {
			t.Fatalf("%q", r)
		}
	}
	b.Reset()
	if err := x.export(&b, x.root, []int32{x.find(`C:\hiberfil.sys`)}); err != nil || strings.Count(b.String(), "\n") != 2 {
		t.Fatalf("%v %q", err, b.String())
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
	m.scan("C")
	m.until("the scan", func() bool { return m.s.space.scan.Files > 0 })
	m.shows("Looking through C:", "412,034 files so far")
	m.shot("9-space-reading")
	x := spExample()
	old := x.past(time.Now().Add(-9 * 24 * time.Hour))
	old.Used -= 21 * growGiB
	old.Items[`C:\Users\Alex\Videos\Holiday 2025.mp4`] = 0
	old.Items[`C:\Windows\Temp`] -= 1900 * growMiB
	old.Items[`C:\Windows\MEMORY.DMP`] = 7 * growGiB
	old.Items[`C:\Program Files (x86)\Games\world.pak`] -= 12 * growGiB
	e.with(func() {
		e.scan = spScan{Letter: "C", Index: x, Bytes: 454 * growGiB, Files: 700, Used: 454 * growGiB, Took: 4 * time.Second, When: time.Now(), Past: []spPast{old}}
	})
	m.until("the map", func() bool { return m.s.space.x != nil })
	m.shows("454 GB in", "scanned 20", " in 4 s", "Click anything to see what it is")
	m.shot("9-space-map")
	var tree *spTree
	var parts *ui.SegSwitch
	look := func() {
		tree = nil
		mvWalk(m.s, func(w ui.Widget) {
			if v, ok := w.(*spTree); ok {
				tree = v
			}
			if v, ok := w.(*ui.SegSwitch); ok && v != m.s.tabs {
				parts = v
			}
		})
	}
	look()
	h := &m.s.space
	click := func(path string, clicks int) {
		t.Helper()
		look()
		id := x.find(path)
		for i := len(tree.boxes) - 1; i >= 0; i-- {
			if b := tree.boxes[i]; b.id == id {
				p := ui.Point{X: b.r.X + 1.5, Y: b.r.Y + 1.5}
				tree.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseMove, Pos: p})
				if !strings.HasPrefix(tree.Tooltip, x.name(id)) {
					t.Fatalf("%s says %q", path, tree.Tooltip)
				}
				tree.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseDown, Button: ui.ButtonLeft, Pos: p, Clicks: clicks})
				tree.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Pos: p, Clicks: clicks})
				return
			}
		}
		t.Fatalf("%s is not on the map", path)
	}
	click(`C:\Example Data\archive.vhdx`, 1)
	m.shows("90 GB · Disk images and virtual disks")
	m.s.pick(x.find(`C:\pagefile.sys`))
	m.shows(`C:\pagefile.sys`, "extra memory")
	click(`C:\Users\Alex\Videos`, 1)
	m.shows("56 GB · 2 files · changed")
	m.shot("9-space-map-picked")
	m.press("Show in Explorer")
	if e.shown != `C:\Users\Alex\Videos` {
		t.Fatalf("shows %q", e.shown)
	}
	click(`C:\Users\Alex\Videos`, 2)
	if h.at != x.find(`C:\Users\Alex\Videos`) {
		t.Fatal("a double-click did not open the folder")
	}
	click(`C:\Users\Alex\Videos\Garden.mp4`, 1)
	m.shows("8.9 GB · Videos · changed")
	m.link("Users")
	// A folder with nothing but one other folder in it is passed.
	click(`C:\Users\Alex`, 1)
	m.press("Open")
	if h.at != x.find(`C:\Users\Alex`) {
		t.Fatal("Open did not open the folder")
	}
	m.link("C: Windows")
	click(`C:\Users`, 2)
	if h.at != x.find(`C:\Users\Alex`) {
		t.Fatalf("a double-click on Users opened %s", x.path(h.at))
	}
	m.link("C: Windows")

	// The small things together open as a list.
	m.s.enter(x.root)
	look()
	for _, b := range tree.boxes {
		if b.id < 0 && !b.inner {
			p := ui.Point{X: b.r.X + 9, Y: b.r.Y + 9}
			tree.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseMove, Pos: p})
			if !strings.Contains(tree.Tooltip, "Click to see it as a list") {
				t.Fatalf("%q", tree.Tooltip)
			}
			tree.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Pos: p, Clicks: 1})
		}
	}
	if h.view != spViewFolders || h.at != x.root {
		t.Fatal("Everything else does not open as a list")
	}

	parts.Pick(spViewRings)
	h.sel = -1
	m.s.pick(x.find(`C:\Users\Alex\Videos`))
	m.shot("9-space-rings")
	var rings *spRings
	mvWalk(m.s, func(w ui.Widget) {
		if v, ok := w.(*spRings); ok {
			rings = v
		}
	})
	turn := 0.0
	for _, a := range rings.arcs {
		if a.ring == 0 {
			turn += a.to - a.from
		}
		mid, far := (a.from+a.to)/2*2*math.Pi, rings.hole+rings.deep*(float64(a.ring)+0.5)
		if n := rings.at(ui.Point{X: rings.mid.X + far*math.Sin(mid), Y: rings.mid.Y - far*math.Cos(mid)}); n < 0 || rings.arcs[n].id != a.id || rings.arcs[n].in != a.in {
			t.Fatalf("%d in %s is not where it is drawn", a.id, x.path(a.in))
		}
	}
	if turn < 0.98 || turn > 1.0001 {
		t.Fatalf("the inner ring is %f of a circle", turn)
	}
	m.s.enter(x.find(`C:\Users`))
	look()
	mvWalk(m.s, func(w ui.Widget) {
		if v, ok := w.(*spRings); ok {
			rings = v
		}
	})
	rings.Event(&m.u.Ctx, &ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Pos: rings.mid})
	if h.at != x.root {
		t.Fatal("the middle does not lead up")
	}

	parts.Pick(spViewFolders)
	list := h.lists[spViewFolders]
	for _, path := range []string{`C:\Users`, `C:\Users\Alex`} {
		list.OnOpen(spKey(x.find(path)))
	}
	list.Select(spKey(x.find(`C:\Users\Alex\Videos`)))
	rows := strings.Join(list.Order(), " ")
	if !strings.Contains(rows, strings.Join([]string{spKey(x.find(`C:\Users`)), spKey(x.find(`C:\Users\Alex`)), spKey(x.find(`C:\Users\Alex\Videos`))}, " ")) {
		t.Fatalf("the tree is not in order: %s", rows)
	}
	m.shot("9-space-folders")
	for _, key := range []string{"name", "files", "when", "size"} {
		for _, down := range []bool{false, true} {
			list.SortKey, list.SortDesc = key, down
			order := list.Order()
			for i, k := range order {
				if up := x.nodes[spID(k)].Up; up != x.root && (i == 0 || !strings.Contains(strings.Join(order[:i], " "), spKey(up))) {
					t.Fatalf("sorted by %s, %s comes before its folder", key, x.path(spID(k)))
				}
			}
			if key == "name" && !down && x.name(spID(order[0])) != "Example Data" {
				t.Fatalf("%s is first by name", x.name(spID(order[0])))
			}
		}
	}

	parts.Pick(spViewFiles)
	m.until("the files", func() bool { return h.res.view == spViewFiles })
	m.shows("384 GB in 640 files", "changed")
	m.s.pick(x.find(`C:\Example Data\archive.vhdx`))
	m.shot("9-space-files")
	h.field.OnChange("*.mp4")
	m.until("the search", func() bool { return len(h.res.found.IDs) == 2 })
	m.shows("56 GB in 2 files")
	m.press("Export…")
	m.until("the table", func() bool { return strings.Contains(m.text(), "Saved as") })
	if !strings.Contains(e.saved, "Garden.mp4") || strings.Contains(e.saved, "archive") {
		t.Fatalf("saved %q", e.saved)
	}

	parts.Pick(spViewTypes)
	m.until("the types", func() bool { return h.res.view == spViewTypes })
	m.shot("9-space-types")
	h.lists[spViewTypes].OnOpen("0")
	m.until("the files of a type", func() bool { return h.res.view == spViewFiles })
	if h.field.Value != "*.pak" || h.find.Text != "*.pak" || len(h.res.found.IDs) != 3 {
		t.Fatalf("%q %+v", h.field.Value, h.find)
	}

	parts.Pick(spViewAge)
	m.until("the ages", func() bool { return h.res.view == spViewAge })
	m.shows("have not changed for two years or more")
	m.shot("9-space-age")
	mvWalk(m.s, func(w ui.Widget) {
		if v, ok := w.(*spBars); ok {
			v.open(5)
		}
	})
	m.until("the old files", func() bool { return h.res.view == spViewFiles })
	if h.find.Age != 6 || h.find.Text != "" || x.name(h.res.found.IDs[0]) != "photos.zip" {
		t.Fatalf("%+v", h.find)
	}

	parts.Pick(spViewChanges)
	m.until("the changes", func() bool { return h.res.view == spViewChanges })
	m.shows("C: uses 21 GB more now.")
	if c := h.res.changes; len(c) != 4 || c[2].ID >= 0 || c[2].Path != `C:\Windows\MEMORY.DMP` {
		t.Fatalf("%+v", c)
	}
	m.shot("9-space-grew")
	h.lists[spViewChanges].OnOpen("1")
	if h.view != spViewFolders || h.at != x.find(`C:\Program Files (x86)\Games`) {
		t.Fatal("a change does not lead to its folder")
	}
	m.s.enter(x.root)
	parts.Pick(spViewClean)
	if e.measured != 0 {
		t.Fatal("the clean-up looks without a press")
	}
	m.press("Check C:")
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

// spBusyExample is as large and as deep as the drives people really have:
// thousands of folders, most of the room in long tails of small things.
func spBusyExample() *spIndex {
	x := newSpIndex(`C:\`)
	seed := uint32(7)
	next := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	when := func() uint32 { return uint32(time.Now().Add(-time.Duration(next(1500)) * 24 * time.Hour).Unix()) }
	words := []string{"Example Studio 2026", "Common Files", "Example Office", "bin", "resources", "cache", "data", "Media Encoder", "lib", "packages", "Render Engine", "en-US", "plugins", "Support Files", "Photo Editor 2025", "models", "x64", "Update"}
	ends := []string{".dll", ".dat", ".exe", ".jpg", ".zip", ".bin", ".mp4", ".pdf"}
	var fill func(up int32, bytes int64, deep int)
	fill = func(up int32, bytes int64, deep int) {
		left := bytes
		for i := 0; i < 14+next(30) && left > 0; i++ {
			size := left/int64(5+next(6)) + 1
			left -= size
			name := words[next(len(words))]
			if deep > 0 && next(5) > 0 {
				fill(x.add(up, fmt.Sprintf("%s %d", name, i), spDir, 0, 0), size, deep-1)
			} else {
				x.add(up, fmt.Sprintf("%s-%d%s", name, i, ends[next(len(ends))]), 0, size, when())
			}
		}
		x.add(up, "rest.dat", 0, left, when())
	}
	folder := func(up int32, name string, gb int64) int32 {
		id := x.add(up, name, spDir, 0, 0)
		if gb > 0 {
			fill(id, gb*growGiB, 3)
		}
		return id
	}
	r := x.root
	alex := folder(folder(r, "Users", 0), "Alex", 0)
	data := folder(alex, "AppData", 0)
	local := folder(data, "Local", 0)
	for i, n := range []string{"Microsoft", "Example Browser", "Packages", "Example CAD", "Example Linux", "Programs", "Temp", "Build Cache", "Example Chat", "Example Mail", "Game Launcher", "NuGet"} {
		folder(local, n, int64(18-i))
	}
	roaming := folder(data, "Roaming", 0)
	for i, n := range []string{"Example Slicer", "Example Blocks", "Example 3D", "Example Player", "Code"} {
		folder(roaming, n, int64(10-i))
	}
	folder(alex, "Documents", 5)
	folder(alex, ".tools", 3)
	folder(folder(r, "Users (old)", 0), "Public", 1)
	apps := folder(r, "Program Files", 0)
	for i, n := range []string{"Example Creative Suite", "WindowsApps", "Windows Kits", "Common Files", "Sculpt 2026", "Example Office", "Sculpt 2025", "Renderer A", "Renderer B", "Containers", "Example Player", "Example Notes", "Example Mail"} {
		folder(apps, n, int64(36/(1+i/2)))
	}
	win := folder(r, "Windows", 0)
	folder(win, "Installer", 20)
	folder(win, "System32", 13)
	folder(win, "WinSxS", 10)
	folder(win, "SoftwareDistribution", 4)
	folder(win, "assembly", 3)
	folder(win, "Fonts", 1)
	share := folder(r, "ProgramData", 0)
	for i, n := range []string{"Example Backup", "Example Upscaler", "Graphics Driver", "Microsoft", "Package Cache"} {
		folder(share, n, int64(12-2*i))
	}
	folder(r, "Program Files (x86)", 20)
	folder(r, "Example Drivers", 2)
	folder(r, "Recovery", 1)
	x.add(r, "pagefile.sys", 0, 2*growGiB, when())
	x.finish(454 * growGiB)
	return x
}

func TestMoveSpaceMapStaysReadable(t *testing.T) {
	x := spBusyExample()
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.scan("C")
	m.until("the scan", func() bool { return m.s.space.scan.Files > 0 })
	e.with(func() {
		e.scan = spScan{Letter: "C", Index: x, Bytes: 454 * growGiB, Files: int64(x.nodes[x.root].Files), Used: 454 * growGiB, Took: 3 * time.Second, When: time.Now()}
	})
	m.until("the map", func() bool { return m.s.space.x != nil })
	h := &m.s.space
	for _, size := range []ui.Size{{W: 980, H: 1000}, {W: 1600, H: 900}, {W: 800, H: 600}} {
		m.u.Resize(size)
		for _, path := range []string{`C:\`, `C:\Users`, `C:\Users\Alex\AppData`, `C:\Program Files`, `C:\Windows`, `C:\Program Files\Example Creative Suite`} {
			h.view, h.sel = spViewMap, -1
			m.s.enter(x.find(path))
			m.u.Layout()
			var tree *spTree
			mvWalk(m.s, func(w ui.Widget) {
				if v, ok := w.(*spTree); ok {
					tree = v
				}
			})
			at := fmt.Sprintf("%s at %.0f x %.0f", path, size.W, size.H)
			blocks, tiles, cut, sum := 0, 0, 0, int64(0)
			for _, b := range tree.boxes {
				if b.id >= 0 && len(b.lines) == 0 {
					t.Fatalf("%s: %s is drawn without its name", at, x.name(b.id))
				}
				if b.r.X < tree.Bounds.X-0.1 || b.r.Y < tree.Bounds.Y-0.1 || b.r.Right() > tree.Bounds.Right()+0.1 || b.r.Bottom() > tree.Bounds.Bottom()+0.1 {
					t.Fatalf("%s: %s lies outside", at, b.title)
				}
				if b.cut {
					cut++
				}
				if b.inner {
					tiles++
				} else {
					blocks++
					sum += b.bytes
				}
			}
			t.Logf("%s: %d blocks, %d tiles, %d names cut", at, blocks, tiles, cut)
			if blocks < 1 || blocks > spMapBlocks+1 || tiles > blocks*(spMapInside+1) || cut > blocks/2+1 {
				t.Errorf("%s is cluttered or empty", at)
			}
			if sum != x.nodes[tree.root].Bytes {
				t.Errorf("%s adds up to %d, not %d", at, sum, x.nodes[tree.root].Bytes)
			}
			nativeuitest.Render(t, m.u, size, fmt.Sprintf("9-busy-%.0f-%s", size.W, strings.NewReplacer(`\`, "", ":", "", " ", "").Replace(path)))
		}
	}
	m.u.Resize(ui.Size{W: 980, H: 1000})
	m.s.enter(x.root)
	for v, name := range spViewNames[:spViewChanges] {
		h.view = v
		m.s.render()
		m.until(name, func() bool { return v < spViewFiles || h.res.view == v })
		m.u.Layout()
		nativeuitest.Render(t, m.u, ui.Size{W: 980, H: 1000}, fmt.Sprintf("9-busyview-%d", v))
	}
}

func TestMoveSpaceKeepsItsScans(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	h := &m.s.space
	finish := func(letter string) *spIndex {
		t.Helper()
		m.until("a scan of "+letter, func() bool { return e.ScanStatus().Running && e.ScanStatus().Letter == letter })
		x := spExample()
		e.with(func() { e.scan = spScan{Letter: letter, Index: x, Files: 700, When: time.Now()} })
		return x
	}
	m.scan("C")
	c := finish("C")
	m.until("the map of C", func() bool { return h.x == c })
	m.s.enter(c.find(`C:\Windows`))
	m.s.pickVolume("E")
	if e.scans != 1 || h.scan.Running {
		t.Fatal("E: is scanned without a press")
	}
	m.s.render()
	m.press("Scan E:")
	g := finish("E")
	m.until("the map of E", func() bool { return h.x == g })
	scans := e.scans
	for i := 0; i < 2; i++ {
		m.s.pickVolume("C")
		if h.x != c || h.at != c.find(`C:\Windows`) || h.scan.Running {
			t.Fatal("C: is not shown as it was left")
		}
		m.s.pickVolume("E")
		if h.x != g || h.scan.Running {
			t.Fatal("E: is not shown as it was left")
		}
	}
	m.s.tabs.Pick(mvTabHealth)
	m.s.tabs.Pick(mvTabSpace)
	if e.scans != scans {
		t.Fatal("a drive was scanned again only to be shown")
	}
	// Refresh scans the shown drive again, and only that one.
	m.press("Refresh")
	m.until("another scan of E", func() bool { return e.scans == scans+1 && h.scan.Running })
	// It goes on while a drive that is known is shown.
	m.s.pickVolume("C")
	if h.x != c || !e.ScanStatus().Running || e.scans != scans+1 {
		t.Fatal("showing C: stopped the scan of E:")
	}
	g = finish("E")
	m.until("the scan in the background", func() bool { return h.kept["E"] != nil && h.kept["E"].scan.Index == g })
	m.s.pickVolume("E")
	if h.x != g || e.scans != scans+1 {
		t.Fatal("the scan that finished meanwhile is not shown")
	}
	// What Organize changed is looked at again.
	m.s.files.touched = []string{`C:\Users\Alex`, ""}
	m.s.filesProgress(flStatus{Done: true})
	m.s.pickVolume("C")
	time.Sleep(700 * time.Millisecond)
	for len(m.q) > 0 {
		(<-m.q)()
	}
	if e.scans != scans+1 || h.x != nil || h.scan.Running {
		t.Fatal("C: is shown as it was before the files were moved")
	}
	m.s.render()
	m.press("Scan C:")
	m.s.pickVolume("E")
	if h.x != g || e.scans != scans+2 {
		t.Fatal("E: was not touched, but is scanned again")
	}
}

// A folder is looked through like a drive (rule 454): it gets a card, keeps
// its scan, and is shown from the drive's own scan where there is one.
func TestMoveWindowSpaceOfFolders(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	h := &m.s.space
	finish := func(place string, x *spIndex) {
		t.Helper()
		m.until("a scan of "+place, func() bool { return e.ScanStatus().Running && e.ScanStatus().Letter == place })
		m.s.render()
		e.with(func() { e.scan = spScan{Letter: place, Index: x, Files: 700, When: time.Now()} })
		m.until("the map of "+place, func() bool { return h.x == x })
	}
	folder := func(root string) *spIndex {
		x := newSpIndex(root)
		x.add(x.add(0, "Raw", spDir, 0, 0), "one.mov", 0, 30*growGiB, 1)
		x.add(0, "setup.exe", 0, 2*growGiB, 1)
		x.finish(0)
		return x
	}
	m.scan("C")
	c := spExample()
	finish("C", c)
	e.picks = []string{`E:\Video projects\`, `C:\Windows`, `\\nas\media\2026`, `C:\`, `C:\New`, `E:\1`, `E:\2`, `E:\3`}
	m.press("Scan a folder…")
	m.until("the folder's scan", func() bool { return h.scan.Running && h.letter == `E:\Video projects` })
	m.shows(`Looking through E:\Video projects`, "files so far")
	m.shot("9-space-folder-reading")
	video := folder(`E:\Video projects`)
	finish(`E:\Video projects`, video)
	m.shows("Video projects", "32 GB in 2 files")
	m.shot("9-space-folder")
	if video.nodes[2].Kind != spVideo || video.nodes[3].Kind != spProgram || video.path(2) != `E:\Video projects\Raw\one.mov` {
		t.Fatal(video.nodes, video.path(2))
	}
	h.view = spViewClean
	m.s.render()
	m.shows("Clean up works on a whole drive")
	h.view = spViewMap
	scans := e.scans
	m.press("Scan a folder…") // on C:, which was looked through
	m.until("the folder on C", func() bool { return h.x == c && h.at == c.find(`C:\Windows`) })
	m.s.pickVolume(`E:\Video projects`)
	if h.x != video || e.scans != scans {
		t.Fatal("something was scanned again only to be shown")
	}
	m.press("Scan a folder…")
	finish(`\\nas\media\2026`, folder(`\\nas\media\2026`))
	m.shows(`\\nas\media\2026`)
	scans = e.scans
	m.press("Scan a folder…") // the drive itself
	m.until("C", func() bool { return h.x == c })
	m.press("Scan a folder…") // newer than the scan of C:
	m.until("the new folder", func() bool { return h.letter == `C:\New` && h.scan.Running && e.scans == scans+1 })
	finish(`C:\New`, folder(`C:\New`))
	// Refresh looks at the shown folder only.
	m.press("Refresh")
	m.until("another scan", func() bool { return e.scans == scans+2 && e.ScanStatus().Letter == `C:\New` })
	finish(`C:\New`, folder(`C:\New`))
	if h.kept["C"] == nil {
		t.Fatal("Refresh of a folder forgot its drive")
	}
	m.s.forget("E")
	if h.kept[`E:\Video projects`] != nil {
		t.Fatal("the folder is shown as it was before the drive changed")
	}
	for i := 1; i <= 3; i++ {
		m.press("Scan a folder…")
		m.until("one more", func() bool { return h.letter == `E:\`+strconv.Itoa(i) })
	}
	if len(h.folders) != spMostFolders || h.folders[0] != `E:\3` || h.folders[3] != `C:\New` {
		t.Fatal(h.folders)
	}
	m.s.render()
	m.shot("9-space-folder-cards")
}

// The page shows what each person wants to see (rule 456), and remembers it.
func TestMoveWindowSpaceOptions(t *testing.T) {
	defer spUnit.Store("")
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	h := &m.s.space
	m.scan("C")
	m.until("the scan", func() bool { return h.scan.Files > 0 })
	m.press("Stop")
	m.shows("The scan of C: was stopped")
	m.press("Scan again")
	m.until("another scan", func() bool { return e.ScanStatus().Running })
	x := spBusyExample()
	x.shut = 3
	office := x.find(`C:\Program Files`)
	for i := range x.nodes {
		if n := x.nodes[i]; n.Flags&spDir == 0 && n.Bytes >= 512*growMiB && x.again < 20*growGiB && !strings.HasPrefix(x.path(int32(i)), `C:\Program Files\`) {
			x.link(int32(i), office, n.name, n.long)
		}
	}
	if x.again < growGiB || office < 0 {
		t.Fatal("the example has no files with several names")
	}
	for i, n := 0, 0; n < 3; i++ {
		if x.has(int32(i), spDir) && int32(i) != x.root {
			x.nodes[i].Flags |= spShut
			n++
		}
	}
	e.with(func() { e.scan = spScan{Letter: "C", Index: x, Cluster: 4096, When: time.Now()} })
	m.until("the map", func() bool { return h.x == x })
	m.shows("22 GB free of 476 GB", "clusters of 4 KB")
	m.shot("10-map")
	m.s.showAgain()
	m.u.Layout()
	m.shot("10-again")
	closeAll := func() {
		for len(m.u.Overlays()) > 0 {
			m.u.CloseOverlay(m.u.Overlays()[0])
		}
	}
	closeAll()
	m.s.showShut()
	m.u.Layout()
	m.shot("10-closed")
	closeAll()

	// Both sizes of a folder that shares files, and the other way to count.
	h.sel = office
	m.s.render()
	m.shows("With every name counted, as in some other programs: " + spSize(x.nodes[office].Bytes+x.again))
	m.shot("10-shared")
	h.opt.Every = true
	m.s.countNames()
	m.until("every name", func() bool { return h.x != x })
	if h.x.base() != x || h.sel != office || h.x.nodes[office].Bytes != x.nodes[office].Bytes+x.again {
		t.Fatal("not every name is counted")
	}
	m.shows("with every name counted, "+spSize(x.nodes[x.root].Bytes)+" in use", "Each file counted once: "+spSize(x.nodes[office].Bytes))
	m.shot("10-every-name")
	h.sel = int32(len(h.x.nodes) - 1)
	m.s.render()
	m.shows("The same file is also")
	m.s.pickVolume("C") // the choice stays
	m.until("every name again", func() bool { return h.x != nil && h.x != x && h.x.base() == x })
	h.opt.Every = false
	m.s.countNames()
	if h.x != x || h.kept["C"].scan.Index != x {
		t.Fatal("the usual count is gone")
	}
	h.opt.Free = true
	h.opt.Detail = spDetailMore
	m.s.render()
	m.shot("10-map-more")
	h.opt.Detail = spDetailAll
	m.s.render()
	m.shot("10-map-all")
	// Every level of detail has one look: what is in a folder has its color,
	// stays inside it, and leaves a gap to its neighbors.
	every := m.s.mapOf(x.root, false).(*spDeep)
	every.Layout(m.s.Ctx(), ui.Rect{W: 960, H: 420})
	var in []spDeepBox
	for _, b := range every.boxes {
		for len(in) > b.depth {
			in = in[:len(in)-1]
		}
		if len(in) > 0 {
			up := in[len(in)-1]
			if !up.head && !up.bare || b.hue != up.hue || b.r.X < up.r.X+2 || !up.bare && b.r.Y < up.r.Y+20 || b.r.Right() > up.r.Right()-1.9 || b.r.Bottom() > up.r.Bottom()-1.9 {
				t.Fatalf("%s in %s: %+v, %+v", b.title, up.title, b, up)
			}
		} else if b.id >= 0 && b.hue != x.rank(x.root, b.id) {
			t.Fatal("another color than on the simple map:", b.title)
		}
		in = append(in, b)
	}
	if len(every.boxes) < 1500 || len(every.boxes) > spMapMost {
		t.Fatal(len(every.boxes), "entries")
	}
	// A block of small things says what it is when it is clicked.
	for i := range every.boxes {
		b := every.boxes[i]
		if b.id >= 0 || b.in == x.root || every.at(ui.Point{X: b.r.X + b.r.W/2, Y: b.r.Y + b.r.H/2}) != i {
			continue
		}
		at := ui.Point{X: b.r.X + b.r.W/2, Y: b.r.Y + b.r.H/2}
		every.Event(m.s.Ctx(), &ui.Event{Kind: ui.MouseMove, Pos: at})
		every.Event(m.s.Ctx(), &ui.Event{Kind: ui.MouseUp, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
		m.shows("Everything else in "+x.path(b.in), spSize(b.bytes)+" in "+spCount(int64(b.n), "item")+", too small to draw", "[Show as a list]")
		if b.n < 1 || !strings.Contains(every.Tooltip, "too small to draw here") {
			t.Fatal(b, every.Tooltip)
		}
		m.shot("10-map-rest")
		m.s.pick(b.in)
		if h.rest != nil {
			t.Fatal("the folder is picked, but the small things are still explained")
		}
		h.sel = -1
		break
	}
	// A cache of like files is one color, not seven and then gray.
	like := newSpIndex(`C:\Cache`)
	for i := 0; i < 90; i++ {
		like.add(like.root, fmt.Sprintf("f_%06d", i), 0, 5*growMiB, 0)
	}
	like.add(like.root, "data_3", 0, 20*growMiB, 0)
	like.finish(0)
	flat := &spDeep{s: m.s, x: like, root: like.root, hover: -1}
	flat.Layout(m.s.Ctx(), ui.Rect{W: 500, H: 420})
	for _, b := range flat.boxes {
		if b.id >= 0 && b.hue != 1 {
			t.Fatal(b)
		}
	}
	// The free space becomes a strip with a click on it, and gives its room to
	// what is used; another click brings it back. The choice stays.
	for _, detail := range []int{spDetailSimple, spDetailAll} {
		h.opt = spOptions{Detail: detail, Free: true}
		free := func() (w ui.Widget, f *spFree) {
			mvWalk(m.s, func(v ui.Widget) {
				switch t := v.(type) {
				case *spTree:
					w, f = v, &t.free
				case *spDeep:
					w, f = v, &t.free
				}
			})
			if f == nil {
				t.Fatal("no map")
			}
			return w, f
		}
		click := func() {
			w, f := free()
			at := ui.Point{X: f.r.X + f.r.W/2, Y: f.r.Y + 60}
			w.(interface {
				Event(*ui.Ctx, *ui.Event) bool
			}).Event(m.s.Ctx(), &ui.Event{Kind: ui.MouseMove, Pos: at})
			if !strings.Contains(w.Base().Tooltip, "Free space: "+spSize(f.bytes)) {
				t.Fatal(w.Base().Tooltip)
			}
			w.(interface {
				Event(*ui.Ctx, *ui.Event) bool
			}).Event(m.s.Ctx(), &ui.Event{Kind: ui.MouseUp, Pos: at, Button: ui.ButtonLeft, Clicks: 1})
			m.u.Layout()
		}
		// Most of the drive is free, as after a move to a larger one.
		var vol *spVolume
		for i := range h.volumes {
			if h.volumes[i].Letter == h.letter {
				vol = &h.volumes[i]
			}
		}
		was := vol.Free
		vol.Free = 3 * x.nodes[x.root].Bytes
		m.s.render()
		m.u.Layout()
		w, f := free()
		if all := w.Base().Bounds.W; f.r.W < 0.74*all || f.r.W > 0.76*all || !f.folds {
			t.Fatal("not its true share:", f.r.W, all)
		}
		m.shot(fmt.Sprint("10-free-", detail))
		click()
		if _, f = free(); f.r.W > 100 || !f.folds || !h.opt.Small {
			t.Fatal("not a strip:", f.r.W)
		}
		var saved spOptions
		m.s.shell.Prefs.get(mvPrefSpace, &saved)
		if !saved.Small {
			t.Fatal("the choice is not kept")
		}
		m.shot(fmt.Sprint("10-free-small-", detail))
		click()
		if _, f = free(); f.r.W < 300 || h.opt.Small {
			t.Fatal("it did not come back:", f.r.W)
		}
		vol.Free = was
	}
	h.opt = spOptions{Detail: spDetailAll}
	h.view = spViewFolders
	m.s.openLevels(3)
	h.sel = x.find(`C:\Users\Alex\AppData`)
	m.s.render()
	m.shot("10-folders-all")
	h.opt, h.sel = spOptions{}, -1

	h.view = spViewFolders
	m.s.openLevels(2)
	m.shot("10-folders")
	var tree *spTree
	find := func() *spTree {
		tree = nil
		mvWalk(m.s, func(w ui.Widget) {
			if v, ok := w.(*spTree); ok {
				tree = v
			}
		})
		return tree
	}
	users := x.find(`C:\Users`)
	if find() == nil || tree.root != h.at || !h.opened[users] {
		t.Fatal("no map beside the list, or the list is not open")
	}
	h.lists[spViewFolders].OnSelect(spKey(users))
	if find().root != users || h.sel != users {
		t.Fatal("the map does not follow the list")
	}
	// A click in the map opens the way to it in the list; the map stays.
	deep := tree.boxes[len(tree.boxes)-1]
	for _, b := range tree.boxes {
		if b.id >= 0 && b.inner {
			deep = b
		}
	}
	m.s.openLevels(1)
	m.s.clickedMap(true, deep.id, &ui.Event{Kind: ui.MouseUp, Button: ui.ButtonLeft, Clicks: 1})
	if h.sel != deep.id || find().root != users || !h.opened[x.nodes[deep.id].Up] {
		t.Fatal("the list does not follow the map")
	}
	h.lists[spViewFolders].Order()
	m.shot("10-folders-picked")
	h.opt = spOptions{Columns: []string{"share", "size", "long", "files", "dirs", "when"}}
	delete(h.lists, spViewFolders)
	m.s.render()
	m.u.Layout()
	m.shot("10-folders-columns")
	// No number or date is ever cut, however narrow the list is.
	list := h.lists[spViewFolders]
	for i, r := range list.ColumnRects() {
		w := r.W
		if c := list.Columns[i]; c.Text != nil && c.Key != "name" {
			for _, k := range list.Order() {
				if need := m.s.Ctx().Measure(m.s.Ctx().Theme.SansFont(12.5, c.Weight), c.Text(k)).W; need > w-16 {
					t.Fatalf("%q does not fit into %s: %v of %v", c.Text(k), c.Title, need, w-16)
				}
			}
		}
	}
	h.opt = spOptions{}
	delete(h.lists, spViewFolders)
	m.s.render()

	m.s.spaceOptions()
	m.u.Layout()
	m.shot("10-options")
	closeAll()
	h.opt = spOptions{Beside: spBesideBelow, Unit: "MB", Columns: []string{"size", "long", "files", "dirs"}}
	spUnit.Store("MB")
	delete(h.lists, spViewFolders)
	m.s.render()
	m.shot("10-folders-below")
	if err := m.s.shell.Prefs.set(mvPrefSpace, h.opt); err != nil {
		t.Fatal(err)
	}
	var again spOptions
	again.load(mvLoadPrefs(filepath.Dir(m.s.shell.Prefs.path)))
	if !reflect.DeepEqual(again, h.opt) || again.shows("when") || !again.shows("dirs") {
		t.Fatalf("%+v", again)
	}
	for unit, want := range map[string]string{"": "2.0 GB", "GB": "2.00 GB", "MB": "2,048 MB", "KB": "2,097,152 KB"} {
		spUnit.Store(unit)
		if got := spSize(2 * growGiB); got != want {
			t.Error(unit, got)
		}
	}
	n := x.nodes[x.root]
	dirs := 0
	for i := range x.nodes {
		if x.nodes[i].Flags&(spUsed|spDir) == spUsed|spDir && int32(i) != x.root {
			dirs++
		}
	}
	if int(n.Dirs) != dirs || x.sizes[x.root] <= 0 {
		t.Fatal(n.Dirs, dirs)
	}
}
