//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestUpdateTrustErrorsNameTheBlockedSites(t *testing.T) {
	for code, want := range map[uint32]string{
		0x800b0109: "ctldl.windowsupdate.com",
		0x800b010a: "www.microsoft.com",
		0x80092013: "www.microsoft.com",
		0x80096010: "Download the update again",
	} {
		if got := updateTrustError(code).Error(); !strings.Contains(got, want) {
			t.Errorf("0x%08x: %s", code, got)
		}
	}
	// A withdrawn certificate (CERT_E_REVOKED) is never waved through.
	if updateRevocationUnavailable(0x800b010c) || updateRevocationUnavailable(0x80092010) {
		t.Fatal("a withdrawn certificate was treated as an unreachable list")
	}
}
