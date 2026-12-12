package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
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
	plan.Pairs[2].Dest = ""
	if _, err := vsSharePaths(plan, fixture(), fixture()); err == nil {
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
		k, err := vsDescriptorKey(sd)
		if err != nil {
			t.Fatal(err)
		}
		return k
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
