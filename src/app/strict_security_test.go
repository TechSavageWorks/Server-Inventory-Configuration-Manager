package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// useStrictSecurity turns the opt-in setting on for one test (rule 372).
func useStrictSecurity(t *testing.T) {
	t.Helper()
	strictSecurity.Store(true)
	t.Cleanup(func() { strictSecurity.Store(false) })
}

func TestStricterSecurityIsOffUnlessChosen(t *testing.T) {
	dir := t.TempDir()
	if loadUISettings(dir).StrictSecurity || strictSecurity.Load() {
		t.Fatal("stricter security must be opt-in")
	}
	if err := os.WriteFile(uiSettingsPath(dir), []byte(`{"schema":1,"confirmStyle":"tick","timeFormat":"12"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadUISettings(dir).StrictSecurity {
		t.Fatal("settings saved by an earlier version turned it on")
	}
	settings := defaultUISettings()
	settings.StrictSecurity = true
	if err := saveUISettings(dir, settings); err != nil || !loadUISettings(dir).StrictSecurity {
		t.Fatal("the choice was not kept", err)
	}
}

// An agent that 3.6.45 or 3.6.46 left with its own key list, and one from
// before them, keep every console they had.
func TestAgentKeepsConsolesFromEveryVersion(t *testing.T) {
	for _, field := range []string{"keyHashes", "enrolledKeys"} {
		dir := t.TempDir()
		raw, _ := json.Marshal(map[string]any{"port": 44390, "keyHash": replKeyHash("current"), field: []string{replKeyHash("second")}})
		if err := os.WriteFile(filepath.Join(dir, replConfigName), raw, 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadReplAgentConfig(dir)
		if err != nil || !replKeyMatches(replKeyHash("second"), cfg.KeyHash, cfg.KeyHashes) {
			t.Fatalf("%s: a second console was dropped: %v", field, err)
		}
		if _, _, _, err := replPairAgent(dir, "third"); err != nil {
			t.Fatal(err)
		}
		cfg, err = loadReplAgentConfig(dir)
		if err != nil || !replKeyMatches(replKeyHash("current"), cfg.KeyHash, cfg.KeyHashes) || !replKeyMatches(replKeyHash("second"), cfg.KeyHash, cfg.KeyHashes) {
			t.Fatalf("%s: pairing a third console dropped an earlier one: %v", field, err)
		}
		// An update installs over the agent with a new key.
		kept := replInstallConfig(dir, 44390, "updated", false)
		if !replKeyMatches(replKeyHash("current"), kept.KeyHash, kept.KeyHashes) {
			t.Fatal("updating the agent dropped a console")
		}
		if only := replInstallConfig(dir, 44390, "updated", true); len(only.KeyHashes) != 0 {
			t.Fatal("stricter security kept other consoles")
		}
	}
}

// The three kinds of paired target: one that takes the pairing code, one that
// only takes its key, and a receiver that has no management at all.
func TestPairingCodeManagesTargetsUnlessTheyNeedTheirKey(t *testing.T) {
	const code = "ABCD-EFGH-JKLM-NPQR-STUV"
	for _, kind := range []string{"code", "key", "receiver"} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case kind == "key":
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": targetKeyRequiredText})
			case kind == "receiver":
				http.NotFound(w, r)
			case r.Header.Get("Authorization") != "Bearer "+vmNormalizePairingCode(code) && r.Header.Get("Authorization") != "Bearer "+code:
				w.WriteHeader(http.StatusUnauthorized)
			default:
				_ = json.NewEncoder(w).Encode(replTargetInfo{OK: true, Computer: "TARGET01", IsHyperV: true, Folder: `D:\\Replicas`})
			}
		}))
		tc, err := newReplTargetConsole(filepath.Join(t.TempDir(), "targets.json"), testMockSeal, testMockSeal)
		if err != nil {
			t.Fatal(err)
		}
		described := 0
		tc.describe = func(context.Context, string, string, string) (bool, []vmReceiverDisk, error) {
			described++
			return true, nil, nil
		}
		rec, err := tc.Add(context.Background(), strings.TrimPrefix(srv.URL, "https://"), testCertThumbprint(srv), code, "", "TARGET01", false)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		tc.RefreshOne(context.Background(), rec.ID)
		live := tc.List()[0].Live
		if !live.Reachable || live.NeedsKey != (kind == "key") || live.Info == nil {
			t.Fatalf("%s: %+v", kind, live)
		}
		if kind == "code" && (!live.Info.IsHyperV || described != 0) {
			t.Fatal("the pairing code did not read the target's details")
		}
		if kind == "key" && live.Error != targetKeyFixText {
			t.Fatalf("the fix is not named: %q", live.Error)
		}
		// With the setting on, the code never reaches a management route.
		strictSecurity.Store(true)
		if _, err := tc.Client(rec.ID); err == nil {
			t.Error("stricter security managed a target with its pairing code")
		}
		strictSecurity.Store(false)
		srv.Close()
	}
}

func TestDiskChainsSpreadOverFolders(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "Base", "parent.vhdx")
	child := filepath.Join(root, "Snapshots", "child.avhdx")
	for _, p := range []string{base, child} {
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{base, `..\Base\parent.vhdx`} {
		if got, err := vmResolveParentPath(child, name); err != nil || filepath.Clean(got) != base {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	useStrictSecurity(t)
	if _, err := vmResolveParentPath(child, base); err == nil {
		t.Fatal("stricter security followed a parent in another folder")
	}
}
