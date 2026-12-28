//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestBootHeartbeatWindowsReplacement(t *testing.T) {
	r, status := tripGuardFixture(t)
	path := filepath.Join(r.app.bootWatchDir(), "ready.json")
	old := status
	old.At = time.Now().Add(-time.Minute)
	returnOK(t, recoverySave(path, old))
	name, err := windows.UTF16PtrFromString(path)
	returnOK(t, err)
	lock, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	returnOK(t, err)
	defer func() {
		if lock != windows.InvalidHandle {
			windows.CloseHandle(lock)
		}
	}()
	opens := 0
	err = checkBootHeartbeat(path, r.svc, func(p string) ([]byte, error) {
		opens++
		data, e := vmReadRecordFile(p)
		if opens == 1 {
			if data != nil || !errors.Is(e, windows.ERROR_SHARING_VIOLATION) {
				t.Fatalf("expected a Windows sharing collision, got %v", e)
			}
			returnOK(t, windows.CloseHandle(lock))
			lock = windows.InvalidHandle
			returnOK(t, recoverySave(path, status))
		}
		return data, e
	})
	returnOK(t, err)
	if opens != 2 {
		t.Fatalf("wanted one replacement, got %d opens", opens)
	}
	returnOK(t, r.service())
}

func TestBootHeartbeatOnlyWaitsForOpen(t *testing.T) {
	r, status := tripGuardFixture(t)
	path := filepath.Join(r.app.bootWatchDir(), "ready.json")
	good, err := json.Marshal(status)
	returnOK(t, err)
	for _, test := range []struct {
		name     string
		op       string
		path     string
		cause    error
		data     []byte
		canOpen  bool
		attempts int
	}{
		{"rename", "open", path, os.ErrNotExist, nil, true, 2},
		{"sharing", "open", path, windows.ERROR_SHARING_VIOLATION, nil, true, 2},
		{"lock", "open", path, windows.ERROR_LOCK_VIOLATION, nil, true, 2},
		{"missing", "open", path, os.ErrNotExist, nil, false, 4},
		{"busy", "open", path, windows.ERROR_SHARING_VIOLATION, nil, false, 4},
		{"denied", "open", path, windows.ERROR_ACCESS_DENIED, nil, false, 1},
		{"other", "open", path + ".other", os.ErrNotExist, nil, false, 1},
		{"read", "read", path, windows.ERROR_SHARING_VIOLATION, nil, false, 1},
		{"bytes", "open", path, windows.ERROR_SHARING_VIOLATION, good, false, 1},
		{"short", "open", path, windows.ERROR_LOCK_VIOLATION, good[:1], false, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			opens := 0
			err := checkBootHeartbeat(path, r.svc, func(p string) ([]byte, error) {
				opens++
				if opens > 1 && test.canOpen {
					return good, nil
				}
				return test.data, &os.PathError{Op: test.op, Path: test.path, Err: test.cause}
			})
			if opens != test.attempts || (err == nil) != test.canOpen || err != nil && !errors.Is(err, errBootService) {
				t.Fatalf("opens %d, result %v", opens, err)
			}
			if err != nil && strings.Contains(err.Error(), path) {
				t.Fatal("the status message included a private path")
			}
			if test.name == "busy" && !strings.Contains(err.Error(), "Windows error 32, attempts 4") {
				t.Fatal("lost the Windows sharing result")
			}
			if test.name == "read" && !strings.Contains(err.Error(), "Windows error 32, attempts 1") {
				t.Fatal("incorrect observation count after a failed read")
			}
			if test.name == "missing" && !strings.Contains(err.Error(), "missing (attempts 4)") {
				t.Fatal("missing status was ambiguous")
			}
		})
	}
}

func TestBootHeartbeatRefusesFirstBadSnapshot(t *testing.T) {
	r, status := tripGuardFixture(t)
	path := filepath.Join(r.app.bootWatchDir(), "ready.json")
	good, err := json.Marshal(status)
	returnOK(t, err)
	for _, kind := range []string{"stale", "future", "wrong-version", "different-pair", "empty", "damaged", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			bad := status
			switch kind {
			case "stale":
				bad.At = time.Now().Add(-46 * time.Second)
			case "future":
				bad.At = time.Now().Add(time.Hour)
			case "wrong-version":
				bad.Version = "other"
			case "different-pair":
				bad.Pairs = []string{nativeHash("other")}
			case "empty":
				bad.Pairs = nil
			}
			b, err := json.Marshal(bad)
			returnOK(t, err)
			switch kind {
			case "damaged":
				b = b[:len(b)-1]
			case "duplicate":
				b = append([]byte("{\"pairs\":null,"), b[1:]...)
			}
			opens := 0
			err = checkBootHeartbeat(path, r.svc, func(string) ([]byte, error) {
				opens++
				if opens == 1 {
					return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
				}
				if opens == 2 {
					return b, nil
				}
				return good, nil
			})
			if opens != 2 || !errors.Is(err, errBootService) {
				t.Fatalf("continued after bad evidence, opens %d, result %v", opens, err)
			}
		})
	}
}

func TestBootHeartbeatMissingLeavesNoBootOrderIntent(t *testing.T) {
	r, _ := tripGuardFixture(t)
	err := r.intent("move-boot-order", "fixture")
	if !errors.Is(err, errBootService) {
		t.Fatalf("missing status produced %v", err)
	}
	files, err := os.ReadDir(r.dir)
	returnOK(t, err)
	if len(files) != 0 {
		t.Fatal("failed heartbeat reserved the device change")
	}
}
