//go:build windows

package main

import (
	"os"
	"strings"
	"testing"
	"unsafe"
)

func TestVSSMgmtStructLayoutMatchesWin64ABI(t *testing.T) {
	if got := unsafe.Sizeof(vssDiffAreaProp{}); got != 40 {
		t.Fatalf("vssDiffAreaProp size = %d, want 40", got)
	}
	if got := unsafe.Sizeof(vssMgmtObjectProp{}); got != 48 {
		t.Fatalf("vssMgmtObjectProp size = %d, want 48", got)
	}
	if got := unsafe.Offsetof(vssMgmtObjectProp{}.Diff); got != 8 {
		t.Fatalf("vssMgmtObjectProp.Diff offset = %d, want 8", got)
	}
}

func TestVSSShadowStorageAllocatedRunsCleanlyOnSystemDrive(t *testing.T) {
	sysDrive := strings.TrimSpace(os.Getenv("SystemDrive"))
	if sysDrive == "" {
		sysDrive = "C:"
	}
	root := strings.TrimRight(sysDrive, `\`) + `\`
	got := replShadowStorageAllocated([]string{root})
	if got != nil && got[root] < 0 {
		t.Fatalf("negative shadow storage bytes for %s: %d", root, got[root])
	}
}
