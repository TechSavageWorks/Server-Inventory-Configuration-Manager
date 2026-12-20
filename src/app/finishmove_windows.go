//go:build windows

package main

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// Finish the move on Windows (rule 310): deletions take over what Windows
// refuses (read-only and TrustedInstaller-owned files of the old Windows)
// the same way the swap's renames do; reparse points are removed, never
// followed; the swap's boot entries go with bcdedit /delete.

func init() {
	replRunsFromCopyFn = permIsNativeVHDBoot
	fmRemove = fmRemoveHard
	fmIsLink = func(path string, info os.FileInfo) bool {
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return true
		}
		if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
			return d.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
		}
		return false
	}
}

func fmRemoveHard(path string) error {
	err := os.Remove(path)
	if err == nil || os.IsNotExist(err) || !swapIsDenied(err) {
		return err
	}
	swapEnablePrivileges()
	swapGrantFull(path)
	if p, perr := windows.UTF16PtrFromString(path); perr == nil {
		if attrs, aerr := windows.GetFileAttributes(p); aerr == nil && attrs&(windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_HIDDEN) != 0 {
			_ = windows.SetFileAttributes(p, attrs&^(windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_SYSTEM|windows.FILE_ATTRIBUTE_HIDDEN))
		}
	}
	return os.Remove(path)
}

// fmWindowsBoot finds every "Moved server (swap files)" boot entry, and the
// one the done swap recorded.
type fmWindowsBoot struct{}

var fmBlockSplit = regexp.MustCompile(`(\r?\n){2,}`)

func (fmWindowsBoot) Find(root string) ([]string, error) {
	out, err := swapBcd("/enum", "all")
	if err != nil {
		return nil, errors.New("bcdedit could not list the boot entries: " + out)
	}
	seen := map[string]bool{}
	var found []string
	for _, block := range fmBlockSplit.Split(out, -1) {
		if !swapDescriptionLine.MatchString(block) {
			continue
		}
		if m := swapIdentifierLine.FindStringSubmatch(block); m != nil && !seen[strings.ToLower(m[1])] {
			seen[strings.ToLower(m[1])] = true
			found = append(found, m[1])
		}
	}
	if recorded, _ := swapDoneEntry(root); recorded != "" && !seen[strings.ToLower(recorded)] {
		if _, err := swapBcd("/enum", recorded); err == nil {
			found = append(found, recorded)
		}
	}
	return found, nil
}

func (fmWindowsBoot) Delete(entry string) error {
	if !swapEntryPattern.MatchString(entry) {
		return errors.New("not a boot entry id")
	}
	if out, err := swapBcd("/delete", entry, "/f"); err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

// FinishMove is the agent's part of Finish the move: the moved server's
// system volume, as Windows started it.
func (replWindowsPlatform) FinishMove(log func(string)) ([]fmRow, string) {
	system := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	if system == "" {
		system = "C:"
	}
	if permIsNativeVHDBoot() {
		if log != nil {
			log("Finish the move did not start: " + fmRunsFromCopyText)
		}
		return []fmRow{{Name: "Ready to finish", Result: "fail", Evidence: fmRunsFromCopyText}}, "fail"
	}
	return fmFinish(system+`\`, fmWindowsBoot{}, log)
}

func init() {
	fmMoveHealth = mfReadHealth
}
