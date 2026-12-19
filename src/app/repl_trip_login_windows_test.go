//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTripLoginRejectsInvalidScope(t *testing.T) {
	for _, v := range []string{"", "user", `host\`, `\user`, `host\user\other`, "host\\a\x00b"} {
		if tripSignIn(v, "synthetic", os.Args[0], nil, strings.NewReader(""), io.Discard, io.Discard) == nil {
			t.Fatal("invalid identity")
		}
	}
}

// Opt in only with the isolated operator accounts on stdin.
func TestTripWindowsSignIn(t *testing.T) {
	if os.Getenv("SIMM_TEST_LOGON") != "check" {
		t.Skip("local operator test")
	}
	var keys struct {
		Discovery, Test struct{ User, Password string }
	}
	if json.NewDecoder(os.Stdin).Decode(&keys) != nil {
		t.Fatal("use sign-in input")
	}
	exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	for i, entry := range []struct{ User, Password string }{keys.Discovery, keys.Test} {
		var out bytes.Buffer
		script := `$ErrorActionPreference='Stop'
if([Console]::In.ReadToEnd() -cne 'sample'){exit 4}
$id=[Security.Principal.WindowsIdentity]::GetCurrent()
$a=New-Object Security.Principal.WindowsPrincipal($id)
if($a.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)){'operator'}else{'reader'}`
		err := tripSignIn(entry.User, entry.Password, exe, []string{"-NoProfile", "-NonInteractive", "-Command", script}, strings.NewReader("sample"), &out, io.Discard)
		if err != nil {
			t.Error(i, err)
			continue
		}
		want := "operator"
		if strings.TrimSpace(out.String()) != want {
			t.Error(i, "sign-in role not confirmed")
			continue
		}
		t.Log(want, "context confirmed")
	}
}
