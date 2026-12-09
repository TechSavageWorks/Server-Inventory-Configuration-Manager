//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	find := user32.NewProc("FindWindowW")
	enum := user32.NewProc("EnumChildWindows")
	var h uintptr
	for i := 0; i < 100 && h == 0; i++ {
		h, _, _ = find.Call(uintptr(unsafe.Pointer(u("DiskSizeCalculator"))), 0)
		time.Sleep(100 * time.Millisecond)
	}
	if h == 0 {
		t.Fatal("no calculator window opened")
	}
	var texts []string
	cb := syscall.NewCallback(func(c, _ uintptr) uintptr {
		if pShowVisible(c) {
			texts = append(texts, getText(c))
		}
		return 1
	})
	enum.Call(h, cb, 0)
	all := strings.Join(texts, "|")
	for _, want := range []string{"646 GB (decimal)", "602 GiB", "Windows size → Platform"} {
		if !strings.Contains(all, want) {
			t.Errorf("window does not show %q; it shows %s", want, all)
		}
	}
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

func TestWindowPlacementMatchesWindows(t *testing.T) {
	if n := unsafe.Sizeof(windowPlacement{}); n != 44 {
		t.Fatalf("windowPlacement is %d bytes, Windows' WINDOWPLACEMENT is 44", n)
	}
}
