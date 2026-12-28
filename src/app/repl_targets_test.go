package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	wantCode := strings.Repeat("f", 64)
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
	key := strings.Repeat("a", 64)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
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
	rec, err := tc.Add(context.Background(), addr, thumb, code, key, "", false)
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
	if strings.Contains(string(rowJSON), key) || strings.Contains(string(rowJSON), "sealedTargetKey") || strings.Contains(string(rowJSON), code) || strings.Contains(string(rowJSON), "sealedCode") {
		t.Fatalf("List() leaked secret material: %s", string(rowJSON))
	}
	if plans := tc.VolSyncPlans(); len(plans) != 1 || plans[0].Job != "job1" {
		t.Fatalf("unexpected VolSyncPlans: %+v", plans)
	}

	diskRaw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatalf("ReadFile(targets.json): %v", err)
	}
	if strings.Contains(string(diskRaw), key) || strings.Contains(string(diskRaw), code) {
		t.Fatalf("targets.json wrote plaintext pairing code")
	}

	// Upserting the same thumbprint should update the existing target rather than duplicate it.
	rec2, err := tc.Upsert(addr, thumb, code, key, "HV-TARGET02", `D:\Replicas2`, true, &replTargetInfo{OK: true, Computer: "HV-TARGET02", IsHyperV: true, Folder: `D:\Replicas2`})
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

func newDistinctTargetTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}
	srv.StartTLS()
	return srv
}

func TestReplTargetConsoleFetchNetUseAndAggregate(t *testing.T) {
	const code1 = "ABCD-EFGH-JKLM-NPQR-STUV"
	const code2 = "WXYZ-2345-6789-ABCD-EFGH"

	srvNew := newDistinctTargetTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("b", 64) {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/v1/target/info":
			_ = json.NewEncoder(w).Encode(replTargetInfo{
				OK:           true,
				Computer:     "SCALE-VM01",
				Capabilities: []string{"volsync", "boothere", "livecut", "permanent", "netuse"},
			})
		case "/v1/target/netuse":
			_ = json.NewEncoder(w).Encode(nuView{
				At:       time.Now().UTC(),
				InBits:   840_000_000,
				OutBits:  24_000_000,
				LinkBits: 10_000_000_000,
				Adapters: []nuAdapter{{Name: "Ethernet 10Gb", LinkBits: 10_000_000_000, InBits: 840_000_000, OutBits: 24_000_000, Percent: 8.4}},
				History:  []nuPoint{{At: time.Now().UTC(), InBits: 840_000_000, OutBits: 24_000_000}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srvNew.Close()

	srvLegacy := newDistinctTargetTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("c", 64) {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/target/info" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(replTargetInfo{OK: true, Computer: "LEGACY-TGT02"})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"ok":false,"error":"not found"}`))
	}))
	defer srvLegacy.Close()

	storePath := filepath.Join(t.TempDir(), "Replication", "targets.json")
	tc, err := newReplTargetConsole(storePath, testMockSeal, testMockSeal)
	if err != nil {
		t.Fatalf("newReplTargetConsole: %v", err)
	}
	rec1, err := tc.Add(context.Background(), strings.TrimPrefix(srvNew.URL, "https://"), testCertThumbprint(srvNew), code1, strings.Repeat("b", 64), "", false)
	if err != nil {
		t.Fatalf("Add srvNew: %v", err)
	}
	rec2, err := tc.Add(context.Background(), strings.TrimPrefix(srvLegacy.URL, "https://"), testCertThumbprint(srvLegacy), code2, strings.Repeat("c", 64), "", false)
	if err != nil {
		t.Fatalf("Add srvLegacy: %v", err)
	}

	// Add a 3rd paired target whose service goes down.
	srvDown := newDistinctTargetTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(replTargetInfo{OK: true, Computer: "DOWN-TGT03"})
	}))
	rec3, err := tc.Add(context.Background(), strings.TrimPrefix(srvDown.URL, "https://"), testCertThumbprint(srvDown), code1, strings.Repeat("b", 64), "", false)
	if err != nil {
		t.Fatalf("Add srvDown: %v", err)
	}
	srvDown.Close()

	v1 := tc.FetchNetUse(context.Background(), rec1.ID)
	if v1.Scope != "target" || v1.TargetID != rec1.ID || v1.TargetName != "SCALE-VM01" || v1.Unsupported || v1.Error != "" {
		t.Fatalf("unexpected single target netuse: %+v", v1)
	}
	if v1.InBits != 840_000_000 || len(v1.Adapters) != 1 {
		t.Fatalf("unexpected rates/adapters: %+v", v1)
	}

	v2 := tc.FetchNetUse(context.Background(), rec2.ID)
	if !v2.Unsupported || v2.TargetName != "LEGACY-TGT02" || v2.Error == "" {
		t.Fatalf("expected 404 legacy target to set Unsupported=true: %+v", v2)
	}

	v3 := tc.FetchNetUse(context.Background(), rec3.ID)
	if v3.Unsupported || v3.Error == "" || !strings.Contains(v3.Error, "did not answer") {
		t.Fatalf("expected offline target error: %+v", v3)
	}

	var agg nuAggregateMeter
	all := tc.FetchAllTargetsNetUse(context.Background(), &agg)
	if all.Scope != "targets" || all.Error != "" || all.InBits != 840_000_000 || all.LinkBits != 10_000_000_000 {
		t.Fatalf("unexpected aggregate view: %+v", all)
	}
	if len(all.Targets) != 3 {
		t.Fatalf("expected 3 targets in summary, got %d", len(all.Targets))
	}
	if all.Targets[0].ID != rec1.ID || all.Targets[0].BusiestAdapter != "Ethernet 10Gb" {
		t.Fatalf("expected SCALE-VM01 first with busiest adapter, got %+v", all.Targets[0])
	}
	var sawLegacy, sawDown bool
	for _, tgt := range all.Targets {
		if tgt.ID == rec2.ID && tgt.Reachable && tgt.Unsupported {
			sawLegacy = true
		}
		if tgt.ID == rec3.ID && !tgt.Reachable && !tgt.Unsupported && tgt.Error != "" {
			sawDown = true
		}
	}
	if !sawLegacy || !sawDown {
		t.Fatalf("expected both legacy (reachable+unsupported) and down target in summary: %+v", all.Targets)
	}
}
