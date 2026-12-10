package main

import (
	"os"
)

// receiverFolderMove returns the receiver's folder. When only the folder
// used before 3.5.31 (VMware\Receiver) exists, it is moved to the new place;
// if the move fails, the old folder keeps being used, so the certificate and
// pairing code that jobs have pinned stay where the receiver finds them.
func receiverFolderMove(oldDir, newDir string) string {
	if _, err := os.Stat(newDir); err == nil {
		return newDir
	}
	if info, err := os.Stat(oldDir); err != nil || !info.IsDir() {
		return newDir
	}
	if err := os.Rename(oldDir, newDir); err != nil {
		return oldDir
	}
	return newDir
}
