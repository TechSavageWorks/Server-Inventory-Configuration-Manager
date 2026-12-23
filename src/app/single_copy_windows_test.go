//go:build windows

package main

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestASecondCopyIsRefusedOnTheSameData(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	release, _, ok := claimDataFolder(root, 0)
	if !ok {
		t.Fatal("the first copy must open")
	}
	if _, _, ok := claimDataFolder(strings.ToUpper(root), 0); ok {
		t.Fatal("a second copy opened on the same data")
	}
	free, _, ok := claimDataFolder(other, 0)
	if !ok {
		t.Fatal("another account's data folder must not be locked")
	}
	free()
	go func() { time.Sleep(300 * time.Millisecond); release() }()
	again, _, ok := claimDataFolder(root, 5*time.Second)
	if !ok {
		t.Fatal("a copy must open once the other has closed")
	}
	again()
}

// Versions without the lock are found through their record in Runtime. The
// test program started a second time stands in for the older copy.
func TestAnOlderOpenCopyIsFoundByItsRecord(t *testing.T) {
	runtimeDir := filepath.Join(t.TempDir(), "Runtime")
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, open := findOpenCopy(runtimeDir); open {
		t.Fatal("no record, no copy")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	// This process's own record never counts as another copy.
	if writeCLIEndpoint(runtimeDir, port) == "" {
		t.Fatal("record not written")
	}
	if _, open := findOpenCopy(runtimeDir); open {
		t.Fatal("this copy was taken for another one")
	}
	// A record left by a copy that ended, whose number now belongs to a
	// program that is not this application.
	if err := writeDesktopMetadata(cliEndpointPath(runtimeDir), []byte(`{"pid":`+strconv.Itoa(os.Getppid())+`,"port":`+strconv.Itoa(port)+`}`)); err != nil {
		t.Fatal(err)
	}
	if other, open := findOpenCopy(runtimeDir); open {
		t.Fatalf("another program was taken for this application: %+v", other)
	}

	child := exec.Command(os.Args[0], "-test.run=^TestAnOlderOpenCopyWaits$")
	child.Env = append(os.Environ(), "SIMM_TEST_OLDER_COPY=1")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := writeDesktopMetadata(cliEndpointPath(runtimeDir), []byte(`{"pid":`+strconv.Itoa(child.Process.Pid)+`,"port":`+strconv.Itoa(port)+`}`)); err != nil {
		t.Fatal(err)
	}
	other, open := findOpenCopy(runtimeDir)
	if !open || int(other.PID) != child.Process.Pid || !other.Closing {
		t.Errorf("the older copy was not found, or not as closing: %+v %v", other, open)
	}
	if _, _, ok := claimDataFolder(filepath.Dir(runtimeDir), 0); ok {
		t.Error("a second copy opened beside an older one")
	}
	_ = input.Close()
	_ = child.Wait()
	release, _, ok := claimDataFolder(filepath.Dir(runtimeDir), 0)
	if !ok {
		t.Fatal("the record of a copy that ended still blocks")
	}
	release()
}

// TestAnOlderOpenCopyWaits is the older copy above: it runs until its input
// closes.
func TestAnOlderOpenCopyWaits(t *testing.T) {
	if os.Getenv("SIMM_TEST_OLDER_COPY") != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestTheSecondCopySaysWhatToDo(t *testing.T) {
	open := openCopyText(openCopy{PID: 4120, Path: `C:\Tools\Server-Inventory-Configuration-Manager.exe`})
	for _, want := range []string{"already open", "has not started anything", "close the other window first", "process 4120"} {
		if !strings.Contains(open, want) {
			t.Errorf("missing %q in %q", want, open)
		}
	}
	if closing := openCopyText(openCopy{Closing: true}); !strings.Contains(closing, "still closing") || strings.Contains(closing, "process") {
		t.Errorf("closing text: %q", closing)
	}
}

// The updater puts the old version back when the new one opens no window, so
// its start goes on even beside a copy that is still open.
func TestTheStartThatEndsAnUpdateIsNeverRefused(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	release, held := takeCopyLock(filepath.Join(local, dataFolder))
	if !held {
		t.Fatal("lock not taken")
	}
	defer release()
	if !onlyOpenCopy(true) {
		t.Fatal("the updated version was refused")
	}
}
