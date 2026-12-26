//go:build windows

package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM security belongs to the process. Keep both probes out of the test
// runner's COM apartment and out of the agent. No service, snapshot or
// machine-wide permissions are created or changed here.
func TestMigrationWriterCallbackDisposableWindows(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable hosted Windows runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	const key = "SIMM_TEST_VSS_CALLBACK"
	if mode := os.Getenv(key); mode != "" {
		if mode != "default" && mode != "local" {
			t.Fatal("unknown probe mode")
		}
		var writers []pfWriter
		err := vssRunOnCOMThread(func() error {
			if mode == "local" {
				if err := testLocalWriterCOM(); err != nil {
					return err
				}
			}
			var err error
			writers, err = pfReadWriters(ctx)
			return err
		})
		if err != nil || len(writers) == 0 {
			t.Fatalf("VSS probe %s: read-only writer query did not complete: %v", mode, err)
		}
		found, stable := 0, false
		for _, w := range writers {
			if strings.EqualFold(w.Name, "System Writer") {
				found++
				stable = w.Status == rdyPass
			}
		}
		t.Logf("VSS probe %s: %d writer states, System Writer count %d, stable %t", mode, len(writers), found, stable)
		if mode == "local" && (found != 1 || !stable) {
			t.Fatal("the scoped process did not receive one stable System Writer response")
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"default", "local"} {
		before, _ := testLastWriterDenial(t, ctx)
		cmd := exec.CommandContext(ctx, exe, "-test.v", "-test.count=1", "-test.run=^TestMigrationWriterCallbackDisposableWindows$")
		cmd.Env = append(os.Environ(), key+"="+mode)
		out, err := cmd.CombinedOutput()
		seen := false
		for _, line := range strings.Split(string(out), "\n") {
			if i := strings.Index(line, "VSS probe "+mode+":"); i >= 0 {
				t.Log(strings.TrimSpace(line[i:]))
				seen = true
			}
		}
		if !seen {
			t.Fatalf("the %s probe returned no evidence: %v", mode, err)
		}
		// Let the Application channel record a rejected callback. Compare
		// record numbers, so a previous denial cannot implicate this probe.
		time.Sleep(time.Second)
		after, system := testLastWriterDenial(t, ctx)
		t.Logf("VSS probe %s: new 8194 event %t, System Writer access denied %t", mode, after > before, after > before && system)
		if err != nil {
			t.Fatalf("read-only %s writer probe failed: %v", mode, err)
		}
		if after < before || (mode == "local" && after > before) {
			t.Fatal("the event log changed unexpectedly during the writer check")
		}
	}
}

// Read at most one matching record. No raw event or writer metadata is logged.
func testLastWriterDenial(t *testing.T, ctx context.Context) (uint64, bool) {
	t.Helper()
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(system, "wevtutil.exe"), "qe", "Application",
		"/q:*[System[Provider[@Name='VSS'] and EventID=8194]]", "/rd:true", "/c:1", "/f:xml", "/uni:false")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("read Application events: %v", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return 0, false
	}
	var event struct {
		ID uint64 `xml:"System>EventRecordID"`
	}
	if err := xml.Unmarshal(raw, &event); err != nil || event.ID == 0 {
		t.Fatal("could not identify the last VSS event")
	}
	detail := strings.ToLower(string(raw))
	return event.ID, strings.Contains(detail, "e8132975-6f93-4464-a53e-1050253ae220") && strings.Contains(detail, "80070005")
}

// Configure COM only inside the short-lived diagnostic process.
// Give the standard local VSS identities execute and execute-local only.
// https://learn.microsoft.com/windows/win32/vss/security-considerations-for-requestors
func testLocalWriterCOM() error {
	sd, err := windows.SecurityDescriptorFromString("O:SYG:SYD:P(A;;0x3;;;SY)(A;;0x3;;;LS)(A;;0x3;;;NS)(A;;0x3;;;BA)(A;;0x3;;;BO)")
	if err != nil {
		return err
	}
	abs, err := sd.ToAbsolute()
	if err != nil {
		return err
	}
	// Let COM select the authentication services, require packet privacy,
	// and allow the peer to identify, but never impersonate, the caller.
	hr, _, _ := modOle32Vss.NewProc("CoInitializeSecurity").Call(uintptr(unsafe.Pointer(abs)), 0xffffffff, 0, 0, 6, 2, 0, 0, 0)
	runtime.KeepAlive(abs)
	if int32(hr) < 0 {
		return fmt.Errorf("VSS callback security returned 0x%08X", uint32(hr))
	}
	return nil
}
