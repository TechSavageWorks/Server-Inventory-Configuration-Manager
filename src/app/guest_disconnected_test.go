package main

import (
	"os"
	"strings"
	"testing"
)

// Rule 571: New-NetIPAddress refuses an adapter that is not connected, so its
// settings go through netsh and are read back before the step says done.
func TestDisconnectedAdapterGetsItsSettingsThroughNetsh(t *testing.T) {
	data, err := os.ReadFile("Migrate-VmGuest.ps1")
	if err != nil {
		t.Fatal(err)
	}
	engine := strings.ReplaceAll(string(data), "\r\n", "\n")
	body := func(name string) string {
		t.Helper()
		start := strings.Index(engine, "\nfunction "+name+" {")
		if start < 0 {
			t.Fatalf("the engine has no function %s", name)
		}
		end := strings.Index(engine[start:], "\n}\n")
		return engine[start : start+end]
	}
	set := body("Set-AdapterConfiguration")
	branch, dhcp := strings.Index(set, "if ($disconnected) {"), strings.Index(set, "Set-NetIPInterface")
	if branch < 0 || dhcp < 0 || branch > dhcp {
		t.Fatal("a disconnected adapter must be handled before Set-NetIPInterface")
	}
	if !strings.Contains(set, "$_.Origin -eq 'Manual' -and -not $disconnected") {
		t.Fatal("New-NetIPAddress must not run for a disconnected adapter")
	}
	offline := body("Set-DisconnectedAdapterAddresses")
	stored := strings.Index(offline, "Get-StoredIPv4 $Adapter")
	if strings.Contains(offline, "New-NetIPAddress") || stored < 0 || strings.Index(offline, "netsh.exe") > stored || !strings.Contains(offline[stored:], "throw (") {
		t.Fatal("the settings must be set through netsh, read back, and refused when Windows did not keep them")
	}
	fix := body("Invoke-AutoFixup")
	if !strings.Contains(fix, "foreach ($pair in $online)") || !strings.Contains(fix, "is not connected to a network, so its settings are used once you connect it.") {
		t.Fatal("only connected adapters are checked for a duplicate address, and the step names the others")
	}
}
