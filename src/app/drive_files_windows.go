//go:build drivetoolkit

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	flKernel       = windows.NewLazySystemDLL("kernel32.dll")
	flCopyFileEx   = flKernel.NewProc("CopyFileExW")
	flFirstStream  = flKernel.NewProc("FindFirstStreamW")
	flNextStream   = flKernel.NewProc("FindNextStreamW")
	flSetInfo      = flKernel.NewProc("SetFileInformationByHandle")
	flCopies       sync.Map // of flCopying, for the one callback Windows calls
	flCopyID       atomic.Uint64
	flCopyProgress = windows.NewCallback(func(total, done, streamTotal, streamDone, stream, reason, from, to, id uintptr) uintptr {
		if c, ok := flCopies.Load(uint64(id)); ok {
			return c.(*flCopying).step(int64(done))
		}
		return 0
	})
)

type flCopying struct {
	ctx   context.Context
	count func(int64)
	done  int64
}

func (c *flCopying) step(done int64) uintptr {
	c.count(done - c.done)
	c.done = done
	if c.ctx.Err() != nil {
		return 1 // PROGRESS_CANCEL
	}
	return 0
}

const (
	flPartial   = ".drive-toolkit-partial"
	flReadAll   = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	flNamedData = 0x00040000 // FILE_NAMED_STREAMS
)

type flWindows struct{}

func flLong(path string) (*uint16, error) { return windows.UTF16PtrFromString(`\\?\` + path) }

func (flWindows) Guard() flGuard {
	g := flGuard{Drive: strings.ToUpper(mvSystemDrive()[:1])}
	if windir, err := windows.GetWindowsDirectory(); err == nil {
		g.Folders = append(g.Folders, windir)
	}
	for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if f := os.Getenv(name); filepath.IsAbs(f) {
			g.Folders = append(g.Folders, f)
		}
	}
	g.Profile = mvSystemDrive() + "Users"
	if f := os.Getenv("PUBLIC"); filepath.IsAbs(f) {
		g.Profile = filepath.Dir(f)
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Desktop, windows.FOLDERID_Documents, windows.FOLDERID_Downloads, windows.FOLDERID_Music, windows.FOLDERID_Pictures, windows.FOLDERID_Videos, windows.FOLDERID_Screenshots, windows.FOLDERID_CameraRoll} {
		if f, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY); err == nil && filepath.IsAbs(f) {
			g.Shell = append(g.Shell, f)
		}
	}
	for _, name := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if f := os.Getenv(name); filepath.IsAbs(f) {
			g.Shell = append(g.Shell, f)
		}
	}
	return g
}

func (flWindows) Look(ctx context.Context, root string, closed func(string) string, count func(int)) (flLook, error) {
	out := flLook{Root: root}
	if len(root) < 3 || root[1:3] != `:\` {
		return out, errors.New("Choose a folder on a drive of this computer")
	}
	buffer := make([]uint64, 64<<10/8)
	queue, files := []string{""}, 0
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		folder := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		items, err := flList(flJoin(root, folder), buffer)
		if err != nil {
			if folder == "" {
				return out, errors.New("The folder cannot be read. " + flWords(err))
			}
			for i := range out.Items {
				if out.Items[i].Path == folder {
					out.Items[i].Why = "Windows does not allow reading it"
				}
			}
		}
		for _, i := range items {
			if folder != "" {
				i.Path = folder + `\` + i.Path
			}
			if i.Dir && i.Why == "" {
				if i.Why = closed(flJoin(root, i.Path)); i.Why == "" {
					queue = append(queue, i.Path)
				}
			}
			if !i.Dir {
				files++
			}
			out.Items = append(out.Items, i)
		}
		if files > flMostFiles {
			return out, errors.New("There are more than 500,000 files in this folder. Choose a smaller one")
		}
		count(files)
	}
	return out, nil
}

// flList lists one folder. Nothing in it is opened.
func flList(path string, buffer []uint64) ([]flItem, error) {
	p, err := flLong(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY, flReadAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	var out []flItem
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&buffer[0])), len(buffer)*8)
	for {
		err := windows.GetFileInformationByHandleEx(h, windows.FileIdBothDirectoryInfo, &raw[0], uint32(len(raw)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		for at := 0; ; {
			b := raw[at:] // FILE_ID_BOTH_DIR_INFO
			attributes, tag := binary.LittleEndian.Uint32(b[56:]), binary.LittleEndian.Uint32(b[64:])
			chars := unsafe.Slice((*uint16)(unsafe.Pointer(&b[104])), binary.LittleEndian.Uint32(b[60:])/2)
			i := flItem{Path: windows.UTF16ToString(chars), Dir: attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
				Hidden: attributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0,
				Bytes:  int64(binary.LittleEndian.Uint64(b[40:])), ID: int64(binary.LittleEndian.Uint64(b[96:])),
				When: time.Unix(int64(ntTime(binary.LittleEndian.Uint64(b[24:]))), 0), Write: int64(binary.LittleEndian.Uint64(b[24:]))}
			if born := ntTime(binary.LittleEndian.Uint64(b[8:])); born > 0 {
				i.Born = time.Unix(int64(born), 0)
			}
			switch {
			case attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && tag&spNameSurrogate != 0:
				i.Why = flWhyLink
			case attributes&(spRecallOnOpen|spRecallOnRead|windows.FILE_ATTRIBUTE_OFFLINE) != 0:
				i.Why = "It is kept online only"
			}
			if i.Dir {
				i.Bytes = 0
			}
			if i.Path != "." && i.Path != ".." {
				out = append(out, i)
			}
			next := binary.LittleEndian.Uint32(b)
			if next == 0 {
				break
			}
			at += int(next)
		}
	}
}

// flVolume is where the volume that holds a place begins, and what it can do.
func flVolume(place string) (root string, flags uint32) {
	for len(place) > 3 && !(flWindows{}).Exists(place) {
		place = flParent(place)
	}
	p, err := windows.UTF16PtrFromString(place)
	if err != nil {
		return "", 0
	}
	name := make([]uint16, windows.MAX_LONG_PATH)
	if windows.GetVolumePathName(p, &name[0], uint32(len(name))) != nil {
		return "", 0
	}
	_ = windows.GetVolumeInformation(&name[0], nil, 0, nil, nil, &flags, nil, 0)
	return windows.UTF16ToString(name), flags
}

func (flWindows) Together(a, b string) bool {
	x, _ := flVolume(a)
	y, _ := flVolume(b)
	return x != "" && strings.EqualFold(x, y)
}

func (flWindows) Free(folder string) (int64, error) {
	root, _ := flVolume(folder)
	p, err := windows.UTF16PtrFromString(root)
	if err != nil || root == "" {
		return 0, errors.New("Windows does not find the drive of the new place")
	}
	var free uint64
	return int64(free), flFree(p, &free)
}

func flFree(p *uint16, free *uint64) error { return windows.GetDiskFreeSpaceEx(p, free, nil, nil) }

func (flWindows) Exists(path string) bool {
	p, err := flLong(path)
	if err != nil {
		return false
	}
	_, err = windows.GetFileAttributes(p)
	// What cannot be asked for is there too.
	return err == nil || !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}

func (flWindows) Rename(from, to string) error {
	a, err := flLong(from)
	if err != nil {
		return err
	}
	b, err := flLong(to)
	if err != nil {
		return err
	}
	// Neither replaces a file nor copies to another volume.
	return flUse(windows.MoveFileEx(a, b, windows.MOVEFILE_WRITE_THROUGH))
}

// flUse says in words that a program has a file open.
func flUse(err error) error {
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errors.New("A program is using it")
	}
	return err
}

func (flWindows) MakeDir(path string) error {
	p, err := flLong(path)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(p, nil)
}

func (w flWindows) Drop(ctx context.Context, copied, original string) error {
	part, err := flLong(copied + flPartial)
	if err != nil {
		return err
	}
	_ = windows.SetFileAttributes(part, windows.FILE_ATTRIBUTE_NORMAL)
	if err := windows.DeleteFile(part); err != nil && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return flUse(err)
	}
	if !w.Exists(copied) {
		return nil
	}
	h, was, err := flOpen(copied, 0)
	if err != nil {
		return err
	}
	windows.CloseHandle(h)
	if same, err := w.Twin(ctx, copied, original, func(int64) {}); err != nil {
		return err
	} else if !same {
		return errors.New("There is a new file in its old place")
	}
	p, err := flLong(copied)
	if err != nil {
		return err
	}
	return flRemove(p, was)
}

func (flWindows) RemoveDir(path string) error {
	p, err := flLong(path)
	if err != nil {
		return err
	}
	if err = windows.RemoveDirectory(p); errors.Is(err, windows.ERROR_DIR_NOT_EMPTY) {
		return errors.New("There is something in it now")
	}
	return flUse(err)
}

// flOpen opens a file for reading, with others kept from changing it. Not with
// FILE_FLAG_OPEN_REPARSE_POINT: files Windows keeps packed would read as
// zeros, and two different ones as the same. Links are left out before.
func flOpen(path string, flags uint32) (windows.Handle, windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	p, err := flLong(path)
	if err != nil {
		return 0, info, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return 0, info, flUse(err)
	}
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return 0, info, err
	}
	return h, info, nil
}

func flSize(i windows.ByHandleFileInformation) int64 {
	return int64(i.FileSizeHigh)<<32 | int64(i.FileSizeLow)
}

const flBlock = 1 << 20

// flReader reads a file in blocks that also suit reading past the cache.
type flReader struct {
	h   windows.Handle
	buf []byte
}

func newFlReader(h windows.Handle) *flReader { return &flReader{h, mvBuffer(flBlock)} }

func (r *flReader) next() ([]byte, error) {
	for at := 0; ; {
		var n uint32
		err := windows.ReadFile(r.h, r.buf[at:], &n, nil)
		if err != nil && !errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return nil, err
		}
		at += int(n)
		if n == 0 || at == len(r.buf) || at%4096 != 0 {
			if at == 0 {
				return nil, io.EOF
			}
			return r.buf[:at], nil
		}
	}
}

func (flWindows) Head(path string, most int) ([]byte, error) {
	h, _, err := flOpen(path, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	out := make([]byte, most)
	for at := 0; at < most; {
		var n uint32
		if err := windows.ReadFile(h, out[at:], &n, nil); err != nil || n == 0 {
			return out[:at], nil
		}
		at += int(n)
	}
	return out, nil
}

func (flWindows) Hash(ctx context.Context, path string, most int64, count func(int64)) (string, error) {
	h, _, err := flOpen(path, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	r := newFlReader(h)
	if most > 0 && most < flBlock {
		r.buf = r.buf[:most]
	}
	sum := sha256.New()
	for ctx.Err() == nil {
		block, err := r.next()
		if errors.Is(err, io.EOF) {
			return hex.EncodeToString(sum.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
		sum.Write(block)
		count(int64(len(block)))
		if most > 0 {
			return hex.EncodeToString(sum.Sum(nil)), nil
		}
	}
	return "", ctx.Err()
}

func (flWindows) Twin(ctx context.Context, a, b string, count func(int64)) (bool, error) {
	x, ix, err := flOpen(a, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(x)
	y, iy, err := flOpen(b, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return false, errors.New("The file that stays cannot be read: " + flWords(err))
	}
	defer windows.CloseHandle(y)
	if ix.VolumeSerialNumber == iy.VolumeSerialNumber && ix.FileIndexHigh == iy.FileIndexHigh && ix.FileIndexLow == iy.FileIndexLow {
		return false, errors.New("It is the same file under two names")
	}
	if flSize(ix) != flSize(iy) {
		return false, nil
	}
	return flSame(ctx, x, y, count)
}

// flSame compares two open files byte by byte.
func flSame(ctx context.Context, x, y windows.Handle, count func(int64)) (bool, error) {
	p, q := newFlReader(x), newFlReader(y)
	for ctx.Err() == nil {
		// Both drives read at the same time.
		var one []byte
		var e1 error
		read := make(chan bool)
		go func() { one, e1 = p.next(); close(read) }()
		two, e2 := q.next()
		<-read
		for _, err := range []error{e1, e2} {
			if err != nil && !errors.Is(err, io.EOF) {
				return false, err
			}
		}
		if !bytes.Equal(one, two) {
			return false, nil
		}
		if e1 != nil || e2 != nil {
			return errors.Is(e1, io.EOF) && errors.Is(e2, io.EOF), nil
		}
		count(int64(len(one)))
	}
	return false, ctx.Err()
}

// flStreams names what a file holds beside its content, with the sizes. The
// mark that a file came from the internet does not count.
func flStreams(path string) (string, error) {
	p, err := flLong(path)
	if err != nil {
		return "", err
	}
	var data struct { // WIN32_FIND_STREAM_DATA
		Size int64
		Name [windows.MAX_PATH + 36]uint16
	}
	h, _, err := flFirstStream.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&data)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		if errors.Is(err, windows.ERROR_HANDLE_EOF) || errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return "", nil // none, or a volume that has none
		}
		return "", err
	}
	defer windows.FindClose(windows.Handle(h))
	var out []string
	for {
		if name := windows.UTF16ToString(data.Name[:]); name != "::$DATA" && name != ":Zone.Identifier:$DATA" {
			var size [8]byte
			binary.LittleEndian.PutUint64(size[:], uint64(data.Size))
			out = append(out, name+" "+hex.EncodeToString(size[:]))
		}
		if ok, _, err := flNextStream.Call(h, uintptr(unsafe.Pointer(&data))); ok == 0 {
			if errors.Is(err, windows.ERROR_HANDLE_EOF) {
				return strings.Join(out, "|"), nil
			}
			return "", err
		}
	}
}

// Across copies, writes to the drive, reads the copy back past the cache,
// compares it byte by byte and gives it its name. Only then the original goes,
// and only when it is still the very file that was copied.
func (w flWindows) Across(ctx context.Context, from, to string, count func(int64)) error {
	was, err := w.copy(ctx, from, to, false, count)
	if err != nil {
		return err
	}
	a, err := flLong(from)
	if err != nil {
		return err
	}
	if err := flRemove(a, was); err != nil {
		if b, e := flLong(to); e == nil { // the original is still there, and complete
			_ = windows.SetFileAttributes(b, windows.FILE_ATTRIBUTE_NORMAL)
			_ = windows.DeleteFile(b)
		}
		return err
	}
	return nil
}

// copy leaves the original where it is and gives what it was when it was read.
// With more, further files follow and Settle makes all of them last.
func (w flWindows) copy(ctx context.Context, from, to string, more bool, count func(int64)) (was windows.ByHandleFileInformation, err error) {
	src, was, err := flOpen(from, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return was, err
	}
	defer windows.CloseHandle(src)
	if w.Exists(to) {
		return was, os.ErrExist
	}
	extra, err := flStreams(from)
	if err != nil {
		return was, err
	}
	if _, can := flVolume(to); extra != "" && can&flNamedData == 0 {
		return was, errors.New("It holds extra data that the new drive cannot keep")
	}
	a, err := flLong(from)
	if err != nil {
		return was, err
	}
	part, err := flLong(to + flPartial)
	if err != nil {
		return was, err
	}
	b, err := flLong(to)
	if err != nil {
		return was, err
	}
	drop := func(p *uint16) {
		_ = windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_NORMAL)
		_ = windows.DeleteFile(p)
	}
	drop(part) // of a program that was ended; the name is this program's own
	id := flCopyID.Add(1)
	flCopies.Store(id, &flCopying{ctx: ctx, count: count})
	ok, _, fault := flCopyFileEx.Call(uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(part)), flCopyProgress, uintptr(id), 0, 1)
	flCopies.Delete(id)
	if ok == 0 {
		drop(part)
		if ctx.Err() != nil {
			return was, ctx.Err()
		}
		if errors.Is(fault, windows.ERROR_DISK_FULL) {
			return was, errors.New("The new drive is full")
		}
		return was, flUse(fault)
	}
	flush, through := windows.FlushFileBuffers, uint32(windows.MOVEFILE_WRITE_THROUGH)
	if more && flCanSettle(to) {
		flush, through = flPass, 0
	}
	if err := flProve(ctx, src, part, to+flPartial, was, flush, count); err != nil {
		drop(part)
		return was, err
	}
	if have, err := flStreams(to + flPartial); err != nil || extra != have {
		drop(part)
		return was, errors.New("Its extra data did not arrive on the new drive")
	}
	if err := windows.MoveFileEx(part, b, through); err != nil {
		drop(part)
		return was, err
	}
	return was, nil
}

// flProve writes a copy out to its drive and compares what the drive holds.
func flProve(ctx context.Context, src windows.Handle, part *uint16, path string, was windows.ByHandleFileInformation, flush func(windows.Handle) error, count func(int64)) error {
	if was.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
		if err := windows.SetFileAttributes(part, was.FileAttributes&^windows.FILE_ATTRIBUTE_READONLY); err != nil {
			return err
		}
	}
	h, err := windows.CreateFile(part, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	err = flush(h)
	if err == nil {
		// The date of the last change stays that of the original.
		err = windows.SetFileTime(h, nil, nil, &was.LastWriteTime)
	}
	windows.CloseHandle(h)
	if err != nil {
		return err
	}
	if was.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
		if err := windows.SetFileAttributes(part, was.FileAttributes); err != nil {
			return err
		}
	}
	dst, now, err := flOpen(path, windows.FILE_FLAG_NO_BUFFERING)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(dst)
	same := flSize(now) == flSize(was)
	if same {
		same, err = flSame(ctx, src, dst, count)
	}
	if err == nil && !same {
		err = errors.New("The copy is not the same as the original. The new drive may be failing")
	}
	return err
}

// flRemove deletes a file only when it is the one seen before, unchanged.
func flRemove(p *uint16, was windows.ByHandleFileInformation) error {
	if was.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
		if err := windows.SetFileAttributes(p, was.FileAttributes&^windows.FILE_ATTRIBUTE_READONLY); err != nil {
			return err
		}
	}
	back := func(err error) error {
		if was.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
			_ = windows.SetFileAttributes(p, was.FileAttributes)
		}
		return err
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return back(flUse(err))
	}
	defer windows.CloseHandle(h)
	var now windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &now); err != nil {
		return back(err)
	}
	if now.FileIndexHigh != was.FileIndexHigh || now.FileIndexLow != was.FileIndexLow || now.LastWriteTime != was.LastWriteTime || flSize(now) != flSize(was) {
		return back(errors.New("It was changed while it was copied"))
	}
	gone := byte(1) // FILE_DISPOSITION_INFO
	if ok, _, err := flSetInfo.Call(uintptr(h), 4, uintptr(unsafe.Pointer(&gone)), 1); ok == 0 {
		return back(err)
	}
	return nil
}

// The engine's part.

func (m *mvWindows) journals() string {
	return filepath.Join(filepath.Dir(m.app.update.logsDir), "Organize")
}

func (m *mvWindows) FilesStatus() flStatus { return m.files.status() }
func (m *mvWindows) FilesStop()            { m.files.stop() }

func (m *mvWindows) FilesLook(ask flAsk) error {
	ctx, err := m.files.begin(flStatus{Looking: true, Do: ask.Do})
	if err != nil {
		return err
	}
	go func() { m.files.finish(ctx, m.files.look(ctx, flWindows{}, ask)) }()
	return nil
}

func (m *mvWindows) FilesRun(p flPlan) error {
	return m.changeFiles(dlFiles(p), dlSteps(p), flStatus{Do: p.Do}, func(ctx context.Context) error {
		return m.files.run(ctx, flWindows{}, p, m.journals(), time.Now())
	})
}

func (m *mvWindows) FilesUndo(journal string) error {
	what := "Undo the last change to files"
	if head, _, err := flReadJournal(journal); err == nil {
		what = "Undo: " + dlFiles(flPlan{Do: *head.Do, Root: head.Root, Dest: head.Dest})
	}
	return m.changeFiles(what, "", flStatus{Undoing: true}, func(ctx context.Context) error {
		return m.files.undo(ctx, flWindows{}, journal)
	})
}

func (m *mvWindows) changeFiles(what, plan string, st flStatus, work func(context.Context) error) error {
	if m.Status().Running || m.ShiftStatus().Running || m.PartStatus().Running {
		return errors.New("Wait until the other work on the drives is finished")
	}
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	ctx, err := m.files.begin(st)
	if err != nil {
		m.app.endCriticalOperation()
		return err
	}
	go mvAwake(func() {
		defer m.app.endCriticalOperation()
		log, end := m.openLog(nil, "%s", what)
		defer end()
		if plan != "" {
			log("%s", plan)
		}
		m.files.finish(ctx, work(ctx))
		failed, ended := dlEnd(m.files.status())
		if failed != "" {
			log("Not done:%s", failed)
		}
		log("%s", ended)
	})
	return nil
}

func (m *mvWindows) FilesLast() (journal string, head flLine, steps int) { return flLast(m.journals()) }
func (m *mvWindows) FilesGuard() flGuard                                 { return flWindows{}.Guard() }
func (m *mvWindows) FilesThere(root, dest string) flThere {
	w := flWindows{}
	there := flThere{Together: w.Together(root, dest), Exists: w.Exists(flJoin(dest, flBase(root)))}
	_, old := flVolume(flParent(root))
	drive, can := flVolume(dest)
	there.NoLinks, there.NoRights = old&flReparse == 0, can&windows.FILE_PERSISTENT_ACLS == 0
	there.Plain = can&flReparse == 0
	there.Loose = flUnplugged(drive)
	if l, err := w.ReadLink(root); l != nil {
		there.Link = l
	} else if err != nil && w.Exists(root) {
		there.Link = &flLink{To: "another drive"}
	}
	return there
}

// PickFolder asks for a folder, "" when nothing was chosen.
func (m *mvWindows) PickFolder(title, at string) (string, error) {
	path, ok, err := chooseFolderAt(title, at)
	if err != nil || !ok {
		return "", err
	}
	return path, nil
}
