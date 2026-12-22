package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func replNewAgentKey() string {
	key, err := generateAgentKey()
	if err != nil {
		panic(err)
	}
	return key
}

func TestAgentEnrollmentOutputForRemoting(t *testing.T) {
	key, thumb := replNewAgentKey(), vmNormalizeThumbprint(strings.Repeat("a", 64))
	for _, add := range []bool{true, false} {
		out := agentEnrollmentText(add, key, thumb, 44555)
		if strings.HasPrefix(out, "Replaced all previous keys.") == add {
			t.Fatal("incorrect enrollment marker")
		}
		// WinRM parses these as individual lines. SSH reads the same text.
		if !strings.Contains(out, "\nAgent port: 44555\nAgent key: "+key+"\nCertificate thumbprint: "+thumb+"\n") {
			t.Fatal("pairing output is missing a separate key, thumbprint or port line")
		}
		got, pin, port, err := replSSHAgentResult(replSSHTarget{}, out, 44390)
		if err != nil || got != key || pin != thumb || port != 44555 {
			t.Fatal("pairing output could not be read")
		}
	}
}

// Synthetic in-memory servers have no service directory or stop callback.
func startReplAgentServer(address string, agent *replAgent, config replAgentConfig, certificate tls.Certificate, thumbprint, version string) (*replAgentServer, error) {
	return startConfiguredReplAgentServer(address, agent, config, certificate, thumbprint, version, "", nil)
}

// Adding a console is intentional. Recovery and reinstall are not additive.
func TestExplicitAgentEnrollmentAndRevocation(t *testing.T) {
	dir := t.TempDir()
	first := replNewAgentKey()
	if err := saveReplAgentConfig(dir, replAgentConfig{Port: 44390, KeyHash: replKeyHash(first)}); err != nil {
		t.Fatal(err)
	}
	server := &replAgentServer{configDir: dir, keyHash: replKeyHash(first)}
	works := func(k string) bool {
		r := httptest.NewRequest("GET", "/agent/v1/hello", nil)
		r.Header.Set("Authorization", "Bearer "+k)
		return server.authorized(r)
	}
	keys := []string{first}
	for i := 0; i < replAgentKeepKeys; i++ {
		key, _, _, err := enrollAgentConsole(dir, "added", true)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	if _, _, _, err := enrollAgentConsole(dir, "extra", true); err == nil {
		t.Fatal("unexpected eviction")
	}
	for _, key := range keys {
		if !works(key) {
			t.Fatal("an enrolled console lost access")
		}
	}
	if err := revokeAgentConsole(dir, replConsoleID(replKeyHash(keys[1]))); err != nil {
		t.Fatal(err)
	}
	if works(keys[1]) || !works(first) || !works(keys[2]) {
		t.Fatal("wrong key revoked")
	}
	replacement, _, _, err := replPairAgent(dir, "recovery")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if works(k) {
			t.Fatal("superseded key still accepted")
		}
	}
	if !works(replacement) {
		t.Fatal("new key rejected")
	}
	if err := os.Remove(filepath.Join(dir, replConfigName)); err != nil {
		t.Fatal(err)
	}
	if works(replacement) || works(first) {
		t.Fatal("read failure accepted cached credentials")
	}
}

// Keep the original clients across key changes. Exercise the running TLS
// server and its on-disk config, without starting any service or real job.
func TestConsoleRevocationOnRunningAgent(t *testing.T) {
	agent, _, _, _, _ := replTestSetup(t)
	dir := t.TempDir()
	first := replNewAgentKey()
	config := replAgentConfig{Port: 44390, KeyHash: replKeyHash(first)}
	if err := saveReplAgentConfig(dir, config); err != nil {
		t.Fatal(err)
	}
	cert, thumb, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	server, err := startConfiguredReplAgentServer("127.0.0.1:0", agent, config, cert, thumb, "9.9.9", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()
	console := func(key string) *replAgentClient {
		t.Helper()
		c, err := newReplAgentClient("127.0.0.1:"+strconv.Itoa(server.Port()), thumb, key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.client.CloseIdleConnections)
		return c
	}
	check := func(c *replAgentClient, enrolled bool) {
		t.Helper()
		reply, err := c.Hello(context.Background())
		if enrolled {
			if err != nil || reply.Version != "9.9.9" {
				t.Fatalf("enrolled console could not contact the running agent: %v", err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "console is not enrolled") {
			t.Fatalf("expected an explicit enrollment refusal, got %v", err)
		}
	}
	primary := console(first)
	check(primary, true)
	added, _, _, err := enrollAgentConsole(dir, "second", true)
	if err != nil {
		t.Fatal(err)
	}
	second := console(added)
	check(second, true)
	check(primary, true)
	if err := revokeAgentConsole(dir, replConsoleID(replKeyHash(first))); err != nil {
		t.Fatal(err)
	}
	check(primary, false)
	check(second, true)
	replacement, _, _, err := replPairAgent(dir, "recovery")
	if err != nil {
		t.Fatal(err)
	}
	check(second, false)
	check(console(replacement), true)
}

func TestLegacyHashHistoryIsNotExplicitEnrollment(t *testing.T) {
	dir := t.TempDir()
	raw, _ := json.Marshal(map[string]any{"keyHash": replKeyHash("current"), "keyHashes": []string{replKeyHash("old")}})
	if err := os.WriteFile(filepath.Join(dir, replConfigName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadReplAgentConfig(dir)
	if err != nil || len(cfg.KeyHashes) != 0 || cfg.KeyHash != replKeyHash("current") {
		t.Fatal("history was promoted to enrollment", err)
	}
}
