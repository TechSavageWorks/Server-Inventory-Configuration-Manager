//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
)

// The bundle writer also runs in portable tests. Keep the same identity
// check there. The application uses held_path_windows.go on Windows.
func supportOpen(path string, directory bool) (*os.File, func(), error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, nil, err
	}
	if resolved != filepath.Clean(path) {
		return nil, nil, errors.New("redirected support path")
	}
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if before.IsDir() != directory || (!directory && !before.Mode().IsRegular()) {
		return nil, nil, errors.New("unexpected support file type")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, nil, errors.New("support file changed")
	}
	return f, func() { f.Close() }, nil
}

func supportRoot(root string) string { return root }
