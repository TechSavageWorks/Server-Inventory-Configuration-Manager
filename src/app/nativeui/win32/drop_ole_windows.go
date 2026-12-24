//go:build windows

package win32

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

var (
	dropOle            = systemDLL("ole32.dll")
	pDropOleInit       = dropOle.NewProc("OleInitialize")
	pDropOleUninit     = dropOle.NewProc("OleUninitialize")
	pRegisterDrop      = dropOle.NewProc("RegisterDragDrop")
	pRevokeDrop        = dropOle.NewProc("RevokeDragDrop")
	pReleaseDropMedium = dropOle.NewProc("ReleaseStgMedium")
	dropUnknownIID     = syscall.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	dropTargetIID      = syscall.GUID{Data1: 0x122, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	dropVtable         = [7]uintptr{
		syscall.NewCallback(dropQueryInterface), syscall.NewCallback(dropAddRef),
		syscall.NewCallback(dropRelease), syscall.NewCallback(dropEnter),
		syscall.NewCallback(dropOver), syscall.NewCallback(dropLeave), syscall.NewCallback(dropCommit),
	}
)

const (
	dropCopy        uint32  = 1
	dropHDROP       uint16  = 15
	dropHGlobal     uint32  = 1
	dropOK          uintptr = 0
	dropNoInterface uintptr = 0x80004002
	dropBadPointer  uintptr = 0x80004003
)

type dropFormat struct {
	format uint16
	device uintptr
	aspect uint32
	index  int32
	medium uint32
}

func hdropFormat() dropFormat {
	return dropFormat{format: dropHDROP, aspect: 1, index: -1, medium: dropHGlobal}
}

type dropMedium struct {
	kind            uint32
	handle, release uintptr
}

type oleFileTarget struct {
	vtable    *[7]uintptr // COM interface header; anchored by Window until revocation.
	refs      atomic.Int32
	win       *Window
	offered   bool
	permitted uint32
}

func dropCast(p uintptr) *oleFileTarget { return (*oleFileTarget)(ptrOf(p)) }

func dropQueryInterface(p, iid, out uintptr) uintptr {
	if out == 0 || iid == 0 {
		return dropBadPointer
	}
	o := (*uintptr)(ptrOf(out))
	*o = 0
	id := *(*syscall.GUID)(ptrOf(iid))
	if id != dropUnknownIID && id != dropTargetIID {
		return dropNoInterface
	}
	*o = p
	dropAddRef(p)
	return dropOK
}

func dropAddRef(p uintptr) uintptr  { return uintptr(dropCast(p).refs.Add(1)) }
func dropRelease(p uintptr) uintptr { return uintptr(dropCast(p).refs.Add(-1)) }

func hdropOffered(data uintptr) bool {
	if data == 0 {
		return false
	}
	vtbl := *(*uintptr)(ptrOf(data))
	if vtbl == 0 {
		return false
	}
	method := (*[12]uintptr)(ptrOf(vtbl))[5] // IDataObject::QueryGetData
	f := hdropFormat()
	hr, _, _ := syscall.SyscallN(method, data, uintptr(unsafe.Pointer(&f)))
	return hr == dropOK
}

func readHDrop(data uintptr) []string {
	if data == 0 {
		return nil
	}
	vtbl := *(*uintptr)(ptrOf(data))
	if vtbl == 0 {
		return nil
	}
	method := (*[12]uintptr)(ptrOf(vtbl))[3] // IDataObject::GetData
	f, m := hdropFormat(), dropMedium{}
	hr, _, _ := syscall.SyscallN(method, data, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&m)))
	if hr != dropOK {
		return nil
	}
	defer call(pReleaseDropMedium, uintptr(unsafe.Pointer(&m)))
	if m.kind != dropHGlobal || m.handle == 0 {
		return nil
	}
	return hdropFiles(m.handle)
}

// On the supported 64-bit Windows ABI, the two 32-bit POINTL members
// arrive packed in one argument. The unsupported 32-bit host keeps WM_DROPFILES.
func (d *oleFileTarget) point(p uintptr) (nativeui.Point, bool) {
	if d.win == nil || d.win.hwnd == 0 {
		return nativeui.Point{}, false
	}
	xy := point{X: int32(p), Y: int32(p >> 32)}
	if call(pScreenToClient, d.win.hwnd, uintptr(unsafe.Pointer(&xy))) == 0 {
		return nativeui.Point{}, false
	}
	return nativeui.Point{X: float64(xy.X) / d.win.scale, Y: float64(xy.Y) / d.win.scale}, true
}

func dropEnter(p, data, _, screen, effect uintptr) uintptr {
	if effect == 0 {
		return dropBadPointer
	}
	d := dropCast(p)
	result := (*uint32)(ptrOf(effect))
	d.permitted = *result & dropCopy
	// Query the format only. Even a delayed source is not opened or read
	// during hover, and we never retain the external IDataObject.
	d.offered = d.permitted != 0 && hdropOffered(data)
	return dropOver(p, 0, screen, effect)
}

func dropOver(p, _, screen, effect uintptr) uintptr {
	if effect == 0 {
		return dropBadPointer
	}
	d := dropCast(p)
	result := (*uint32)(ptrOf(effect))
	allowed := *result & d.permitted & dropCopy
	*result = 0
	if d.win == nil {
		return dropOK
	}
	at, ok := d.point(screen)
	if ok && allowed != 0 && d.offered && d.win.UI.PreviewFileDrop(at) {
		*result = dropCopy
	} else {
		d.win.UI.ClearFileDropPreview()
	}
	return dropOK
}

func dropLeave(p uintptr) uintptr {
	d := dropCast(p)
	d.offered, d.permitted = false, 0
	if d.win != nil {
		d.win.UI.ClearFileDropPreview()
	}
	return dropOK
}

func dropCommit(p, data, _, screen, effect uintptr) uintptr {
	if effect == 0 {
		return dropBadPointer
	}
	d := dropCast(p)
	result := (*uint32)(ptrOf(effect))
	allowed := *result & d.permitted & dropCopy
	*result = 0
	defer dropLeave(p)
	if d.win == nil {
		return dropOK
	}
	at, ok := d.point(screen)
	if !ok || !d.offered || allowed == 0 || !d.win.UI.PreviewFileDrop(at) {
		return dropOK
	}
	files := readHDrop(data)
	// GetData can pump messages. Re-hit-test the visible widget and its
	// availability once Windows has delivered the selection.
	if d.win != nil && d.win.UI.CommitFileDrop(at, files) {
		*result = dropCopy
	}
	return dropOK
}

// enableOLEDrop is called on Run's locked Win32/OLE STA. Legacy registration
// stays the fallback without relaxing integrity boundaries or offering both.
func (w *Window) enableOLEDrop() bool {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return false
	}
	if hr := int32(call(pDropOleInit, 0)); hr < 0 {
		return false
	}
	w.dropApartment = true
	t := &oleFileTarget{vtable: &dropVtable, win: w}
	t.refs.Store(1)
	if hr := call(pRegisterDrop, w.hwnd, uintptr(unsafe.Pointer(t))); hr != dropOK {
		runtime.KeepAlive(t)
		call(pDropOleUninit)
		w.dropApartment = false
		return false
	}
	w.dropTarget = t
	w.dropRegistered = true
	return true
}

func (w *Window) revokeOLEDrop() {
	if !w.dropRegistered {
		return
	}
	t := w.dropTarget
	w.UI.ClearFileDropPreview()
	t.win = nil
	call(pRevokeDrop, w.hwnd)
	w.dropRegistered = false
	runtime.KeepAlive(t)
}
