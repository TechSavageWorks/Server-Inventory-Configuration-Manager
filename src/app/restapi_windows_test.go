//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrationManagerModuleDrivesTheRestAPI runs the PowerShell module in
// Windows PowerShell against the REST API's own router: it pins the API's
// certificate, sends the key as a bearer token, reads plans and jobs and
// starts a cutover through the plan's own endpoint, and refuses a server
// whose certificate is not the pinned one.
func TestMigrationManagerModuleDrivesTheRestAPI(t *testing.T) {
	store := newRestStore(filepath.Join(t.TempDir(), "api.json"))
	key, _, err := store.Create("Scheduler", restAccessManage)
	if err != nil {
		t.Fatal(err)
	}
	fake := restFakeEstate()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		access, _ := store.Check(restKeyFrom(r))
		if access == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "no key"})
			return
		}
		body, _ := io.ReadAll(r.Body)
		answer := restServe(fake, "9.9.9", access, r.Method, r.URL.Path, body)
		writeJSON(w, answer.Status, answer.Body)
	}))
	defer server.Close()
	sum := sha256.Sum256(server.Certificate().Raw)
	pin := strings.ToUpper(hex.EncodeToString(sum[:]))
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]

	folder := t.TempDir()
	if err := restWriteModule(filepath.Join(folder, "MigrationManager")); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(folder, "run.ps1")
	text := `$ErrorActionPreference = 'Stop'
Import-Module (Join-Path $PSScriptRoot 'MigrationManager\MigrationManager.psd1')
$c = Connect-MigrationManager -ComputerName 127.0.0.1 -Port ` + port + ` -ApiKey '` + key + `' -Thumbprint '` + pin + `'
'ACCESS=' + $c.Access
$plans = @(Get-MigrationManagerPlan)
'PLANS=' + $plans.Count + ':' + $plans[0].name
$jobs = @(Get-MigrationManagerJob)
'JOBS=' + $jobs.Count
Start-MigrationManagerCutover -Plan 'Wave one' -VM APP01 -Confirmation 'Wave one' -Confirm:$false | Out-Null
'CUTOVER=ok'
try { Start-MigrationManagerCutover -Plan 'Wave one' -VM APP01 -Confirmation 'Wrong' -Confirm:$false | Out-Null; 'WRONG=accepted' } catch { 'WRONG=refused' }
try { Connect-MigrationManager -ComputerName 127.0.0.1 -Port ` + port + ` -ApiKey '` + key + `' -Thumbprint ('0' * 64) | Out-Null; 'PIN=accepted' } catch { 'PIN=refused: ' + $_ }
`
	if err := os.WriteFile(script, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script).CombinedOutput()
	got := string(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	for _, want := range []string{"ACCESS=operate", "PLANS=1:Wave one", "JOBS=1", "CUTOVER=ok", "WRONG=refused", "PIN=refused"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s in\n%s", want, got)
		}
	}
	if strings.Contains(got, key) {
		t.Fatal("the key was written to the output")
	}
	cut := false
	for _, c := range fake.calls {
		if c.Method == "POST" && c.Path == "/api/plans" && c.Body["action"] == "cutover" && c.Body["confirm"] == "Wave one" {
			cut = true
		}
	}
	if !cut {
		t.Fatalf("no cutover reached the plans endpoint: %+v", fake.calls)
	}
}
