//go:build drivetoolkit

package main

// Runs on real Windows storage, only when asked to: with virtual disks on a
// throwaway build machine (scripts/Test-DriveToolkit.ps1), or as a whole move
// inside a test VM. Both erase the named disk.

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func mvLabApp(t *testing.T) *mvWindows {
	t.Helper()
	if !isAdministrator() {
		t.Fatal("run this as administrator")
	}
	dir := t.TempDir()
	a := &application{admin: true, powerShellPath: powershellPath(), shutdown: make(chan struct{})}
	a.update.appDataRoot, a.update.logsDir = dir, dir
	a.update.updateLogPath = dir + `\window.log`
	return &mvWindows{app: a}
}

func mvLabNumber(t *testing.T, name string) int {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skip(name + " is not set")
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMoveReadsThisComputer(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_READ") == "" {
		t.Skip("DRIVE_TOOLKIT_READ is not set")
	}
	m := mvLabApp(t)
	lkTimes(t, m)
	f := lkSame(t, m)
	source, part := f.source()
	if source == nil || part.Used <= 0 || part.Cluster == 0 || part.GUID == "" && source.Style == "GPT" {
		t.Fatalf("%+v", f)
	}
	if f.UEFI != (source.Style == "GPT") { // Windows itself starts from GPT only with UEFI
		t.Fatalf("UEFI %t with a %s drive", f.UEFI, source.Style)
	}
	for _, d := range f.Disks {
		t.Logf("%+v", d)
	}
}

// TestMoveVirtualDisks moves drive letter DRIVE_TOOLKIT_LETTER of one virtual
// disk to the disk DRIVE_TOOLKIT_TARGET, as a move of Windows does up to the
// start files, which need a Windows.
func TestMoveVirtualDisks(t *testing.T) {
	target := mvLabNumber(t, "DRIVE_TOOLKIT_TARGET")
	m, ctx := mvLabApp(t), context.Background()
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	f.Letter, f.UEFI, f.Block = os.Getenv("DRIVE_TOOLKIT_LETTER"), true, ""
	for i := range f.Disks {
		if f.Disks[i].Bus == "File Backed Virtual" {
			f.Disks[i].Bus = "NVMe"
		} else {
			f.Disks[i].ReadOnly = true // never a real drive
		}
	}
	plan, err := mvMakePlan(mvCheckDisks(f), target, 0)
	if err != nil {
		t.Fatal(err)
	}
	volumes := []string{}
	for _, p := range plan.Source.Parts {
		if mvCopied(p) {
			volumes = append(volumes, p.Volume)
		}
	}
	set, err := vssCreateSnapshotSet(volumes)
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	made, err := m.script(ctx, "Prepare", map[string]any{"target": plan.Target, "parts": plan.Parts})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range made.Parts {
		if p.Offset != plan.Parts[i].Offset || p.Bytes != plan.Parts[i].Bytes || p.GUID == "" || (p.Volume == "") != (p.Kind == "reserved") {
			t.Fatalf("%+v", p)
		}
		if p.From != 0 {
			var volume string
			for _, old := range plan.Source.Parts {
				if old.Number == p.From {
					volume = old.Volume
				}
			}
			c, err := mvOpenCopy(ctx, set.Devices[volume])
			if err != nil {
				t.Fatal(err)
			}
			err = mvWriteCopy(ctx, c, p, func(string, int64) {})
			lkWide(t, c, set.Devices[volume])
			c.close()
			if err != nil {
				t.Fatal(err)
			}
			if err := mvExtend(p, plan.Target.Sector); err != nil {
				t.Fatal(err)
			}
			t.Logf("%s %s from %s", p.Kind, p.Volume, volume)
		}
		switch p.Kind {
		case "start":
			err = mvSetType(p, mvEFIType, 0)
		case "recovery":
			err = mvSetType(p, mvRecoveryType, mvNoLetter|mvRequired)
		}
		if err != nil {
			t.Fatalf("%s: %v", p.Kind, err)
		}
		if info, err := mvPartitionInfo(p.Volume); p.Volume != "" && (err != nil || info.guid() != p.GUID) {
			t.Fatalf("%s %+v %v", p.Kind, info, err)
		}
	}

	// Files change on both sides; the catch-up makes the copy equal again.
	plan.Parts = made.Parts
	for _, p := range plan.Source.Parts {
		if mvCopied(p) {
			mvLabChange(t, p.Letter+`:\`)
		}
	}
	for _, p := range plan.Parts {
		if p.From != 0 {
			if err := mvWithLetter(p.Volume, func(root string) error { return os.WriteFile(root+"only on the copy.txt", []byte("x"), 0644) }); err != nil {
				t.Fatal(err)
			}
		}
	}
	steps := []int{}
	sync := func(copied *mvMoved, whole bool) (mvStatus, time.Duration) {
		t.Helper()
		steps = nil
		began := time.Now()
		if err := m.syncCopy(ctx, &plan, copied, whole, func(n int) { steps = append(steps, n) }, t.Logf); err != nil {
			t.Fatal(err)
		}
		return m.Status(), time.Since(began)
	}
	st, _ := sync(nil, false)
	if len(steps) != 3 || !st.Erased || st.Changed == 0 || st.Changed > 400*growMiB || st.Quick || !strings.Contains(st.Why, mvNotDone) {
		t.Fatalf("%v %+v", steps, st)
	}
	t.Logf("%s changed", vmFormatBytes(st.Changed))
	mvLabQuick(t, m, plan, sync)
	if err := mvReopen(plan); err != nil {
		t.Fatal(err)
	}
	for _, p := range plan.Parts {
		if p.Kind != "start" && p.Kind != "recovery" {
			continue
		}
		if err := mvWithLetter(p.Volume, func(root string) error { return os.WriteFile(root+"again.txt", []byte("x"), 0644) }); err != nil {
			t.Fatalf("%s cannot be written again: %v", p.Kind, err)
		}
		kind, attributes := mvEFIType, uint64(0)
		if p.Kind == "recovery" {
			kind, attributes = mvRecoveryType, mvNoLetter|mvRequired
		}
		if err := mvSetType(p, kind, attributes); err != nil {
			t.Fatal(err)
		}
	}
}

// mvLabKeep writes the list of the last copy to it, as its last step does.
func mvLabKeep(t *testing.T, m *mvWindows, plan mvPlan) *mvMoved {
	t.Helper()
	if m.bases == nil {
		t.Fatal("what was copied was not written down")
	}
	copied := &mvMoved{}
	if err := mvWithLetter(plan.windows().Volume, func(root string) (err error) {
		if err = os.MkdirAll(root+mvFolder, 0755); err == nil {
			copied.Changes, err = mvWriteBases(root+mvFolder, m.bases)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return copied
}

// mvLabQuick proves that a quick Catch up misses nothing: after changes of
// every kind on both sides, a comparison of everything finds no difference
// that it should have found.
func mvLabQuick(t *testing.T, m *mvWindows, plan mvPlan, sync func(*mvMoved, bool) (mvStatus, time.Duration)) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := plan.Letter + `:\`
	change := func(path string, at int64, text string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		must(err)
		_, err = f.WriteAt([]byte(text), at)
		must(err)
		must(f.Close())
	}
	entries, err := os.ReadDir(root + `a\b`)
	must(err)
	name := func(i int) string { return root + `a\b\` + entries[i].Name() }
	// Open and written to before the copy, and again after it: Windows gives
	// the second change no number of its own.
	open, err := os.OpenFile(name(10), os.O_RDWR, 0)
	must(err)
	defer open.Close()
	_, err = open.WriteAt([]byte("before"), 0)
	must(err)
	// Windows keeps a journal for its own drive by itself. The other partition
	// has none, so that one is always read completely.
	journal := func(args ...string) {
		t.Helper()
		if text, err := mvRun(context.Background(), "fsutil.exe", append([]string{"usn"}, args...)...); err != nil {
			t.Fatal(err, text)
		}
	}
	journal("createjournal", "m=33554432", "a=8388608", plan.Letter+":")
	sync(nil, false)
	copied := mvLabKeep(t, m, plan)

	for round := 0; round < 3; round++ {
		mark := "round " + strconv.Itoa(round)
		_, err = open.WriteAt([]byte(mark), 40960)
		must(err)
		// A change that leaves the file's time as it was.
		info, err := os.Stat(name(11))
		must(err)
		change(name(11), 8192, mark)
		must(os.Chtimes(name(11), info.ModTime(), info.ModTime()))
		must(os.WriteFile(root+"streams.txt:second", bytes.Repeat([]byte(mark), 9000), 0644))
		must(os.Mkdir(root+"later "+mark, 0755))
		for i := 0; i < 200; i++ {
			must(os.WriteFile(root+"later "+mark+`\`+strconv.Itoa(i), bytes.Repeat([]byte{byte(i)}, 3000), 0644))
		}
		must(os.Remove(name(20 + round)))
		must(os.WriteFile(root+"in its place "+mark, bytes.Repeat([]byte(mark), 200000), 0644))
		if text, err := mvRun(context.Background(), "defrag.exe", plan.Letter+":", "/X"); err != nil {
			t.Logf("defrag: %v %s", err, text)
		}
		// And on the copy: a file changed, one replaced, one deleted and its
		// room used again.
		must(mvWithLetter(plan.windows().Volume, func(there string) error {
			change(there+strings.TrimPrefix(name(12), root), 0, "not from Windows")
			if err := os.Remove(there + strings.TrimPrefix(name(13), root)); err != nil {
				return err
			}
			for i := 0; i < 5; i++ {
				if err := os.WriteFile(there+"foreign"+strconv.Itoa(i), bytes.Repeat([]byte("foreign"), 1<<20), 0644); err != nil {
					return err
				}
			}
			return nil
		}))
		quick, took := sync(copied, false)
		if !quick.Quick || !strings.Contains(quick.Why, mvNoJournal) || quick.Changed == 0 {
			t.Fatalf("%+v", quick)
		}
		copied = mvLabKeep(t, m, plan)
		whole, long := sync(copied, true)
		if whole.Quick || whole.Stray != 0 {
			t.Fatalf("a quick catch-up missed %s: %+v", vmFormatBytes(whole.Stray), whole)
		}
		copied = mvLabKeep(t, m, plan)
		t.Logf("%s: quick read %s in %s, everything %s in %s", mark, vmFormatBytes(quick.Total), took.Round(time.Millisecond), vmFormatBytes(whole.Total), long.Round(time.Millisecond))
	}

	// What changes without a trace is found by comparing everything only.
	v, err := mvLockVolume(*plan.windows())
	must(err)
	table, err := mvReadTable(context.Background(), v, nil)
	must(err)
	at, list := int64(-1), m.bases.Parts[plan.windows().GUID]
	for i := 100; i < len(table.marks) && at < 0; i++ {
		if runs := table.runsOf(i); table.marks[i] > mvAlways && table.marks[i] == list.mark(i) && len(runs) == 1 && runs[0].Count > 200 {
			at = (runs[0].Start + 100) * list.Cluster
		}
	}
	if at < 0 {
		t.Fatal("no file to damage")
	}
	raw := mvBuffer(mvAlign)
	_, err = v.ReadAt(raw, at)
	must(err)
	raw[100] ^= 0xFF
	_, err = v.WriteAt(raw, at)
	must(err)
	must(mvRelease(v))
	must(v.Close())
	if whole, _ := sync(copied, true); whole.Stray == 0 {
		t.Fatalf("damage on the new drive was not reported: %+v", whole)
	}

	// A list that does not fit is not used.
	copied = mvLabKeep(t, m, plan)
	good := copied.Changes
	copied.Changes = strings.Repeat("0", len(good))
	if st, _ := sync(copied, false); st.Quick || !strings.Contains(st.Why, mvBadList) {
		t.Fatalf("%+v", st)
	}
	copied = mvLabKeep(t, m, plan)
	journal("deletejournal", "/d", plan.Letter+":")
	journal("createjournal", "m=33554432", "a=8388608", plan.Letter+":")
	if st, _ := sync(copied, false); st.Quick || !strings.Contains(st.Why, mvOtherLog) {
		t.Fatalf("%+v", st)
	}
	if st, _ := sync(&mvMoved{}, false); st.Quick || !strings.Contains(st.Why, mvNoList) {
		t.Fatalf("%+v", st)
	}
}

// mvLabChange does to a volume what a person does between copy and switch.
func mvLabChange(t *testing.T, root string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	data := make([]byte, 7*growMiB+123)
	for i := range data {
		data[i] = byte(i * 31 >> 3)
	}
	must(os.MkdirAll(root+`later\deeper`, 0755))
	must(os.WriteFile(root+`later\deeper\new.bin`, data, 0644))
	for i := 0; i < 300; i++ { // enough to make the file table grow
		must(os.WriteFile(root+`later\small`+strconv.Itoa(i)+`.txt`, []byte("saved after the copy "+strconv.Itoa(i)), 0644))
	}
	var files []string
	entries, err := os.ReadDir(root + `a\b`)
	must(err)
	for _, e := range entries {
		files = append(files, root+`a\b\`+e.Name())
	}
	if len(files) < 10 {
		t.Fatal("too few files to change")
	}
	must(os.Remove(files[0]))
	must(os.Rename(files[1], root+`later\renamed.bin`))
	must(os.Truncate(files[2], 100))
	f, err := os.OpenFile(files[3], os.O_WRONLY, 0)
	must(err)
	_, err = f.WriteAt([]byte("changed in place"), 0)
	must(err)
	must(f.Close())
}

// TestMoveWholeWindows is the whole move in a test VM: the running Windows to
// the disk DRIVE_TOOLKIT_VM_TARGET, then the switch to it when
// DRIVE_TOOLKIT_KEEP is set, with the VM turned off.
func TestMoveWholeWindows(t *testing.T) {
	target := mvLabNumber(t, "DRIVE_TOOLKIT_VM_TARGET")
	m := mvLabApp(t)
	if !strings.Contains(mvLabModel(t), "Virtual Machine") {
		t.Fatal("this is not a virtual machine")
	}
	if program := os.Getenv("DRIVE_TOOLKIT_EXE"); program != "" {
		mvProgram = func() (string, error) { return program, nil }
	}
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	var want int64
	if text := os.Getenv("DRIVE_TOOLKIT_SIZE"); text != "" {
		if want, err = strconv.ParseInt(text, 10, 64); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := mvMakePlan(f, target, want)
	if err != nil {
		t.Fatal(err)
	}
	drop := os.Getenv("DRIVE_TOOLKIT_DROP") != ""
	if drop { // the new drive goes away at the last step and stays away
		mvBootHook = func() { mvLabOffline(t, target, true) }
	}
	if err := m.Start(plan); err != nil {
		t.Fatal(err)
	}
	for m.Status().Running {
		time.Sleep(time.Second)
	}
	st := m.Status()
	if log, err := os.ReadFile(st.Log); err == nil {
		t.Log(string(log))
	}
	if drop {
		mvLabOffline(t, target, false)
		if st.Done || st.Step != mvStepBoot || st.Checked != st.Total || !strings.Contains(st.Error, "press Continue") {
			t.Fatalf("%+v", st)
		}
		t.Logf("%+v", st)
		return
	}
	if !st.Done || st.Copied != st.Total || st.Checked != st.Total {
		t.Fatalf("%+v", st)
	}
	t.Logf("%+v", st)
	if os.Getenv("DRIVE_TOOLKIT_KEEP") != "" {
		mvLabSwitch(t, m, target)
	}
}

// mvLabOffline takes a disk of a test VM away as when its cable is pulled:
// its volumes are gone at once, whatever has them open.
func mvLabOffline(t *testing.T, number int, off bool) {
	t.Helper()
	h, err := vmOpenDiskHandle(number, true)
	if err != nil {
		t.Error(err)
		return
	}
	defer windows.CloseHandle(h)
	set := make([]byte, 40)
	binary.LittleEndian.PutUint32(set, 40)
	if off {
		binary.LittleEndian.PutUint64(set[8:], diskAttributeOffline)
	}
	binary.LittleEndian.PutUint64(set[16:], diskAttributeOffline)
	if _, err := vmDeviceIoControl(h, ioctlDiskSetDiskAttributes, set, nil); err != nil {
		t.Errorf("offline %t: %v", off, err)
		return
	}
	_, _ = vmDeviceIoControl(h, 0x00070140, nil, nil) // IOCTL_DISK_UPDATE_PROPERTIES
	t.Logf("disk %d offline: %t", number, off)
}

// TestMoveContinueWindows finishes the copy on DRIVE_TOOLKIT_VM_TARGET that
// stopped at its last step, with a program that knows nothing of it. At that
// step the drive goes away for some seconds again, and this time comes back.
func TestMoveContinueWindows(t *testing.T) {
	target := mvLabNumber(t, "DRIVE_TOOLKIT_VM_TARGET")
	m := mvLabApp(t)
	if !strings.Contains(mvLabModel(t), "Virtual Machine") {
		t.Fatal("this is not a virtual machine")
	}
	if program := os.Getenv("DRIVE_TOOLKIT_EXE"); program != "" {
		mvProgram = func() (string, error) { return program, nil }
	}
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Disks {
		if d.Half != (d.Number == target) || d.Copy != nil {
			t.Fatalf("disk %d: unfinished %t, copy %+v\n%+v", d.Number, d.Half, d.Copy, d.Parts)
		}
	}
	dropped := 0
	mvBootHook = func() {
		if dropped++; dropped == 1 {
			mvLabOffline(t, target, true)
			time.AfterFunc(12*time.Second, func() { mvLabOffline(t, target, false) })
		}
	}
	// The number it had before is another drive's or nobody's now.
	if err := m.CatchUp(99, false); err != nil {
		t.Fatal(err)
	}
	for m.Status().Running {
		time.Sleep(time.Second)
	}
	st := m.Status()
	if log, err := os.ReadFile(st.Log); err == nil {
		t.Log(string(log))
	}
	if !st.Done || len(st.Notes) > 0 || st.Changed == 0 || dropped != 2 {
		t.Fatalf("dropped %d times: %+v", dropped, st)
	}
	if st.Changed > 6*growGiB {
		t.Fatalf("%s was copied again", vmFormatBytes(st.Changed))
	}
	if f, err = m.Read(); err != nil {
		t.Fatal(err)
	}
	if d := f.disk(target); d == nil || d.Half || d.Copy == nil || d.Copy.Used {
		t.Fatalf("not a finished copy: %+v", d)
	}
	t.Logf("%s changed", vmFormatBytes(st.Changed))
}

// TestMoveCatchUpWindows brings the finished copy on DRIVE_TOOLKIT_VM_TARGET up
// to date with a program that knows nothing of the first copy, as after a
// restart. DRIVE_TOOLKIT_USED says the copy has run and must be refused.
func TestMoveCatchUpWindows(t *testing.T) {
	target := mvLabNumber(t, "DRIVE_TOOLKIT_VM_TARGET")
	m := mvLabApp(t)
	if !strings.Contains(mvLabModel(t), "Virtual Machine") {
		t.Fatal("this is not a virtual machine")
	}
	if program := os.Getenv("DRIVE_TOOLKIT_EXE"); program != "" {
		mvProgram = func() (string, error) { return program, nil }
	}
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	d := f.disk(target)
	if d == nil || d.Copy == nil {
		t.Fatalf("the copy is not recognized: %+v", d)
	}
	if used := os.Getenv("DRIVE_TOOLKIT_USED") != ""; d.Copy.Used != used {
		t.Fatalf("used: %t", d.Copy.Used)
	} else if used {
		if _, err := mvCopyPlan(f, target); err == nil {
			t.Fatal("changes of the new Windows would be lost")
		}
		return
	}
	run := func(stopAt int, whole bool) mvStatus {
		if err := m.CatchUp(target, whole); err != nil {
			t.Fatal(err)
		}
		for m.Status().Running {
			if st := m.Status(); st.Step == stopAt && st.Copied > 0 {
				m.Cancel()
			}
			time.Sleep(200 * time.Millisecond)
		}
		return m.Status()
	}
	if st := run(mvCatchCompare, true); !st.Canceled || st.Erased {
		t.Fatalf("a comparison that was stopped changed the copy: %+v", st)
	}
	// A quick one first. Then everything is compared, which must find nothing
	// that the quick one left out. Then a quick one again, for the switch.
	for _, whole := range []bool{false, true, false} {
		began := time.Now()
		st := run(-1, whole)
		if log, err := os.ReadFile(st.Log); err == nil {
			t.Log(string(log))
			if st.Stray != 0 {
				for _, id := range regexp.MustCompile(`file (0x[0-9a-f]{16})`).FindAllStringSubmatch(string(log), -1) {
					name, _ := exec.Command("fsutil", "file", "queryFileNameById", `C:\`, id[1]).CombinedOutput()
					t.Logf("%s: %s", id[1], name)
				}
			}
		}
		if !st.Done || len(st.Notes) > 0 || st.Changed == 0 || st.Quick == whole || st.Stray != 0 {
			t.Fatalf("%+v", st)
		}
		t.Logf("Everything %t: %s changed, %s", whole, vmFormatBytes(st.Changed), time.Since(began).Round(time.Second))
	}
	mvLabSwitch(t, m, target)
}

// mvLabSwitch switches to the new disk, but turns the VM off instead of
// restarting it, so the old disk can be read before the new Windows has run.
func mvLabSwitch(t *testing.T, m *mvWindows, target int) {
	t.Helper()
	if err := m.Switch(target, true, false); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"/a"}, {"/s", "/t", "5"}} {
		if _, err := mvRun(context.Background(), "shutdown.exe", args...); err != nil {
			t.Fatal(err)
		}
	}
}

// TestMoveFirstStart does in the moved Windows what the buttons of the
// first-start page do: settle, here, offline, read or use.
func TestMoveFirstStart(t *testing.T) {
	do := os.Getenv("DRIVE_TOOLKIT_FIRST")
	if do == "" {
		t.Skip("DRIVE_TOOLKIT_FIRST is not set")
	}
	m := mvLabApp(t)
	moved := m.Moved()
	if moved == nil {
		t.Fatal("this Windows does not know that it was moved")
	}
	t.Logf("%+v", *moved)
	var notes []string
	var err error
	switch do {
	case "settle":
		notes, err = m.Settle()
	case "here":
		err = m.StartHere()
	default:
		err = m.UseOld(do)
	}
	if err != nil || len(notes) > 0 {
		t.Fatal(notes, err)
	}
	f, err := m.Read()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Disks {
		t.Logf("%d %s offline=%t readonly=%t boot=%t %q", d.Number, vmFormatBytes(d.Bytes), d.Offline, d.ReadOnly, d.Boot, d.Block)
	}
}

func mvLabModel(t *testing.T) string {
	out, err := mvRun(context.Background(), "reg.exe", "query", `HKLM\HARDWARE\DESCRIPTION\System\BIOS`, "/v", "SystemProductName")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestMovePartitionForReal moves the partition DRIVE_TOOLKIT_SHIFT (its GUID)
// on the disk DRIVE_TOOLKIT_TARGET by DRIVE_TOOLKIT_BY bytes, or continues a
// move with 0. With DRIVE_TOOLKIT_DIE the program ends without any clean-up
// once so many bytes are moved.
func TestMovePartitionForReal(t *testing.T) {
	guid := os.Getenv("DRIVE_TOOLKIT_SHIFT")
	if guid == "" {
		t.Skip("only on a throwaway machine")
	}
	disk, m := mvLabNumber(t, "DRIVE_TOOLKIT_TARGET"), mvLabApp(t)
	by, err := strconv.ParseInt(os.Getenv("DRIVE_TOOLKIT_BY"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	die, _ := strconv.ParseInt(os.Getenv("DRIVE_TOOLKIT_DIE"), 10, 64)
	left, err := m.Shifting()
	if err != nil || (left != nil) != (by == 0) {
		t.Fatal(left != nil, err)
	}
	if by == 0 {
		f, err := m.Read()
		if err != nil {
			t.Fatal(err)
		}
		if d := f.disk(disk); d == nil || !strings.Contains(d.Block, "still being moved") {
			t.Fatalf("the drive could be erased: %+v", d)
		}
		err = m.ContinueShift()
		if err != nil {
			t.Fatal(err)
		}
	} else if err := m.Shift(disk, guid, by); err != nil {
		t.Fatal(err)
	}
	st := m.ShiftStatus()
	for ; st.Running; st = m.ShiftStatus() {
		if die > 0 && st.Copied > die {
			os.Exit(9)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if log, err := os.ReadFile(st.Log); err == nil {
		t.Log(string(log))
	}
	if left, err := m.Shifting(); !st.Done || left != nil || err != nil {
		t.Fatalf("%+v, left %t, %v", st, left != nil, err)
	}
}
