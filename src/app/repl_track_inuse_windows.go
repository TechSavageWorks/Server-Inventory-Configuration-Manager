package main

// Which files are in use (rule 434). When the change journal does not go back
// to the last start of Windows, nothing tells which files have been open since
// before its oldest record, and a change in one of them leaves no new record
// (rule 416). NTFS answers for each file: it grants a filter oplock only while
// nobody else has the file open, and a read oplock only while nobody has it
// mapped for writing. Both are given back at once. The files are opened for
// their attributes only, which neither reads their content nor stops another
// program from opening them.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	replFsctlRequestFilterOplock = 0x0009005C
	replFsctlRequestOplock       = 0x00090240
	// replInUseLimit is how long a round may ask; after that it reads the
	// volume whole each time, as before.
	replInUseLimit   = 10 * time.Minute
	replInUseWorkers = 4
)

// replUseAsker asks for one file at a time.
type replUseAsker struct {
	hint  windows.Handle // the volume's root folder
	event windows.Handle
}

func newReplUseAsker(root string) (*replUseAsker, error) {
	hint, err := replOpenAttributes(root)
	if err != nil {
		return nil, err
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(hint)
		return nil, err
	}
	return &replUseAsker{hint: hint, event: event}, nil
}

func (a *replUseAsker) Close() {
	windows.CloseHandle(a.event)
	windows.CloseHandle(a.hint)
}

const replOplockOpenFlags = windows.FILE_FLAG_BACKUP_SEMANTICS | windows.FILE_FLAG_OVERLAPPED | windows.FILE_FLAG_OPEN_REPARSE_POINT

// ask says whether anyone has a file or one of its named streams open, or
// mapped for writing. A file that is gone is not in use; answered is false
// when Windows would not say, which counts as in use.
func (a *replUseAsker) ask(id uint64) (used, answered bool) {
	handle, err := replOpenByIDWith(a.hint, id, replOplockOpenFlags)
	if err != nil {
		if replFileIsGone(err) {
			return false, true
		}
		return true, false
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return true, false
	}
	// A folder counts only through its named streams: its list is compared
	// every round (rule 419).
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		if used, answered := a.stream(handle); used {
			return true, answered
		}
	}
	streams, err := replStreamNames(handle)
	if err != nil {
		return true, false
	}
	if len(streams) == 0 {
		return false, true
	}
	path, err := replFinalPath(handle)
	if err != nil {
		return true, false
	}
	for _, name := range streams {
		text, err := windows.UTF16PtrFromString(path + name)
		if err != nil {
			return true, false
		}
		stream, err := windows.CreateFile(text, 0x80, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, replOplockOpenFlags, 0)
		if err != nil {
			if replFileIsGone(err) {
				continue
			}
			return true, false
		}
		used, answered := a.stream(stream)
		windows.CloseHandle(stream)
		if used {
			return true, answered
		}
	}
	return false, true
}

func replFileIsGone(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}

func (a *replUseAsker) stream(handle windows.Handle) (used, answered bool) {
	if granted, err := a.oplock(handle, replFsctlRequestFilterOplock, nil, nil); !granted {
		return true, errors.Is(err, windows.ERROR_OPLOCK_NOT_GRANTED)
	}
	// REQUEST_OPLOCK_INPUT_BUFFER: version 1, its length, read caching,
	// a new request.
	in, out := make([]byte, 12), make([]byte, 28)
	binary.LittleEndian.PutUint16(in, 1)
	binary.LittleEndian.PutUint16(in[2:], uint16(len(in)))
	binary.LittleEndian.PutUint32(in[4:], 1)
	binary.LittleEndian.PutUint32(in[8:], 1)
	if granted, err := a.oplock(handle, replFsctlRequestOplock, in, out); !granted {
		return true, errors.Is(err, windows.ERROR_OPLOCK_NOT_GRANTED)
	}
	return false, true
}

// oplock asks for one and gives it back: a granted one stays pending until it
// is canceled.
func (a *replUseAsker) oplock(handle windows.Handle, code uint32, in, out []byte) (bool, error) {
	overlapped := &windows.Overlapped{HEvent: a.event}
	var inAt, outAt *byte
	if len(in) > 0 {
		inAt, outAt = &in[0], &out[0]
	}
	var returned uint32
	err := windows.DeviceIoControl(handle, code, inAt, uint32(len(in)), outAt, uint32(len(out)), &returned, overlapped)
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return err == nil, err
	}
	windows.CancelIoEx(handle, overlapped)
	// Windows writes to overlapped and out until the request has ended.
	windows.GetOverlappedResult(handle, overlapped, &returned, true)
	return true, nil
}

// replFilesInUse asks for many files of a volume, root being its root folder.
// It returns those in use and how many of them Windows would not say.
func replFilesInUse(ctx context.Context, root string, files []replMFTFile) ([]replMFTFile, int, error) {
	vsEnableBackupRestorePrivileges()
	ctx, cancel := context.WithTimeout(ctx, replInUseLimit)
	defer cancel()
	var (
		next   int64
		lock   sync.Mutex
		wait   sync.WaitGroup
		used   []replMFTFile
		silent int
		failed error
	)
	fail := func(err error) {
		lock.Lock()
		if failed == nil {
			failed = err
		}
		lock.Unlock()
		cancel()
	}
	for i := 0; i < replInUseWorkers; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			asker, err := newReplUseAsker(root)
			if err != nil {
				fail(err)
				return
			}
			defer asker.Close()
			for {
				at := atomic.AddInt64(&next, 1) - 1
				if at >= int64(len(files)) {
					return
				}
				if ctx.Err() != nil {
					fail(fmt.Errorf("stopped after %d of %d files: %w", at, len(files), ctx.Err()))
					return
				}
				inUse, answered := asker.ask(files[at].File)
				if !inUse {
					continue
				}
				lock.Lock()
				used = append(used, files[at])
				if !answered {
					silent++
				}
				many := len(used) > replTrackMaxFiles
				lock.Unlock()
				if many {
					fail(fmt.Errorf("more than %d files are in use", replTrackMaxFiles))
					return
				}
			}
		}()
	}
	wait.Wait()
	if failed != nil {
		return nil, 0, failed
	}
	return used, silent, nil
}

// replIdleFiles lists, for each volume, the files on the last round's list
// that nobody has open any more. A file that was only read has no record of
// its close. It must be asked between the journal position and the shadow
// copy: whatever changes such a file later opens it anew, and the journal
// says so.
func replIdleFiles(ctx context.Context, trackDir, job string, marks map[string]replMark) map[string][]uint64 {
	idle := map[string][]uint64{}
	if trackDir == "" {
		return idle
	}
	store, err := newReplTrackStore(trackDir, job)
	if err != nil {
		return idle
	}
	tracks := store.Load().Volumes
	for name := range marks {
		open := tracks[replVolumeKey(name)].Open
		if len(open) == 0 {
			continue
		}
		vsEnableBackupRestorePrivileges()
		asker, err := newReplUseAsker(strings.TrimSuffix(name, `\`) + `\`)
		if err != nil {
			continue
		}
		for _, file := range open {
			if ctx.Err() != nil {
				break
			}
			if used, _ := asker.ask(file[0]); !used {
				idle[name] = append(idle[name], file[0])
			}
		}
		asker.Close()
	}
	return idle
}

func replOpenByIDWith(hint windows.Handle, id uint64, flags uint32) (windows.Handle, error) {
	descriptor := make([]byte, 24)
	binary.LittleEndian.PutUint32(descriptor, 24)
	binary.LittleEndian.PutUint64(descriptor[8:], id)
	handle, _, err := replProcOpenFileID.Call(uintptr(hint), uintptr(unsafe.Pointer(&descriptor[0])), 0x80 /* FILE_READ_ATTRIBUTES */, uintptr(windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE), 0, uintptr(flags))
	if windows.Handle(handle) == windows.InvalidHandle {
		return 0, err
	}
	return windows.Handle(handle), nil
}
