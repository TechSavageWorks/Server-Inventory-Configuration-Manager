//go:build windows

package main

import (
	"os/exec"
	"strings"
	"testing"
)

// Rule 318: the startup scripts changed; make sure Windows PowerShell still
// parses them. Parsing runs nothing.
func TestBootScriptsParse(t *testing.T) {
	for name, script := range map[string]string{"network": bootNetworkScript, "exchange": bootExchangeScript} {
		cmd := exec.Command(powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
			`$s=[Console]::In.ReadToEnd();$e=$null;$null=[Management.Automation.Language.Parser]::ParseInput($s,[ref]$null,[ref]$e);if($e.Count){$e|ForEach-Object {$_.Message};exit 1}`)
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s script: %v %s", name, err, out)
		}
	}
}
