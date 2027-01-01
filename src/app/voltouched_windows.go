//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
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
	written, jerr := vsJournalTouched(ctx, p.Dest, ran)
	err = vsSecuritySession(func() (err error) {
		marked, failed, bytes, err = vsMarkTouched(ctx, p.Dest, ran, p.System, written)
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
	if jerr != nil {
		a.vsLog("Data drives: %s: the change journal of the target's drive could not add to that (%v). If the replacement was turned off by force, another kind of file that a program had open then may still differ.", p.Letter+":", jerr)
	}
	return bytes, nil
}

// vsJournalTouched reads which files the change journal of root's own drive
// says were written since ran (rule 401). They only add to what the files'
// times say; the error says why they may be incomplete.
func vsJournalTouched(ctx context.Context, root string, ran time.Time) (map[uint64]bool, error) {
	path, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	mount, name := make([]uint16, 1024), make([]uint16, 64)
	if err = windows.GetVolumePathName(path, &mount[0], uint32(len(mount))); err != nil {
		return nil, err
	}
	if err = windows.GetVolumeNameForVolumeMountPoint(&mount[0], &name[0], uint32(len(name))); err != nil {
		return nil, err
	}
	volume, err := replOpenVolume(strings.TrimSuffix(windows.UTF16ToString(name), `\`))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(volume)
	mark, err := replQueryJournal(volume)
	if errors.Is(err, replErrorJournalNotActive) {
		return nil, errors.New("it is turned off")
	}
	if err != nil {
		return nil, err
	}
	look := vsJournalLook{Since: ran}
	in, buf := make([]byte, 40), make([]byte, 256<<10)
	binary.LittleEndian.PutUint32(in[8:], 0xffffffff)
	binary.LittleEndian.PutUint64(in[32:], mark.ID)
	from := mark.Lowest
	if from < mark.First {
		from = mark.First // what was before it is cut off
	}
	for from < mark.Next {
		if ctx.Err() != nil {
			return look.Files, ctx.Err()
		}
		binary.LittleEndian.PutUint64(in, uint64(from))
		var n uint32
		if err = windows.DeviceIoControl(volume, replFsctlReadUsnJournal, &in[0], 40, &buf[0], uint32(len(buf)), &n, nil); err != nil {
			return look.Files, err
		}
		if n < 8 || !look.Read(buf[8:n]) {
			return look.Files, errors.New("its records could not all be read")
		}
		next := int64(binary.LittleEndian.Uint64(buf))
		if next <= from {
			break
		}
		from = next
	}
	if !look.Whole() {
		return look.Files, errors.New("it does not reach back to when the replacement started as the moved server")
	}
	return look.Files, nil
}

// vsMarkTouched gives every such file below root vsTouchedTime, and those the
// change journal lists in written. Links are not followed: what they point to
// is not part of the copy.
func vsMarkTouched(ctx context.Context, root string, ran time.Time, system bool, written map[uint64]bool) (marked, failed int, bytes int64, err error) {
	ft := windows.NsecToFiletime(vsTouchedTime.UnixNano())
	dirs := []string{""}
	buf := make([]byte, 64<<10)
	for len(dirs) != 0 {
		rel := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		var files []string
		var sizes []int64
		err := vsReadChangeTimes(ctx, filepath.Join(root, rel), buf, func(attr uint32, id uint64, changed time.Time, size int64, name string) {
			if vsNeverCopied(filepath.Join(rel, name), system) {
				return // this computer's own, which the copy never replaces
			}
			switch {
			case attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
			case attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
				dirs = append(dirs, filepath.Join(rel, name))
			case written[id] || vsFileTouched(name, changed, ran):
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

// vsRecopyNamed makes the compare that follows copy every file again that the
// old server's change journal names since the last complete pass, whatever its
// size and time say (rule 421). known is false when the journal could not be
// asked: the pass must then not move the journal position on.
func (a *application) vsRecopyNamed(ctx context.Context, p vsPair) (known bool, err error) {
	since := vsNamedSince(p)
	if since.ID == "" || !strings.EqualFold(p.FileSystem, "NTFS") {
		return true, nil // nothing was copied up to a known position yet
	}
	raw, why := a.vsSnapReader()
	var reply vsJournalReply
	req := vsJournalRequest{Drive: p.Letter, Since: since}
	switch reader := raw.(type) {
	case vsFinalJournalReader:
		reply, err = reader.fileJournalFinal(ctx, req)
	case vsJournalReader:
		reply, err = reader.fileJournal(ctx, req)
	default:
		err = errors.New(vmNonEmpty(why, "the old server's agent cannot be reached"))
	}
	if err == nil && reply.Error != "" {
		err = errors.New(reply.Error)
	}
	if err != nil {
		a.vsLog("Data drives: %s the change journal could not be asked which files changed (%v). The next copy asks again.", p.Letter+":", err)
		return false, nil
	}
	if ok, why := vsFinalReplyCheck(since, reply); !ok {
		a.vsLog("Data drives: %s files are compared by size and time only: %s.", p.Letter+":", why)
		return true, nil
	}
	files := vsNamedFiles(reply, p.System)
	var marked, failed int
	err = vsSecuritySession(func() error {
		marked, failed = vsMarkNamed(ctx, p.Dest, files)
		return ctx.Err()
	})
	if err == nil && failed > 0 {
		err = errors.New(rdyCount(failed, "file") + " that the old server's change journal names could not be marked")
	}
	if err != nil {
		return true, err
	}
	if marked > 0 {
		a.vsLog("Data drives: %s %s that the old server's change journal names will be copied again, whatever the size and time say.", p.Letter+":", rdyCount(marked, "file"))
	}
	return true, nil
}

// vsMarkNamed gives the target's copy of each file vsTouchedTime. A file that
// is not there, or is under a link, is left to the compare.
func vsMarkNamed(ctx context.Context, dest string, files []string) (marked, failed int) {
	ft := windows.NsecToFiletime(vsTouchedTime.UnixNano())
	for _, rel := range files {
		if ctx.Err() != nil {
			return marked, failed
		}
		path := filepath.Join(dest, rel)
		if kind, err := vsFinalKind(path); err == nil && kind != vsEntryFile || !vsPlainPath(dest, rel) {
			continue
		}
		if vsSetModified(path, &ft) != nil {
			failed++
		} else {
			marked++
		}
	}
	return marked, failed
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
func vsReadChangeTimes(ctx context.Context, dir string, buf []byte, entry func(attr uint32, id uint64, changed time.Time, size int64, name string)) error {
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
				entry(le.Uint32(b[56:]), le.Uint64(b[96:]), time.Unix(0, ft.Nanoseconds()), int64(le.Uint64(b[40:])), name)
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

// vsWrittenBy is how many bytes a running process has written, 0 when
// Windows doesn't say.
func vsWrittenBy(pid int) int64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var counters [6]uint64 // read, write, other operations; then their bytes
	if ok, _, _ := procGetProcessIoCounters.Call(uintptr(h), uintptr(unsafe.Pointer(&counters[0]))); ok == 0 {
		return 0
	}
	return int64(counters[4])
}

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
