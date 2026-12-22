//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Test the download and verification phase separately from offer selection.
// Read the live Stable feed and download the same signed version as this source.
// Use fresh directories. Do not launch or install any downloaded code.
func TestSignedPublishedDownload(t *testing.T) {
	version := os.Getenv("SIMM_TEST_PUBLIC_VERSION")
	digest := os.Getenv("SIMM_TEST_PUBLIC_HASH")
	if version == "" || version != appVersion || len(digest) != 64 {
		t.Fatal("expected a pinned signed fixture")
	}
	data, err := os.ReadFile(os.Getenv("SIMM_TEST_PUBLIC_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != digest {
		t.Fatal("public release digest mismatch")
	}
	admin := isAdministrator()
	if os.Getenv("GITHUB_ACTIONS") == "true" && !admin {
		t.Fatal("expected an elevated runner")
	}
	for _, mode := range []string{"standard", "strict"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "strict" {
				useStrictSecurity(t)
			}
			a := testApp(t)
			manifest, _, err := a.automaticFeedCheck("", &updateCache{})
			if err != nil {
				t.Fatal("live feed", err)
			}
			if err := validateManifest(manifest); err != nil {
				t.Fatal(err)
			}
			m := *manifest
			if m.Version != version || m.Asset.Size != int64(len(data)) || !strings.EqualFold(m.Asset.SHA256, digest) || a.update.httpClient != nil {
				t.Fatal("Stable feed, signed file or production HTTP client changed")
			}
			t.Logf("live Stable feed matched the signed %s file, SHA-256 %s", version, digest)
			a.update.currentManifest = &m
			if err := os.WriteFile(a.update.readyPath, []byte("previous test download"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(a.update.settingsPath, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				a.performUpdateDownload(m)
				if s := a.updateSnapshot(); s.Status != "ready" || !s.CanInstall || s.Progress != 100 || s.Received != m.Asset.Size {
					t.Fatalf("download %d: %s (%s)", i, s.Status, s.Message)
				}
				if admin {
					d, err := a.protectUpdateReady(a.update.readyDir)
					if err != nil {
						t.Fatal(err)
					}
					if d.followed {
						d.Close()
						t.Fatal("local folder unexpectedly redirected")
					}
					sd, err := windows.GetSecurityInfo(windows.Handle(d.file.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
					d.Close()
					if err != nil {
						t.Fatal(err)
					}
					got := strings.NewReplacer("D:PAI(", "D:P(", "S:AI(", "S:(").Replace(sd.String())
					if got != "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)S:(ML;;NW;;;HI)" {
						t.Fatal("wrong directory owner, ACL, or integrity label")
					}
					t.Logf("pass %d: local folder has administrator ownership, protected ACL for administrators and SYSTEM only, high integrity", i)
					log, err := os.ReadFile(a.update.updateLogPath)
					if err != nil || bytes.Contains(log, []byte("without extra protection")) {
						t.Fatal("folder protection was skipped or log unavailable", err)
					}
				}
				file, err := lockUpdateFile(a.update.readyPath, m.Version, m.Asset.SHA256, m.Asset.Size)
				if err != nil {
					t.Fatal(err)
				}
				err = verifyUpdatePublisher(file.file)
				file.Close()
				if err != nil {
					t.Fatal("real Windows publisher verification", err)
				}
				saved, err := os.ReadFile(a.update.settingsPath)
				if err != nil || !bytes.Equal(saved, []byte("{}")) {
					t.Fatal("settings changed", err)
				}
				entries, err := os.ReadDir(a.update.downloadsDir)
				if err != nil || len(entries) != 0 {
					t.Fatal("unfinished download", err)
				}
				t.Logf("pass %d: publisher, version, size and SHA-256 verified, ready to install, settings unchanged, scratch files cleared", i)
			}
		})
	}
}
