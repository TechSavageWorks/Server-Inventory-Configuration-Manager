//go:build drivetoolkit

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func acProcessor() time.Duration {
	var a, b, kernel, user windows.Filetime
	_ = windows.GetProcessTimes(windows.CurrentProcess(), &a, &b, &kernel, &user)
	ticks := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100
}

// TestMoveActivityForReal watches this computer while the test itself reads
// and writes files, as administrator and without those rights.
func TestMoveActivityForReal(t *testing.T) {
	if os.Getenv("DRIVE_TOOLKIT_SPACE") == "" {
		t.Skip("DRIVE_TOOLKIT_SPACE is not set")
	}
	if a, b, c := unsafe.Sizeof(acLogFile{}), unsafe.Offsetof(acLogFile{}.Record), unsafe.Offsetof(acRecord{}.Data); a != 448 || b != 424 || c != 96 {
		t.Fatal(a, b, c)
	}
	m := &mvWindows{}
	dir := spLongName(t, t.TempDir()) // Windows reports the long name
	block := make([]byte, 4<<20)
	for i := range block {
		block[i] = byte(i * 7)
	}
	// Open before the watching starts, so its name is only in Windows' list.
	early := filepath.Join(dir, "early.bin")
	if err := os.WriteFile(early, append(append([]byte{}, block...), block...), 0600); err != nil {
		t.Fatal(err)
	}
	p, _ := windows.UTF16PtrFromString(early)
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0x20000000|0x80000000, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := m.WatchStart(); err != nil {
		t.Fatal(err)
	}
	defer m.WatchStop()
	time.Sleep(3 * time.Second)
	at, _ := windows.VirtualAlloc(0, uintptr(len(block)), windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	straight := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&at))), len(block))
	for i := 0; i < 20; i++ {
		var n uint32
		if _, err := windows.Seek(h, 0, 0); err != nil {
			t.Fatal(err)
		}
		if err := windows.ReadFile(h, straight, &n, nil); err != nil {
			t.Fatal(err)
		}
	}
	// Windows writes this one to the drive by itself, some seconds later.
	late := filepath.Join(dir, "late.bin")
	if err := os.WriteFile(late, block, 0600); err != nil {
		t.Fatal(err)
	}
	letter := strings.ToUpper(filepath.VolumeName(dir)[:1])
	find := func(rows []acRow, name string) *acRow {
		for i := range rows {
			if strings.EqualFold(filepath.Base(rows[i].Path), name) {
				return &rows[i]
			}
		}
		return nil
	}
	me, _ := os.Executable()
	var v acView
	var first, second *acRow
	for until := time.Now().Add(40 * time.Second); time.Now().Before(until); time.Sleep(time.Second) {
		v = m.Watch(acAsk{Disk: -1, Files: true, Span: acSpanAll})
		first, second = find(v.Rows, "early.bin"), find(v.Rows, "late.bin")
		// Windows may write it in several parts, some seconds apart.
		if first != nil && second != nil && second.Write >= int64(len(block)) && len(v.Drives) > 0 && len(v.Drives[0].Past) > 5 {
			break
		}
	}
	for _, d := range v.Drives {
		t.Logf("%s %q busy %v, %s read, %s written, %.2f ms", d.title(), d.Name, d.Past, acRate(d.Read), acRate(d.Write), d.Wait)
	}
	for i, r := range v.Rows {
		if i < 25 {
			t.Logf("%5.1f%% %s | %s | read %d, written %d, by %v", 100*r.Share, r.Path, r.Why, r.Read, r.Write, r.With)
		}
	}
	programs := m.Watch(acAsk{Disk: -1, Span: acSpanAll})
	for i, r := range programs.Rows {
		if i < 25 {
			t.Logf("%5.1f%% %s (%s) | %s | read %d, written %d", 100*r.Share, r.Name, r.Path, r.Why, r.Read, r.Write)
		}
	}
	if !v.Running || !v.Names || v.Error != "" {
		t.Fatalf("running %t, names %t, %s", v.Running, v.Names, v.Error)
	}
	if first == nil || first.Read < int64(20*len(block)) || !strings.EqualFold(first.Path, early) {
		t.Fatalf("the file that was open before: %+v", first)
	}
	if second == nil || second.Write < int64(len(block)) {
		t.Fatalf("the file Windows wrote later: %+v", second)
	}
	mine := find(programs.Rows, filepath.Base(me))
	if mine == nil || mine.Read < int64(20*len(block)) || mine.Write < int64(len(block)) || !strings.EqualFold(mine.Path, me) {
		t.Fatalf("this program: %+v", mine)
	}
	on := false
	for _, d := range v.Drives {
		on = on || strings.Contains(strings.Join(d.Letters, " "), letter) && d.Name != ""
	}
	if !on {
		t.Fatalf("no drive has %s:", letter)
	}
	files, folder := 0, filepath.Join(dir, "many")
	_ = os.Mkdir(folder, 0700)
	spent, began := acProcessor(), time.Now()
	for time.Since(began) < 5*time.Second { // a lot to report
		if err := os.WriteFile(filepath.Join(folder, string(rune('a'+files%26))+".txt"), block[:20000], 0600); err != nil {
			t.Fatal(err)
		}
		files++
	}
	t.Logf("TIME %d small files in 5 s used %d ms of the processor, with the watching; missed %t", files, (acProcessor() - spent).Milliseconds(), m.Watch(acAsk{Disk: -1}).Missed)
	spent = acProcessor()
	time.Sleep(5 * time.Second)
	t.Logf("TIME watching a quiet computer for 5 s used %d ms of the processor", (acProcessor() - spent).Milliseconds())
	began = time.Now()
	m.WatchStop()
	t.Logf("TIME stopping took %d ms", time.Since(began).Milliseconds())
	for _, name := range []string{acSession, acNaming} {
		props, n := acNewProperties(0), windows.StringToUTF16Ptr(name)
		code, _, _ := acControlTrace.Call(0, uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(props)), 0)
		runtime.KeepAlive(n)
		if code != 4201 { // ERROR_WMI_INSTANCE_NOT_FOUND
			t.Fatalf("%s is still there (%d)", name, code)
		}
	}
	if v = m.Watch(acAsk{Disk: -1}); v.Running || len(v.Drives) == 0 {
		t.Fatalf("after the end: %+v", v)
	}
	// Without the rights only the drives are known, and that is no error.
	if err := acOnly.start(false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3500 * time.Millisecond)
	if v = m.Watch(acAsk{Disk: -1}); v.Names || v.Error != "" || len(v.Drives) == 0 || len(v.Drives[0].Past) < 2 {
		t.Fatalf("without rights: %+v", v)
	}
}
