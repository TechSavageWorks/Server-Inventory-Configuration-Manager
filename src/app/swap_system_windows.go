//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

func init() {
	swapArmBoot = swapBcdArm
}

func swapBcdPath() string {
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "bcdedit.exe")
}

func swapBcd(args ...string) (string, error) {
	command := exec.Command(swapBcdPath(), args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := command.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// swapBcdArm makes entry the next start's one-time choice, or takes it off.
func swapBcdArm(entry string, arm bool) error {
	args := []string{"/bootsequence", entry}
	if !arm {
		args = append(args, "/remove")
	}
	if out, err := swapBcd(args...); err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

var swapDescriptionLine = regexp.MustCompile(`(?m)^description\s+Moved server \(swap files\)\s*$`)
var swapIdentifierLine = regexp.MustCompile(`(?m)^identifier\s+(\{[0-9A-Fa-f-]{36}\})`)

// swapFindEntry is the swap's boot entry: the one recorded in the done plan
// when it still exists, otherwise the only "Moved server (swap files)" entry.
func swapFindEntry(root string) (string, error) {
	recorded, _ := swapDoneEntry(root)
	if recorded != "" {
		if _, err := swapBcd("/enum", recorded); err == nil {
			return recorded, nil
		}
	}
	out, err := swapBcd("/enum", "all")
	if err != nil {
		return "", errors.New("the boot entries could not be read: " + out)
	}
	var found []string
	for _, block := range regexp.MustCompile(`(\r?\n){2,}`).Split(out, -1) {
		if !swapDescriptionLine.MatchString(block) {
			continue
		}
		if m := swapIdentifierLine.FindStringSubmatch(block); m != nil {
			found = append(found, m[1])
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", errors.New("the swap's boot entry is gone, so Windows Recovery cannot be started to undo it")
	}
	return "", fmt.Errorf("there are %d swap boot entries, so the right one could not be told apart", len(found))
}

// swapRequestUndo asks for the undo of this computer's files swap (rule
// 292): it checks the swap can be undone, writes the request, arms the
// swap's entry for the next start only and restarts in a minute. A failure
// leaves everything as it was.
func swapRequestUndo(by string, log func(string)) error {
	system := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	if system == "" {
		system = "C:"
	}
	root := system + `\`
	if _, why := swapUndoReady(root); why != "" {
		return errors.New(why)
	}
	entry, err := swapFindEntry(root)
	if err != nil {
		return err
	}
	j, _ := swapUndoReady(root)
	if _, err := swapWriteUndo(root, entry, by, time.Now()); err != nil {
		return err
	}
	if err := swapBcdArm(entry, true); err != nil {
		swapCancelUndo(root)
		return errors.New("the swap's boot entry could not be chosen for the next start: " + err.Error())
	}
	log("Undoing the C: swap: at the restart Windows Recovery moves this computer's own Windows back from \"" + j.Before + "\" and keeps the moved server's files in " + filepath.Join(root, vsStageFolderName) + ".")
	command := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe"), "/r", "/t", "60", "/d", "p:4:1", "/c", "Undoing the C: swap: this computer restarts into its own Windows.")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if out, err := command.CombinedOutput(); err != nil {
		_ = swapBcdArm(entry, false)
		swapCancelUndo(root)
		return fmt.Errorf("the restart could not be started (%v: %s); nothing was changed", err, strings.TrimSpace(string(out)))
	}
	log("Restarting in one minute to undo the swap.")
	return nil
}
