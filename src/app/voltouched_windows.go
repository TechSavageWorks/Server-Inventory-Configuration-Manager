//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// vsRecopyTouched makes the compare that follows copy every file again that
// the moved server may have changed (rule 397), and says how much that is.
func (a *application) vsRecopyTouched(ctx context.Context, p vsPair) (bytes int64, err error) {
	plan := a.vsPlanCopy()
	if plan == nil {
		return 0, nil
	}
	ran := a.vsRanAsMoved(plan.Job)
	if !vsNeedsTouchedLook(p, ran) {
		return 0, nil
	}
	a.vsSetPair(p.Letter, func(q *vsPair) { q.Note = "Looking for files that the moved server changed." })
	var marked, failed int
	err = vsSecuritySession(func() (err error) {
		marked, failed, bytes, err = vsMarkTouched(ctx, p.Dest, ran, p.System)
		return err
	})
	a.vsSetPair(p.Letter, func(q *vsPair) {
		q.Note = ""
		if err == nil && failed == 0 {
			q.TouchedFor = ran
		}
	})
	if err == nil && failed > 0 {
		err = errors.New(rdyCount(failed, "file") + " that the moved server may have changed could not be marked")
	}
	if err != nil {
		return 0, err
	}
	a.vsLog("Data drives: %s: %s (%s) that the moved server changed or may have changed will be copied again, in place.", p.Letter+":", rdyCount(marked, "file"), vmFormatBytes(bytes))
	return bytes, nil
}

// vsMarkTouched gives every such file below root vsTouchedTime. Links are not
// followed: what they point to is not part of the copy.
func vsMarkTouched(ctx context.Context, root string, ran time.Time, system bool) (marked, failed int, bytes int64, err error) {
	ft := windows.NsecToFiletime(vsTouchedTime.UnixNano())
	dirs := []string{""}
	buf := make([]byte, 64<<10)
	for len(dirs) != 0 {
		rel := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		var files []string
		var sizes []int64
		err := vsReadChangeTimes(ctx, filepath.Join(root, rel), buf, func(attr uint32, changed time.Time, size int64, name string) {
			if vsNeverCopied(filepath.Join(rel, name), system) {
				return // this computer's own, which the copy never replaces
			}
			switch {
			case attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
			case attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
				dirs = append(dirs, filepath.Join(rel, name))
			case vsFileTouched(name, changed, ran):
				files, sizes = append(files, name), append(sizes, size)
			}
		})
		if err != nil {
			return marked, failed, bytes, err
		}
		for i, name := range files {
			if ctx.Err() != nil {
				return marked, failed, bytes, ctx.Err()
			}
			if vsSetModified(filepath.Join(root, rel, name), &ft) != nil {
				failed++
			} else {
				marked++
				bytes += sizes[i]
			}
		}
	}
	return marked, failed, bytes, ctx.Err()
}

func vsSetModified(path string, ft *windows.Filetime) error {
	ptr, err := windows.UTF16PtrFromString(winLongPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(ptr, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetFileTime(h, nil, nil, ft)
}

// vsReadChangeTimes lists a folder with each entry's change time, which
// programs do not set back as they do the modified time.
func vsReadChangeTimes(ctx context.Context, dir string, buf []byte, entry func(attr uint32, changed time.Time, size int64, name string)) error {
	path, err := windows.UTF16PtrFromString(winLongPath(dir))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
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
				return errors.New("invalid directory entry")
			}
			u := make([]uint16, n/2)
			for i := range u {
				u[i] = le.Uint16(b[header+i*2:])
			}
			if name := string(utf16.Decode(u)); name != "." && name != ".." {
				ft := windows.Filetime{LowDateTime: le.Uint32(b[32:]), HighDateTime: le.Uint32(b[36:])}
				entry(le.Uint32(b[56:]), time.Unix(0, ft.Nanoseconds()), int64(le.Uint64(b[40:])), name)
			}
			if next == 0 {
				break
			}
			b = b[next:]
		}
	}
	return ctx.Err()
}

var procGetProcessIoCounters = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")

// vsWatchTouched keeps the drive's note at how much of those files the running
// robocopy wrote, until stop is called: replaced files do not fill the drive,
// so its row would stand still for hours.
func (a *application) vsWatchTouched(letter string, pid int, total int64) (stop func()) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return func() {}
	}
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		defer windows.CloseHandle(h)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				var counters [6]uint64 // read, write, other operations; then their bytes
				if ok, _, _ := procGetProcessIoCounters.Call(uintptr(h), uintptr(unsafe.Pointer(&counters[0]))); ok != 0 {
					a.vsSetPair(letter, func(q *vsPair) { q.Note = vsTouchedNote(int64(counters[4]), total) })
				}
			}
		}
	}()
	return func() { close(done); <-finished; a.vsSetPair(letter, func(q *vsPair) { q.Note = "" }) }
}
