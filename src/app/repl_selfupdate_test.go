package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRememberedAccountsCrossMatchVolsyncAndReplAndAgentID(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	seal := func(b []byte) ([]byte, error) { return append([]byte("S:"), b...), nil }
	unseal := func(b []byte) ([]byte, error) {
		if len(b) < 2 || string(b[:2]) != "S:" {
			return nil, errors.New("bad seal")
		}
		return append([]byte(nil), b[2:]...), nil
	}
	store := newVCRemember(filepath.Join(t.TempDir(), "vcenter-signins.json"), seal, unseal)
	if err := store.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	// A domain account remembered only under volsync: (short name) must still
	// be found for FQDN and IP-addressed agent pushes.
	if err := store.Remember(vsRememberKey("PCRODBROCNEW"), `PCROD\jadmin`, "Pass-1!", "", now); err != nil {
		t.Fatal(err)
	}
	// A local account under volsync: must never leak into agent push lookups.
	if err := store.Remember(vsRememberKey("LOCALSRV"), `LOCALSRV\Administrator`, "Local-1!", "", now); err != nil {
		t.Fatal(err)
	}

	u, pw, key, ok := replFindRememberedPushAccount(store, "pcrodbrocnew.pcrod.mass", "PCRODBROCNEW", "PCRODBROCNEW-TA")
	if !ok || u != `PCROD\jadmin` || pw != "Pass-1!" || key != "volsync:pcrodbrocnew" {
		t.Fatalf("volsync fallback for FQDN = (%q, %q, %q, %v)", u, pw, key, ok)
	}
	u, pw, key, ok = replFindRememberedPushAccount(store, "172.16.2.20", "PCRODBROCNEW", "PCRODBROCNEW-TA")
	if !ok || u != `PCROD\jadmin` || pw != "Pass-1!" || key != "volsync:pcrodbrocnew" {
		t.Fatalf("volsync fallback for IP+computer = (%q, %q, %q, %v)", u, pw, key, ok)
	}
	if _, _, _, ok := replFindRememberedPushAccount(store, "localsrv.pcrod.mass", "LOCALSRV", "PCRODBROCNEW-TA"); ok {
		t.Fatal("local volsync account should not match remote agent push")
	}

	// Conversely, an account saved only under repl: (FQDN) must be found by
	// vsFindRememberedPassword for a short-name drive-copy plan.
	if !replRememberPushAccount(store, "appsrv.pcrod.mass", `PCROD\svc`, "Pass-2!", "PCRODBROCNEW-TA", now) {
		t.Fatal("replRememberPushAccount failed")
	}
	if gotPW, ok := vsFindRememberedPassword(store, "APPSRV", `pcrod\svc`); !ok || gotPW != "Pass-2!" {
		t.Fatalf("vsFindRememberedPassword(repl fallback) = (%q, %v)", gotPW, ok)
	}

	// replRememberedPushAccountsForRows attaches matched agent IDs and adds
	// paired direct-update capability only for reachable older Windows agents
	// without an already-remembered account.
	rows := []replAgentRow{
		{ID: "ag-pcrod", Name: "PCRODBROCNEW", Address: "pcrodbrocnew.pcrod.mass:44390", OS: "Windows", Live: replAgentLive{Reachable: true, Version: "3.5.53", Computer: "PCRODBROCNEW", Platform: "Windows", DirectUpdate: true}},
		{ID: "ag-direct", Name: "SQL01", Address: "sql01.pcrod.mass:44390", OS: "Windows", Live: replAgentLive{Reachable: true, Version: "3.5.54", Computer: "SQL01", Platform: "Windows", DirectUpdate: true}},
		{ID: "ag-current", Name: "CUR01", Address: "cur01.pcrod.mass:44390", OS: "Windows", Live: replAgentLive{Reachable: true, Version: "3.5.55", Computer: "CUR01", Platform: "Windows", DirectUpdate: true}},
		{ID: "ag-linux", Name: "LNX01", Address: "lnx01.pcrod.mass:44390", OS: "Linux", Live: replAgentLive{Reachable: true, Version: "3.5.54", Computer: "LNX01", Platform: "Linux", DirectUpdate: true}},
	}
	listed := replRememberedPushAccountsForRows(store, rows, "PCRODBROCNEW-TA", "3.5.55")
	byAgent := map[string]map[string]string{}
	for _, item := range listed {
		if item["agent"] != "" {
			byAgent[item["agent"]] = item
		}
	}
	if byAgent["ag-pcrod"]["user"] != `PCROD\jadmin` {
		t.Fatalf("ag-pcrod entry = %+v, want PCROD\\jadmin", byAgent["ag-pcrod"])
	}
	if byAgent["ag-direct"]["user"] != "its paired key" {
		t.Fatalf("ag-direct entry = %+v, want direct paired key", byAgent["ag-direct"])
	}
	if _, ok := byAgent["ag-current"]; ok {
		t.Fatalf("current agent should not get direct-update placeholder: %+v", byAgent["ag-current"])
	}
	if _, ok := byAgent["ag-linux"]; ok {
		t.Fatalf("linux agent should not get Windows direct-update placeholder: %+v", byAgent["ag-linux"])
	}
}

func TestPostConnectAccessDeniedDoesNotForgetRememberedAccount(t *testing.T) {
	if !replPushAuthRefused(errors.New("WinRM: Access is denied")) {
		t.Fatal("pre-connect WinRM Access is denied must still count as auth refusal")
	}
	postErr := &replPostConnectError{err: errors.New("the setup on pcrodbrocnew.pcrod.mass did not finish: Copy-Item: Access is denied")}
	if replPushAuthRefused(postErr) {
		t.Fatal("post-connect Access is denied must not forget a verified remembered password")
	}
}

func TestSameAuthenticodeSignerValidation(t *testing.T) {
	if err := replSameAuthenticodeSigner("TechSavageWorks", "techsavageworks"); err != nil {
		t.Fatalf("matching publisher failed: %v", err)
	}
	if err := replSameAuthenticodeSigner("TechSavageWorks", "Other Corp"); err == nil {
		t.Fatal("mismatched publisher was accepted")
	}
	if err := replSameAuthenticodeSigner("TechSavageWorks", ""); err == nil {
		t.Fatal("empty candidate publisher was accepted")
	}
	if err := replSameAuthenticodeSigner("", "TechSavageWorks"); err == nil {
		t.Fatal("empty self publisher was accepted")
	}
}

func TestDirectAgentUpdateOverPairedTLS(t *testing.T) {
	dir := t.TempDir()
	key := replNewAgentKey()
	cfg := replAgentConfig{Port: 0, KeyHash: replKeyHash(key)}
	cert, thumb, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := newReplAgent(dir, &replFakePlatform{})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := startReplAgentServer("127.0.0.1:0", agent, cfg, cert, thumb, "3.5.53")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	var stopRequested int32
	srv.requestStop = func() { atomic.StoreInt32(&stopRequested, 1) }

	// Isolate hooks and restore after test.
	origSupported := replSelfUpdateSupportedFn
	origVerify := replSelfUpdateVerifyFn
	origApply := replSelfUpdateApplyFn
	origSelfPath := replSelfUpdateSelfPathFn
	defer func() {
		replSelfUpdateSupportedFn = origSupported
		replSelfUpdateVerifyFn = origVerify
		replSelfUpdateApplyFn = origApply
		replSelfUpdateSelfPathFn = origSelfPath
	}()

	selfDir := t.TempDir()
	fakeSelf := filepath.Join(selfDir, "SIMM-Agent.exe")
	if err := os.WriteFile(fakeSelf, bytes.Repeat([]byte("A"), 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(t.TempDir(), "Server-Inventory-Configuration-Manager.exe")
	candidateBytes := bytes.Repeat([]byte("B"), 4096)
	if err := os.WriteFile(candidate, candidateBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	replSelfUpdateSelfPathFn = func() (string, error) { return fakeSelf, nil }
	replSelfUpdateSupportedFn = func() bool { return false }

	client, err := newReplAgentClient(srv.listener.Addr().String(), thumb, key)
	if err != nil {
		t.Fatal(err)
	}

	// Keep a non-default saved job across an unsuccessful update.
	job, err := agent.SaveJob(replJobSpec{Name: "Preserve settings", FilesOnly: true, RPOMinutes: 22, NoStopFor: "source", Receiver: replReceiverLink{Address: "localhost:44380", Thumbprint: strings.Repeat("a", 64), Code: strings.Repeat("A", 20)}})
	if err != nil {
		t.Fatal(err)
	}
	// Older/unsupported agent advertises DirectUpdate=false and returns errReplAgentNoDirectUpdate.
	hello, err := client.Hello(context.Background())
	if err != nil || hello.DirectUpdate {
		t.Fatalf("unsupported hello = (%+v, %v), want DirectUpdate=false", hello, err)
	}
	if err := client.UpdateAgent(context.Background(), candidate, "3.5.54", nil); !errors.Is(err, errReplAgentNoDirectUpdate) {
		t.Fatalf("unsupported UpdateAgent err = %v, want errReplAgentNoDirectUpdate", err)
	}

	// Enable direct update.
	replSelfUpdateSupportedFn = func() bool { return true }
	hello, err = client.Hello(context.Background())
	if err != nil || !hello.DirectUpdate {
		t.Fatalf("supported hello = (%+v, %v), want DirectUpdate=true", hello, err)
	}

	// Downgrade and same-version uploads are refused.
	if err := client.UpdateAgent(context.Background(), candidate, "3.5.53", nil); err == nil || !strings.Contains(err.Error(), "not newer") {
		t.Fatalf("same-version err = %v, want not newer", err)
	}
	if err := client.UpdateAgent(context.Background(), candidate, "3.5.52", nil); err == nil || !strings.Contains(err.Error(), "not newer") {
		t.Fatalf("downgrade err = %v, want not newer", err)
	}

	// Tampered SHA-256 header is refused and leaves no temp file behind.
	badReq, _ := http.NewRequest(http.MethodPost, "https://"+srv.listener.Addr().String()+replAgentPath+"update", bytes.NewReader(candidateBytes))
	badReq.Header.Set("Authorization", "Bearer "+key)
	badReq.Header.Set(replSelfUpdateHeaderVer, "3.5.54")
	badReq.Header.Set(replSelfUpdateHeaderHash, strings.Repeat("0", 64))
	resp, err := client.client.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad sha256 status = %d, want 400", resp.StatusCode)
	}

	// Verifier rejection (e.g. bad Authenticode signature) returns 403 and cleans up temp file.
	replSelfUpdateVerifyFn = func(selfPath, stagedPath, targetVersion string) error {
		return errors.New("Authenticode signature mismatch")
	}
	if err := client.UpdateAgent(context.Background(), candidate, "3.5.54", nil); err == nil || !strings.Contains(err.Error(), "Authenticode signature mismatch") {
		t.Fatalf("verifier rejection err = %v", err)
	}

	reopened, err := newReplAgent(dir, &replFakePlatform{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []*replAgent{agent, reopened} {
		rows := a.Jobs()
		if len(rows) != 1 || rows[0].Spec.ID != job.Spec.ID || !rows[0].Spec.FilesOnly || rows[0].Spec.NoStopFor != "source" || rows[0].Spec.RPOMinutes != 22 || !rows[0].HasCode {
			t.Fatal("an unsuccessful update changed the job")
		}
	}

	// Active shadow-copy session blocks update with errReplAgentUpdateBusy (409).
	replSnaps.mu.Lock()
	if replSnaps.sessions == nil {
		replSnaps.sessions = map[string]*replSnapSession{}
	}
	replSnaps.sessions["test-snap"] = &replSnapSession{drive: "C", used: time.Now(), release: func() {}}
	replSnaps.mu.Unlock()
	if err := client.UpdateAgent(context.Background(), candidate, "3.5.54", nil); !errors.Is(err, errReplAgentUpdateBusy) {
		t.Fatalf("busy shadow copy err = %v, want errReplAgentUpdateBusy", err)
	}
	replSnaps.mu.Lock()
	delete(replSnaps.sessions, "test-snap")
	replSnaps.mu.Unlock()

	// Happy path: verifier confirms exact staged bytes & version, applier swaps and requests stop.
	var verifiedVersion string
	var appliedBytes []byte
	wantSum := sha256.Sum256(candidateBytes)
	replSelfUpdateVerifyFn = func(selfPath, stagedPath, targetVersion string) error {
		verifiedVersion = targetVersion
		raw, err := os.ReadFile(stagedPath)
		if err != nil {
			return err
		}
		gotSum := sha256.Sum256(raw)
		if hex.EncodeToString(gotSum[:]) != hex.EncodeToString(wantSum[:]) {
			return errors.New("staged bytes mismatch")
		}
		return nil
	}
	replSelfUpdateApplyFn = func(selfPath, stagedPath string, requestStop func()) error {
		var err error
		appliedBytes, err = os.ReadFile(stagedPath)
		if err != nil {
			return err
		}
		_ = os.Remove(stagedPath)
		requestStop()
		return nil
	}

	if err := client.UpdateAgent(context.Background(), candidate, "3.5.54", nil); err != nil {
		t.Fatalf("happy-path UpdateAgent failed: %v", err)
	}
	if verifiedVersion != "3.5.54" {
		t.Fatalf("verifiedVersion = %q, want 3.5.54", verifiedVersion)
	}
	if !bytes.Equal(appliedBytes, candidateBytes) {
		t.Fatal("applied bytes did not match uploaded executable")
	}
	if atomic.LoadInt32(&stopRequested) != 1 {
		t.Fatal("requestStop was not invoked after applying update")
	}
	// Ensure no leftover .tmp files remain in selfDir.
	entries, _ := os.ReadDir(selfDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover staged temp file: %s", e.Name())
		}
	}
}

// Windows takes the next wait in the list for every stop within a day, so a
// longer later wait made the third update of a day pause for a minute.
func TestEveryAgentUpdateOfADayRestartsQuickly(t *testing.T) {
	for i, delay := range replSelfUpdateRestartDelays {
		if delay <= 0 || delay > 5*time.Second {
			t.Errorf("restart %d waits %s", i+1, delay)
		}
	}
}
