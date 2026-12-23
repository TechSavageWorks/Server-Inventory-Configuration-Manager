//go:build windows

package win32

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"unsafe"

	"serverinventory/src/app/nativeui"
)

type shellDropProbe struct {
	nativeui.Node
	drops []nativeui.Event
}

func (p *shellDropProbe) Measure(_ *nativeui.Ctx, avail nativeui.Size) nativeui.Size { return avail }
func (p *shellDropProbe) Layout(_ *nativeui.Ctx, r nativeui.Rect)                    { p.Bounds = r }
func (p *shellDropProbe) Paint(_ *nativeui.Ctx, _ nativeui.Canvas)                   {}
func (p *shellDropProbe) Event(_ *nativeui.Ctx, e *nativeui.Event) bool {
	if e.Kind != nativeui.FileDrop {
		return false
	}
	p.drops = append(p.drops, *e)
	return true
}

// sendShellDrop sends an Explorer-format DROPFILES handle through the test
// window's actual WM_DROPFILES handler. DragFinish in the receiver owns h.
func sendShellDrop(w *Window, x, y int32, nonclient bool, paths []string) error {
	buf := make([]byte, 20)
	binary.LittleEndian.PutUint32(buf, uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[4:], uint32(x))
	binary.LittleEndian.PutUint32(buf[8:], uint32(y))
	if nonclient {
		binary.LittleEndian.PutUint32(buf[12:], 1)
	}
	binary.LittleEndian.PutUint32(buf[16:], 1) // UTF-16
	for _, path := range paths {
		chars, err := syscall.UTF16FromString(path)
		if err != nil {
			return err
		}
		for _, c := range chars {
			buf = binary.LittleEndian.AppendUint16(buf, c)
		}
	}
	buf = binary.LittleEndian.AppendUint16(buf, 0)
	h := call(pGlobalAlloc, gmemMoveable, uintptr(len(buf)))
	if h == 0 {
		return syscall.ENOMEM
	}
	addr := call(pGlobalLock, h)
	if addr == 0 {
		call(pGlobalFree, h)
		return syscall.EINVAL
	}
	copy(unsafe.Slice((*byte)(ptrOf(addr)), len(buf)), buf)
	call(pGlobalUnlock, h)
	call(user32.NewProc("SendMessageW"), w.HWND(), wmDropFiles, h, 0)
	return nil
}

func TestWindowReceivesExplorerFormatFileDrop(t *testing.T) {
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "境界 one.bin"), filepath.Join(dir, "two.txt"), dir}
	data := [][]byte{{0, 1, 127, 128, 255}, []byte("second file\n")}
	for i, b := range data {
		if err := os.WriteFile(paths[i], b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := &shellDropProbe{}
	err := Run(Options{Title: "Native file drop test", Width: 400, Height: 280, Ready: func(w *Window) {
		defer w.Close()
		w.SetZoom(1.25)
		w.UI.Layout()
		const x, y int32 = 48, 61
		if err := sendShellDrop(w, x, y, true, paths); err != nil {
			t.Error(err)
			return
		}
		if len(p.drops) != 0 {
			t.Error("nonclient drop unexpectedly reached the widget")
		}
		if err := sendShellDrop(w, x, y, false, paths); err != nil {
			t.Error(err)
			return
		}
		if len(p.drops) != 1 {
			t.Errorf("got %d widget drops, want one", len(p.drops))
			return
		}
		e := p.drops[0]
		if !reflect.DeepEqual(e.Files, paths) {
			t.Errorf("drop paths = %q, want %q", e.Files, paths)
			return
		}
		if math.Abs(e.Pos.X-float64(x)/w.Scale()) > 0.01 || math.Abs(e.Pos.Y-float64(y)/w.Scale()) > 0.01 {
			t.Errorf("wrong drop coordinates: %+v at scale %g", e.Pos, w.Scale())
		}
		for i, want := range data {
			got, err := os.ReadFile(e.Files[i])
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("read fixture %d: bytes %v, error %v", i, got, err)
			}
		}
	}}, nativeui.ThemeNamed("dark"), p)
	if err != nil {
		t.Fatal(err)
	}
}
