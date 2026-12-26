//go:build windows && amd64 && simm_repl_lab && simm_volume_lab

package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Small subset of esent.h for the disposable amd64 worker. Recovery
// uses the Windows engine and a dedicated instance for one database.
const (
	indexSystemPath         = 0
	indexTempPath           = 1
	indexLogPath            = 2
	indexRecovery           = 34
	indexNoInformationEvent = 50
)

type indexProc struct {
	*windows.LazyProc
	t *testing.T
}

func (p indexProc) ok(status uintptr, _ uintptr, _ error) {
	p.t.Helper()
	if int32(status) != 0 {
		p.t.Fatalf("%s returned JET status %d", p.Name, int32(status))
	}
}

// esent.h, JET_COLUMNDEF. All calls below are synchronous. Pointer
// conversions are in the argument list of windows.LazyProc.Call.
type indexColumn struct {
	size, id, kind                       uint32
	country, language, codepage, collate uint16
	max, flags                           uint32
}

type eventIndex struct {
	t                        *testing.T
	dll                      *windows.LazyDLL
	instance, session, table uintptr
	db, column               uint32
	path                     *uint16
}

func (x *eventIndex) proc(name string) indexProc {
	p := x.dll.NewProc(name)
	trialOK(x.t, p.Find())
	return indexProc{p, x.t}
}

type indexPaths struct {
	db, logs, tmp string
	redirect      bool
}

func openEventIndex(t *testing.T, dir string, create bool) *eventIndex {
	t.Helper()
	return openIndexPaths(t, indexPaths{db: dir, logs: dir, tmp: dir}, create)
}

// A split index has a private database path and separate ESE log path.
// On recovery the database name recorded in the source log must resolve
// only inside the empty private recovery directory on the receiver.
func openIndexPaths(t *testing.T, places indexPaths, create bool) *eventIndex {
	t.Helper()
	wide := func(s string) *uint16 {
		w, err := windows.UTF16PtrFromString(s)
		trialOK(t, err)
		return w
	}
	x := &eventIndex{t: t, dll: windows.NewLazySystemDLL("esent.dll"), path: wide(filepath.Join(places.db, "events.edb"))}
	p := x.proc("JetCreateInstanceW")
	p.ok(p.Call(uintptr(unsafe.Pointer(&x.instance)), uintptr(unsafe.Pointer(wide("SIMM909Index")))))
	// Per-instance paths only. No service or shared ESE instance is used.
	p = x.proc("JetSetSystemParameterW")
	setDir := func(n uintptr, dir string) {
		p.ok(p.Call(uintptr(unsafe.Pointer(&x.instance)), 0, n, 0, uintptr(unsafe.Pointer(wide(dir+"\\")))))
	}
	setDir(indexSystemPath, places.logs)
	setDir(indexTempPath, places.tmp)
	setDir(indexLogPath, places.logs)
	if places.logs != places.db {
		p.ok(p.Call(uintptr(unsafe.Pointer(&x.instance)), 0, 11, 512, 0)) // JET_paramLogFileSize, KiB
	}
	if places.redirect {
		if create || places.db == places.logs {
			t.Fatal("unexpected redirect")
		}
		setDir(113, places.db) // JET_paramAlternateDatabaseRecoveryPath
	}
	p.ok(p.Call(uintptr(unsafe.Pointer(&x.instance)), 0, indexRecovery, 0, uintptr(unsafe.Pointer(wide("On")))))
	p.ok(p.Call(uintptr(unsafe.Pointer(&x.instance)), 0, indexNoInformationEvent, 1, 0))
	// JetInit performs recovery using the previous child's log files.
	p = x.proc("JetInit")
	p.ok(p.Call(uintptr(unsafe.Pointer(&x.instance))))
	p = x.proc("JetBeginSessionW")
	p.ok(p.Call(x.instance, uintptr(unsafe.Pointer(&x.session)), 0, 0))
	table, value := wide("Events"), wide("Payload")
	column := indexColumn{kind: 9, max: indexSlot, flags: 4} // Binary, not null.
	column.size = uint32(unsafe.Sizeof(column))
	if column.size != 28 {
		t.Fatal("unexpected ESE column layout")
	}
	if create {
		p = x.proc("JetCreateDatabaseW")
		p.ok(p.Call(x.session, uintptr(unsafe.Pointer(x.path)), 0, uintptr(unsafe.Pointer(&x.db)), 0))
		p = x.proc("JetCreateTableW")
		p.ok(p.Call(x.session, uintptr(x.db), uintptr(unsafe.Pointer(table)), 1, 80, uintptr(unsafe.Pointer(&x.table))))
		p = x.proc("JetAddColumnW")
		p.ok(p.Call(x.session, x.table, uintptr(unsafe.Pointer(value)), uintptr(unsafe.Pointer(&column)), 0, 0, uintptr(unsafe.Pointer(&x.column))))
	} else {
		p = x.proc("JetAttachDatabaseW")
		p.ok(p.Call(x.session, uintptr(unsafe.Pointer(x.path)), 0))
		p = x.proc("JetOpenDatabaseW")
		p.ok(p.Call(x.session, uintptr(unsafe.Pointer(x.path)), 0, uintptr(unsafe.Pointer(&x.db)), 0))
		p = x.proc("JetOpenTableW")
		p.ok(p.Call(x.session, uintptr(x.db), uintptr(unsafe.Pointer(table)), 0, 0, 0, uintptr(unsafe.Pointer(&x.table))))
		p = x.proc("JetGetTableColumnInfoW")
		p.ok(p.Call(x.session, x.table, uintptr(unsafe.Pointer(value)), uintptr(unsafe.Pointer(&column)), uintptr(column.size), 0))
		if column.kind != 9 || column.max != indexSlot || column.flags&4 == 0 {
			t.Fatal("unexpected ESE event column")
		}
		x.column = column.id
	}
	if x.column == 0 {
		t.Fatal("missing ESE column")
	}
	return x
}

// The x64 esent.h JET_DBINFOMISC is 216 bytes. Its 32-bit dbstate
// starts at byte 36. Inspect a private file before recovery and after
// the last clean detach. A dirty header alone does not prove recoverability.
func checkIndexShutdown(t *testing.T, dir string, dirty bool) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, "events.edb"))
	trialOK(t, err)
	var info [54]uint32
	x := eventIndex{t: t, dll: windows.NewLazySystemDLL("esent.dll")}
	p := x.proc("JetGetDatabaseFileInfoW")
	p.ok(p.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&info[0])), unsafe.Sizeof(info), 14)) // JET_DbInfoMisc
	expected := uint32(3)                                                                                   // JET_dbstateCleanShutdown
	if dirty {
		expected = 2
	} // JET_dbstateDirtyShutdown
	if info[9] != expected {
		t.Fatalf("unexpected ESE shutdown state %d, expected %d", info[9], expected)
	}
}

func (x *eventIndex) commit() {
	p := x.proc("JetCommitTransaction")
	p.ok(p.Call(x.session, 0))
}

func (x *eventIndex) close() {
	p := x.proc("JetCloseTable")
	p.ok(p.Call(x.session, x.table))
	p = x.proc("JetCloseDatabase")
	p.ok(p.Call(x.session, uintptr(x.db), 0))
	p = x.proc("JetDetachDatabaseW")
	p.ok(p.Call(x.session, uintptr(unsafe.Pointer(x.path))))
	p = x.proc("JetEndSession")
	p.ok(p.Call(x.session, 0))
	p = x.proc("JetTerm")
	p.ok(p.Call(x.instance))
}

func (x *eventIndex) insert(batch [][]byte) {
	p := x.proc("JetBeginTransaction")
	p.ok(p.Call(x.session))
	for _, row := range batch {
		if len(row) == 0 || len(row) > indexSlot {
			x.t.Fatal("bad event length")
		}
		p = x.proc("JetPrepareUpdate")
		p.ok(p.Call(x.session, x.table, 0)) // JET_prepInsert
		p = x.proc("JetSetColumn")
		p.ok(p.Call(x.session, x.table, uintptr(x.column), uintptr(unsafe.Pointer(&row[0])), uintptr(len(row)), 0, 0))
		p = x.proc("JetUpdate")
		p.ok(p.Call(x.session, x.table, 0, 0, 0))
	}
}

// Check every byte and reject a duplicate even if the total row count is
// correct. The table does not promise a particular scan order.
func (x *eventIndex) matches(rows [][]byte) bool {
	move, read := x.proc("JetMove"), x.proc("JetRetrieveColumn")
	seen := make(map[int]bool)
	for step := uintptr(0x80000000); ; step = 1 { // MoveFirst, MoveNext
		status, _, _ := move.Call(x.session, x.table, step, 0)
		if int32(status) == -1603 { // JET_errNoCurrentRecord
			return len(seen) == len(rows)
		}
		move.ok(status, 0, nil)
		var data [indexSlot]byte
		var size uint32
		read.ok(read.Call(x.session, x.table, uintptr(x.column), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&size)), 0, 0))
		var ev catalogEvent
		if size > indexSlot || json.Unmarshal(data[:size], &ev) != nil || ev.Seq < 1 || ev.Seq > len(rows) || seen[ev.Seq] || !bytes.Equal(data[:size], rows[ev.Seq-1]) {
			return false
		}
		seen[ev.Seq] = true
	}
}
