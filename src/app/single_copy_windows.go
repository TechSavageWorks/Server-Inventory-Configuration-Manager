//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Two open copies on the same data folder would both run the saved jobs:
// both would answer the same agents, start the same rounds and write the
// same job files. A copy that starts second says so and stops before it has
// loaded anything.
//
// Copies from this version on hold a named lock. Earlier ones (3.6.8 and
// later) are found through the process number and port that every copy keeps
// in its Runtime folder while it is open.

// openCopy is another copy of the application on the same data folder.
type openCopy struct {
	PID     uint32
	Path    string
	Closing bool // its window's service has stopped, the process hasn't
}

// copyLockName names one lock for each data folder, so two Windows accounts
// on one server can each have their own copy open.
func copyLockName(dataRoot string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dataRoot))))
	return `Global\SIMM-Open-` + hex.EncodeToString(sum[:12])
}

// takeCopyLock holds the lock until release or the end of the process. held
// is false only when another process has it. A lock Windows refuses to
// create for any other reason doesn't stop the application.
func takeCopyLock(dataRoot string) (release func(), held bool) {
	name, err := windows.UTF16PtrFromString(copyLockName(dataRoot))
	if err != nil {
		return func() {}, true
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if err == windows.ERROR_ALREADY_EXISTS || (handle == 0 && err == windows.ERROR_ACCESS_DENIED) {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return func() {}, false
	}
	if handle == 0 {
		return func() {}, true
	}
	return func() { _ = windows.CloseHandle(handle) }, true
}

// findOpenCopy reads who last opened this data folder and reports it while
// that process still runs. The record outlives a copy that was ended in Task
// Manager, and Windows uses process numbers again, so the process must be
// older than the record and must be this application.
func findOpenCopy(runtimeDir string) (openCopy, bool) {
	path := cliEndpointPath(runtimeDir)
	info, err := os.Stat(path)
	if err != nil {
		return openCopy{}, false
	}
	endpoint, err := readCLIEndpoint(path)
	if err != nil || endpoint.PID <= 0 || endpoint.PID == os.Getpid() {
		return openCopy{}, false
	}
	pid := uint32(endpoint.PID)
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return openCopy{}, false
	}
	defer windows.CloseHandle(handle)
	if state, err := windows.WaitForSingleObject(handle, 0); err != nil || state == windows.WAIT_OBJECT_0 {
		return openCopy{}, false
	}
	image, started, err := vmProcessImage(handle)
	if err != nil || started.After(info.ModTime().Add(2*time.Second)) {
		return openCopy{}, false
	}
	listening := tcpListenerPID(endpoint.Port) == pid
	if !listening && !vmSameApplication(image) && !strings.EqualFold(filepath.Base(image), stableExecutableName) {
		return openCopy{}, false
	}
	return openCopy{PID: pid, Path: image, Closing: !listening}, true
}

// claimDataFolder makes this the only open copy on dataRoot. It waits up to
// wait for a copy that is closing, then returns what is still open.
func claimDataFolder(dataRoot string, wait time.Duration) (release func(), other openCopy, ok bool) {
	deadline := time.Now().Add(wait)
	for {
		release, held := takeCopyLock(dataRoot)
		other, open := findOpenCopy(filepath.Join(dataRoot, "Runtime"))
		if held && !open {
			return release, openCopy{}, true
		}
		release()
		if time.Now().After(deadline) {
			return nil, other, false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// openCopyText is what the second copy says.
func openCopyText(other openCopy) string {
	text := displayName + " is already open on this computer.\r\n\r\n"
	if other.Closing {
		text = displayName + " is still closing. It saves its work first, which can take a few minutes.\r\n\r\n"
	}
	text += "Two open copies would work on the same migrations at the same time, so this one has not started anything.\r\n\r\n"
	if other.Closing {
		text += "Wait a moment, then choose Retry."
	} else {
		text += "To use the open one, choose Cancel. To use this one, close the other window first, then choose Retry. If you can't see it, look in your other Remote Desktop sessions on this computer."
	}
	if other.PID != 0 {
		text += fmt.Sprintf("\r\n\r\nThe other copy: %s (process %d)", other.Path, other.PID)
	}
	return text
}

// copyUpdateWait is how long the start that ends an update waits for a copy
// that is still closing.
const copyUpdateWait = 15 * time.Second

// onlyOpenCopy asks until this is the only open copy. false means the person
// chose Cancel.
//
// updated is the start that ends an update. The updater has already waited
// for the copy it replaces, and it puts the old version back when no window
// opens. So that start is never refused: only a second copy of an older
// version, open beside the one that updated, can still be there.
func onlyOpenCopy(updated bool) bool {
	root := os.Getenv("LOCALAPPDATA")
	if strings.TrimSpace(root) == "" {
		return true // newApplication explains this one
	}
	root = filepath.Join(root, dataFolder)
	for {
		// The lock is held until the process ends.
		wait := 3 * time.Second
		if updated {
			wait = copyUpdateWait
		}
		_, other, ok := claimDataFolder(root, wait)
		if ok || updated {
			return true
		}
		if frontMessageBox(openCopyText(other), displayName, mbRetryCancel|mbIconWarning) != idRetry {
			return false
		}
	}
}

// frontMessageBox is messageBox for a copy that has just started. Windows can
// refuse to put a new process in front, and the message then opens behind the
// window that is already there, so it is raised once it exists.
func frontMessageBox(text, caption string, flags uintptr) int {
	done := make(chan struct{})
	defer close(done)
	go func() {
		for i := 0; i < 50; i++ {
			select {
			case <-done:
				return
			case <-time.After(100 * time.Millisecond):
			}
			if window := ownMessageWindow(caption); window != 0 {
				raiseMessageWindow(window)
				return
			}
		}
	}()
	return messageBox(text, caption, flags|mbSetForeground)
}

// ownMessageWindow finds this process's open message box with that caption.
func ownMessageWindow(caption string) uintptr {
	var window uintptr
	for {
		window, _, _ = procFindWindowExW.Call(0, window, uintptr(unsafe.Pointer(utf16Ptr("#32770"))), uintptr(unsafe.Pointer(utf16Ptr(caption))))
		if window == 0 {
			return 0
		}
		var pid uint32
		procGetWindowThreadPID.Call(window, uintptr(unsafe.Pointer(&pid)))
		if visible, _, _ := procIsWindowVisible.Call(window); visible != 0 && pid == uint32(os.Getpid()) {
			return window
		}
	}
}

// raiseMessageWindow activates it. Where Windows refuses that, it is still
// above every other window and its taskbar button flashes.
func raiseMessageWindow(window uintptr) {
	const noMoveNoSize = 0x0002 | 0x0001
	withForegroundInput(func() {
		procSetWindowPos.Call(window, ^uintptr(0), 0, 0, 0, 0, noMoveNoSize) // HWND_TOPMOST
		procBringWindowToTop.Call(window)
		procSetForegroundWindow.Call(window)
	})
	if now, _, _ := procGetForegroundWindow.Call(); now != window {
		procFlashWindow.Call(window, 1)
	}
}
