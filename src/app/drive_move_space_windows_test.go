//go:build drivetoolkit

package main

// Reads the folders of the build machine and lets Windows clean up one kind
// of file there. Runs only when asked to, on a throwaway machine.

import (
	"context"
	"encoding/binary"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/win32"
)

func spLab(t *testing.T) *mvWindows {
	t.Helper()
	if os.Getenv("DRIVE_TOOLKIT_SPACE") == "" {
		t.Skip("DRIVE_TOOLKIT_SPACE is not set")
	}
	return mvLabApp(t)
}

func TestMoveSpaceReadsFoldersForReal(t *testing.T) {
	spLab(t)
	dir := t.TempDir()
	write := func(name string, size int64) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`a\large.bin`, 3*growMiB)
	write(`a\b\other.bin`, 2*growMiB)
	for _, n := range []string{"1", "2", "3"} {
		write(`a\b\small`+n, 8192)
	}
	if err := os.Link(filepath.Join(dir, `a\large.bin`), filepath.Join(dir, `a\b\same.bin`)); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", filepath.Join(dir, "elsewhere"), `C:\Windows`).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	x, err := spWalk(dir, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	x.finish(0)
	if n := x.nodes[x.root]; n.Bytes != 5*growMiB+3*8192 || n.Files != 5 {
		t.Fatalf("%d bytes in %d files", n.Bytes, n.Files)
	}
	if x.again != 3*growMiB || x.sizes[x.root] != x.nodes[x.root].Bytes || x.nodes[x.root].Dirs != 2 {
		t.Fatalf("again %d, length %d, %d folders", x.again, x.sizes[x.root], x.nodes[x.root].Dirs)
	}
	if kids := x.items(x.root); len(kids) != 1 || x.path(kids[0]) != filepath.Join(dir, "a") {
		t.Fatalf("%d entries", len(kids))
	}
	if n := x.nodes[x.find(filepath.Join(dir, `a\b\other.bin`))]; time.Since(time.Unix(int64(n.When), 0)) > time.Hour {
		t.Fatalf("changed %d", n.When)
	}
	if _, err := spWalk(filepath.Join(dir, "missing"), &atomic.Bool{}, func(int64, int64) {}); err == nil {
		t.Fatal("a missing folder reads as empty")
	}
}

// Windows keeps many of its own files packed, with the data out of the
// folder's sight.
func TestMoveSpaceCountsPackedFilesForReal(t *testing.T) {
	spLab(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "packed.bin")
	data := make([]byte, 8*growMiB)
	rand.New(rand.NewSource(5)).Read(data[:4*growMiB])
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := mvRun(context.Background(), "compact.exe", "/c", "/exe:xpress16k", path)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := spList(`\\?\`+dir+`\`, make([]uint64, 8<<10))
	if err != nil || len(entries) != 1 {
		t.Fatalf("%+v %v", entries, err)
	}
	x, err := spWalk(dir, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	x.finish(0)
	got := x.nodes[x.root].Bytes
	t.Logf("%sthe folder says %+v, the file %d, counted %d", out, entries[0], spPacked(path), got)
	if got < 4*growMiB || got > 5*growMiB {
		t.Fatalf("%d bytes counted for 4 MB of content that cannot be packed", got)
	}
}

// Everything done is in one log, and Open logs shows it in Explorer (rules
// 468, 470).
func TestMoveSpaceLogForReal(t *testing.T) {
	spLab(t)
	// Explorer keeps the folder open, so it stays on the throwaway machine.
	base := filepath.Join(os.TempDir(), "Drive Toolkit test", strconv.FormatInt(time.Now().UnixNano(), 36))
	a := &application{admin: isAdministrator(), powerShellPath: powershellPath(), shutdown: make(chan struct{})}
	a.update.appDataRoot, a.update.logsDir = base, filepath.Join(base, "Logs, new")
	m := &mvWindows{app: a}
	media := filepath.Join(base, "Media")
	if err := os.MkdirAll(media, 0700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.jpg", "b.pdf"} {
		if err := os.WriteFile(filepath.Join(media, n), []byte(n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rest := func() {
		t.Helper()
		for limit := time.Now().Add(20 * time.Second); m.FilesStatus().Running; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(limit) {
				t.Fatal("it does not end")
			}
		}
		time.Sleep(200 * time.Millisecond) // the log follows
	}
	plan := flPlan{Do: flSort, Root: media, Steps: []flStep{{From: filepath.Join(media, "a.jpg"), To: filepath.Join(media, "Pictures", "a.jpg")}, {From: filepath.Join(media, "gone.pdf"), To: filepath.Join(media, "Documents", "gone.pdf")}}}
	if err := m.FilesRun(plan); err != nil {
		t.Fatal(err)
	}
	rest()
	journal, _, _ := m.FilesLast()
	if err := m.FilesUndo(journal); err != nil {
		t.Fatal(err)
	}
	rest()
	if err := m.Scan(media); err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(20 * time.Second); m.ScanStatus().Running && time.Now().Before(limit); time.Sleep(20 * time.Millisecond) {
	}
	raw, err := os.ReadFile(m.record().path())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", raw)
	for _, want := range []string{"Sort into folders: " + media, "Finished, 1 item done, 1 not.", "Undo: Sort into folders", "Look at what uses the space of " + media} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%q is missing", want)
		}
	}
	all, _ := filepath.Glob(filepath.Join(a.update.logsDir, dlDetails, "*Sort into folders*.txt"))
	if len(all) != 2 {
		t.Fatal(all)
	}
	if raw, _ := os.ReadFile(all[0]); !strings.Contains(string(raw), "gone.pdf") || !strings.Contains(string(raw), "a.jpg") {
		t.Errorf("%s", raw)
	}
	if err := m.showLog(); err != nil {
		t.Fatal(err)
	}
}

func spLongName(t *testing.T, path string) string {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	long := make([]uint16, windows.MAX_LONG_PATH)
	if _, err := windows.GetLongPathName(p, &long[0], uint32(len(long))); err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(long)
}

// The file table must say the same about files with several names, packed
// ones, holes, further streams and links to other places.
func TestMoveSpaceReadsTheFileTableForReal(t *testing.T) {
	spLab(t)
	dir := spLongName(t, t.TempDir()) // the table knows no short names
	run := func(program string, arguments ...string) {
		t.Helper()
		if out, err := mvRun(context.Background(), program, arguments...); err != nil {
			t.Fatalf("%s: %v %s", program, err, out)
		}
	}
	noise := make([]byte, 6*growMiB)
	rand.New(rand.NewSource(6)).Read(noise)
	files := map[string]int64{}
	write := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		files[path] = 0
		return path
	}
	plain := write(`plain ünit 日本.bin`, noise)
	wof := write(`packed.bin`, append(noise[:2*growMiB:2*growMiB], make([]byte, 6*growMiB)...))
	run("compact.exe", "/c", "/exe:lzx", wof)
	squeezed := write(`compressed.bin`, append(noise[:growMiB:growMiB], make([]byte, 6*growMiB)...))
	run("compact.exe", "/c", squeezed)
	sparse := write(`holes.bin`, noise[:growMiB])
	run("fsutil.exe", "sparse", "setflag", sparse)
	run("fsutil.exe", "file", "seteof", sparse, strconv.FormatInt(512*growMiB, 10))
	tiny := write(`sub\tiny.txt`, []byte("kept in the table"))
	named := filepath.Join(dir, `sub\second name.bin`)
	if err := os.Link(plain, named); err != nil {
		t.Fatal(err)
	}
	streams := write(`streams.txt`, []byte("x"))
	if err := os.WriteFile(streams+":more", noise[:3*growMiB], 0600); err != nil {
		t.Fatal(err)
	}
	gone := write(`gone.bin`, noise)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd.exe", "/c", "mklink", "/J", filepath.Join(dir, "elsewhere"), `C:\Windows`).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	letter := dir[:1]
	x, err := spTable(letter, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	x.finish(0)
	// NTFS sorts a file's names itself, so either may come first.
	shown, other := plain, named
	if x.find(plain) < 0 {
		shown, other = named, plain
	}
	for path, want := range map[string]int64{shown: 6 * growMiB, wof: spPacked(wof), squeezed: spPacked(squeezed), sparse: spPacked(sparse), tiny: 0, streams: 3 * growMiB} {
		id := x.find(path)
		if id < 0 {
			t.Fatalf("%s is missing", path)
		}
		got := x.nodes[id].Bytes
		t.Logf("%s: %d, Windows says %d", path, got, want)
		if off := got - want; off < -8192 || off > 8192 {
			t.Errorf("%s takes %d, not %d", path, got, want)
		}
	}
	for path, want := range map[string]int64{shown: 6 * growMiB, wof: 8 * growMiB, squeezed: 7 * growMiB, sparse: 512 * growMiB, tiny: 17, streams: 1} {
		if got := x.sizes[x.find(path)]; got != want {
			t.Errorf("%s is %d long, not %d", path, got, want)
		}
	}
	if x.again < 6*growMiB {
		t.Errorf("further names would add %d", x.again)
	}
	if x.find(gone) >= 0 || x.find(other) >= 0 {
		t.Error("a deleted file or a second name is counted")
	}
	if id := x.find(filepath.Join(dir, "elsewhere")); id < 0 || x.nodes[id].Files != 0 {
		t.Error("the link counts what it leads to")
	}
	if id := x.find(dir); x.nodes[id].Files != 6 {
		t.Errorf("%d files", x.nodes[id].Files)
	}
}

// spKept is what Windows keeps on a drive outside every folder: the unused
// part of its reserve for updates.
func spKept(t *testing.T, letter string) int64 {
	t.Helper()
	kept := int64(0)
	reserve, err := mvRun(context.Background(), "fsutil.exe", "storagereserve", "query", letter+":")
	t.Logf("%v\n%s", err, reserve)
	for _, block := range strings.Split(reserve, "Reserve ID")[1:] {
		size := map[string]int64{}
		for _, m := range regexp.MustCompile(`Space (Guarantee|Used)\s*:\s*0x([0-9a-fA-F]+)`).FindAllStringSubmatch(block, -1) {
			size[m[1]], _ = strconv.ParseInt(m[2], 16, 64)
		}
		if left := size["Guarantee"] - size["Used"]; left > 0 {
			kept += left
		}
	}
	report, err := mvRun(context.Background(), "fsutil.exe", "volume", "allocationreport", letter+":")
	t.Logf("%v\n%s", err, report)

	path, _ := windows.UTF16PtrFromString(`\\.\` + letter + `:`)
	h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	raw := make([]byte, 128) // NTFS_VOLUME_DATA_BUFFER
	var got uint32
	if err := windows.DeviceIoControl(h, replFsctlGetNtfsVolumeData, nil, 0, &raw[0], uint32(len(raw)), &got, nil); err != nil {
		t.Fatal(err)
	}
	table := int64(binary.LittleEndian.Uint64(raw[56:]))
	t.Logf("reserve %s, file table %s", spSize(kept), spSize(table))
	return kept
}

func TestMoveSpaceOfTheWindowsDriveForReal(t *testing.T) {
	m := spLab(t)
	for number := 0; number < 4; number++ {
		t.Logf("health of disk %d: %+v", number, hpReadDrive(number, "", ""))
	}
	letter := mvSystemDrive()[:1]
	scan := func() spScan {
		t.Helper()
		if err := m.Scan(letter); err != nil {
			t.Fatal(err)
		}
		st := m.ScanStatus()
		for ; st.Running; st = m.ScanStatus() {
			time.Sleep(50 * time.Millisecond)
		}
		if st.Error != "" || st.Index == nil {
			t.Fatalf("%+v", st)
		}
		t.Logf("from the file table: %t, %s in %d files, %s", st.Table, spSize(st.Bytes), st.Files, st.Took.Round(time.Millisecond))
		return st
	}
	st := scan()
	x := st.Index
	if !st.Table {
		t.Fatal("the file table was not read")
	}
	if again := scan(); len(st.Past) != 0 || len(again.Past) != 1 || again.Past[0].Used == 0 {
		t.Fatalf("%d and %d earlier scans", len(st.Past), len(again.Past))
	}
	missing := int64(0)
	for _, k := range x.items(x.root) {
		t.Logf("%10s  %s (shut %t)", spSize(x.nodes[k].Bytes), x.path(k), x.has(k, spShut))
		if x.name(k) == spKeptName {
			missing = x.nodes[k].Bytes
		}
	}
	for _, f := range []func(){func() { x.search(x.root, spFilter{Text: "e"}, spMostFiles, time.Now()) }, func() { x.types(x.root) }, func() { x.ages(x.root, time.Now()) }} {
		began := time.Now()
		f()
		t.Logf("a view takes %s", time.Since(began).Round(time.Millisecond))
	}

	// The largest folder again, folder by folder as before 0.7.0. The whole
	// drive took 6 min 24 s that way and 3.5 s from the table.
	part := x.find(letter + `:\Program Files`)
	if part < 0 {
		t.Fatal("no Program Files")
	}
	began := time.Now()
	w, err := spWalk(letter+`:\Program Files`, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	w.finish(0)
	t.Logf("folder by folder: %s in %d files, %s", spSize(w.nodes[w.root].Bytes), w.nodes[w.root].Files, time.Since(began).Round(time.Millisecond))
	if a, b := int64(x.nodes[part].Files), int64(w.nodes[w.root].Files); a < b-b/50 || a > b+b/50 {
		t.Errorf("%d files, folder by folder %d", a, b)
	}
	// Every large file must be there with the size Windows tells for it.
	checked, wrong := 0, 0
	for _, i := range w.search(w.root, spFilter{}, 3000, time.Now()).IDs {
		path := w.path(i)
		takes := spPacked(path)
		if takes == 0 {
			continue // Windows keeps it shut, or it is gone
		}
		checked++
		at := x.find(path)
		if at >= 0 && spAbs(x.nodes[at].Bytes-takes) <= takes/50+64<<10 {
			continue
		}
		got := int64(-1)
		if at >= 0 {
			got = x.nodes[at].Bytes
		}
		if wrong++; wrong <= 20 {
			t.Logf("%d, Windows says %d: %s", got, takes, path)
		}
	}
	t.Logf("%d of the %d largest files differ", wrong, checked)
	if checked < 1000 || wrong > checked/50 {
		t.Errorf("%d of %d large files differ", wrong, checked)
	}

	// The sizes must be believable: neither twice what is used nor half.
	// Windows counts its reserve as used, and no folder lists it.
	kept := spKept(t, letter)
	listed := st.Bytes - missing
	if off := listed + kept - st.Used; off > st.Used/20 || off < -st.Used/20 {
		t.Fatalf("found %s, %s not listed (Windows keeps %s), but %s is used", spSize(st.Bytes), spSize(missing), spSize(kept), spSize(st.Used))
	}
	if err := m.Scan(letter); err != nil {
		t.Fatal(err)
	}
	m.StopScan()
	if m.ScanStatus().Running {
		t.Fatal("the scan does not stop")
	}
}

func TestMoveSpaceCleansOnlyWhatIsTickedForReal(t *testing.T) {
	m := spLab(t)
	letter := mvSystemDrive()[:1]
	old := time.Now().Add(-60 * 24 * time.Hour)
	make1 := func(path string, when time.Time) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, 5*growMiB), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return path
	}
	windir := os.Getenv("SystemRoot")
	gone := make1(filepath.Join(windir, "Temp", "drive-toolkit-old.tmp"), old)
	fresh := make1(filepath.Join(windir, "Temp", "drive-toolkit-new.tmp"), time.Now())
	kept := make1(filepath.Join(windir, "Minidump", "drive-toolkit.dmp"), old)
	mine := make1(filepath.Join(mvSystemDrive(), "drive-toolkit-own", "file.tmp"), old)
	defer os.RemoveAll(filepath.Dir(mine))
	defer os.Remove(fresh)

	wait := func(limit time.Duration, ready func(spCleanStatus) bool) spCleanStatus {
		t.Helper()
		for end := time.Now().Add(limit); ; time.Sleep(200 * time.Millisecond) {
			st := m.CleanStatus()
			if ready(st) {
				return st
			}
			if time.Now().After(end) {
				t.Fatalf("still busy: %+v", st)
			}
		}
	}
	began := time.Now()
	if err := m.Measure(letter); err != nil {
		t.Fatal(err)
	}
	st := wait(8*time.Minute, func(st spCleanStatus) bool { return !st.Running })
	t.Logf("measured in %s", time.Since(began).Round(time.Millisecond))
	sizes := map[string]int64{}
	for _, i := range st.Items {
		t.Logf("%-32s state %d, %d bytes %s", i.Key, i.State, i.Bytes, i.Error)
		sizes[i.Key] = i.Bytes
	}
	if sizes["Temporary Files"] < 5*growMiB {
		t.Fatal("the old temporary file was not found")
	}
	if err := m.Clean(letter, []string{"Temporary Files"}); err != nil {
		t.Fatal(err)
	}
	st = wait(5*time.Minute, func(st spCleanStatus) bool { return !st.Running })
	for _, i := range st.Items {
		if (i.State == spCleaned) != (i.Key == "Temporary Files") {
			t.Fatalf("%+v", i)
		}
	}
	if !st.Done || st.Cleaning {
		t.Fatalf("%+v", st)
	}
	t.Logf("freed %d, free %d", st.Freed, st.Free)
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Fatalf("the old temporary file is still there: %v", err)
	}
	for _, path := range []string{fresh, kept, mine} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("removed something nobody ticked: %v", err)
		}
	}
	os.Remove(kept)
	if m.app.beginCriticalOperation() {
		m.app.endCriticalOperation()
	} else {
		t.Fatal("an update can never be installed after a clean-up")
	}
}

// A folder is found by its local and by its network path (rule 454), also
// when names in it are longer than Windows' old limit.
func TestMoveSpaceScansOneFolderForReal(t *testing.T) {
	m := spLab(t)
	root := filepath.Join(mvSystemDrive(), "drive-toolkit-folder")
	defer os.RemoveAll(`\\?\` + root)
	deep := `\\?\` + filepath.Join(root, strings.Repeat("a", 120), strings.Repeat("b", 120), strings.Repeat("c", 60))
	if err := os.MkdirAll(deep, 0700); err != nil {
		t.Fatal(err)
	}
	for path, size := range map[string]int64{deep + `\long.bin`: 3 * growMiB, `\\?\` + root + `\setup.exe`: 2 * growMiB} {
		if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, place := range []string{root, `\\localhost\` + root[:1] + `$` + root[2:]} {
		if err := m.Scan(place); err != nil {
			t.Fatal(err)
		}
		st := m.ScanStatus()
		for end := time.Now().Add(time.Minute); st.Running && time.Now().Before(end); st = m.ScanStatus() {
			time.Sleep(50 * time.Millisecond)
		}
		if st.Index == nil || st.Letter != place || st.Files != 2 || st.Bytes != 5*growMiB {
			t.Fatalf("%s: %+v", place, st)
		}
		if id := st.Index.find(place + `\setup.exe`); id < 0 || st.Index.path(id) != place+`\setup.exe` {
			t.Fatal(place, id)
		}
	}
	if err := m.Scan(root + `\not there`); err != nil {
		t.Fatal(err)
	}
	for m.ScanStatus().Running {
		time.Sleep(50 * time.Millisecond)
	}
	if st := m.ScanStatus(); st.Error == "" || st.Index != nil {
		t.Fatalf("a missing folder: %+v", st)
	}
}

// What the app says other programs show more is what counting every name of
// every file gives (rule 456).
func TestMoveSpaceKnowsWhatCountingEveryNameGivesForReal(t *testing.T) {
	spLab(t)
	windir := os.Getenv("SystemRoot")
	x, err := spWalk(windir, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	x.finish(0)
	naive, named := int64(0), int64(0)
	cluster := spCluster(windir[:1])
	if cluster < 512 {
		t.Fatal("no cluster size", cluster)
	}
	_ = filepath.WalkDir(`\\?\`+windir, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if n := spPacked(path); n > 700 { // less is kept in the file table
				naive += (n + cluster - 1) / cluster * cluster
			}
		}
		return nil
	})
	// How far the folders' own notes of the sizes are from the files.
	buffer := make([]uint64, 64<<10/8)
	more, less, shown := int64(0), int64(0), 0
	_ = filepath.WalkDir(`\\?\`+windir, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		entries, _ := spList(path+`\`, buffer)
		for _, e := range entries {
			if e.dir || e.packed {
				continue
			}
			named += e.bytes
			n := spPacked(path + `\` + e.name)
			if off := e.bytes - n; off > cluster && n > 700 {
				more += off
				if shown++; shown <= 15 {
					t.Logf("the folder says %d, the file %d of %d: %s", e.bytes, n, e.long, path+`\`+e.name)
				}
			} else if off < -cluster {
				less -= off
			} else if n == 0 && e.bytes > growMiB {
				t.Logf("not told, the folder says %d: %s", e.bytes, path+`\`+e.name)
			}
		}
		return nil
	})
	t.Logf("the folders say %s, too much %s, too little %s", spSize(named), spSize(more), spSize(less))
	once := x.nodes[x.root].Bytes
	t.Logf("once %s, further names %s, every name counted %s", spSize(once), spSize(x.again), spSize(naive))
	if x.again < 100*growMiB {
		t.Fatal("hardly any file of Windows has several names")
	}
	if off := once + x.again - naive; off > naive/25 || off < -naive/25 {
		t.Fatalf("off by %d MB", off/growMiB)
	}
}

// everyName is the plain way of other programs: each name of each file under a
// folder counts. The result is by the folder's own entries.
func everyName(root string, cluster int64) (sum map[string]int64, missed int64) {
	type found struct{ top, path string }
	var (
		work = make(chan found, 1024)
		mu   sync.Mutex
		wait sync.WaitGroup
	)
	sum = map[string]int64{}
	for i := 0; i < 16; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			own := map[string]int64{}
			for f := range work {
				if n := spPacked(f.path); n > 700 { // less is kept in the file table
					own[f.top] += (n + cluster - 1) / cluster * cluster
				}
			}
			mu.Lock()
			for k, n := range own {
				sum[k] += n
			}
			mu.Unlock()
		}()
	}
	long := `\\?\` + root
	_ = filepath.WalkDir(long, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			missed++
		} else if d.Type().IsRegular() {
			work <- found{strings.SplitN(path[len(long)+1:], `\`, 2)[0], path}
		}
		return nil
	})
	close(work)
	wait.Wait()
	return sum, missed
}

// James, 2026-12-24: "treesize and toolkit show different sizes for the same
// directories". Folder by folder, what the app shows with every name counted
// is what a plain count of every name finds, so no file is missed and none is
// in a wrong folder (rule 457).
func TestMoveSpaceExplainsEachFolderForReal(t *testing.T) {
	spLab(t)
	letter := os.Getenv("SystemDrive")[:1]
	x, err := spTable(letter, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	x.finish(0)
	y := x.every()
	if y.nodes[y.root].Bytes != x.nodes[x.root].Bytes+x.again || y.nodes[y.root].Files != x.nodes[x.root].Files+int32(len(x.links)) {
		t.Fatalf("every name: %+v, once: %+v, %d", y.nodes[y.root], x.nodes[x.root], x.again)
	}
	for _, name := range []string{"Program Files (x86)", "Windows", "Program Files"} {
		root := letter + `:\` + name
		id := x.find(root)
		if id < 0 {
			t.Error("missing:", root)
			continue
		}
		start := time.Now()
		plain, missed := everyName(root, spCluster(letter))
		sum := int64(0)
		for top, want := range plain {
			sum += want
			at := y.find(root + `\` + top)
			if at < 0 {
				t.Errorf("%s\\%s is missing", root, top)
				continue
			}
			if off := y.nodes[at].Bytes - want; off > 64*growMiB || off < -64*growMiB {
				t.Logf("%s\\%s: %s, a plain count %s", root, top, spSize(y.nodes[at].Bytes), spSize(want))
			}
		}
		once, every := x.nodes[id].Bytes, y.nodes[id].Bytes
		t.Logf("%s: once %s, every name %s, a plain count %s (%d not opened, %d s)", root, spSize(once), spSize(every), spSize(sum), missed, int(time.Since(start).Seconds()))
		if every != once+x.further(id) {
			t.Errorf("%s: two ways to count differ: %d and %d", root, every, once+x.further(id))
		}
		if off := every - sum; off > sum/50 || off < -sum/50 {
			t.Errorf("%s is off by %d MB", root, off/growMiB)
		}
	}
}

// The letters are known without asking any drive (rule 461), and the finest
// map of a real Windows drive is drawn quickly (rule 462).
func TestMoveSpaceDrawsTheFinestMapForReal(t *testing.T) {
	m := spLab(t)
	letters, err := m.Letters()
	if err != nil {
		t.Fatal(err)
	}
	asked, err := m.Volumes()
	if err != nil || len(asked) == 0 || len(asked) > len(letters) {
		t.Fatal(asked, letters, err)
	}
	for _, v := range letters {
		if v.Letter == "" || v.Label != "" || v.Bytes != 0 {
			t.Fatalf("%+v", v)
		}
	}
	for _, v := range asked {
		if v.Bytes == 0 {
			t.Fatalf("%+v", v)
		}
	}
	letter := mvSystemDrive()[:1]
	if err := m.Scan(letter); err != nil {
		t.Fatal(err)
	}
	st := m.ScanStatus()
	for ; st.Running; st = m.ScanStatus() {
		time.Sleep(50 * time.Millisecond)
	}
	if st.Index == nil || st.Volume.Letter != letter || st.Volume.Bytes == 0 {
		t.Fatalf("%+v", st)
	}
	b, err := win32.NewBitmap(1900, 1000, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s := newMoveScreen(m, nil)
	x := &ui.Ctx{Theme: ui.Light}
	for _, detail := range []int{spDetailMore, spDetailAll} {
		s.space.x, s.space.opt.Detail, s.space.sel = st.Index, detail, -1
		w := s.mapOf(st.Index.root, false)
		var layout, took time.Duration
		b.Paint(func(c ui.Canvas) {
			began := time.Now()
			w.Layout(x, ui.Rect{W: 1900, H: 1000})
			layout, began = time.Since(began), time.Now()
			w.Paint(x, c)
			took = time.Since(began)
		})
		t.Logf("detail %d: laid out in %s, drawn in %s", detail, layout, took)
		if d, ok := w.(*spDeep); ok {
			t.Logf("%d blocks, the smallest of %.0f square pixels", len(d.boxes), d.least)
			if took > 700*time.Millisecond || len(d.boxes) < 500 {
				t.Fatal("too slow, or hardly anything is drawn")
			}
		}
	}
}
