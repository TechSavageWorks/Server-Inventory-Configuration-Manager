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
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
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
	root, err := spRead(dir, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	root.sum()
	if root.Bytes != 5*growMiB+3*8192 || root.Files != 5 {
		t.Fatalf("%d bytes in %d files", root.Bytes, root.Files)
	}
	if got := root.Kids[0].path(); got != filepath.Join(dir, "a") || len(root.Kids) != 1 {
		t.Fatalf("%s, %d entries", got, len(root.Kids))
	}
	if _, err := spRead(filepath.Join(dir, "missing"), &atomic.Bool{}, func(int64, int64) {}); err == nil {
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
	root, err := spRead(dir, &atomic.Bool{}, func(int64, int64) {})
	if err != nil {
		t.Fatal(err)
	}
	root.sum()
	t.Logf("%sthe folder says %+v, the file %d, counted %d", out, entries[0], spPacked(path), root.Bytes)
	if root.Bytes < 4*growMiB || root.Bytes > 5*growMiB {
		t.Fatalf("%d bytes counted for 4 MB of content that cannot be packed", root.Bytes)
	}
}

// spKept is what Windows keeps on a drive outside every folder: the unused
// part of its reserve for updates, and the table of all files.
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
	return kept + table
}

func TestMoveSpaceOfTheWindowsDriveForReal(t *testing.T) {
	m := spLab(t)
	for number := 0; number < 4; number++ {
		t.Logf("health of disk %d: %+v", number, hpReadDrive(number))
	}
	letter := mvSystemDrive()[:1]
	began := time.Now()
	if err := m.Scan(letter); err != nil {
		t.Fatal(err)
	}
	st := m.ScanStatus()
	for ; st.Running; st = m.ScanStatus() {
		time.Sleep(200 * time.Millisecond)
	}
	if st.Error != "" || st.Root == nil {
		t.Fatalf("%+v", st)
	}
	t.Logf("%s in %d files, %s", spSize(st.Bytes), st.Files, time.Since(began).Round(time.Millisecond))
	missing := int64(0)
	for _, k := range st.Root.Kids {
		t.Logf("%10s  %s (shut %t)", spSize(k.Bytes), k.path(), k.Shut)
		if k.Rest && k.Files == 0 {
			missing = k.Bytes
		}
		if k.Name == "Windows" {
			for _, w := range k.Kids[:6] {
				t.Logf("            %10s  %s", spSize(w.Bytes), w.path())
			}
		}
	}
	// The sizes must be believable: neither twice what is used nor half.
	// Windows counts its reserve and its file table as used, and no folder
	// lists them.
	kept := spKept(t, letter)
	listed := st.Bytes - missing
	type file struct {
		path         string
		bytes, takes int64
	}
	var wrong []file
	var walk func(*spItem)
	walk = func(i *spItem) {
		for _, k := range i.Kids {
			walk(k)
		}
		if !i.Dir && !i.Rest {
			if takes := spPacked(i.path()); takes != i.Bytes {
				wrong = append(wrong, file{i.path(), i.Bytes, takes})
			}
		}
	}
	walk(st.Root)
	sort.Slice(wrong, func(a, b int) bool { return wrong[a].bytes-wrong[a].takes > wrong[b].bytes-wrong[b].takes })
	for i, w := range wrong {
		if i < 10 || i > len(wrong)-10 {
			t.Logf("listed as %d, takes %d: %s", w.bytes, w.takes, w.path)
		}
	}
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
