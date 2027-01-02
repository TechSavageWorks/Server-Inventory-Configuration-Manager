//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Run only on a method choice or drive read, outside the plan lock. Nothing
// here runs in the polling loop. Read actual free space after the walk.
func vsInspectSystemStage(ctx context.Context, plan *vsPlan, system string, f *vsSystemFacts) error {
	p := vsSystemPair(plan)
	if p == nil || len(p.Letter) != 1 || p.Letter[0] < 'A' || p.Letter[0] > 'Z' {
		return errors.New("invalid Windows drive letter")
	}
	path := vsStagePath(system, p.Letter)
	if p.Dest != "" && !strings.EqualFold(p.Dest, path) {
		return errors.New("the Windows destination does not match the staging folder")
	}
	id, err := vsStageIdentity(path)
	if err != nil {
		return err
	}
	if !vsStageMatches(plan, p, path, id) {
		return errors.New("the saved staging directory has been moved or replaced")
	}
	f.Staged = 0
	if limit := vsStageLimit(plan, p, path, id); limit > 0 {
		f.Staged, err = vsMeasureStage(ctx, path, limit)
		if err != nil {
			return err
		}
	}
	if p.Dest != "" || f.Staged > 0 {
		p.StageID = id
	}
	used, total, ok := vsSpace(system + `\`)
	if !ok || total <= 0 || used < 0 || used > total {
		return errors.New("could not measure the Windows destination drive")
	}
	f.Free, f.Total = total-used, total
	if f.Staged > used {
		f.Staged = used
	}
	return ctx.Err()
}

// vsForgetRemovedStage drops what is known of a staged copy whose folder was
// removed (rule 738). Only a person's choice of files comes here: a refresh
// must not take a folder on a drive that is away for a removed one.
func vsForgetRemovedStage(p *vsPair, system string) bool {
	if len(p.Letter) != 1 || p.StageID == "" && p.Journal.Scope == "" {
		return false
	}
	path := vsStagePath(system, p.Letter)
	if id, err := vsStageIdentity(path); err != nil || id != "" || p.Dest != "" && !strings.EqualFold(p.Dest, path) {
		return false
	}
	vsResetPairProgress(p, "")
	p.Base = 0
	return true
}

// A re-pair can change the agent ID. A saved NTFS checkpoint identifies
// both the job and the directory even when an older plan cleared Dest.
func vsStageMatches(plan *vsPlan, p *vsPair, path, id string) bool {
	if p.StageID != "" {
		return p.StageID == id
	}
	if p.Journal.Scope == "" {
		return true
	}
	parts := strings.Split(p.Journal.Scope, "|")
	return len(parts) == 7 && parts[1] == plan.Job && (plan.Job != "" || parts[0] == plan.Agent) &&
		strings.EqualFold(parts[3], path) && parts[4] == id
}

// Older plans could lose Dest and Base on refresh while keeping the last
// pass. Only credit that job's own Windows stage, never the whole volume's
// growth or a similarly named directory from a new job.
func vsStageLimit(plan *vsPlan, p *vsPair, path, id string) int64 {
	if !p.System || id == "" || !vsStageMatches(plan, p, path, id) {
		return 0
	}
	if p.Dest == "" {
		if plan.Job == "" || plan.Agent == "" || p.LastPass.IsZero() && p.StartedAt.IsZero() {
			return 0
		}
	} else if !strings.EqualFold(p.Dest, path) {
		return 0
	}
	// Completed passes include skipped (unchanged) and open files. A first
	// pass interrupted before its summary only has a destination sample.
	if p.SyncedBytes > 0 {
		return p.SyncedBytes
	}
	return p.DestUsed
}

// Validate both components even when the final directory is missing.
func vsStageIdentity(path string) (string, error) {
	dir := filepath.Clean(path)
	for _, part := range []string{filepath.Dir(dir), dir} {
		link, folder, exists, err := vsStageEntryInfo(part)
		if err != nil || !exists {
			return "", err
		}
		if link || !folder {
			return "", fmt.Errorf("the staging path %s is redirected or is not a directory", part)
		}
	}
	return vsFileIdentity(dir)
}

// Read local directory entries in batches, without opening the copied files
// or walking links. FILE_ID_BOTH_DIR_INFO supplies length, allocation and
// NTFS identity together. An unreadable subtree earns no additional credit.
func vsMeasureStage(ctx context.Context, root string, limit int64) (int64, error) {
	var total int64
	seen := make(map[uint64]struct{})
	dirs := []string{""}
	buf := make([]byte, 64<<10)
	for len(dirs) != 0 && total < limit {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		rel := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		err := vsReadStageDir(ctx, filepath.Join(root, rel), buf, func(attr uint32, id uint64, size int64, name string) bool {
			switch strings.ToLower(name) {
			case "system volume information", "$recycle.bin", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
				return true
			}
			if attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
				child := filepath.Join(rel, name)
				if !replSkipLinkScanDir(child) {
					dirs = append(dirs, child)
				}
			} else if _, duplicate := seen[id]; !duplicate && id != 0 && size > 0 {
				for _, excluded := range vsSystemExcludeFiles {
					if strings.EqualFold(name, excluded) {
						return true
					}
				}
				seen[id] = struct{}{}
				if size >= limit-total {
					total = limit
					return false
				}
				total += size
			}
			return true
		})
		if err != nil && (rel == "" || ctx.Err() != nil) {
			return 0, err
		}
	}
	return total, ctx.Err()
}

func vsReadStageDir(ctx context.Context, dir string, buf []byte, entry func(uint32, uint64, int64, string) bool) error {
	path, err := windows.UTF16PtrFromString(winLongPath(dir))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("redirected staging directory")
	}
	const header = 104 // offset of FileName in FILE_ID_BOTH_DIR_INFO
	le := binary.LittleEndian
	for ctx.Err() == nil {
		err = windows.GetFileInformationByHandleEx(h, windows.FileIdBothDirectoryInfo, &buf[0], uint32(len(buf)))
		if err == windows.ERROR_NO_MORE_FILES {
			return nil
		}
		if err != nil {
			return err
		}
		for b := buf; ; {
			next, n := int(le.Uint32(b)), int(le.Uint32(b[60:]))
			if n <= 0 || n%2 != 0 || n > len(b)-header || next != 0 && (next < header+n || next > len(b)-header) {
				return errors.New("invalid staging directory entry")
			}
			attr := le.Uint32(b[56:])
			if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
				size, alloc := int64(le.Uint64(b[40:])), int64(le.Uint64(b[48:]))
				if alloc < size {
					size = alloc
				}
				u := make([]uint16, n/2)
				for i := range u {
					u[i] = le.Uint16(b[header+i*2:])
				}
				name := string(utf16.Decode(u))
				if name != "." && name != ".." && !entry(attr, le.Uint64(b[96:]), size, name) {
					return nil
				}
			}
			if next == 0 {
				break
			}
			b = b[next:]
		}
	}
	return ctx.Err()
}
