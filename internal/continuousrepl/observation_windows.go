package continuousrepl

import (
	"context"
	"sync"

	"golang.org/x/sys/windows"
)

// Windows may retain these pointers until completion. Keep the operation
// on the heap and drain it before closing the event or recycling its storage.
type directoryRead struct {
	op   windows.Overlapped
	n    uint32
	data [4096]byte
}

var directoryReads = sync.Pool{New: func() any { return new(directoryRead) }}

// CaptureFixtureWrite watches one private temporary directory containing
// live.bin. The cooperative writer must flush and close before returning.
// It must wait for admission and never call back into b. The caller supplies
// a deadline. This experiment has no background service or volume listener.
func (b *BufferedSource) CaptureFixtureWrite(ctx context.Context, dir string, after Position, w FixtureWrite, write func() error) (Position, error) {
	if err := ctx.Err(); err != nil {
		return Position{}, err
	}
	if _, ok := ctx.Deadline(); !ok || write == nil {
		return Position{}, ErrPayload
	}
	return b.observeWrite(dir, after, w, func() error {
		name, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return err
		}
		h, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		event, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(event)
		read := directoryReads.Get().(*directoryRead)
		defer directoryReads.Put(read)
		read.op = windows.Overlapped{HEvent: event}
		read.n = 0
		const mask = windows.FILE_NOTIFY_CHANGE_LAST_WRITE | windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_FILE_NAME
		err = windows.ReadDirectoryChanges(h, &read.data[0], uint32(len(read.data)), false, mask, nil, &read.op, 0)
		if err != nil && err != windows.ERROR_IO_PENDING {
			return err
		}
		pending := true
		defer func() {
			if pending {
				_ = windows.CancelIoEx(h, &read.op)
				_ = windows.GetOverlappedResult(h, &read.op, &read.n, true)
			}
		}()
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = write(); err != nil {
			return err
		}
		for {
			if err = ctx.Err(); err != nil {
				return err
			}
			state, err := windows.WaitForSingleObject(event, 50)
			if err != nil {
				return err
			}
			if state == windows.WAIT_OBJECT_0 {
				break
			}
		}
		err = windows.GetOverlappedResult(h, &read.op, &read.n, true)
		pending = false
		if err != nil {
			return err
		}
		if read.n > uint32(len(read.data)) {
			return ErrReconcile
		}
		return verifyNotice(read.data[:read.n])
	})
}
