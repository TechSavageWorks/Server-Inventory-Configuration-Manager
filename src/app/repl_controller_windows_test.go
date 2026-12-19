//go:build windows

package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApplicationTrustedSQLAddress(t *testing.T) {
	// Parse the connection used by the actual check without opening a socket.
	const prefix = " $cn.ConnectionString="
	i := strings.Index(applicationSQL, prefix)
	if i < 0 {
		t.Fatal("missing application connection")
	}
	line := strings.Split(applicationSQL[i:], "\n")[0]
	ps := applicationSQL + `
$ErrorActionPreference='Stop'
$server='192.0.2.75'
$cn=New-Object System.Data.SqlClient.SqlConnection
` + line + `
$b=New-Object System.Data.SqlClient.SqlConnectionStringBuilder $cn.ConnectionString
if($b.DataSource -cne 'tcp:192.0.2.75,1433' -or $b.InitialCatalog -cne 'SIMMRecovery' -or !$b.IntegratedSecurity -or !$b.Encrypt -or $b.TrustServerCertificate -or $b.ConnectRetryCount -ne 0 -or $b.Pooling){throw 'unexpected application connection'}
'checked'`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, powershellPath(), "-NoProfile", "-NonInteractive", "-Command", ps).CombinedOutput()
	if err != nil || strings.TrimSpace(string(raw)) != "checked" {
		t.Fatalf("SQL address or trust policy: %v %s", err, raw)
	}
}

func TestBootPairedStartupService(t *testing.T) {
	a := &application{}
	a.reverse.watchDir = t.TempDir()
	p := replAgentRecord{ID: "agent", Address: "192.0.2.75:44390", Thumbprint: strings.Repeat("a", 64), key: "synthetic"}
	c := &replConsole{agents: []*replAgentRecord{&p}}
	set := func(age time.Duration, v string) {
		t.Helper()
		st := bootServiceStatus{At: time.Now().UTC().Add(-age), Version: v, Pairs: []string{bootPairID(p)}}
		if err := recoverySave(filepath.Join(a.reverse.watchDir, "ready.json"), st); err != nil {
			t.Fatal(err)
		}
	}
	if a.pairedStartupService(c) {
		t.Fatal("missing service")
	}
	set(time.Minute, appVersion)
	if a.pairedStartupService(c) {
		t.Fatal("stale heartbeat")
	}
	set(-time.Minute, appVersion)
	if a.pairedStartupService(c) {
		t.Fatal("future heartbeat")
	}
	set(0, "0.0.1")
	if a.pairedStartupService(c) {
		t.Fatal("old service")
	}
	set(0, appVersion)
	if !a.pairedStartupService(c) {
		t.Fatal("healthy paired service would be stopped")
	}
	if a.pairedStartupService(nil) || a.pairedStartupService(&replConsole{}) {
		t.Fatal("ordinary receiver took startup path")
	}
	p.Thumbprint = strings.Repeat("b", 64)
	if a.pairedStartupService(c) {
		t.Fatal("mismatched certificate")
	}
	p.Thumbprint = strings.Repeat("a", 64)
	c.agents = append(c.agents, &p)
	if a.pairedStartupService(c) {
		t.Fatal("ambiguous pairing")
	}
}
