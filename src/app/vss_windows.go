//go:build windows

package main

// Volume Shadow Copies through the VSS requester interface
// (IVssBackupComponents), the way backup software takes them. The snapshot
// set is a non-persistent, auto-release backup set of type "copy": it never
// changes application backup history, and Windows removes it when the
// requester releases it (or when this process ends for any reason), so the
// agent never deletes a shadow copy. Endpoint protection treats a process
// that deletes shadow copies, above all through PowerShell and WMI, as
// ransomware; this path has neither.

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	vssAPI          = windows.NewLazySystemDLL("vssapi.dll")
	vssCreateProc   = vssAPI.NewProc("CreateVssBackupComponentsInternal")
	vssFreePropProc = vssAPI.NewProc("VssFreeSnapshotPropertiesInternal")
)

// IVssBackupComponents vtable slots (vsbackup.h order).
const (
	vssRelease               = 2
	vssInitializeForBackup   = 5
	vssSetBackupState        = 6
	vssGatherWriterMetadata  = 9
	vssPrepareForBackup      = 14
	vssAbortBackup           = 15
	vssBackupComplete        = 27
	vssSetContext            = 35
	vssStartSnapshotSet      = 36
	vssAddToSnapshotSet      = 37
	vssDoSnapshotSet         = 38
	vssGetSnapshotProperties = 42
)

// IVssAsync vtable slots.
const (
	vssAsyncCancel      = 3
	vssAsyncWait        = 4
	vssAsyncQueryStatus = 5
)

const (
	vssCtxBackup         = 0 // non-persistent, auto-release, writers take part
	vssBackupTypeCopy    = 5
	vssAsyncFinished     = 0x0004230A
	vssAsyncPending      = 0x00042309
	vssErrSetInProgress  = 0x80042316
	vssAsyncTimeout      = 10 * time.Minute
	vssSetInProgressWait = 15 * time.Second
)

var vssErrorText = map[uint32]string{
	0x80042301: "VSS is in the wrong state for this step",
	0x80042302: "VSS hit an unexpected error",
	0x80042306: "the shadow copy provider failed",
	0x80042308: "a VSS object was not found",
	0x8004230C: "shadow copies are not supported on this volume",
	0x8004230F: "the shadow copy provider failed unexpectedly",
	0x80042312: "too many volumes are in this shadow copy set",
	0x80042316: "another shadow copy is being taken right now",
	0x80042317: "the volume already has the maximum number of shadow copies",
	0x8004231F: "there is not enough shadow copy storage space on the volume",
	0x80042320: "the shadow copy provider has too many shadow copies",
	0x80070005: "access denied (the agent must run as SYSTEM or an administrator)",
	0x8004230D: "the shadow copy provider is not registered",
	0x80042318: "a VSS writer timed out while freezing",
}

type vssError struct {
	step string
	code uint32
}

func (e vssError) Error() string {
	text := vssErrorText[e.code]
	if text == "" {
		text = "Volume Shadow Copy failed"
	}
	return fmt.Sprintf("%s: %s (0x%08X)", e.step, text, e.code)
}

// vssCall calls slot index of a COM object's vtable and turns a failing
// HRESULT into an error.
func vssCall(object unsafe.Pointer, step string, index int, args ...uintptr) error {
	vtable := *(*unsafe.Pointer)(object)
	fn := *(*uintptr)(unsafe.Add(vtable, index*int(unsafe.Sizeof(uintptr(0)))))
	result, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(object)}, args...)...)
	if int32(result) < 0 {
		return vssError{step: step, code: uint32(result)}
	}
	return nil
}

func vssReleaseObject(object unsafe.Pointer) {
	if object != nil {
		vtable := *(*unsafe.Pointer)(object)
		fn := *(*uintptr)(unsafe.Add(vtable, vssRelease*int(unsafe.Sizeof(uintptr(0)))))
		syscall.SyscallN(fn, uintptr(object))
	}
}

// vssWait waits for an IVssAsync operation and releases it.
func vssWait(step string, async unsafe.Pointer, err error) error {
	return vssWaitLimit(step, async, err, vssAsyncTimeout)
}

func vssWaitLimit(step string, async unsafe.Pointer, err error, limit time.Duration) error {
	if err != nil {
		return err
	}
	if async == nil {
		return vssError{step: step, code: 0x80042302}
	}
	defer vssReleaseObject(async)
	if err := vssCall(async, step, vssAsyncWait, uintptr(limit/time.Millisecond)); err != nil {
		return err
	}
	var status, reserved int32
	if err := vssCall(async, step, vssAsyncQueryStatus, uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&reserved))); err != nil {
		return err
	}
	switch {
	case status < 0:
		return vssError{step: step, code: uint32(status)}
	case uint32(status) == vssAsyncPending:
		vssCall(async, step, vssAsyncCancel)
		return fmt.Errorf("%s did not finish within %s", step, limit)
	case uint32(status) != vssAsyncFinished:
		return fmt.Errorf("%s ended with status 0x%08X", step, uint32(status))
	}
	return nil
}

func vssAsyncCall(object unsafe.Pointer, step string, index int) error {
	var async unsafe.Pointer
	err := vssCall(object, step, index, uintptr(unsafe.Pointer(&async)))
	return vssWait(step, async, err)
}

// vssSnapshotProp is VSS_SNAPSHOT_PROP.
type vssSnapshotProp struct {
	SnapshotID         windows.GUID
	SnapshotSetID      windows.GUID
	SnapshotsCount     int32
	DeviceObject       *uint16
	OriginalVolumeName *uint16
	OriginatingMachine *uint16
	ServiceMachine     *uint16
	ExposedName        *uint16
	ExposedPath        *uint16
	ProviderID         windows.GUID
	SnapshotAttributes int32
	CreationTimestamp  int64
	Status             int32
}

// vssSnapshotSet is one shadow copy set held by a requester. Its COM calls
// all run on one locked thread, which ends when the set is released.
type vssSnapshotSet struct {
	// Devices maps each volume name to its shadow copy device.
	Devices map[string]string
	// Failed maps each volume that could not join the set to the reason.
	Failed  map[string]error
	release chan struct{}
	done    chan struct{}
	once    sync.Once
}

// Close releases the set; Windows then removes its shadow copies.
func (s *vssSnapshotSet) Close() error {
	s.once.Do(func() {
		close(s.release)
		<-s.done
	})
	return nil
}

// vssCreateMu keeps this process to one snapshot set being created at a
// time (VSS allows one system-wide).
var vssCreateMu sync.Mutex

// vssCreateSnapshotSet takes one shadow copy set of volumes (volume GUID
// paths with a trailing backslash). A volume that cannot join the set is
// listed in Failed; the rest are taken together, at one moment. It fails
// only when no shadow copy could be taken.
func vssCreateSnapshotSet(volumes []string) (*vssSnapshotSet, error) {
	if len(volumes) == 0 {
		return nil, errors.New("no volumes to take shadow copies of")
	}
	if err := vssAPI.Load(); err != nil {
		return nil, fmt.Errorf("Volume Shadow Copy is not available: %w", err)
	}
	vssCreateMu.Lock()
	defer vssCreateMu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(vssSetInProgressWait)
		}
		set, err := vssTryCreate(volumes)
		if err == nil {
			return set, nil
		}
		lastErr = err
		var verr vssError
		if !errors.As(err, &verr) || verr.code != vssErrSetInProgress {
			break
		}
	}
	return nil, lastErr
}

func vssTryCreate(volumes []string) (*vssSnapshotSet, error) {
	set := &vssSnapshotSet{Devices: map[string]string{}, Failed: map[string]error{}, release: make(chan struct{}), done: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		// The thread is never unlocked, so it ends with this goroutine and
		// takes its COM state with it.
		runtime.LockOSThread()
		defer close(set.done)
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) { // S_FALSE
			ready <- fmt.Errorf("COM could not start for Volume Shadow Copy: %w", err)
			return
		}
		defer windows.CoUninitialize()
		var components unsafe.Pointer
		if result, _, _ := vssCreateProc.Call(uintptr(unsafe.Pointer(&components))); int32(result) < 0 || components == nil {
			ready <- vssError{step: "starting Volume Shadow Copy", code: uint32(result)}
			return
		}
		defer vssReleaseObject(components) // releases the shadow copies
		prepared := false
		fail := func(err error) {
			if prepared {
				vssCall(components, "aborting the shadow copy", vssAbortBackup)
			}
			ready <- err
		}
		if err := vssCall(components, "starting the shadow copy", vssInitializeForBackup, 0); err != nil {
			fail(err)
			return
		}
		if err := vssCall(components, "starting the shadow copy", vssSetContext, vssCtxBackup); err != nil {
			fail(err)
			return
		}
		if err := vssCall(components, "starting the shadow copy", vssSetBackupState, 0, 0, vssBackupTypeCopy, 0); err != nil {
			fail(err)
			return
		}
		if err := vssAsyncCall(components, "asking the VSS writers to report", vssGatherWriterMetadata); err != nil {
			fail(err)
			return
		}
		var setID windows.GUID
		if err := vssCall(components, "starting the shadow copy set", vssStartSnapshotSet, uintptr(unsafe.Pointer(&setID))); err != nil {
			fail(err)
			return
		}
		prepared = true
		ids := map[string]windows.GUID{}
		var provider windows.GUID // the system chooses the provider
		for _, volume := range volumes {
			name, err := windows.UTF16PtrFromString(volume)
			if err != nil {
				set.Failed[volume] = err
				continue
			}
			var id windows.GUID
			err = vssCall(components, "adding "+volume+" to the shadow copy", vssAddToSnapshotSet, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&provider)), uintptr(unsafe.Pointer(&id)))
			// 0x80042308 (VSS object not found) came back for PCRODBROCNEW's
			// D: when the system chose the provider by the volume GUID
			// path (2026-12-09). Try again by its drive letter, then with
			// Microsoft's own software provider named.
			var verr vssError
			if err != nil && errors.As(err, &verr) && verr.code == vssErrObjectNotFound {
				for _, retry := range vssAddRetries(volume) {
					retryName, nameErr := windows.UTF16PtrFromString(retry.path)
					if nameErr != nil {
						continue
					}
					retryProvider := retry.provider
					if again := vssCall(components, "adding "+retry.path+" to the shadow copy", vssAddToSnapshotSet, uintptr(unsafe.Pointer(retryName)), uintptr(unsafe.Pointer(&retryProvider)), uintptr(unsafe.Pointer(&id))); again == nil {
						err = nil
						break
					}
				}
			}
			if err != nil {
				set.Failed[volume] = err
				continue
			}
			ids[volume] = id
		}
		if len(ids) == 0 {
			fail(fmt.Errorf("no volume could join the shadow copy set: %v", firstVSSFailure(set.Failed)))
			return
		}
		if err := vssAsyncCall(components, "preparing the shadow copy", vssPrepareForBackup); err != nil {
			fail(err)
			return
		}
		if err := vssAsyncCall(components, "taking the shadow copy", vssDoSnapshotSet); err != nil {
			fail(err)
			return
		}
		for volume, id := range ids {
			var prop vssSnapshotProp
			if err := vssCall(components, "reading the shadow copy of "+volume, vssGetSnapshotProperties, uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&prop))); err != nil {
				set.Failed[volume] = err
				continue
			}
			if prop.DeviceObject != nil {
				set.Devices[volume] = windows.UTF16PtrToString(prop.DeviceObject)
			}
			vssFreePropProc.Call(uintptr(unsafe.Pointer(&prop)))
			if set.Devices[volume] == "" {
				set.Failed[volume] = errors.New("the shadow copy has no device")
			}
		}
		if len(set.Devices) == 0 {
			fail(fmt.Errorf("no shadow copy could be opened: %v", firstVSSFailure(set.Failed)))
			return
		}
		ready <- nil
		<-set.release
		// Tells the writers the copy is over; then the release removes the
		// shadow copies.
		vssAsyncCall(components, "ending the shadow copy", vssBackupComplete)
	}()
	if err := <-ready; err != nil {
		<-set.done
		return nil, err
	}
	return set, nil
}

func firstVSSFailure(failed map[string]error) error {
	names := []string{}
	for name := range failed {
		names = append(names, name)
	}
	if len(names) == 0 {
		return errors.New("unknown reason")
	}
	parts := []string{}
	for _, name := range names {
		parts = append(parts, failed[name].Error())
	}
	return errors.New(strings.Join(parts, "; "))
}

// vssErrObjectNotFound is VSS_E_OBJECT_NOT_FOUND.
const vssErrObjectNotFound = 0x80042308

// vssMicrosoftProvider is the Microsoft Software Shadow Copy provider 1.0,
// {b5946137-7b9f-4925-af80-51abd60b20d5}.
var vssMicrosoftProvider = windows.GUID{Data1: 0xb5946137, Data2: 0x7b9f, Data3: 0x4925, Data4: [8]byte{0xaf, 0x80, 0x51, 0xab, 0xd6, 0x0b, 0x20, 0xd5}}

type vssAddRetry struct {
	path     string
	provider windows.GUID
}

// vssAddRetries lists the other ways to name a volume to VSS: its first
// drive letter or mount folder with the system's provider and with
// Microsoft's, then the volume path itself with Microsoft's provider.
func vssAddRetries(volume string) []vssAddRetry {
	out := []vssAddRetry{}
	if letter := vssVolumeMountPath(volume); letter != "" && !strings.EqualFold(letter, volume) {
		out = append(out, vssAddRetry{path: letter}, vssAddRetry{path: letter, provider: vssMicrosoftProvider})
	}
	return append(out, vssAddRetry{path: volume, provider: vssMicrosoftProvider})
}

// vssVolumeMountPath returns a volume's first drive letter or mount folder
// (with its trailing backslash), or "".
func vssVolumeMountPath(volume string) string {
	name, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return ""
	}
	buffer := make([]uint16, 1024)
	var length uint32
	if err := windows.GetVolumePathNamesForVolumeName(name, &buffer[0], uint32(len(buffer)), &length); err != nil {
		return ""
	}
	// The answer is a list of strings, each ending in a NUL.
	for i := 0; i < len(buffer) && buffer[i] != 0; {
		end := i
		for end < len(buffer) && buffer[end] != 0 {
			end++
		}
		path := windows.UTF16ToString(buffer[i:end])
		if path != "" {
			return path
		}
		i = end + 1
	}
	return ""
}

var (
	vssOle32            = windows.NewLazySystemDLL("ole32.dll")
	vssCoCreateInstance = vssOle32.NewProc("CoCreateInstance")
	vssCoTaskMemFree    = vssOle32.NewProc("CoTaskMemFree")
)

// VSS management COM identifiers (vsmgmt.h).
var (
	vssCLSIDSnapshotMgmt = windows.GUID{Data1: 0x0b5a2c52, Data2: 0x3eb9, Data3: 0x470a, Data4: [8]byte{0x96, 0xe2, 0x6c, 0x6d, 0x45, 0x70, 0xe4, 0x0f}}
	vssIIDSnapshotMgmt   = windows.GUID{Data1: 0xfa7df749, Data2: 0x66e7, Data3: 0x4986, Data4: [8]byte{0xa2, 0x7f, 0xe2, 0xf0, 0x4a, 0xe5, 0x37, 0x72}}
	vssIIDDiffMgmt       = windows.GUID{Data1: 0x214a0f28, Data2: 0xb737, Data3: 0x4026, Data4: [8]byte{0xb8, 0x47, 0x4f, 0x9e, 0x37, 0xd7, 0x95, 0x29}}
)

const (
	vssClsCtxInprocAndLocal = 0x5 // CLSCTX_INPROC_SERVER | CLSCTX_LOCAL_SERVER
	// IVssSnapshotMgmt vtable slot.
	vssMgmtGetProviderMgmtInterface = 3
	// IVssDifferentialSoftwareSnapshotMgmt vtable slot.
	vssDiffQueryDiffAreasOnVolume = 7
	// IVssEnumMgmtObject vtable slot.
	vssEnumNext = 3
	// VSS_MGMT_OBJECT_DIFF_AREA.
	vssMgmtObjectDiffArea = 3
)

// vssDiffAreaProp matches VSS_DIFF_AREA_PROP in vsmgmt.h (40 bytes on amd64).
type vssDiffAreaProp struct {
	VolumeName         *uint16
	DiffAreaVolumeName *uint16
	MaximumDiffSpace   int64
	AllocatedDiffSpace int64
	UsedDiffSpace      int64
}

// vssMgmtObjectProp matches VSS_MGMT_OBJECT_PROP in vsmgmt.h (48 bytes on amd64).
type vssMgmtObjectProp struct {
	Type int32
	_    int32
	Diff vssDiffAreaProp
}

// replShadowStorageAllocated queries Windows VSS read-only through COM
// (IVssSnapshotMgmt -> IVssDifferentialSoftwareSnapshotMgmt::QueryDiffAreasOnVolume)
// and returns the allocated shadow-copy storage bytes physically held on each
// requested volume. Uses direct COM without starting any child process, and
// fails soft (returning an empty map) when VSS is unavailable or has no shadow storage.
func replShadowStorageAllocated(volumes []string) map[string]int64 {
	if len(volumes) == 0 {
		return nil
	}
	out := make(chan map[string]int64, 1)
	go func() {
		runtime.LockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) {
			out <- nil
			return
		}
		defer windows.CoUninitialize()

		var mgmt unsafe.Pointer
		hr, _, _ := vssCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&vssCLSIDSnapshotMgmt)),
			0,
			vssClsCtxInprocAndLocal,
			uintptr(unsafe.Pointer(&vssIIDSnapshotMgmt)),
			uintptr(unsafe.Pointer(&mgmt)),
		)
		if int32(hr) < 0 || mgmt == nil {
			out <- nil
			return
		}
		defer vssReleaseObject(mgmt)

		provider := vssMicrosoftProvider
		var diffMgmt unsafe.Pointer
		if err := vssCall(
			mgmt,
			"opening shadow copy storage info",
			vssMgmtGetProviderMgmtInterface,
			uintptr(unsafe.Pointer(&provider)),
			uintptr(unsafe.Pointer(&vssIIDDiffMgmt)),
			uintptr(unsafe.Pointer(&diffMgmt)),
		); err != nil || diffMgmt == nil {
			out <- nil
			return
		}
		defer vssReleaseObject(diffMgmt)

		result := map[string]int64{}
		for _, raw := range volumes {
			vol := strings.TrimSpace(raw)
			if vol == "" {
				continue
			}
			if !strings.HasSuffix(vol, `\`) {
				vol += `\`
			}
			allocated := vssQueryDiffAreaBytesOnVolume(diffMgmt, vol)
			if allocated == 0 {
				if alt := vssVolumeMountPath(vol); alt != "" && !strings.EqualFold(alt, vol) {
					allocated = vssQueryDiffAreaBytesOnVolume(diffMgmt, alt)
				}
			}
			if allocated > 0 {
				result[raw] = allocated
			}
		}
		out <- result
	}()
	return <-out
}

func vssQueryDiffAreaBytesOnVolume(diffMgmt unsafe.Pointer, volume string) int64 {
	name, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return 0
	}
	var enumObj unsafe.Pointer
	if err := vssCall(
		diffMgmt,
		"reading shadow copy storage for "+volume,
		vssDiffQueryDiffAreasOnVolume,
		uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&enumObj)),
	); err != nil || enumObj == nil {
		return 0
	}
	defer vssReleaseObject(enumObj)

	var total int64
	vtable := *(*unsafe.Pointer)(enumObj)
	nextFn := *(*uintptr)(unsafe.Add(vtable, vssEnumNext*int(unsafe.Sizeof(uintptr(0)))))
	for i := 0; i < 1024; i++ {
		var prop vssMgmtObjectProp
		var fetched uint32
		hr, _, _ := syscall.SyscallN(
			nextFn,
			uintptr(enumObj),
			1,
			uintptr(unsafe.Pointer(&prop)),
			uintptr(unsafe.Pointer(&fetched)),
		)
		if int32(hr) < 0 {
			break
		}
		if fetched > 0 {
			if prop.Type == vssMgmtObjectDiffArea {
				if prop.Diff.AllocatedDiffSpace > 0 {
					total += prop.Diff.AllocatedDiffSpace
				} else if prop.Diff.UsedDiffSpace > 0 {
					total += prop.Diff.UsedDiffSpace
				}
			}
			if prop.Diff.VolumeName != nil {
				vssCoTaskMemFree.Call(uintptr(unsafe.Pointer(prop.Diff.VolumeName)))
			}
			if prop.Diff.DiffAreaVolumeName != nil {
				vssCoTaskMemFree.Call(uintptr(unsafe.Pointer(prop.Diff.DiffAreaVolumeName)))
			}
		}
		if hr != 0 || fetched == 0 {
			break
		}
	}
	return total
}
