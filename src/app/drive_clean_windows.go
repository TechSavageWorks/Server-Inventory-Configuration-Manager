//go:build drivetoolkit

package main

// Cleans up with Windows' own Disk Cleanup handlers (rule 443), the parts
// cleanmgr.exe uses, so Windows decides which files are safe to remove.

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	spCachesKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\VolumeCaches`
	spInProcess = 1    // CLSCTX_INPROC_SERVER
	spAgreed    = 0x80 // EVCF_USERCONSENTOBTAINED
	spAbort     = 0x80004004
	spNoFace    = 0x80004002
)

var (
	spOle            = windows.NewLazySystemDLL("ole32.dll")
	spCreateInstance = spOle.NewProc("CoCreateInstance")
	spCacheIID       = windows.GUID{Data1: 0x8FCE5227, Data2: 0x04DA, Data3: 0x11d1, Data4: [8]byte{0xA0, 0x04, 0x00, 0x80, 0x5F, 0x8A, 0xBE, 0x06}}
	spCache2IID      = windows.GUID{Data1: 0x02b7e3ba, Data2: 0x4db3, Data3: 0x11d2, Data4: [8]byte{0xb2, 0xd9, 0x00, 0xc0, 0x4f, 0x8e, 0xec, 0x8c}}
	spCallbackIID    = windows.GUID{Data1: 0x6E793361, Data2: 0x73C6, Data3: 0x11D0, Data4: [8]byte{0x84, 0x69, 0x00, 0xAA, 0x00, 0x44, 0x29, 0x01}}
	spUnknownIID     = windows.GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	spCallbackTable  = [5]uintptr{
		syscall.NewCallback(func(this, iid, out uintptr) uintptr { // QueryInterface
			id := *(*windows.GUID)(spPtr(iid))
			if id != spUnknownIID && id != spCallbackIID {
				*(*uintptr)(spPtr(out)) = 0
				return spNoFace
			}
			*(*uintptr)(spPtr(out)) = this
			return 0
		}),
		syscall.NewCallback(func(uintptr) uintptr { return 2 }), // AddRef: Go keeps the object
		syscall.NewCallback(func(uintptr) uintptr { return 1 }), // Release
		syscall.NewCallback(func(this, _, _, _ uintptr) uintptr { return spGoOn(this) }),
		syscall.NewCallback(func(this, _, _, _, _ uintptr) uintptr { return spGoOn(this) }),
	}
	// spKeep holds the call that runs now, so its memory stays where Windows
	// writes to it. Handlers run one at a time.
	spKeep *spCall
)

// spPtr is a pointer Windows passed as a number.
func spPtr(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// spCall is the IEmptyVolumeCacheCallBack object and the room for answers.
type spCall struct {
	table   *[5]uintptr
	stop    *atomic.Bool
	object  uintptr
	better  uintptr
	texts   [3]uintptr
	flags   uint32
	used    uint64
	volume  *uint16
	name    *uint16
	class   windows.GUID
	wantIID [2]windows.GUID
}

func spGoOn(this uintptr) uintptr {
	if (*spCall)(spPtr(this)).stop.Load() {
		return spAbort
	}
	return 0
}

func spMethod(object uintptr, n int, args ...uintptr) uint32 {
	table := *(*uintptr)(spPtr(object))
	method := *(*uintptr)(spPtr(table + uintptr(n)*unsafe.Sizeof(table)))
	r, _, _ := syscall.SyscallN(method, append([]uintptr{object}, args...)...)
	return uint32(r)
}

func spBad(hr uint32) bool { return int32(hr) < 0 }

// spHandler runs one handler: it finds what can go, and with remove also
// removes it. ok is false when this Windows does not have the handler or it
// has nothing to do with this volume.
func spHandler(key, letter string, remove bool, stop *atomic.Bool) (bytes int64, ok bool, err error) {
	base, err := registry.OpenKey(registry.LOCAL_MACHINE, spCachesKey+`\`+key, registry.READ)
	if err != nil {
		return 0, false, nil
	}
	defer base.Close()
	text, _, err := base.GetStringValue("")
	if err != nil {
		return 0, false, nil
	}
	class, err := windows.GUIDFromString(text)
	if err != nil {
		return 0, false, nil
	}
	c := &spCall{table: &spCallbackTable, stop: stop, class: class, wantIID: [2]windows.GUID{spCacheIID, spCache2IID}, flags: spAgreed}
	c.volume, _ = windows.UTF16PtrFromString(letter + `:\`)
	c.name, _ = windows.UTF16PtrFromString(key)
	spKeep = c
	defer func() { spKeep = nil }()
	at := func(p unsafe.Pointer) uintptr { return uintptr(p) }

	if hr, _, _ := spCreateInstance.Call(at(unsafe.Pointer(&c.class)), 0, spInProcess, at(unsafe.Pointer(&c.wantIID[0])), at(unsafe.Pointer(&c.object))); spBad(uint32(hr)) || c.object == 0 {
		return 0, false, nil
	}
	defer spMethod(c.object, 2)
	var hr uint32
	if !spBad(spMethod(c.object, 0, at(unsafe.Pointer(&c.wantIID[1])), at(unsafe.Pointer(&c.better)))) && c.better != 0 {
		defer spMethod(c.better, 2)
		hr = spMethod(c.better, 8, uintptr(base), at(unsafe.Pointer(c.volume)), at(unsafe.Pointer(c.name)),
			at(unsafe.Pointer(&c.texts[0])), at(unsafe.Pointer(&c.texts[1])), at(unsafe.Pointer(&c.texts[2])), at(unsafe.Pointer(&c.flags)))
	} else {
		hr = spMethod(c.object, 3, uintptr(base), at(unsafe.Pointer(c.volume)), at(unsafe.Pointer(&c.texts[0])), at(unsafe.Pointer(&c.texts[1])), at(unsafe.Pointer(&c.flags)))
	}
	defer func() {
		for _, t := range c.texts {
			if t != 0 {
				windows.CoTaskMemFree(spPtr(t))
			}
		}
	}()
	if hr != 0 { // S_FALSE: nothing to clean here
		if spBad(hr) {
			return 0, true, fmt.Errorf("Windows could not check it (0x%08X)", hr)
		}
		return 0, true, nil
	}
	defer spMethod(c.object, 7, at(unsafe.Pointer(&c.flags)))
	if hr = spMethod(c.object, 4, at(unsafe.Pointer(&c.used)), at(unsafe.Pointer(c))); spBad(hr) {
		if stop.Load() {
			return 0, true, context.Canceled
		}
		return 0, true, fmt.Errorf("Windows could not check it (0x%08X)", hr)
	}
	bytes = int64(c.used)
	if bytes < 0 {
		bytes = 0
	}
	if !remove || bytes == 0 {
		return bytes, true, nil
	}
	if stop.Load() {
		return bytes, true, context.Canceled
	}
	if hr = spMethod(c.object, 5, uintptr(c.used), at(unsafe.Pointer(c))); spBad(hr) {
		if stop.Load() {
			return bytes, true, context.Canceled
		}
		return bytes, true, fmt.Errorf("Windows could not remove all of it (0x%08X)", hr)
	}
	return bytes, true, nil
}

func (m *mvWindows) CleanStatus() spCleanStatus {
	m.space.mu.Lock()
	defer m.space.mu.Unlock()
	st := m.space.clean
	st.Items = append([]spClean(nil), st.Items...)
	return st
}

func (m *mvWindows) StopClean() {
	m.space.mu.Lock()
	defer m.space.mu.Unlock()
	if m.space.cleanStop != nil {
		m.space.cleanStop.Store(true)
	}
}

func (m *mvWindows) Measure(letter string) error {
	if m.CleanStatus().Cleaning {
		return errors.New("The clean-up is still running")
	}
	st := spCleanStatus{Running: true, Letter: letter}
	for _, k := range spKinds {
		st.Items = append(st.Items, spClean{spKind: k})
	}
	return m.cleanWith(st, nil)
}

func (m *mvWindows) Clean(letter string, keys []string) error {
	st := m.CleanStatus()
	if st.Cleaning {
		return errors.New("The clean-up is already running")
	}
	if st.Letter != letter || len(keys) == 0 {
		return errors.New("Choose what to clean up first")
	}
	st.Running, st.Cleaning, st.Done, st.Error, st.Freed = true, true, false, "", 0
	chosen := map[string]bool{}
	for _, k := range keys {
		chosen[k] = true
	}
	if !m.app.beginCriticalOperation() {
		return errors.New("An update is being installed")
	}
	if err := m.cleanWith(st, chosen); err != nil {
		m.app.endCriticalOperation()
		return err
	}
	return nil
}

// cleanWith removes the chosen ones, then measures what has no size yet. It
// first waits for an earlier round to stop.
func (m *mvWindows) cleanWith(st spCleanStatus, chosen map[string]bool) error {
	j := &m.space
	m.StopClean()
	stop := &atomic.Bool{}
	j.mu.Lock()
	j.clean, j.cleanStop = st, stop
	j.mu.Unlock()
	mine := func(change func(*spCleanStatus)) bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.cleanStop != stop {
			return false
		}
		change(&j.clean)
		return true
	}
	work := func() {
		j.work.Lock()
		defer j.work.Unlock()
		// The handlers want a thread of their own that stays the same.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
			defer windows.CoUninitialize()
		}
		if chosen != nil {
			m.cleanChosen(st.Letter, chosen, stop, mine)
			m.app.endCriticalOperation()
			stop.Store(false) // stopping the removal still leaves the sizes to be read
		}
		for i := range st.Items {
			key, need := st.Items[i].Key, false
			if !mine(func(c *spCleanStatus) {
				if need = c.Items[i].State == spWaiting || c.Items[i].State == spSizing; need {
					c.Items[i].State = spSizing
				}
			}) {
				return
			}
			if stop.Load() {
				mine(func(c *spCleanStatus) { c.Running = false })
				return
			}
			if !need {
				continue
			}
			bytes, known, err := spHandler(key, st.Letter, false, stop)
			if errors.Is(err, context.Canceled) {
				mine(func(c *spCleanStatus) { c.Running = false })
				return
			}
			mine(func(c *spCleanStatus) { c.Items[i].size(bytes, known, err) })
		}
		mine(func(c *spCleanStatus) { c.Running = false })
	}
	if chosen != nil {
		go mvAwake(work)
	} else {
		go work()
	}
	return nil
}

func (i *spClean) size(bytes int64, known bool, err error) {
	i.State, i.Bytes, i.Error = spSized, bytes, ""
	if err != nil {
		i.State, i.Error = spFailed, err.Error()
	} else if !known {
		i.Bytes = 0
	}
}

func (m *mvWindows) cleanChosen(letter string, chosen map[string]bool, stop *atomic.Bool, mine func(func(*spCleanStatus)) bool) {
	log, end := m.openLog(nil, "Clean up %s:", letter)
	defer end()
	before, _ := m.volume(letter)
	failed := 0
	for i, k := range spKinds {
		if !chosen[k.Key] || stop.Load() {
			continue
		}
		mine(func(c *spCleanStatus) { c.Items[i].State = spCleaning })
		bytes, _, err := spHandler(k.Key, letter, true, stop)
		if err != nil {
			failed++
			log("%s: failed. %v", k.Name, err)
		} else {
			log("%s: %s removed.", k.Name, spSize(bytes))
		}
		mine(func(c *spCleanStatus) {
			switch {
			case errors.Is(err, context.Canceled):
				c.Items[i].State = spWaiting // measured again below
			case err != nil:
				c.Items[i].State, c.Items[i].Error = spFailed, err.Error()
			default:
				c.Items[i].State = spCleaned
			}
		})
	}
	after, err := m.volume(letter)
	room := fmt.Sprintf("%s free before, %s after.", spSize(before.Free), spSize(after.Free))
	if stop.Load() {
		log("Stopped by you. %s", room)
	} else if failed > 0 {
		log("Finished, %s failed. %s", dlCount(failed, "kind"), room)
	} else {
		log("Finished. %s", room)
	}
	mine(func(c *spCleanStatus) {
		c.Cleaning, c.Done = false, true
		if err == nil && before.Bytes > 0 {
			c.Free = after.Free
			if after.Free > before.Free {
				c.Freed = after.Free - before.Free
			}
		}
	})
}
