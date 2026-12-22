//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A copy is often a volume mounted in a folder. Its top folder, not the
// folder it is mounted in, takes the old drive's owner and permissions, and
// every comparison reads that same top folder (lab, 2026-12-22, rule 377).
func TestTopFolderSecurityReachesAMountedVolume(t *testing.T) {
	if !isAdministrator() {
		t.Skip("requires Windows disk and audit rights")
	}
	folder := t.TempDir()
	source, mount := filepath.Join(folder, "source"), filepath.Join(folder, "D")
	for _, d := range []string{source, mount, filepath.Join(source, "Shares")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	disk := filepath.Join(folder, "d.vhdx")
	diskpart := func(lines string) error {
		script := filepath.Join(folder, "script.txt")
		if err := os.WriteFile(script, []byte(lines), 0o600); err != nil {
			return err
		}
		out, err := exec.Command("diskpart.exe", "/s", script).CombinedOutput()
		if err != nil {
			t.Logf("diskpart: %v\n%s", err, out)
		}
		return err
	}
	t.Cleanup(func() {
		// DiskPart can report a disk attached by an earlier run of it as
		// detached, so the image is dismounted by its file.
		vmPowerShell(t, "Dismount-DiskImage -ImagePath '"+strings.ReplaceAll(disk, "'", "''")+"' | Out-Null")
		for i := 0; i < 50 && os.Remove(disk) != nil; i++ {
			time.Sleep(200 * time.Millisecond)
		}
	})
	if err := diskpart("create vdisk file=\"" + disk + "\" maximum=64 type=expandable\r\nselect vdisk file=\"" + disk + "\"\r\nattach vdisk\r\ncreate partition primary\r\nformat fs=ntfs quick\r\nassign mount=\"" + mount + "\"\r\n"); err != nil {
		t.Fatal(err)
	}
	top := vsVolumeTop(mount)
	if top == mount {
		t.Fatal("the volume is not mounted in the folder")
	}
	hash := func(path string, link uint32) string {
		t.Helper()
		h, _, err := vsOpenFlags(path, false, vsShareRW, link)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		return vsSDHashOfHandle(h)
	}
	var folderBefore, want string
	err := vsSecuritySession(func() error {
		sd, err := windows.SecurityDescriptorFromString("O:LSG:LSD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;FR;;;WD)")
		if err != nil {
			return err
		}
		owner, _, _ := sd.Owner()
		group, _, _ := sd.Group()
		acl, _, _ := sd.DACL()
		if err := windows.SetNamedSecurityInfo(source, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, group, acl, nil); err != nil {
			return err
		}
		want = hash(source, 0)
		folderBefore = hash(mount, windows.FILE_FLAG_OPEN_REPARSE_POINT)
		t.Logf("without following, a trailing backslash opens the folder itself: %v", hash(mount+`\`, windows.FILE_FLAG_OPEN_REPARSE_POINT) == folderBefore)
		if hash(top, 0) == want {
			t.Error("the new volume already matches; the test proves nothing")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if fixed, err := vsCopyRootSecurity(source, mount+`\`); err != nil || !fixed {
		t.Fatalf("fixed %v, %v", fixed, err)
	}
	if err := os.Mkdir(filepath.Join(mount, "Shares"), 0o700); err != nil {
		t.Fatal(err)
	}
	err = vsSecuritySession(func() error {
		if got := hash(top, 0); got != want {
			t.Error("the volume's top folder does not have the old drive's security")
		}
		if hash(mount, windows.FILE_FLAG_OPEN_REPARSE_POINT) != folderBefore {
			t.Error("the folder the volume is mounted in was changed")
		}
		if own, _, _, err := vsSecReadFolder(mount+`\`, "", false); err != nil || own != want {
			t.Errorf("the bulk comparison read another folder: %v", err)
		}
		n := 0
		return vsCheckTreeCollect(context.Background(), vsPair{Letter: "D", Dest: mount + `\`}, source, "", &n, func(p vsTreeProblem) bool {
			t.Errorf("%q: %s: %v", p.Rel, p.Kind, p.Err)
			return true
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if fixed, err := vsCopyRootSecurity(source, mount+`\`); err != nil || fixed {
		t.Fatalf("a second pass changed it again: %v, %v", fixed, err)
	}
}
