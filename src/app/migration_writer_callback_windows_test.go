//go:build windows

package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// COM security belongs to the process. Keep both probes out of the test
// runner's COM apartment and out of the agent. No service, snapshot or
// machine-wide permissions are created or changed here.
func TestMigrationWriterCallbackDisposableWindows(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || !isAdministrator() {
		t.Skip("requires a disposable hosted Windows runner")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	const key = "SIMM_TEST_VSS_CALLBACK"
	if mode := os.Getenv(key); mode != "" {
		if mode != "default" && mode != "local" {
			t.Fatal("unknown probe mode")
		}
		if mode == "local" {
			release := startAgentWriters(func(string) {})
			defer release()
		}
		var writers []pfWriter
		// Gathering the writers has pfWriterLimit, as in the application. A busy
		// build machine can need more; which writers answer is what counts.
		var err error
		for try := 0; try < 2; try++ {
			err = vssRunOnCOMThread(func() error {
				var err error
				writers, err = pfReadWriters(ctx)
				return err
			})
			if err == nil || !strings.Contains(err.Error(), "did not finish within") {
				break
			}
			t.Logf("VSS probe %s: %v, reading again", mode, err)
		}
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

func TestAgentCallbackRights(t *testing.T) {
	sid := func(value string) *windows.SID {
		t.Helper()
		s, err := windows.StringToSid(value)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(rules []writerAccessRule, want string) {
		t.Helper()
		got, err := writerCallbackSDDL(rules)
		if err != nil || got != "O:SYG:SYD:P"+want {
			t.Fatalf("unexpected local callback rights %q, %v", got, err)
		}
		sd, err := windows.SecurityDescriptorFromString(got)
		if err != nil || !sd.IsValid() {
			t.Fatalf("invalid COM descriptor: %v", err)
		}
		if _, err := sd.ToAbsolute(); err != nil {
			t.Fatal(err)
		}
	}
	const system = "(A;;0x3;;;S-1-5-18)(A;;0x3;;;S-1-5-19)"
	const network = "(A;;0x3;;;S-1-5-20)"
	const groups = "(A;;0x3;;;S-1-5-32-544)(A;;0x3;;;S-1-5-32-551)"
	const service = "S-1-5-80-101-102-103-104-105"
	const user = "S-1-5-21-100-200-300-1001"
	check(nil, system+network+groups)
	check([]writerAccessRule{
		{sid(service), false, 1},
		{sid(user), true, 3},
		{sid("S-1-5-18"), false, 1},
		{sid("S-1-5-21-100-200-300-1002"), true, 2},
	}, system+network+"(A;;0x3;;;"+user+")"+groups+"(A;;0x3;;;"+service+")")
	// A writer can also be in Administrators or Backup Operators. A deny
	// always takes precedence, even if a later alias grants access.
	check([]writerAccessRule{
		{sid(user), true, 1},
		{sid(user), true, 0},
		{sid("S-1-5-20"), false, 0},
		{sid("S-1-5-20"), false, 3},
	}, "(D;;0x3;;;S-1-5-20)(D;;0x3;;;"+user+")"+system+groups)
	for _, invalid := range []writerAccessRule{
		{nil, false, 1},
		{sid(user), true, 4},
		{sid("S-1-1-0"), false, 1},      // Everyone
		{sid("S-1-5-11"), false, 3},     // Authenticated Users
		{sid("S-1-5-80-0"), false, 1},   // All Services
		{sid("S-1-5-32-545"), false, 1}, // Users
	} {
		if descriptor, err := writerCallbackSDDL([]writerAccessRule{invalid}); err == nil || descriptor != "" {
			t.Fatal("untrusted callback rights were accepted")
		}
	}
}

func testHoldAgentWriters() func() {
	vssCreateMu.Lock()
	previous := agentWriterProblem
	agentWriterProblem = fmt.Errorf("%w in test", errAgentWriterAccess)
	vssCreateMu.Unlock()
	return func() {
		vssCreateMu.Lock()
		agentWriterProblem = previous
		vssCreateMu.Unlock()
	}
}

func TestAgentWriterSetupFailureHoldsSnapshots(t *testing.T) {
	restore := testHoldAgentWriters()
	defer restore()
	if rows, err := pfReadWriters(context.Background()); !errors.Is(err, errAgentWriterAccess) || len(rows) != 0 {
		t.Fatal("inventory did not report the writer setup failure")
	}
	if set, err := vssCreateSnapshotSet([]string{"invalid-volume"}); !errors.Is(err, errAgentWriterAccess) || set != nil {
		t.Fatal("snapshot preparation did not stop at the writer setup failure")
	}
}

// Run against the actual service in the existing clean install test. Verify
// a copy through paired TLS using a disposable NTFS volume and synthetic data.
func testInstalledWriterCallbacks(t *testing.T, c *replAgentClient) {
	t.Helper()
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		return
	}
	number, root, detach := replTestNTFSDisk(t, 4<<30)
	defer detach()
	if len(root) != 3 || root[1:] != `:\` || strings.EqualFold(root[:2], os.Getenv("SystemDrive")) {
		t.Fatal("could not identify the disposable test volume")
	}
	// A failed security check stays a hold even when a job normally
	// permits live reads. Inject the failure in the test process only.
	func() {
		restore := testHoldAgentWriters()
		defer restore()
		set, err := openVMAgentDisks([]int{number}, true, nil)
		if set != nil {
			set.Close()
			t.Fatal("writer setup failure allowed a live disk read")
		}
		if !errors.Is(err, errAgentWriterAccess) {
			t.Fatalf("the copy did not report the writer setup failure: %v", err)
		}
	}()
	dir, err := os.MkdirTemp(root, "writer-proof-")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(filepath.Base(dir), "orders.txt")
	const saved = "the original synthetic record"
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	before, _ := testLastWriterDenial(t, ctx)
	facts, err := c.migrationEvidence(ctx)
	if err != nil || facts.WriterProblem != "" {
		t.Fatalf("the installed agent could not report its writers: %v, %s", err, facts.WriterProblem)
	}
	count := 0
	for _, w := range facts.Writers {
		if strings.EqualFold(w.Name, "System Writer") && w.Status == rdyPass {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the service reported %d stable System Writers", count)
	}
	// Send each session change once. A lost response is a failed test.
	var opened struct{ ID, Error string }
	if err := c.callWith(ctx, c.snapClient(), http.MethodPost, "snapopen", nil, replSnapRequest{Drive: root[:1]}, &opened); err != nil || opened.ID == "" || opened.Error != "" {
		t.Fatalf("the installed agent could not take a snapshot of the test disk: %v, %s", err, opened.Error)
	}
	id := opened.ID
	func() {
		defer func() {
			closeCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
			defer stop()
			var closed struct{ OK bool }
			if err := c.callWith(closeCtx, c.snapClient(), http.MethodPost, "snapclose", nil, replSnapRequest{ID: id}, &closed); err != nil || !closed.OK {
				t.Errorf("the agent did not confirm snapshot release: %v", err)
			}
		}()
		const live = "updated after taking the snapshot"
		if err := os.WriteFile(path, []byte(live), 0600); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != live {
			t.Fatal("the live file did not change as expected")
		}
		var got []byte
		size, _, err := c.SnapFile(ctx, id, name, nil, func(offset int64, data []byte) error {
			if offset != int64(len(got)) || len(got)+len(data) > len(saved) {
				return errors.New("invalid snapshot read")
			}
			got = append(got, data...)
			return nil
		})
		if err != nil || size != int64(len(saved)) || string(got) != saved {
			t.Fatalf("did not receive the original file from the snapshot: %v", err)
		}
	}()
	time.Sleep(time.Second)
	if after, _ := testLastWriterDenial(t, ctx); after != before {
		t.Fatal("Windows reported a new VSS callback error or the event log changed")
	}
	t.Logf("Installed agent reported %d writers including one stable System Writer. The snapshot returned the original file with no new VSS 8194 event.", len(facts.Writers))
}
