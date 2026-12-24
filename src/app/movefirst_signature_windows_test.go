package main

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Lab, 2026-12-23: the script on a moved server read HashMismatch. The
// application had put a byte order mark in front of the signed bytes, so a
// policy that wants signed scripts would refuse it (rule 441).
func TestTheScriptsOnAMovedServerKeepTheirSignature(t *testing.T) {
	for name, handed := range map[string]func(signed []byte) string{
		"Complete-Move.ps1": func(signed []byte) string {
			return mfFiles(signed, "j1", nil, "OLD01", nil)["Complete-Move.ps1"]
		},
		"Complete-DcMove.ps1": func(signed []byte) string {
			kept := dcMoveScript
			defer func() { dcMoveScript = kept }()
			dcMoveScript = signed
			return dcMoveFiles("j1", false)["Complete-DcMove.ps1"]
		},
	} {
		source := map[string][]byte{"Complete-Move.ps1": mfScript, "Complete-DcMove.ps1": dcMoveScript}[name]
		for _, b := range source {
			if b > 126 {
				t.Fatal(name + " must stay plain ASCII: without a byte order mark Windows PowerShell reads anything else wrongly")
			}
		}
		dir := t.TempDir()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, source, 0o600); err != nil {
			t.Fatal(err)
		}
		// A certificate of its own that nothing trusts: the state is then
		// UnknownError or NotTrusted, and HashMismatch only for changed bytes.
		run := func(script string) string {
			out, err := exec.Command(powershellPath(), "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop';"+script).CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			return strings.TrimSpace(string(out))
		}
		run("$c=New-SelfSignedCertificate -Type CodeSigningCert -Subject 'CN=Example test signer' -CertStoreLocation Cert:\\CurrentUser\\My; try { [void](Set-AuthenticodeSignature -FilePath '" + path + "' -Certificate $c -HashAlgorithm SHA256) } finally { Remove-Item -LiteralPath $c.PSPath }")
		signed, err := os.ReadFile(path)
		if err != nil || len(signed) <= len(source) {
			t.Fatal("not signed", err)
		}
		given, err := base64.StdEncoding.DecodeString(handed(signed))
		if err != nil {
			t.Fatal(err)
		}
		state := func(data []byte) string {
			p := filepath.Join(dir, "check.ps1")
			if err := os.WriteFile(p, data, 0o600); err != nil {
				t.Fatal(err)
			}
			return run("$s=Get-AuthenticodeSignature -FilePath '" + p + "'; [string]$s.Status + ' ' + [bool]$s.SignerCertificate")
		}
		before, after, marked := state(signed), state(given), state(append([]byte("\ufeff"), signed...))
		t.Logf("%s: signed %s, on the moved server %s, with a byte order mark %s", name, before, after, marked)
		if after != before || strings.HasPrefix(after, "HashMismatch") || !strings.HasSuffix(after, "True") {
			t.Fatalf("%s lost its signature: %s, then %s", name, before, after)
		}
	}
}
