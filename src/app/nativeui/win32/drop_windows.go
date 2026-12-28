//go:build windows

package win32

import (
	"syscall"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

const wmDropFiles = 0x0233

var (
	dropShell        = systemDLL("shell32.dll")
	pDragAcceptFiles = dropShell.NewProc("DragAcceptFiles")
	pDragQueryFile   = dropShell.NewProc("DragQueryFileW")
	pDragQueryPoint  = dropShell.NewProc("DragQueryPoint")
	pDragFinish      = dropShell.NewProc("DragFinish")
)

// A native window receives local Explorer file paths, not source clipboard
// text or URLs. Do not widen the message filter across Windows integrity levels.
func (w *Window) receiveFiles(h uintptr) {
	if h == 0 {
		return
	}
	defer call(pDragFinish, h)
	var pt point
	if call(pDragQueryPoint, h, uintptr(unsafe.Pointer(&pt))) == 0 {
		return
	}
	files := hdropFiles(h)
	if len(files) > 0 {
		w.UI.Dispatch(&nativeui.Event{Kind: nativeui.FileDrop, Pos: nativeui.Point{X: float64(pt.X) / w.scale, Y: float64(pt.Y) / w.scale}, Files: files})
	}
}

// hdropFiles reads bounded paths but leaves ownership to the caller: legacy
// messages call DragFinish; OLE media are released with ReleaseStgMedium.
func hdropFiles(h uintptr) []string {
	if h == 0 {
		return nil
	}
	count := call(pDragQueryFile, h, uintptr(0xffffffff), 0, 0)
	if count == 0 || count > 128 {
		return nil
	}
	files := make([]string, 0, count)
	for i := uintptr(0); i < count; i++ {
		n := call(pDragQueryFile, h, i, 0, 0)
		if n == 0 || n > 4096 {
			return nil
		}
		buf := make([]uint16, n+1)
		if call(pDragQueryFile, h, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))) != n {
			return nil
		}
		files = append(files, syscall.UTF16ToString(buf))
	}
	return files
}
