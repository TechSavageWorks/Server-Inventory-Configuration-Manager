package main

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Mounts another fixed drive of the runner in a folder, as the application
// does with an empty disk, and asks Windows itself.
func TestVSOwnMountOnWindows(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || !isAdministrator() {
		t.Skip("hosted Windows administrator fixture")
	}
	system := os.Getenv("SystemDrive")
	data := t.TempDir()
	t.Setenv("ProgramData", data)
	root := vsVolumesFolder()
	folder := filepath.Join(root, "D")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	pair := vsPair{Letter: "D", Dest: folder + `\`}
	if vsGuardPair(pair, system) == nil {
		t.Fatal("accepted a folder with no drive mounted in it")
	}
	volume := ""
	for c := 'D'; c <= 'Z' && volume == ""; c++ {
		if v, err := vsWindowsMounts.volume(string(c) + `:\`); err == nil && vsWindowsMounts.fixed(v) {
			volume = v
		}
	}
	if volume == "" {
		t.Skip("this computer has one fixed drive")
	}
	mount := func(volume string) {
		at, _ := windows.UTF16PtrFromString(folder + `\`)
		v, _ := windows.UTF16PtrFromString(volume)
		if r, _, err := permSetVolumeMountPointW.Call(uintptr(unsafe.Pointer(at)), uintptr(unsafe.Pointer(v))); r == 0 {
			t.Fatal(err)
		}
	}
	unmount := func() {
		at, _ := windows.UTF16PtrFromString(folder + `\`)
		permDelVolumeMountPointW.Call(uintptr(unsafe.Pointer(at)))
	}
	// The temporary folder is removed later: never with a drive in it.
	defer unmount()
	mount(volume)
	if err := vsGuardPair(pair, system); err != nil {
		t.Fatal(err)
	}
	inside, err := os.MkdirTemp(folder, "simm-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(inside)
	plan := &vsPlan{Pairs: []vsPair{pair}}
	for _, path := range []string{folder, inside} { // a share of the drive, and of a folder on it
		real, err := vsStagedReal(plan, path)
		if err != nil {
			t.Fatal(err)
		}
		if err = vsCheckCopiedPath(plan, real); err != nil {
			t.Fatal(err)
		}
	}
	if vsCheckPlainPath(inside) == nil {
		t.Fatal("control: the old check accepted a mounted drive")
	}
	os.Remove(inside)
	unmount()
	windowsVolume, err := vsWindowsMounts.volume(system + `\`)
	if err != nil {
		t.Fatal(err)
	}
	mount(windowsVolume)
	if vsGuardPair(pair, system) == nil {
		t.Fatal("accepted this computer's Windows drive")
	}
}
