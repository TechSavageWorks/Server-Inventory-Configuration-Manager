//go:build drivetoolkit

package main

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"unicode/utf16"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

// acTold writes reports the way Windows lays them out.
type acTold struct{ t *acTrack }

func acBytes(parts ...any) []byte {
	var b []byte
	for _, p := range parts {
		switch v := p.(type) {
		case uint32:
			b = binary.LittleEndian.AppendUint32(b, v)
		case uint64:
			b = binary.LittleEndian.AppendUint64(b, v)
		case string:
			for _, w := range utf16.Encode([]rune(v + "\x00")) {
				b = binary.LittleEndian.AppendUint16(b, w)
			}
		case []byte:
			b = append(b, v...)
		}
	}
	return b
}

func (a acTold) process(pid uint32, image string) {
	sid := []byte{1, 2, 0, 0, 0, 0, 0, 5, 32, 0, 0, 0, 32, 2, 0, 0}
	a.t.event(acEventProcess, 3, acBytes(uint64(0xff), pid, uint32(1), uint32(0), uint32(0), uint64(0), uint32(0), uint64(1), uint64(0), sid, []byte(image+"\x00"), `C:\x.exe -a`), 1, false)
	a.t.event(acEventThread, 3, acBytes(pid, pid*10, uint64(0)), 1, false)
}
func (a acTold) name(key uint64, path string, op byte, older bool) {
	a.t.event(acEventFile, op, acBytes(key, path), 1, older)
}
func (a acTold) disk(disk, pid uint32, key uint64, bytes uint32, ms float64, write bool) {
	op := byte(10)
	if write {
		op = 11
	}
	a.t.event(acEventDisk, op, acBytes(disk, uint32(0), bytes, uint32(0), uint64(0), key, uint64(0), uint64(ms*1e4), pid*10), 100, false)
}
func (a acTold) change(pid uint32, key uint64) {
	a.t.event(acEventFile, 68, acBytes(uint64(0), uint64(0), uint64(1), key, pid*10, uint32(4096), uint32(0)), 1, false)
}

func TestMoveActivityCounts(t *testing.T) {
	tr := newACTrack()
	tr.place = func(s string) string { return strings.Replace(s, `\Device\HarddiskVolume3`, "C:", 1) }
	a := acTold{tr}
	a.process(4, "System")
	a.process(700, "MsMpEng.exe")
	a.process(800, "editor.exe")
	a.process(900, "chrome.exe")
	a.process(901, "chrome.exe")
	const v = `\Device\HarddiskVolume3`
	a.name(1, v+`\big.iso`, 0, false)
	a.disk(0, 700, 1, 1<<20, 6, false)
	// The name of a file that was open before comes late.
	a.disk(0, 900, 2, 8192, 1, false)
	a.disk(0, 901, 2, 8192, 1, false)
	a.name(2, v+`\Users\Alex\History`, 36, true)
	// Windows writes what the editor changed.
	a.name(3, v+`\Users\Alex\letter.docx`, 32, false)
	a.change(800, 3)
	a.disk(0, 4, 3, 4096, 2, true)
	a.disk(1, 4, 9, 4096, 10, true) // no name ever comes
	tr.tick()
	rows, sum := tr.rows(acAsk{Disk: 0})
	if len(rows) != 3 || sum.Count != 4 || sum.Read != 1<<20+16384 || sum.Write != 4096 {
		t.Fatalf("%+v %+v", rows, sum)
	}
	if r := rows[0]; r.Name != "Microsoft Defender" || math.Abs(r.Share-0.6) > 0.001 || r.Why != "Microsoft Defender checks files for viruses" || r.With[0] != `C:\big.iso` {
		t.Fatalf("%+v", r)
	}
	who := map[string]acRow{}
	for _, r := range rows {
		who[r.Name] = r
	}
	if who["editor.exe"].Write != 4096 || who["editor.exe"].Why != "Writes letter.docx" {
		t.Fatalf("the change is not the editor's: %+v", rows)
	}
	if who["chrome.exe"].Read != 16384 {
		t.Fatalf("two processes of one program are not together: %+v", rows)
	}
	files, _ := tr.rows(acAsk{Disk: -1, Files: true})
	text := fmt.Sprint(files)
	if len(files) != 4 || files[0].Name != "Files Windows gives no name for" || !strings.Contains(text, `C:\Users\Alex\History`) || !strings.Contains(text, "Written by editor.exe") {
		t.Fatal(text)
	}
	// The number of a closed file stands for another one later.
	a.t.event(acEventFile, 35, acBytes(uint64(1)), 1, false)
	a.name(1, v+`\other.txt`, 32, false)
	a.disk(0, 700, 1, 100, 1, false)
	for i := 0; i < acNow; i++ {
		tr.tick()
	}
	if rows, _ := tr.rows(acAsk{Disk: 0, Files: true}); len(rows) != 1 || rows[0].Name != "other.txt" {
		t.Fatalf("now shows %+v", rows)
	}
	for i := 0; i < acKeep; i++ {
		tr.tick()
	}
	if rows, _ := tr.rows(acAsk{Disk: 0, Span: acSpanMinute}); len(rows) != 0 {
		t.Fatalf("the last minute shows %+v", rows)
	}
	if rows, _ := tr.rows(acAsk{Disk: 0, Span: acSpanAll}); len(rows) != 3 {
		t.Fatalf("since the start shows %+v", rows)
	}
	// Reports that are cut off are left out.
	for kind := acEventDisk; kind <= acEventProcess; kind++ {
		for _, op := range []byte{0, 1, 3, 10, 11, 32, 35, 36, 68} {
			for n := 0; n < 70; n++ {
				b := make([]byte, n)
				for i := range b {
					b[i] = 0xff
				}
				newACTrack().event(kind, op, b, 1, false)
			}
		}
	}
}

// Windows names the parts of a file by themselves; people know only the file.
func TestMoveActivityPartsOfAFile(t *testing.T) {
	tr := newACTrack()
	tr.place = func(s string) string { return strings.Replace(s, `\Device\HarddiskVolume3`, "C:", 1) }
	a := acTold{tr}
	a.process(700, "one.exe")
	const v = `\Device\HarddiskVolume3`
	a.name(1, v+`\Windows\app.dll`, 0, false)
	a.disk(0, 700, 1, 4096, 1, false)
	a.name(2, v+`\Windows\app.dll:WofCompressedData`, 0, false)
	a.disk(0, 700, 2, 8192, 1, false)
	a.disk(0, 700, 3, 4096, 1, false) // its name comes after the reading
	a.name(3, v+`\Windows\app.dll:notes:$DATA`, 36, true)
	tr.tick()
	rows, _ := tr.rows(acAsk{Disk: -1, Files: true, Span: acSpanAll})
	if len(rows) != 1 || rows[0].Path != `C:\Windows\app.dll` || rows[0].Name != "app.dll" || rows[0].Read != 16384 {
		t.Fatalf("%+v", rows)
	}
}

func TestMoveActivityStaysSmall(t *testing.T) {
	tr := newACTrack()
	a := acTold{tr}
	a.process(700, "copy.exe")
	var bytes int64
	n := acMostKept + 5000
	for i := 1; i <= n; i++ {
		a.name(uint64(i), fmt.Sprintf(`C:\f\%d.dat`, i), 32, false)
		a.disk(0, 700, uint64(i), 1000, float64(i%7+1), false)
		bytes += 1000
	}
	tr.tick()
	if len(tr.all) > acMostKept/2+1 {
		t.Fatal(len(tr.all))
	}
	rows, sum := tr.rows(acAsk{Disk: -1, Files: true, Span: acSpanAll})
	if sum.Read != bytes || rows[0].Name != "Many small files" {
		t.Fatal(sum, bytes, rows[0])
	}
	for i := 0; i < acKeep; i++ {
		tr.tick()
	}
	tr.shrink()
	if len(tr.free) == 0 {
		t.Fatal("nothing was let go")
	}
	a.disk(0, 700, uint64(n), 500, 1, false)
	tr.tick()
	if rows, _ := tr.rows(acAsk{Disk: -1, Files: true}); len(rows) != 1 || rows[0].Name != fmt.Sprintf("%d.dat", n) {
		t.Fatalf("%+v", rows)
	}
}

func TestMoveActivityDriveNumbers(t *testing.T) {
	d := &acDrive{Letters: []string{"C"}}
	d.sample(acCounters{Clock: 1e7})
	d.sample(acCounters{Clock: 2e7, Idle: 0.25e7, Read: 5e6, Written: 1e6, Reads: 10, Writes: 10, ReadTime: 1e6, WriteTime: 1e6})
	if d.Busy != 0.75 || d.Read != 5e6 || d.Write != 1e6 || d.Wait != 10 {
		t.Fatalf("%+v", d)
	}
	// Two answers in the same moment, and counters that start again.
	d.sample(d.last)
	d.sample(acCounters{Clock: 3e7})
	if len(d.Past) != 1 {
		t.Fatalf("%+v", d.Past)
	}
	for _, c := range []struct{ path, want string }{
		{`C:\pagefile.sys`, "extra memory"}, {`C:\$Mft`, "list of files"}, {`D:\VMs\a.VHDX`, "virtual machine"}, {`C:\Users\a\report.docx`, ""},
		{`C:\Windows\System32\config\SOFTWARE`, "Settings"},
	} {
		if got := acKnown(c.path); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Fatalf("%s: %q", c.path, got)
		}
	}
	if acServiceWhy([]string{"CDPUserSvc_4a1", "wuauserv"}) == "" {
		t.Fatal("a service is not known")
	}
}

// acExample is a busy computer with fictional files.
func acExample() acView {
	wave := func(base, by float64) []float64 {
		var out []float64
		for i := 0; i < acKeep; i++ {
			v := base + by*math.Sin(float64(i)/4) + by/2*math.Sin(float64(i)*1.7)
			out = append(out, math.Max(0, math.Min(1, v)))
		}
		return out
	}
	flat := make([]float64, acKeep)
	v := acView{Running: true, Names: true, Seconds: 60, Drives: []acDrive{
		{Number: 0, Name: "Example NVMe 500 GB", Letters: []string{"C"}, Read: 214e6, Write: 38e6, Wait: 1.4, Past: wave(0.62, 0.2), Waits: flat},
		{Number: 1, Name: "Example SSD 2 TB", Letters: []string{"D", "E"}, Read: 1.2e6, Write: 300e3, Past: wave(0.08, 0.06), Waits: flat},
		{Number: 2, Name: "Example HDD 4 TB", Letters: []string{"F"}, Past: flat, Waits: flat},
		{Number: 3, Name: "Example USB Drive", Letters: []string{"G"}, Write: 21e6, Wait: 120, Past: wave(0.95, 0.05), Waits: flat},
	}}
	v.Rows = []acRow{
		{Key: "defender", Name: "Microsoft Defender", Path: `C:\ProgramData\Microsoft\Windows Defender\Platform\MsMpEng.exe`, Real: true, Why: acPrograms[0].why, Drives: []int{0, 1}, Read: 612 * growMiB, Share: 0.46, With: []string{`C:\Users\Alex\Downloads\setup.iso`, `C:\Program Files\Example\data.bin`}},
		{Key: "copy", Name: "Windows Explorer", Path: `C:\Windows\explorer.exe`, Real: true, Why: "Writes Holiday 2026.mp4", Drives: []int{3}, Write: 104 * growMiB, Read: 0, Share: 0.31, With: []string{`G:\Holiday 2026.mp4`}},
		{Key: "windows", Name: "Windows", Why: "Windows uses the drive as extra memory. Closing programs helps", Drives: []int{0}, Read: 18 * growMiB, Write: 90 * growMiB, Share: 0.14, With: []string{`C:\pagefile.sys`, `C:\$LogFile`}},
		{Key: "chrome", Name: "Google Chrome", Path: `C:\Program Files\Google\Chrome\Application\chrome.exe`, Real: true, Why: "Keeps web pages and their data", Drives: []int{0}, Read: 2 * growMiB, Write: 11 * growMiB, Share: 0.06, With: []string{`C:\Users\Alex\AppData\Local\Google\Chrome\User Data\Default\History`}},
		{Key: "update", Name: "Windows Update", Path: `C:\Windows\System32\svchost.exe`, Real: true, Why: acServices["wuauserv"], Drives: []int{0}, Read: growMiB, Write: 3 * growMiB, Share: 0.03, With: []string{`C:\Windows\SoftwareDistribution\DataStore\DataStore.edb`}},
	}
	v.Lead = map[int]acLead{0: {v.Rows[0].Name, v.Rows[0].Why, 0.71}, 3: {"Windows Explorer", "Writes Holiday 2026.mp4", 0.98}}
	return v
}

func TestMoveWindowActivity(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts(), watch: acExample()}
	m := mvOpen(t, e)
	m.s.tabs.Pick(mvTabLive)
	m.shows("See what your drives are doing", "[Start watching]")
	m.shot("11-activity-start")
	if e.watched != 0 {
		t.Fatal("it started by itself")
	}
	m.press("Start watching")
	h := &m.s.live
	m.until("the numbers", func() bool { return len(h.view.Rows) > 0 && h.list != nil })
	m.shows("G: is busy", "Windows Explorer causes 98% of it. Writes Holiday 2026.mp4.", "[Stop]")
	m.shot("11-activity")
	if got := h.list.Order(); strings.Join(got, " ") != "defender copy windows chrome update" {
		t.Fatal(got)
	}
	h.list.OnSelect("windows")
	m.shows("Windows uses the drive as extra memory", `Uses most: C:\pagefile.sys, C:\$LogFile`)
	h.list.OnSelect("copy")
	m.press("Show in Explorer")
	if e.shown != `C:\Windows\explorer.exe` {
		t.Fatal(e.shown)
	}
	m.shot("11-activity-picked")
	h.files = true
	files := acExample()
	files.Rows = nil
	for _, f := range []struct {
		path, by string
		disk     int
		u        acUse
		share    float64
	}{
		{`C:\Users\Alex\Downloads\setup.iso`, "Microsoft Defender", 0, acUse{Read: 580 * growMiB}, 0.43},
		{`G:\Holiday 2026.mp4`, "Windows Explorer", 3, acUse{Write: 104 * growMiB}, 0.31},
		{`C:\pagefile.sys`, "Windows", 0, acUse{Read: 18 * growMiB, Write: 88 * growMiB}, 0.13},
		{`D:\VMs\Test server.vhdx`, "Virtual Machine Worker Process", 1, acUse{Read: 9 * growMiB, Write: 12 * growMiB}, 0.05},
		{`C:\$LogFile`, "Windows", 0, acUse{Write: 2 * growMiB}, 0.01},
	} {
		files.Rows = append(files.Rows, acRow{Key: f.path, Name: acFileName(f.path), Path: f.path, Real: true, Why: acWhyFile(f.path, f.by, f.u), Drives: []int{f.disk}, Read: f.u.Read, Write: f.u.Write, Share: f.share, With: []string{f.by}})
	}
	h.order = nil
	m.s.showActivity(files)
	h.list = nil
	m.s.render()
	h.list.OnSelect(`D:\VMs\Test server.vhdx`)
	m.shows("The disk of a virtual machine", "Used by: Virtual Machine Worker Process")
	m.shot("11-activity-files")
	h.files, h.order, h.sel = false, nil, ""
	m.s.showActivity(acExample())
	m.s.render()
	h.list.OnSelect("copy")
	// The numbers change, the page and the picked row stay.
	list, cards := h.list, h.drives
	next := acExample()
	next.Rows = next.Rows[2:]
	next.Rows[0].Share = 0.9
	m.s.showActivity(next)
	if h.list != list || h.drives != cards || h.list.Order()[0] != "windows" {
		t.Fatal("the page was built again")
	}
	m.shows("Windows Explorer")
	h.drives.pick(0)
	m.until("one drive", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.asked.Disk == 0 })
	m.until("its headline", func() bool { return strings.HasPrefix(h.title.Text, "C: is busy") })
	h.drives.pick(0)
	if h.disk != -1 {
		t.Fatal("a second click does not show all")
	}
	m.press("Stop")
	m.until("the end", func() bool { return !h.view.Running && !h.busy })
	if m.shows("[Start again]"); len(h.list.Order()) != 5 {
		t.Fatal("stopping emptied the list")
	}
	for _, size := range []ui.Size{{W: 760, H: 520}, {W: 1500, H: 900}} {
		m.u.Resize(size)
		nativeuitest.Render(t, m.u, size, fmt.Sprintf("11-activity-%.0f", size.W))
	}
	// Without administrator rights only the drives are known.
	m.s.shell.Limited = true
	v := acExample()
	v.Names, v.Rows, v.Lead = false, nil, nil
	m.s.showActivity(v)
	m.s.render()
	m.shows("only the drives are shown", "[Restart as administrator]", "G: is busy")
	m.u.Resize(ui.Size{W: 980, H: 720})
	m.shot("11-activity-plain")
}

func TestMoveActivityHeadline(t *testing.T) {
	v := acExample()
	if a, b := acHeadline(v, 2); a != "F: is resting" || b == "" {
		t.Fatal(a, b)
	}
	for i := range v.Drives[3].Waits {
		v.Drives[3].Waits[i] = 120
	}
	if _, b := acHeadline(v, -1); !strings.Contains(b, "Each request takes 120 ms") {
		t.Fatal(b)
	}
	for i := range v.Drives {
		v.Drives[i].Past = make([]float64, 9)
	}
	if a, _ := acHeadline(v, -1); a != "All drives are resting" {
		t.Fatal(a)
	}
}
