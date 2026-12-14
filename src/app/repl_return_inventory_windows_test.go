//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestGuidedReturnShadowCopyDrive(t *testing.T) {
	const name = `\Device\HarddiskVolumeShadowCopy12`
	const ro = windows.FILE_READ_ONLY_VOLUME
	if !rvShadowCopy(windows.DRIVE_RAMDISK, ro|windows.FILE_PERSISTENT_ACLS, name) {
		t.Fatal("read-only shadow copy refused")
	}
	if rvShadowCopy(windows.DRIVE_RAMDISK, 0, name) || rvShadowCopy(windows.DRIVE_REMOTE, ro, name) {
		t.Fatal("accepted writable or remote drive")
	}
	for _, target := range []string{"", `\Device\Ramdisk`, `\Device\HarddiskVolumeShadowCopy`, name + `\subdir`, name + ".bak", `\??\C:\` + name} {
		if rvShadowCopy(windows.DRIVE_RAMDISK, ro, target) {
			t.Errorf("accepted %q", target)
		}
	}
}

func TestGuidedReturnReadOnlyInventory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "orders")
	returnOK(t, os.Mkdir(dir, 0700))
	file := filepath.Join(dir, "sale.txt")
	body := []byte("example")
	returnOK(t, os.WriteFile(file, body, 0600))
	before, err := os.Stat(file)
	returnOK(t, err)
	scan := func() rvInventory {
		t.Helper()
		inv, err := rvReadInventory(context.Background(), root, rvInventory{Writes: []recoveryWrite{returnWrite("txn")}})
		returnOK(t, err)
		if len(inv.Objects) != 3 || inv.Objects[0].Kind != "file" || len(inv.Writes) != 1 {
			t.Fatalf("expected a root, one folder, file and write, got %d items", len(inv.Objects))
		}
		return inv
	}
	first := scan()
	sum := sha256.Sum256(body)
	if first.Objects[0].Content != hex.EncodeToString(sum[:]) || first.Objects[0].Name != "orders/sale.txt" || !recoveryDigest(first.Objects[0].Access) {
		t.Fatal("incomplete object")
	}
	if nativeHash(first) != nativeHash(scan()) {
		t.Fatal("unstable repeated inventory")
	}
	after, err := os.Stat(file)
	returnOK(t, err)
	if !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		t.Fatal("scanner changed the file")
	}
	renamed := filepath.Join(dir, "renamed.txt")
	returnOK(t, os.Rename(file, renamed))
	returnOK(t, os.WriteFile(renamed, []byte("changed"), 0600))
	var p rvPreview
	p.compare(first, scan())
	if p.Changes.Renamed != 1 || p.Changes.Changed != 1 || p.Changes.Deleted > 0 || p.Changes.New > 0 {
		t.Fatal(p.Details)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = rvReadInventory(ctx, root, rvInventory{Writes: []recoveryWrite{}})
	returnRefuse(t, err)
	_, err = rvReadInventory(context.Background(), root, first)
	returnRefuse(t, err)
	returnOK(t, os.Link(renamed, file))
	partial, err := rvReadInventory(context.Background(), root, rvInventory{Writes: []recoveryWrite{}})
	returnRefuse(t, err)
	if len(partial.Objects) != 0 {
		t.Fatal("returned a partial inventory")
	}
}
