package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A domain controller's SCRIPTS share sits under a SYSVOL junction that
// names C:\ (PCRODBROCNEW, 2026-12-16): the check maps it into the copy.
func TestStagedShareFollowsSysvolJunctionInsideTheCopy(t *testing.T) {
	root := t.TempDir()
	stage := filepath.Join(root, "Moved server", "C")
	domain := filepath.Join(stage, `Windows\SYSVOL_DFSR\domain\scripts`)
	if err := os.MkdirAll(domain, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stage, `Windows\SYSVOL_DFSR\sysvol`), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(stage, `Windows\SYSVOL_DFSR\sysvol\example.test`)
	// The junction names C:\ as the source's did; the copy is under root.
	target := `C:\Windows\SYSVOL_DFSR\domain`
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot make a junction here: %v %s", err, out)
	}
	plan := &vsPlan{Pairs: []vsPair{{Letter: "C", System: true, Dest: stage}}}
	got, err := vsStagedReal(plan, filepath.Join(link, "SCRIPTS"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(got, filepath.Join(stage, `Windows\SYSVOL_DFSR\domain\SCRIPTS`)) {
		t.Fatalf("mapped to %s", got)
	}
	if fi, err := os.Stat(got); err != nil || !fi.IsDir() {
		t.Fatalf("mapped folder missing: %v", err)
	}
	// A link that leaves the copied drives is still refused.
	out := filepath.Join(stage, "elsewhere")
	if o, err := exec.Command("cmd", "/c", "mklink", "/J", out, `Q:\nowhere`).CombinedOutput(); err != nil {
		t.Skipf("cannot make a junction here: %v %s", err, o)
	}
	if _, err := vsStagedReal(plan, filepath.Join(out, "x")); err == nil {
		t.Fatal("a link outside the copy was accepted")
	}
	plain := filepath.Join(stage, `Data`)
	os.MkdirAll(plain, 0o700)
	if got, err := vsStagedReal(plan, plain); err != nil || got != plain {
		t.Fatalf("plain path: %v %s", err, got)
	}
}
