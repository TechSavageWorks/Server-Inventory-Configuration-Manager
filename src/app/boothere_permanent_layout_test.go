package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rule 347, rehearsal run 3: Make it permanent recorded the host volume as
// "DMIO:ID:" and E:'s GPT partition GUID, and Windows Recovery must read the
// same ID back from the partition layout.
func TestPermanentVolumeIDReadsTheGptPartitionId(t *testing.T) {
	recorded := "RE1JTzpJRDohRREvHBWKTbhuDF3+RRb8" // E: of REH-TGT, 2f114521-151c-4d8a-b86e-0c5dfe4516fc
	want, _ := base64.StdEncoding.DecodeString(recorded)
	layout := make([]byte, 48+4*144)
	binary.LittleEndian.PutUint32(layout[0:4], 1) // GPT
	binary.LittleEndian.PutUint32(layout[4:8], 4)
	starts := []int64{1048576, 273678336, 290455552, 128022740992}
	for i, s := range starts {
		off := 48 + i*144
		binary.LittleEndian.PutUint64(layout[off+8:off+16], uint64(s))
		for j := 0; j < 16; j++ {
			layout[off+32+j] = 0xAA // PartitionType: must not be read
			layout[off+48+j] = byte(i*16 + j)
		}
		copy(layout[off+72:off+144], "B\x00a\x00s\x00i\x00c\x00 \x00d\x00a\x00t\x00a\x00 \x00p\x00a\x00r\x00t\x00")
	}
	copy(layout[48+2*144+48:48+2*144+64], want[8:24])
	got, err := permVolumeIDFromLayout(layout, 290455552)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
	if _, err := permVolumeIDFromLayout(layout, 42); err == nil {
		t.Fatal("a partition that is not in the layout must be an error")
	}
}

func TestPermanentVolumeIDForMbrDisk(t *testing.T) {
	layout := make([]byte, 48)
	binary.LittleEndian.PutUint32(layout[8:12], 0x1234abcd)
	got, err := permVolumeIDFromLayout(layout, 1048576)
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(got[0:4]) != 0x1234abcd || binary.LittleEndian.Uint64(got[4:12]) != 1048576 {
		t.Fatalf("got %x", got)
	}
}

// Rule 347: the copy opens on a spare drive letter, never a folder mount
// point that Robocopy's /SJ would copy as a link.
func TestPermanentCopyOpensOnASpareDriveLetter(t *testing.T) {
	if got := permPickFreeLetter(0); got != "Z:" {
		t.Fatalf("empty mask: got %q", got)
	}
	used := uint32(1<<25 | 1<<24 | 1<<2) // Z:, Y:, C:
	if got := permPickFreeLetter(used); got != "X:" {
		t.Fatalf("got %q, want X:", got)
	}
	if got := permPickFreeLetter(^uint32(0) &^ (1 << 1)); got != "" {
		t.Fatalf("only B: free: got %q, want none", got)
	}
}

// Rule 348: copied items Windows Recovery cannot delete are moved aside, so
// the target's own Windows can always move back to the root.
func TestPermanentCleanupMovesUndeletableCopyAside(t *testing.T) {
	root := t.TempDir()
	stuck := filepath.Join(root, "Windows")
	if err := os.MkdirAll(filepath.Join(stuck, "System32"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stuck, "System32", "a.dll"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(stuck, "System32"), 0500); err != nil {
		t.Fatal(err)
	}
	aside := permAsideName("Before permanent 2026-12-20 1242")
	defer os.Chmod(filepath.Join(root, aside, "Windows", "System32"), 0700)
	defer os.Chmod(filepath.Join(stuck, "System32"), 0700)
	if err := permCleanPartial(root, nil, aside); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if _, err := os.Lstat(stuck); !os.IsNotExist(err) {
		t.Fatalf("the copied Windows is still at the root: %v", err)
	}
	if !permKept(aside, nil) {
		t.Fatal("the aside folder must be kept by later moves")
	}
}

// Rule 348: every profile's App Execution Alias folder is left out of the copy.
func TestPermanentCopySkipsAppExecutionAliases(t *testing.T) {
	src := t.TempDir()
	tail := filepath.Join("AppData", "Local", "Microsoft", "WindowsApps")
	want := []string{
		filepath.Join(src, "Users", "Administrator", tail),
		filepath.Join(src, "Windows", "ServiceProfiles", "LocalService", tail),
		filepath.Join(src, "Windows", "System32", "config", "systemprofile", tail),
	}
	for _, d := range want {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(src, "Program Files", "WindowsApps"), 0700); err != nil {
		t.Fatal(err)
	}
	got := permAliasFolders(src)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Rule 349: the copy leaves out root items only. Bare names matched at every
// depth and dropped Windows\Boot, so bcdboot failed with 0x80092003.
func TestPermanentCopyExcludesOnlyRootItems(t *testing.T) {
	dirs, files := permRootExcludes(`Z:\`, []string{"Received"})
	for _, d := range dirs {
		if !strings.HasPrefix(d, `Z:\`) && !strings.HasPrefix(d, "Before ") {
			t.Fatalf("directory exclude %q is a bare name and would match at every depth", d)
		}
	}
	for _, f := range files {
		if !strings.HasPrefix(f, `Z:\`) {
			t.Fatalf("file exclude %q is a bare name and would match at every depth", f)
		}
	}
	all := strings.Join(append(dirs, files...), "|")
	for _, want := range []string{`Z:\Boot`, `Z:\Recovery`, `Z:\Received`, `Z:\Moved server`, `Z:\bootmgr`, `Z:\pagefile.sys`} {
		if !strings.Contains("|"+all+"|", "|"+want+"|") {
			t.Fatalf("missing %s in %s", want, all)
		}
	}
	if strings.Contains(all, `Windows`) {
		t.Fatalf("nothing under Windows may be excluded here: %s", all)
	}
}

// Rule 352: when Windows Recovery's bcdboot fails, the copied Windows' own
// bcdboot is tried next, and the failure keeps the tool's last line.
func TestPermanentBcdbootFallsBackToTheCopiedWindows(t *testing.T) {
	got := permBcdbootCandidates(`X:\Windows\System32\bcdboot.exe`, `C:\Windows`)
	if len(got) != 2 || got[0] != `X:\Windows\System32\bcdboot.exe` || got[1] != filepath.Join(`C:\Windows`, "System32", "bcdboot.exe") {
		t.Fatalf("got %v", got)
	}
	if line := permLastLine("Copying boot files\r\nBFSVC Error: Could not open the BCD template store. Status = [c000000f]\r\n\r\n"); line != "BFSVC Error: Could not open the BCD template store. Status = [c000000f]" {
		t.Fatalf("last line %q", line)
	}
}

// Rule 353: a path under a volume root keeps the separator after the drive.
// Make it permanent ran "bcdboot C:Windows", and bcdboot looked for its
// template at \Device\HarddiskVolume3Windows\System32\config\BCD-Template.
func TestPermanentPathsUnderAVolumeRootKeepTheSeparator(t *testing.T) {
	cases := [][3]string{
		{"C:", "Windows", `C:\Windows`},
		{`C:\`, "Windows", `C:\Windows`},
		{`X:\`, `\Received\REH-SRC-disk0.vhdx`, `X:\Received\REH-SRC-disk0.vhdx`},
		{"E:", "/Received/REH-SRC-disk0.vhdx", `E:\Received\REH-SRC-disk0.vhdx`},
		{`C:\`, "", `C:\`},
	}
	for _, c := range cases {
		if got := permUnderRoot(c[0], c[1]); got != c[2] {
			t.Fatalf("permUnderRoot(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
