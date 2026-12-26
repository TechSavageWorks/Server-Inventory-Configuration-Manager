package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The snapshot only has what Windows wrote out (rule 459).
func TestMoveWindowsWritesItsSettingsOut(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs administrator rights, as moving Windows does")
	}
	done, left := mvFlushRegistry()
	t.Logf("written: %s", strings.Join(done, ", "))
	if len(left) > 0 {
		t.Errorf("not written: %s", strings.Join(left, "; "))
	}
	have := map[string]bool{}
	for _, name := range done {
		have[strings.ToUpper(name)] = true
	}
	if have["SAM"] || have["SECURITY"] {
		t.Error("the accounts were opened")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SYSTEM", "SOFTWARE", user.User.Sid.String()} {
		if !have[strings.ToUpper(name)] {
			t.Errorf("%s was not written out", name)
		}
	}
}

func TestShadowCopyNeedsTheSettingsWrittenOut(t *testing.T) {
	if err := snapSettingsWritten(func() ([]string, []string) { return []string{"System", "SOFTWARE"}, []string{"S-1-5-21-1: denied"} }); err != nil {
		t.Error("a signed-in person's settings must not stop the copy:", err)
	}
	err := snapSettingsWritten(func() ([]string, []string) { return []string{"SOFTWARE"}, []string{"SYSTEM: disk full"} })
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Error("the server's settings stayed in memory without a word:", err)
	}
}

// A setting changed right before the agent's shadow copy is in the files that
// come from it (rule 483).
func TestAgentShadowCopyHasTheLastSettings(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs administrator rights")
	}
	drive := strings.TrimSuffix(os.Getenv("SystemDrive"), ":")
	name := fmt.Sprintf("SIMMFlushTest%d", os.Getpid())
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, `SOFTWARE\`+name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		key.Close()
		registry.DeleteKey(registry.LOCAL_MACHINE, `SOFTWARE\`+name)
	})
	if err := key.SetStringValue("Last", "written"); err != nil {
		t.Fatal(err)
	}
	root, release, err := replSnapOpener(drive)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	dir := t.TempDir()
	for _, file := range []string{"SOFTWARE", "SOFTWARE.LOG1", "SOFTWARE.LOG2"} {
		src, _, err := replSnapOpenFile(replSnapJoin(root, `Windows\System32\config\`+file))
		if os.IsNotExist(err) && file != "SOFTWARE" {
			continue
		}
		if err != nil {
			t.Fatal(file, err)
		}
		dst, err := os.Create(filepath.Join(dir, file))
		if err == nil {
			_, err = io.Copy(dst, src)
			dst.Close()
		}
		src.Close()
		if err != nil {
			t.Fatal(file, err)
		}
	}
	vsEnableBackupRestorePrivileges()
	dll := windows.NewLazySystemDLL("advapi32.dll")
	n, _ := windows.UTF16PtrFromString(name)
	file, _ := windows.UTF16PtrFromString(filepath.Join(dir, "SOFTWARE"))
	if rc, _, _ := dll.NewProc("RegLoadKeyW").Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(file))); rc != 0 {
		t.Fatal(syscall.Errno(rc))
	}
	defer dll.NewProc("RegUnLoadKeyW").Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(n)))
	copied, err := registry.OpenKey(registry.LOCAL_MACHINE, name+`\`+name, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal("the last setting is not in the shadow copy:", err)
	}
	defer copied.Close()
	if v, _, err := copied.GetStringValue("Last"); err != nil || v != "written" {
		t.Fatal(v, err)
	}
}
