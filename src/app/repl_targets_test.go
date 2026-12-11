package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testCertThumbprint(srv *httptest.Server) string {
	sum := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(sum[:])
}

func testMockSeal(plain []byte) ([]byte, error) {
	out := make([]byte, len(plain))
	for i, b := range plain {
		out[i] = b ^ 0x5A
	}
	return out, nil
}

func TestReplTargetClientPinningAndAPI(t *testing.T) {
	const wantCode = "ABCD-EFGH-JKLM-NPQR-STUV"
	var gotAuth, gotMethod, gotPath, gotQuery, gotBody string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		if gotAuth != "Bearer "+wantCode {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/v1/target/info":
			_ = json.NewEncoder(w).Encode(replTargetInfo{
				OK:       true,
				Computer: "SCALE-VM01",
				OS:       "Microsoft Windows Server 2022 Standard",
				IsHyperV: false,
				Folder:   `C:\Received`,
			})
		case "/v1/target/volsync":
			_, _ = w.Write([]byte(`{"ok":true,"proxied":true}`))
		case "/v1/target/source-link":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/v1/target/livecut":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"ok":true,"started":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "https://")
	thumb := testCertThumbprint(srv)

	if _, err := newReplTargetClient(addr, "bad", wantCode); err == nil {
		t.Fatal("expected invalid thumbprint to be rejected")
	}
	if _, err := newReplTargetClient(addr, thumb, "SHORT"); err == nil {
		t.Fatal("expected short pairing code to be rejected")
	}

	wrongThumb := strings.Repeat("0", 64)
	badClient, err := newReplTargetClient(addr, wrongThumb, wantCode)
	if err != nil {
		t.Fatalf("newReplTargetClient(wrongThumb): %v", err)
	}
	if _, err := badClient.Info(context.Background()); err == nil {
		t.Fatal("expected TLS certificate thumbprint mismatch to fail")
	}

	client, err := newReplTargetClient(addr, thumb, wantCode)
	if err != nil {
		t.Fatalf("newReplTargetClient: %v", err)
	}
	info, err := client.Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if !info.OK || info.Computer != "SCALE-VM01" || info.IsHyperV {
		t.Fatalf("unexpected Info: %+v", info)
	}

	status, ct, body, err := client.Proxy(context.Background(), http.MethodPost, "/volsync", "dests=1", []byte(`{"action":"read"}`))
	if err != nil || status != http.StatusOK {
		t.Fatalf("Proxy status=%d err=%v body=%s", status, err, string(body))
	}
	if !strings.Contains(ct, "application/json") || gotMethod != http.MethodPost || gotPath != "/v1/target/volsync" || gotQuery != "dests=1" || !strings.Contains(gotBody, `"read"`) {
		t.Fatalf("unexpected proxy forwarding: ct=%q method=%s path=%s query=%s body=%s", ct, gotMethod, gotPath, gotQuery, gotBody)
	}

	if err := client.UpsertSourceLink(context.Background(), targetSourceLink{ID: "ag1", Name: "PHYS01", Address: "192.0.2.10:44390", Thumbprint: thumb, Key: "k1"}); err != nil {
		t.Fatalf("UpsertSourceLink: %v", err)
	}
	if gotPath != "/v1/target/source-link" {
		t.Fatalf("expected /v1/target/source-link, got %s", gotPath)
	}

	cStatus, cBody, err := client.StartLiveCutover(context.Background(), targetLiveCutRequest{Agent: "ag1", Job: "job1"})
	if err != nil || cStatus != http.StatusAccepted || !strings.Contains(string(cBody), `"started":true`) {
		t.Fatalf("StartLiveCutover status=%d err=%v body=%s", cStatus, err, string(cBody))
	}
}

func TestReplTargetConsolePersistRedactAndFind(t *testing.T) {
	const code = "WXYZ-2345-6789-ABCD-EFGH"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+code {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(replTargetInfo{
			OK:       true,
			Computer: "HV-TARGET02",
			IsHyperV: true,
			Folder:   `D:\Replicas`,
			VolSyncPlan: &vsPlan{
				Source: "PHYS01",
				Agent:  "ag1",
				Job:    "job1",
				Pairs:  []vsPair{{Letter: "D", Dest: `E:\`}},
			},
		})
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "https://")
	thumb := testCertThumbprint(srv)
	storePath := filepath.Join(t.TempDir(), "Replication", "targets.json")

	tc, err := newReplTargetConsole(storePath, testMockSeal, testMockSeal)
	if err != nil {
		t.Fatalf("newReplTargetConsole: %v", err)
	}
	rec, err := tc.Add(context.Background(), addr, thumb, code, "", false)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if rec.Name != "HV-TARGET02" || rec.Folder != `D:\Replicas` {
		t.Fatalf("unexpected added record: %+v", rec)
	}

	rows := tc.List()
	if len(rows) != 1 {
		t.Fatalf("expected 1 target row, got %d", len(rows))
	}
	rowJSON, err := json.Marshal(rows)
	if err != nil {
		t.Fatalf("Marshal rows: %v", err)
	}
	if strings.Contains(string(rowJSON), code) || strings.Contains(string(rowJSON), "sealedCode") {
		t.Fatalf("List() leaked secret material: %s", string(rowJSON))
	}
	if plans := tc.VolSyncPlans(); len(plans) != 1 || plans[0].Job != "job1" {
		t.Fatalf("unexpected VolSyncPlans: %+v", plans)
	}

	diskRaw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatalf("ReadFile(targets.json): %v", err)
	}
	if strings.Contains(string(diskRaw), code) {
		t.Fatalf("targets.json wrote plaintext pairing code")
	}

	// Upserting the same thumbprint should update the existing target rather than duplicate it.
	rec2, err := tc.Upsert(addr, thumb, code, "HV-TARGET02", `D:\Replicas2`, true, &replTargetInfo{OK: true, Computer: "HV-TARGET02", IsHyperV: true, Folder: `D:\Replicas2`})
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if rec2.ID != rec.ID || len(tc.List()) != 1 {
		t.Fatalf("Upsert created duplicate: id1=%s id2=%s len=%d", rec.ID, rec2.ID, len(tc.List()))
	}

	found, ok := tc.FindByReceiver("", thumb)
	if !ok || found.ID != rec.ID {
		t.Fatalf("FindByReceiver by thumbprint failed: ok=%v found=%+v", ok, found)
	}
	foundByAddr, ok := tc.FindByReceiver(addr, "")
	if !ok || foundByAddr.ID != rec.ID {
		t.Fatalf("FindByReceiver by address failed: ok=%v found=%+v", ok, foundByAddr)
	}

	// Reload from disk and verify sealed pairing code unseals and client still connects.
	reloaded, err := newReplTargetConsole(storePath, testMockSeal, testMockSeal)
	if err != nil {
		t.Fatalf("reload newReplTargetConsole: %v", err)
	}
	if len(reloaded.List()) != 1 {
		t.Fatalf("reloaded len=%d", len(reloaded.List()))
	}
	reloaded.RefreshOne(context.Background(), rec.ID)
	after := reloaded.List()[0]
	if !after.Live.Reachable || after.Live.Info == nil || after.Live.Info.Computer != "HV-TARGET02" {
		t.Fatalf("expected reloaded RefreshOne to succeed: %+v", after.Live)
	}

	if err := reloaded.Remove(rec.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := reloaded.Remove("missing-id"); err == nil {
		t.Fatal("expected Remove(missing) to error")
	}
}

func TestTargetHostMatches(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"scale-vm01.example.com", "SCALE-VM01", true},
		{"scale-vm01.example.com:44380", "scale-vm01", true},
		{"192.168.10.20:44380", "192.168.10.20", true},
		{"192.168.10.20", "192.168.10.21", false},
		{"192.168.10.20", "host01", false},
		{"", "host01", false},
	}
	for _, tc := range cases {
		if got := targetHostMatches(tc.a, tc.b); got != tc.want {
			t.Errorf("targetHostMatches(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
