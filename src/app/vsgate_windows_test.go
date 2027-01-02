package main

import (
	"context"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestVSShareCoverage(t *testing.T) {
	plan := &vsPlan{Job: "example", SystemMethod: "files", Pairs: []vsPair{{System: true, Letter: "C", Dest: `C:\Moved server\C\`}, {Letter: "D", Dest: `X:\`}, {Letter: "E", Dest: `Y:\`}}}
	fixture := func() vsShares {
		return vsShares{map[string][]string{"Apps": {`Path=C:\Apps`}, "Data$": {`Path=D:\Data`}, "Photos": {`Path=E:\Photos`}}, map[string]string{"APPS": "a", "DATA$": "b", "PHOTOS": "c"}}
	}
	paths, err := vsSharePaths(plan, fixture(), fixture())
	if err != nil || len(paths) != 3 || !containsFold(paths, `C:\Moved server\C\Apps`) || !containsFold(paths, `X:\Data`) || !containsFold(paths, `Y:\Photos`) {
		t.Fatal(paths, err)
	}
	for _, change := range []func(vsShares){
		func(s vsShares) { delete(s.Definitions, "Data$") },
		func(s vsShares) { s.Permissions["APPS"] = "changed" },
		func(s vsShares) { s.Definitions["Photos"][0] = `Path=D:\Photos` },
		func(s vsShares) { s.Definitions["Unexpected"] = []string{`Path=D:\Private`} },
	} {
		copy := fixture()
		change(copy)
		if _, err := vsSharePaths(plan, fixture(), copy); err == nil {
			t.Fatal("accepted mismatch")
		}
	}
	locked, before := fixture(), fixture()
	locked.Definitions["Apps"] = []string{"MaxUses=5", `Path=C:\Apps`, "Permissions=860"}
	before.Definitions["Apps"] = []string{"MaxUses=5", `Path=C:\Apps`, "Permissions=0"}
	if _, err := vsSharePaths(plan, locked, before); err != nil {
		t.Fatal("refused a number that Windows changes by itself", err)
	}
	before.Definitions["Apps"][0] = "MaxUses=6"
	if _, err := vsSharePaths(plan, locked, before); err == nil {
		t.Fatal("accepted another user limit")
	}
	// Rule 750: a data drive left out on purpose takes its shares with it; a
	// drive the plan doesn't know, and a role's own share, still stop.
	plan.Pairs[2].Dest = ""
	if paths, err := vsSharePaths(plan, fixture(), fixture()); err != nil || len(paths) != 2 {
		t.Fatal("a drive that stays behind stopped the move", paths, err)
	}
	role := fixture()
	role.Definitions["SYSVOL"], role.Permissions["SYSVOL"] = []string{`Path=E:\SYSVOL\sysvol`}, "s"
	if _, err := vsSharePaths(plan, role, role); err == nil {
		t.Fatal("accepted SYSVOL on a drive that stays behind")
	}
	unknown := *plan
	unknown.Pairs = plan.Pairs[:2]
	if _, err := vsSharePaths(&unknown, fixture(), fixture()); err == nil {
		t.Fatal("accepted missing drive")
	}
	other := *plan
	other.Job = "different"
	if vsSameTargets(plan, &other) {
		t.Fatal("accepted another job")
	}
}

func TestVSAccessComparison(t *testing.T) {
	key := func(s string) string {
		sd, err := windows.SecurityDescriptorFromString(s)
		if err != nil {
			t.Fatal(err)
		}
		m, err := vsSDFromWindows(sd)
		if err != nil {
			t.Fatal(err)
		}
		return vsSDKey(m)
	}
	base := key("O:SYG:BAD:(A;;FA;;;SY)")
	for _, s := range []string{"O:BAG:BAD:(A;;FA;;;SY)", "O:SYG:SYD:(A;;FA;;;SY)", "O:SYG:BAD:P(A;;FA;;;SY)", "O:SYG:BAD:(D;;FA;;;SY)", "O:SYG:BAD:(A;;FA;;;SY)S:(AU;SA;FA;;;SY)"} {
		if key(s) == base {
			t.Fatal("missed security difference", s)
		}
	}
}

func TestVSLastPassOnSyntheticFiles(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires Windows audit rights")
	}
	src, dst := t.TempDir(), t.TempDir()
	for _, root := range []string{src, dst} {
		if err := os.WriteFile(filepath.Join(root, "sample"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	err := vsSecuritySession(func() error {
		path := filepath.Join(src, "sample")
		sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;BA)(A;;FA;;;SY)(A;;FR;;;WD)")
		if err != nil {
			return err
		}
		acl, _, err := sd.DACL()
		if err != nil {
			return err
		}
		if err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
			return err
		}
		n := 0
		if err = vsCheckTree(context.Background(), vsPair{Dest: dst}, src, "", &n); err != nil {
			return err
		}
		if n != 2 {
			t.Errorf("verified %d items", n)
		}
		stop, cancel := context.WithCancel(context.Background())
		cancel()
		if vsCheckTree(stop, vsPair{Dest: dst}, src, "", &n) == nil {
			t.Error("ignored cancellation")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Use only a synthetic key on the hosted Windows runner, never a live
// server's share settings, and unload it before the temp directory goes.
func TestVSStagedSharesRoundTrip(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || !isAdministrator() {
		t.Skip("hosted Windows administrator fixture")
	}
	stage := t.TempDir()
	file := filepath.Join(stage, `Windows\System32\config\SYSTEM`)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("SIMMTest%d", time.Now().UnixNano())
	root, existing, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil || existing {
		t.Fatal("cannot create isolated fixture", err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, name)
	defer root.Close()
	makeKey := func(parent registry.Key, path string) registry.Key {
		k, _, err := registry.CreateKey(parent, path, registry.ALL_ACCESS)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	sel := makeKey(root, "Select")
	if err := sel.SetDWordValue("Default", 1); err != nil {
		t.Fatal(err)
	}
	sel.Close()
	defer registry.DeleteKey(root, "Select")
	parent := root
	for _, part := range []string{"ControlSet001", "Services", "LanmanServer", "Shares", "Security"} {
		k := makeKey(parent, part)
		defer registry.DeleteKey(parent, part)
		defer k.Close()
		if part == "Shares" {
			if err := k.SetStringsValue("Hidden$", []string{`Path=D:\Shared`, "Type=0"}); err != nil {
				t.Fatal(err)
			}
		}
		if part == "Security" {
			if err := k.SetBinaryValue("Hidden$", []byte("fixture")); err != nil {
				t.Fatal(err)
			}
		}
		parent = k
	}
	err = vsSecuritySession(func() error {
		dst, e := windows.UTF16PtrFromString(file)
		if e != nil {
			return e
		}
		rc, _, _ := windows.NewLazySystemDLL("advapi32.dll").NewProc("RegSaveKeyW").Call(uintptr(root), uintptr(unsafe.Pointer(dst)), 0)
		if rc != 0 {
			return syscall.Errno(rc)
		}
		before, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		snapshot, e := vsReviewHive(context.Background(), stage)
		if e != nil {
			return e
		}
		after, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		if string(before) != string(after) || snapshot.Permissions["HIDDEN$"] != "fixture" {
			return fmt.Errorf("live check modified or misread staged settings")
		}
		for attempt := 0; attempt < 2; attempt++ {
			got, e := vsStagedShares(stage)
			if e != nil {
				return e
			}
			if got.Permissions["HIDDEN$"] != "fixture" || len(got.Definitions["Hidden$"]) != 2 {
				return fmt.Errorf("incomplete share information")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The old server still runs during the final check: a file written there
// after the copy started is counted as changed, not a failure (2026-12-16).
func TestVSCheckTreeToleratesFilesNewSinceTheCopy(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires Windows audit rights")
	}
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "rotated.log.gz"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	err := vsSecuritySession(func() error {
		n, changed := 0, 0
		if vsCheckTree(context.Background(), vsPair{Dest: dst}, src, "", &n) == nil {
			t.Error("a file missing from the copy passed the strict check")
		}
		n = 0
		if err := vsCheckTreeSince(context.Background(), vsPair{Dest: dst}, src, "", &n, time.Now().Add(-time.Minute), &changed); err != nil {
			return err
		}
		if changed != 1 {
			t.Errorf("changed = %d", changed)
		}
		n, changed = 0, 0
		if vsCheckTreeSince(context.Background(), vsPair{Dest: dst}, src, "", &n, time.Now().Add(time.Hour), &changed) == nil {
			t.Error("an old file missing from the copy passed")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The cutover's check compares folders only: a file missing from the copy
// is not opened on the old server (42 million files took hours).
func TestVSCheckTreeComparesFoldersOnly(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires Windows audit rights")
	}
	src, dst := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(src, "sub"), 0700)
	os.MkdirAll(filepath.Join(dst, "sub"), 0700)
	if err := os.WriteFile(filepath.Join(src, "sub", "only-here.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	err := vsSecuritySession(func() error {
		n := 0
		if err := vsCheckTree(vsWithFoldersOnly(context.Background()), vsPair{Dest: dst}, src, "", &n); err != nil {
			return err
		}
		if n != 2 {
			t.Errorf("checked %d items, want the two folders", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
