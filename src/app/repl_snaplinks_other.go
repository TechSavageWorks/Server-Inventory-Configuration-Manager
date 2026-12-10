//go:build !windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func replScanSnapLinks(ctx context.Context, root string) ([]replSnapLink, error) {
	var links []replSnapLink
	var walk func(absDir, relPrefix string, depth int) error
	walk = func(absDir, relPrefix string, depth int) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := entry.Name()
			if replSkipLinkScanDir(depth, name) {
				continue
			}
			full := filepath.Join(absDir, name)
			rel := name
			if relPrefix != "" {
				rel = relPrefix + `\` + name
			}
			info, err := os.Lstat(full)
			if err != nil {
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				target, err := os.Readlink(full)
				if err != nil {
					continue
				}
				stat, statErr := os.Stat(full)
				isDir := statErr == nil && stat.IsDir()
				links = append(links, replSnapLink{
					Path:     rel,
					Kind:     "symlink",
					Target:   target,
					Dir:      isDir,
					Relative: !filepath.IsAbs(target),
				})
				continue
			}
			if entry.IsDir() {
				if err := walk(full, rel, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(root, "", 0); err != nil {
		return nil, err
	}
	return links, nil
}

func vsStageEntryInfo(path string) (reparse, isDir, exists bool, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, false, nil
		}
		return false, false, false, err
	}
	return info.Mode()&os.ModeSymlink != 0, info.IsDir(), true, nil
}

func vsRemoveStageLinkTarget(dst string) error {
	_, err := os.Lstat(dst)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Remove(dst)
}

func vsCreateStageLink(dst string, link replSnapLink) error {
	target := link.Target
	if link.Kind == "junction" && strings.HasPrefix(target, `\??\`) {
		target = ntfsCleanWin32Target(target)
	}
	return os.Symlink(target, dst)
}
