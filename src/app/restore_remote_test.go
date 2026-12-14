package main

import (
	"regexp"
	"testing"
)

func TestValidateRestoreRemoteTarget(t *testing.T) {
	if _, err := validateRestoreRemoteTarget("", "ADMIN01"); err == nil {
		t.Fatal("expected empty target to fail")
	}
	if _, err := validateRestoreRemoteTarget("localhost", "ADMIN01"); err == nil {
		t.Fatal("expected localhost to be rejected")
	}
	if _, err := validateRestoreRemoteTarget("127.0.0.1", "ADMIN01"); err == nil {
		t.Fatal("expected loopback IP to be rejected")
	}
	if _, err := validateRestoreRemoteTarget("ADMIN01", "ADMIN01"); err == nil {
		t.Fatal("expected same short computer name to be rejected")
	}
	if _, err := validateRestoreRemoteTarget("admin01.example.com", "ADMIN01"); err == nil {
		t.Fatal("expected same FQDN as local computer to be rejected")
	}
	if _, err := validateRestoreRemoteTarget("bad host!", "ADMIN01"); err == nil {
		t.Fatal("expected invalid hostname characters to be rejected")
	}
	got, err := validateRestoreRemoteTarget("  web02.example.com  ", "ADMIN01")
	if err != nil || got != "web02.example.com" {
		t.Fatalf("validateRestoreRemoteTarget valid failed: got=%q err=%v", got, err)
	}
}

func TestRestoreRemoteNames(t *testing.T) {
	workRe := regexp.MustCompile(`^[A-Za-z0-9._-]{1,120}$`)
	for _, host := range []string{"web02.example.com", "WEB-02", "192.0.2.50", "!!!"} {
		w := restoreRemoteWorkName("ADMIN01", host)
		if !workRe.MatchString(w) || len(w) > 80 {
			t.Fatalf("invalid work name %q for host %q", w, host)
		}
	}

	pkgRe := regexp.MustCompile(`^[A-Za-z0-9.\-]{1,63}_ServerInventory_\d{8}_\d{6}$`)
	exact := "WEB01_ServerInventory_20261201_140500"
	if got := restoreRemotePackageName(`C:\Packages\` + exact); got != exact {
		t.Fatalf("restoreRemotePackageName(exact) = %q, want %q", got, exact)
	}
	withExtra := "WEB01_ServerInventory_20261201_140500_copy"
	if got := restoreRemotePackageName(`C:\Packages\` + withExtra); got != exact {
		t.Fatalf("restoreRemotePackageName(prefix) = %q, want %q", got, exact)
	}
	custom := restoreRemotePackageName(`D:\Backups\My Custom Server Export`)
	if !pkgRe.MatchString(custom) {
		t.Fatalf("restoreRemotePackageName(custom) = %q does not match Invoke-ServerMoveRemote PackageName pattern", custom)
	}
}
