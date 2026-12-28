//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// The real EXE opens a window whose controls show the sums (the WebView build
// opened blank on James's computer, 2026-12-09).
func TestCalculatorWindowOpensAndShowsTheSums(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Disk-Size-Calculator.exe")
	build := exec.Command("go", "build", "-ldflags", "-H=windowsgui", "-o", exe, ".")
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "LOCALAPPDATA="+t.TempDir())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	// Find only this test's calculator, even when another copy is open.
	find := user32.NewProc("FindWindowExW")
	owner := user32.NewProc("GetWindowThreadProcessId")
	item := user32.NewProc("GetDlgItem")
	var h uintptr
	for i := 0; i < 120 && h == 0; i++ {
		var w uintptr
		for {
			w, _, _ = find.Call(0, w, uintptr(unsafe.Pointer(u("DiskSizeCalculator"))), 0)
			if w == 0 {
				break
			}
			var pid uint32
			owner.Call(w, uintptr(unsafe.Pointer(&pid)))
			if int(pid) == cmd.Process.Pid && pShowVisible(w) {
				h = w
				break
			}
		}
		if h == 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if h == 0 {
		t.Fatal("no calculator window opened")
	}
	child := func(id int) uintptr {
		t.Helper()
		c, _, _ := item.Call(h, uintptr(id))
		if c == 0 {
			t.Fatalf("control %d not found", id)
		}
		return c
	}
	expect := func(id int, part string) {
		t.Helper()
		c := child(id)
		if txt := getText(c); !pShowVisible(c) || !strings.Contains(txt, part) {
			t.Fatalf("control %d should show %q, got %q", id, part, txt)
		}
	}
	hidden := func(id int) {
		t.Helper()
		if pShowVisible(child(id)) {
			t.Fatalf("control %d should be hidden", id)
		}
	}
	click := func(id int) {
		t.Helper()
		c := child(id)
		if !pShowVisible(c) {
			t.Fatalf("cannot press hidden control %d", id)
		}
		pSend.Call(c, 0x00F5, 0, 0) // BM_CLICK
	}
	fill := func(id int, s string) {
		t.Helper()
		if ok, _, _ := pSend.Call(child(id), 0x000C, 0, uintptr(unsafe.Pointer(u(s)))); ok == 0 {
			t.Fatalf("could not set field %d", id)
		}
	}
	expect(101, "Windows → Platform")
	expect(301, "Enter on Scale HyperCore")
	expect(300, "646 GB")
	expect(302, "600.5 GiB")
	expect(304, "Copy size")
	hidden(401)
	hidden(307)
	click(305)
	expect(401, "646 GB")
	expect(404, "602 GiB")
	expect(402, "600.5 GiB")
	click(306)
	hidden(401)
	expect(307, "1,141 MiB")
	click(306)
	hidden(307)
	click(221)
	expect(300, "602 GiB")
	click(211)
	expect(300, "601 GiB")
	click(104)
	expect(300, "646 GB")
	click(102)
	expect(300, "600.5 GiB")
	fill(202, "550")
	expect(300, "511.1 GiB")
	click(103)
	hidden(300)
	hidden(304)
	fill(204, "396")
	expect(300, "554 GB")
	expect(302, "514 GiB")
	fill(206, "-2")
	hidden(300)
	hidden(304)
	fill(206, "16")
	expect(300, "554 GB")
	click(102)
	expect(300, "511.1 GiB")
	click(101)
	expect(300, "646 GB")
	fill(201, "")
	hidden(300)
	hidden(304)
	fill(201, "600")
	expect(300, "646 GB")
	click(100)
	expect(300, "646 GB")
	click(305)
	expect(401, "646 GB")
	// At short heights the comparison replaces the inputs. The buttons
	// still work, and collapsing restores the previous sizing input.
	user32.NewProc("SetWindowPos").Call(h, 0, 0, 0, uintptr(px(minW+16)), uintptr(px(minH+52)), 0x16)
	expect(401, "646 GB")
	expect(305, "Back to inputs")
	hidden(201)
	click(305)
	hidden(401)
	expect(300, "646 GB")
	if !pShowVisible(child(201)) {
		t.Fatal("input did not return")
	}
	// Use the real controls after resizing, not merely the layout calculation.
	pSetPos.Call(h, 0, 0, 0, 1382, 961, 0x16)
	clientRect := user32.NewProc("GetClientRect")
	mapPoints := user32.NewProc("MapWindowPoints")
	var client, left, right rect
	if ok, _, _ := clientRect.Call(h, uintptr(unsafe.Pointer(&client))); ok == 0 {
		t.Fatal("could not measure the calculator client area")
	}
	for id, b := range map[int]*rect{305: &left, 306: &right} {
		if ok, _, _ := pWinRc.Call(child(id), uintptr(unsafe.Pointer(b))); ok == 0 {
			t.Fatalf("could not measure calculator control %d", id)
		}
		mapPoints.Call(0, h, uintptr(unsafe.Pointer(b)), 2)
	}
	if client.R < 1000 || left.L < 0 || left.L > 25 || client.R-right.R < 0 || client.R-right.R > 25 ||
		client.B-right.B < 0 || client.B-right.B > 34 {
		t.Fatalf("calculator did not fill its resized window: client=%+v left=%+v right=%+v", client, left, right)
	}
	expect(300, "646 GB")
	user32.NewProc("PostMessageW").Call(h, 0x0010, 0, 0)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the window did not close")
	}
}

func pShowVisible(h uintptr) bool {
	r, _, _ := user32.NewProc("IsWindowVisible").Call(h)
	return r != 0
}

func TestCalculatorKeepsCustomWindowSizes(t *testing.T) {
	s := settings{W: 720, H: 700, Theme: "dark"}
	s.useCompactLayout()
	if s.H != minH || s.W != 720 || s.Theme != "dark" {
		t.Fatalf("legacy default did not collapse cleanly: %+v", s)
	}
	s.H = 700
	s.useCompactLayout()
	if s.H != 700 {
		t.Fatal("a deliberate resize was lost on the second launch")
	}
	custom := settings{W: 830, H: 700}
	custom.useCompactLayout()
	if custom.W != 830 || custom.H != 700 {
		t.Fatal("a custom window size was lost")
	}
}

func TestWindowPlacementMatchesWindows(t *testing.T) {
	if n := unsafe.Sizeof(windowPlacement{}); n != 44 {
		t.Fatalf("windowPlacement is %d bytes, Windows' WINDOWPLACEMENT is 44", n)
	}
}
