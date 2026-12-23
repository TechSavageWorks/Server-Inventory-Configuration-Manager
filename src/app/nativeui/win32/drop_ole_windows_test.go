//go:build windows

package win32

import (
	"runtime"
	"syscall"
	"testing"
)

type offerFixture struct {
	vtable         *[12]uintptr
	queries, reads int
	valid          bool
}

func queryOfferFixture(p, f uintptr) uintptr {
	d := (*offerFixture)(ptrOf(p))
	d.queries++
	d.valid = *(*dropFormat)(ptrOf(f)) == hdropFormat()
	if d.valid {
		return 0
	}
	return 0x80040064 // DV_E_FORMATETC
}
func readOfferFixture(p, _, _ uintptr) uintptr {
	(*offerFixture)(ptrOf(p)).reads++
	return 0x80040064
}

func TestOLEDragHoverQueriesOnlyHDropAndNeverReadsSource(t *testing.T) {
	var vtable [12]uintptr
	vtable[3], vtable[5] = syscall.NewCallback(readOfferFixture), syscall.NewCallback(queryOfferFixture)
	f := &offerFixture{vtable: &vtable}
	d := &oleFileTarget{}
	effect := uint32(2) // move-only offer
	dropEnter(ptr(d), ptr(f), 0, 0, ptr(&effect))
	if effect != 0 || f.queries != 0 || f.reads != 0 {
		t.Fatal("move-only source must not be queried or offered")
	}
	effect = 3 // copy and move
	dropEnter(ptr(d), ptr(f), 0, 0, ptr(&effect))
	if !d.offered || d.permitted != dropCopy || !f.valid || f.queries != 1 || f.reads != 0 {
		t.Fatal("hover must only query the CF_HDROP HGLOBAL format")
	}
	dropOver(ptr(d), 0, 0, ptr(&effect))
	dropLeave(ptr(d))
	if d.offered || f.queries != 1 || f.reads != 0 {
		t.Fatal("hover movement or leave accessed the data object")
	}
	runtime.KeepAlive(f)
}
