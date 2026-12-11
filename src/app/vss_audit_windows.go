//go:build windows
// +build windows

package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	vssCOINITMultiThreaded uint32 = 0
	vssCLSCTXAll           uint32 = 0x17
	vssRPCChangedMode      uint32 = 0x80010106

	vssCtxAll          uint32 = 0xffffffff
	vssObjNone         int32  = 1
	vssObjSnapshot     int32  = 3
	vssMgmtObjDiffArea int32  = 3
	vssBackupQuerySlot        = 43 // IVssBackupComponents::Query
	vssEnumNextSlot           = 3  // IVssEnumObject::Next / IVssEnumMgmtObject::Next
	vssSFalse          uint32 = 1

	vssMgmtGetProviderSlot    = 3 // IVssSnapshotMgmt::GetProviderMgmtInterface
	vssDiffAddSlot            = 3 // IVssDifferentialSoftwareSnapshotMgmt::AddDiffArea
	vssDiffChangeMaxSizeSlot  = 4 // IVssDifferentialSoftwareSnapshotMgmt::ChangeDiffAreaMaximumSize
	vssDiffQueryForVolumeSlot = 6 // IVssDifferentialSoftwareSnapshotMgmt::QueryDiffAreasForVolume

	vssTaskServiceGetFolderSlot = 7
	vssTaskServiceConnectSlot   = 10
	vssTaskFolderGetTasksSlot   = 14
	vssTaskCollCountSlot        = 7
	vssTaskCollItemSlot         = 8
	vssTaskGetNameSlot          = 7
	vssTaskGetEnabledSlot       = 10
	vssTaskGetXmlSlot           = 20
	vssTaskEnumHidden           = 1

	vssVariantEmpty uint16 = 0
	vssVariantI4    uint16 = 3
	vssVariantBSTR  uint16 = 8
)

var (
	modOle32Vss    = windows.NewLazySystemDLL("ole32.dll")
	modOleAut32Vss = windows.NewLazySystemDLL("oleaut32.dll")
	modKernelVss   = windows.NewLazySystemDLL("kernel32.dll")

	procVssCoInitializeEx     = modOle32Vss.NewProc("CoInitializeEx")
	procVssCoUninitialize     = modOle32Vss.NewProc("CoUninitialize")
	procVssCoCreateInstance   = modOle32Vss.NewProc("CoCreateInstance")
	procVssCoCreateInstanceEx = modOle32Vss.NewProc("CoCreateInstanceEx")
	procVssCoTaskMemFree      = modOle32Vss.NewProc("CoTaskMemFree")

	procVssSysAllocString = modOleAut32Vss.NewProc("SysAllocString")
	procVssSysFreeString  = modOleAut32Vss.NewProc("SysFreeString")

	procVssGetVolumeInformationW         = modKernelVss.NewProc("GetVolumeInformationW")
	procVssGetDiskFreeSpaceExW           = modKernelVss.NewProc("GetDiskFreeSpaceExW")
	procVssGetVolumePathNamesForVolNameW = modKernelVss.NewProc("GetVolumePathNamesForVolumeNameW")

	clsidVssSnapshotMgmt   = windows.GUID{Data1: 0x0b5a2c52, Data2: 0x3eb9, Data3: 0x470a, Data4: [8]byte{0x96, 0xe2, 0x6c, 0x6d, 0x45, 0x70, 0xe4, 0x0f}}
	iidVssSnapshotMgmt     = windows.GUID{Data1: 0xfa7df749, Data2: 0x66e7, Data3: 0x4986, Data4: [8]byte{0xa2, 0x7f, 0xe2, 0xf0, 0x4a, 0xe5, 0x37, 0x72}}
	iidVssDiffSoftSnapMgmt = windows.GUID{Data1: 0x214a0f28, Data2: 0xb737, Data3: 0x4026, Data4: [8]byte{0xb8, 0x47, 0x4f, 0x9e, 0x37, 0xd7, 0x95, 0x29}}

	clsidTaskScheduler = windows.GUID{Data1: 0x0f87369f, Data2: 0xa4e5, Data3: 0x4cfc, Data4: [8]byte{0xbd, 0x3e, 0x73, 0xe6, 0x15, 0x45, 0x72, 0xdd}}
	iidTaskService     = windows.GUID{Data1: 0x2faba4c7, Data2: 0x4da9, Data3: 0x4013, Data4: [8]byte{0x96, 0x97, 0x20, 0xcc, 0x3f, 0xd4, 0x0f, 0x85}}
)

type vssObjectProp struct {
	Type int32
	_    int32
	Snap vssSnapshotProp
}

type vssComVariant struct {
	vt   uint16
	res1 uint16
	res2 uint16
	res3 uint16
	val  uintptr
	val2 uintptr
}

func vssComCall(object unsafe.Pointer, index int, args ...uintptr) (uint32, error) {
	if object == nil {
		return 0x80004003, errors.New("COM object is nil")
	}
	vtable := *(*unsafe.Pointer)(object)
	fn := *(*uintptr)(unsafe.Add(vtable, index*int(unsafe.Sizeof(uintptr(0)))))
	callArgs := make([]uintptr, 0, 1+len(args))
	callArgs = append(callArgs, uintptr(object))
	callArgs = append(callArgs, args...)
	hr, _, _ := syscall.SyscallN(fn, callArgs...)
	code := uint32(hr)
	if int32(code) < 0 {
		return code, fmt.Errorf("COM error 0x%08x", code)
	}
	return code, nil
}

func vssRunOnCOMThread(fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		hr, _, _ := procVssCoInitializeEx.Call(0, uintptr(vssCOINITMultiThreaded))
		code := uint32(hr)
		if int32(code) < 0 && code != vssRPCChangedMode {
			done <- fmt.Errorf("COM initialization failed (0x%08x)", code)
			return
		}
		if code == 0 || code == 1 {
			defer procVssCoUninitialize.Call()
		}
		done <- fn()
	}()
	return <-done
}

func vssAllocBSTR(s string) (uintptr, error) {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0, err
	}
	bstr, _, _ := procVssSysAllocString.Call(uintptr(unsafe.Pointer(p)))
	if bstr == 0 {
		return 0, errors.New("could not allocate Windows string")
	}
	return bstr, nil
}

func vssFreeBSTR(bstr uintptr) {
	if bstr != 0 {
		procVssSysFreeString.Call(bstr)
	}
}

func vssFreeBSTRPtr(p *uint16) {
	if p != nil {
		procVssSysFreeString.Call(uintptr(unsafe.Pointer(p)))
	}
}

func vssBSTRVariant(s string) (vssComVariant, func(), error) {
	if s == "" {
		return vssComVariant{vt: vssVariantEmpty}, func() {}, nil
	}
	bstr, err := vssAllocBSTR(s)
	if err != nil {
		return vssComVariant{}, func() {}, err
	}
	return vssComVariant{vt: vssVariantBSTR, val: bstr}, func() { vssFreeBSTR(bstr) }, nil
}

func vssCreateLocalCOM(clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	var obj unsafe.Pointer
	hr, _, _ := procVssCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		uintptr(vssCLSCTXAll),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&obj)),
	)
	code := uint32(hr)
	if int32(code) < 0 {
		return nil, fmt.Errorf("COM create failed (0x%08x)", code)
	}
	if obj == nil {
		return nil, errors.New("COM object was empty")
	}
	return obj, nil
}

func vssInspectLocal() (*vssAuditReport, error) {
	var report *vssAuditReport
	err := vssRunOnCOMThread(func() error {
		var innerErr error
		report, innerErr = vssInspectWithCOM(nil)
		return innerErr
	})
	return report, err
}

func vssSetDiffAreaCapLocal(volume string, maxBytes int64) error {
	return vssRunOnCOMThread(func() error {
		return vssSetDiffAreaCapWithCOM(nil, volume, maxBytes)
	})
}

func vssInspectWithCOM(target *vssRemoteTarget) (*vssAuditReport, error) {
	isRemote := target != nil && target.server != ""
	if !isRemote {
		vsEnableBackupRestorePrivileges()
	}
	host := ""
	if isRemote {
		host = target.server
	} else {
		host, _ = os.Hostname()
	}
	report := &vssAuditReport{
		Computer:  host,
		CheckedAt: time.Now().UTC(),
	}

	var vols []vssVolumeAudit
	var byGUID = map[string]int{}
	var byLetter = map[string]int{}
	var letterForGUID = map[string]string{}

	if !isRemote {
		localVols, err := vssEnumLocalVolumes()
		if err != nil {
			report.Warnings = append(report.Warnings, "Could not list local volumes cleanly.")
		} else {
			vols = localVols
		}
	} else {
		remoteVols, err := vssEnumRemoteVolumes(target)
		if err != nil {
			return nil, err
		}
		vols = remoteVols
	}

	for i := range vols {
		if g := vssCanonicalVolumeGUID(vols[i].VolumeGUID); g != "" {
			vols[i].VolumeGUID = g
			byGUID[g] = i
		}
		if l := vssDriveLetterUpper(vols[i].Letter); l != "" {
			vols[i].Letter = l
			byLetter[l] = i
			if vols[i].VolumeGUID != "" {
				letterForGUID[vols[i].VolumeGUID] = l
			}
		}
	}

	// Query differential shadow storage associations on all volumes.
	diffMgmt, err := vssOpenDiffMgmt(target)
	if err != nil {
		report.Warnings = append(report.Warnings, "Shadow storage settings could not be read: "+err.Error())
	} else {
		defer vssReleaseObject(diffMgmt)
		for i := range vols {
			if vols[i].FileSystem != "" && !strings.EqualFold(vols[i].FileSystem, "NTFS") {
				continue
			}
			diffInfo, qErr := vssQueryDiffAreaForVol(diffMgmt, target, &vols[i])
			if qErr != nil {
				continue
			}
			if diffInfo != nil {
				if g := vssCanonicalVolumeGUID(diffInfo.DiffVolume); g != "" {
					if dl := letterForGUID[g]; dl != "" {
						diffInfo.DiffVolume = dl + ":"
					}
				}
				vols[i].DiffArea = diffInfo
			}
		}
	}

	// Local inspection additionally enumerates existing snapshots via IVssBackupComponents
	// and System Volume Information feature folders (no remote RPC/child tools needed).
	if !isRemote {
		vssPopulateLocalSnapshots(vols, byGUID, byLetter, &report.Warnings)
	}

	// Enumerate Scheduled Tasks for ShadowCopyVolume{GUID}.
	tasks, taskErr := vssQueryScheduleTasks(target)
	if taskErr != nil {
		report.Warnings = append(report.Warnings, "Scheduled shadow copy tasks could not be read: "+taskErr.Error())
	} else {
		for _, t := range tasks {
			vg := vssCanonicalVolumeGUID(t.VolumeGUID)
			if vg != "" {
				if idx, ok := byGUID[vg]; ok {
					tCopy := t
					tCopy.VolumeGUID = vg
					// Prefer enabled task if duplicates ever appear.
					if vols[idx].Schedule == nil || (!vols[idx].Schedule.Enabled && tCopy.Enabled) {
						vols[idx].Schedule = &tCopy
					}
					continue
				}
			}
			t.VolumeGUID = vg
			report.OrphanTasks = append(report.OrphanTasks, t)
		}
	}

	// Filter out unmounted system/recovery partitions that have no drive letter and no VSS state.
	var kept []vssVolumeAudit
	for _, v := range vols {
		if v.Letter == "" && !vssVolumeHasRelevantSourceState(&v) {
			continue
		}
		kept = append(kept, v)
	}
	sort.Slice(kept, func(i, j int) bool {
		li, lj := kept[i].Letter, kept[j].Letter
		if li != "" && lj != "" {
			return li < lj
		}
		if li != "" {
			return true
		}
		if lj != "" {
			return false
		}
		return kept[i].VolumeGUID < kept[j].VolumeGUID
	})
	report.Volumes = kept
	sort.Slice(report.OrphanTasks, func(i, j int) bool {
		return strings.ToLower(report.OrphanTasks[i].TaskName) < strings.ToLower(report.OrphanTasks[j].TaskName)
	})
	return report, nil
}

func vssEnumLocalVolumes() ([]vssVolumeAudit, error) {
	buf := make([]uint16, 260)
	h, err := windows.FindFirstVolume(&buf[0], uint32(len(buf)))
	if err != nil {
		return nil, err
	}
	defer windows.FindVolumeClose(h)

	var out []vssVolumeAudit
	for {
		volName := windows.UTF16ToString(buf)
		canon := vssCanonicalVolumeGUID(volName)
		if canon == "" {
			canon = volName
		}
		volPtr, pErr := windows.UTF16PtrFromString(canon)
		if pErr == nil && windows.GetDriveType(volPtr) == windows.DRIVE_FIXED {
			v := vssVolumeAudit{
				VolumeGUID: canon,
				Letter:     vssReadVolumeLetter(volPtr),
			}
			var labelBuf [128]uint16
			var fsBuf [64]uint16
			ok, _, _ := procVssGetVolumeInformationW.Call(
				uintptr(unsafe.Pointer(volPtr)),
				uintptr(unsafe.Pointer(&labelBuf[0])),
				uintptr(len(labelBuf)),
				0, 0, 0,
				uintptr(unsafe.Pointer(&fsBuf[0])),
				uintptr(len(fsBuf)),
			)
			if ok != 0 {
				v.Label = strings.TrimSpace(windows.UTF16ToString(labelBuf[:]))
				v.FileSystem = strings.TrimSpace(windows.UTF16ToString(fsBuf[:]))
			}
			var avail, total, free uint64
			dOk, _, _ := procVssGetDiskFreeSpaceExW.Call(
				uintptr(unsafe.Pointer(volPtr)),
				uintptr(unsafe.Pointer(&avail)),
				uintptr(unsafe.Pointer(&total)),
				uintptr(unsafe.Pointer(&free)),
			)
			if dOk != 0 {
				v.TotalBytes = int64(total)
				v.FreeBytes = int64(free)
			}
			v.SVIFeatures = vssDetectSVIFeatures(canon)
			out = append(out, v)
		}
		if nextErr := windows.FindNextVolume(h, &buf[0], uint32(len(buf))); nextErr != nil {
			break
		}
	}
	return out, nil
}

func vssReadVolumeLetter(volPtr *uint16) string {
	var needed uint32
	buf := make([]uint16, 260)
	ok, _, _ := procVssGetVolumePathNamesForVolNameW.Call(
		uintptr(unsafe.Pointer(volPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&needed)),
	)
	if ok == 0 && needed > uint32(len(buf)) {
		buf = make([]uint16, needed)
		ok, _, _ = procVssGetVolumePathNamesForVolNameW.Call(
			uintptr(unsafe.Pointer(volPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			uintptr(unsafe.Pointer(&needed)),
		)
	}
	if ok == 0 {
		return ""
	}
	for i := 0; i < len(buf); {
		if buf[i] == 0 {
			break
		}
		end := i
		for end < len(buf) && buf[end] != 0 {
			end++
		}
		mount := windows.UTF16ToString(buf[i:end])
		if l := vssDriveLetterUpper(mount); l != "" {
			return l
		}
		i = end + 1
	}
	return ""
}

func vssDetectSVIFeatures(volRoot string) vssSVIFeatures {
	if !strings.HasSuffix(volRoot, `\`) {
		volRoot += `\`
	}
	svi := volRoot + "System Volume Information\\"
	return vssSVIFeatures{
		Dedup: vssProbeDirExists(svi + "Dedup"),
		DFSR:  vssProbeDirExists(svi + "DFSR"),
		FSRM:  vssProbeDirExists(svi + "SRM"),
	}
}

func vssProbeDirExists(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	if err == nil {
		return attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return false
	}
	h, openErr := windows.CreateFile(
		p,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if openErr != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var fi windows.ByHandleFileInformation
	if infoErr := windows.GetFileInformationByHandle(h, &fi); infoErr == nil {
		return fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	}
	return true
}

func vssOpenDiffMgmt(target *vssRemoteTarget) (unsafe.Pointer, error) {
	var mgmt unsafe.Pointer
	var err error
	if target != nil && target.server != "" {
		mgmt, err = vssCreateRemoteCOM(target, &clsidVssSnapshotMgmt, &iidVssSnapshotMgmt)
	} else {
		mgmt, err = vssCreateLocalCOM(&clsidVssSnapshotMgmt, &iidVssSnapshotMgmt)
	}
	if err != nil {
		return nil, err
	}
	defer vssReleaseObject(mgmt)

	if target != nil && target.server != "" {
		_ = vssApplyProxyBlanket(mgmt, target)
	}
	var diffMgmt unsafe.Pointer
	if _, err := vssComCall(
		mgmt,
		vssMgmtGetProviderSlot,
		uintptr(unsafe.Pointer(&vssMicrosoftProvider)),
		uintptr(unsafe.Pointer(&iidVssDiffSoftSnapMgmt)),
		uintptr(unsafe.Pointer(&diffMgmt)),
	); err != nil {
		return nil, err
	}
	if diffMgmt == nil {
		return nil, errors.New("differential shadow storage interface unavailable")
	}
	if target != nil && target.server != "" {
		_ = vssApplyProxyBlanket(diffMgmt, target)
	}
	return diffMgmt, nil
}

func vssQueryDiffAreaForVol(diffMgmt unsafe.Pointer, target *vssRemoteTarget, vol *vssVolumeAudit) (*vssDiffAreaInfo, error) {
	candidates := []string{vol.VolumeGUID}
	if vol.Letter != "" {
		candidates = append(candidates, vol.Letter+`:\`)
	}
	for _, volName := range candidates {
		if volName == "" {
			continue
		}
		ptr, err := windows.UTF16PtrFromString(volName)
		if err != nil {
			continue
		}
		var enumMgmt unsafe.Pointer
		if _, err := vssComCall(
			diffMgmt,
			vssDiffQueryForVolumeSlot,
			uintptr(unsafe.Pointer(ptr)),
			uintptr(unsafe.Pointer(&enumMgmt)),
		); err != nil || enumMgmt == nil {
			continue
		}
		if target != nil && target.server != "" {
			_ = vssApplyProxyBlanket(enumMgmt, target)
		}
		info := vssReadFirstDiffArea(enumMgmt)
		vssReleaseObject(enumMgmt)
		if info != nil {
			return info, nil
		}
	}
	return nil, nil
}

func vssReadFirstDiffArea(enumMgmt unsafe.Pointer) *vssDiffAreaInfo {
	for {
		var prop vssMgmtObjectProp
		var fetched uint32
		code, err := vssComCall(
			enumMgmt,
			vssEnumNextSlot,
			1,
			uintptr(unsafe.Pointer(&prop)),
			uintptr(unsafe.Pointer(&fetched)),
		)
		if err != nil || fetched == 0 {
			return nil
		}
		var diffVol string
		if prop.Diff.DiffAreaVolumeName != nil {
			diffVol = windows.UTF16PtrToString(prop.Diff.DiffAreaVolumeName)
			procVssCoTaskMemFree.Call(uintptr(unsafe.Pointer(prop.Diff.DiffAreaVolumeName)))
		}
		if prop.Diff.VolumeName != nil {
			procVssCoTaskMemFree.Call(uintptr(unsafe.Pointer(prop.Diff.VolumeName)))
		}
		if prop.Type == vssMgmtObjDiffArea {
			maxBytes := prop.Diff.MaximumDiffSpace
			unbounded := maxBytes < 0 || maxBytes == math.MaxInt64
			if unbounded {
				maxBytes = -1
			}
			return &vssDiffAreaInfo{
				DiffVolume:     diffVol,
				UsedBytes:      prop.Diff.UsedDiffSpace,
				AllocatedBytes: prop.Diff.AllocatedDiffSpace,
				MaxBytes:       maxBytes,
				Unbounded:      unbounded,
			}
		}
		if code == vssSFalse {
			return nil
		}
	}
}

func vssPopulateLocalSnapshots(vols []vssVolumeAudit, byGUID, byLetter map[string]int, warnings *[]string) {
	if vssAPI == nil || vssCreateProc == nil || vssFreePropProc == nil {
		return
	}
	if err := vssAPI.Load(); err != nil {
		return
	}
	if err := vssCreateProc.Find(); err != nil {
		return
	}
	if err := vssFreePropProc.Find(); err != nil {
		return
	}
	var bc unsafe.Pointer
	hr, _, _ := vssCreateProc.Call(uintptr(unsafe.Pointer(&bc)))
	if int32(uint32(hr)) < 0 || bc == nil {
		*warnings = append(*warnings, "Existing shadow copies could not be queried (VSS requester unavailable).")
		return
	}
	defer vssReleaseObject(bc)

	if err := vssCall(bc, "InitializeForBackup", vssInitializeForBackup, 0); err != nil {
		*warnings = append(*warnings, "Existing shadow copies could not be queried.")
		return
	}
	if err := vssCall(bc, "SetContext", vssSetContext, uintptr(uint32(vssCtxAll))); err != nil {
		*warnings = append(*warnings, "Existing shadow copies could not be queried across all contexts.")
		return
	}
	var guidNull windows.GUID
	var enumObj unsafe.Pointer
	if code, err := vssComCall(
		bc,
		vssBackupQuerySlot,
		uintptr(unsafe.Pointer(&guidNull)),
		uintptr(vssObjNone),
		uintptr(vssObjSnapshot),
		uintptr(unsafe.Pointer(&enumObj)),
	); err != nil {
		if code == vssErrObjectNotFound {
			return
		}
		*warnings = append(*warnings, "Existing shadow copies could not be listed.")
		return
	}
	if enumObj == nil {
		return
	}
	defer vssReleaseObject(enumObj)

	providerNames := vssReadProviderNames()
	type provKey struct {
		id  string
		cat string
	}
	volProvs := map[int]map[provKey]*vssShadowCreator{}

	for {
		var prop vssObjectProp
		var fetched uint32
		code, err := vssComCall(
			enumObj,
			vssEnumNextSlot,
			1,
			uintptr(unsafe.Pointer(&prop)),
			uintptr(unsafe.Pointer(&fetched)),
		)
		if err != nil || fetched == 0 {
			break
		}
		if prop.Type == vssObjSnapshot {
			orig := ""
			if prop.Snap.OriginalVolumeName != nil {
				orig = windows.UTF16PtrToString(prop.Snap.OriginalVolumeName)
			}
			idx := -1
			if g := vssCanonicalVolumeGUID(orig); g != "" {
				if pos, ok := byGUID[g]; ok {
					idx = pos
				}
			}
			if idx < 0 {
				if l := vssDriveLetterUpper(orig); l != "" {
					if pos, ok := byLetter[l]; ok {
						idx = pos
					}
				}
			}
			if idx >= 0 {
				sum := &vols[idx].Shadows
				sum.Total++
				cat := vssClassifySnapshotAttrs(prop.Snap.SnapshotAttributes)
				switch cat {
				case vssCatPreviousVersions:
					sum.PreviousVersions++
				case vssCatPersistentBackup:
					sum.PersistentBackup++
				case vssCatAppRollback:
					sum.AppRollback++
				case vssCatFileShareBackup:
					sum.FileShareBackup++
				default:
					sum.Transient++
				}
				if ts := vssFiletimeToTime(prop.Snap.CreationTimestamp); !ts.IsZero() {
					if sum.OldestAt == nil || ts.Before(*sum.OldestAt) {
						tCopy := ts
						sum.OldestAt = &tCopy
					}
					if sum.NewestAt == nil || ts.After(*sum.NewestAt) {
						tCopy := ts
						sum.NewestAt = &tCopy
					}
				}
				pid := strings.ToLower(prop.Snap.ProviderID.String())
				if volProvs[idx] == nil {
					volProvs[idx] = map[provKey]*vssShadowCreator{}
				}
				pk := provKey{id: pid, cat: cat}
				entry := volProvs[idx][pk]
				if entry == nil {
					pname := providerNames[pid]
					if pname == "" && strings.EqualFold(pid, strings.ToLower(vssMicrosoftProvider.String())) {
						pname = "Microsoft Software Shadow Copy provider"
					}
					if pname == "" {
						pname = "Shadow copy provider " + pid
					}
					entry = &vssShadowCreator{
						ProviderID:   pid,
						ProviderName: pname,
						Category:     cat,
					}
					volProvs[idx][pk] = entry
				}
				entry.Count++
			}
			vssFreePropProc.Call(uintptr(unsafe.Pointer(&prop.Snap)))
		}
		if code == vssSFalse {
			break
		}
	}

	for idx, m := range volProvs {
		var list []vssShadowCreator
		for _, c := range m {
			list = append(list, *c)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Count != list[j].Count {
				return list[i].Count > list[j].Count
			}
			return list[i].ProviderName < list[j].ProviderName
		})
		vols[idx].Shadows.Providers = list
	}
}

func vssReadProviderNames() map[string]string {
	out := map[string]string{}
	base, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\VSS\Providers`, registry.ENUMERATE_SUB_KEYS|registry.READ)
	if err != nil {
		return out
	}
	defer base.Close()
	names, err := base.ReadSubKeyNames(0)
	if err != nil {
		return out
	}
	for _, sub := range names {
		k, err := registry.OpenKey(base, sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		val, _, _ := k.GetStringValue("")
		k.Close()
		val = strings.TrimSpace(val)
		if val != "" {
			out[strings.ToLower(strings.TrimSpace(sub))] = val
		}
	}
	return out
}

func vssOpenTaskService(target *vssRemoteTarget) (unsafe.Pointer, error) {
	svc, err := vssCreateLocalCOM(&clsidTaskScheduler, &iidTaskService)
	if err != nil {
		return nil, err
	}
	server := ""
	if target != nil {
		server = target.server
	}
	vServer, freeServer, err := vssBSTRVariant(server)
	if err != nil {
		vssReleaseObject(svc)
		return nil, err
	}
	defer freeServer()

	var empty vssComVariant
	vUser := empty
	vDomain := empty
	vPass := empty
	var freeUser, freeDomain, freePass func()
	if target != nil && target.user != "" {
		user, domain := vssSplitDomainUser(target.user)
		if uVar, f, uErr := vssBSTRVariant(user); uErr == nil {
			vUser, freeUser = uVar, f
			defer freeUser()
		}
		if domain != "" {
			if dVar, f, dErr := vssBSTRVariant(domain); dErr == nil {
				vDomain, freeDomain = dVar, f
				defer freeDomain()
			}
		}
		if target.password != "" {
			if pVar, f, pErr := vssBSTRVariant(target.password); pErr == nil {
				vPass, freePass = pVar, f
				defer freePass()
			}
		}
	}

	if code, err := vssComCall(
		svc,
		vssTaskServiceConnectSlot,
		uintptr(unsafe.Pointer(&vServer)),
		uintptr(unsafe.Pointer(&vUser)),
		uintptr(unsafe.Pointer(&vDomain)),
		uintptr(unsafe.Pointer(&vPass)),
	); err != nil {
		vssReleaseObject(svc)
		if target != nil && target.server != "" {
			return nil, vssFriendlyRemoteError(code, target.server)
		}
		return nil, err
	}
	return svc, nil
}

func vssSplitDomainUser(account string) (user, domain string) {
	account = strings.TrimSpace(account)
	if idx := strings.Index(account, `\`); idx > 0 {
		return account[idx+1:], account[:idx]
	}
	return account, ""
}

func vssQueryScheduleTasks(target *vssRemoteTarget) ([]vssScheduleTask, error) {
	svc, err := vssOpenTaskService(target)
	if err != nil {
		return nil, err
	}
	defer vssReleaseObject(svc)

	folders := []string{`\`, `\Microsoft\Windows\ShadowCopy`}
	seen := map[string]bool{}
	var out []vssScheduleTask

	for i, folderPath := range folders {
		bstrPath, err := vssAllocBSTR(folderPath)
		if err != nil {
			continue
		}
		var folder unsafe.Pointer
		_, err = vssComCall(svc, vssTaskServiceGetFolderSlot, bstrPath, uintptr(unsafe.Pointer(&folder)))
		vssFreeBSTR(bstrPath)
		if err != nil || folder == nil {
			if i == 0 {
				return nil, err
			}
			continue
		}
		tasks, readErr := vssReadFolderShadowTasks(folder)
		vssReleaseObject(folder)
		if readErr != nil && i == 0 {
			return nil, readErr
		}
		for _, t := range tasks {
			key := strings.ToLower(t.TaskName)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func vssReadFolderShadowTasks(folder unsafe.Pointer) ([]vssScheduleTask, error) {
	var coll unsafe.Pointer
	if _, err := vssComCall(folder, vssTaskFolderGetTasksSlot, uintptr(vssTaskEnumHidden), uintptr(unsafe.Pointer(&coll))); err != nil {
		return nil, err
	}
	if coll == nil {
		return nil, nil
	}
	defer vssReleaseObject(coll)

	var count int32
	if _, err := vssComCall(coll, vssTaskCollCountSlot, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	var out []vssScheduleTask
	for i := int32(1); i <= count; i++ {
		idx := vssComVariant{vt: vssVariantI4, val: uintptr(i)}
		var task unsafe.Pointer
		if _, err := vssComCall(coll, vssTaskCollItemSlot, uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&task))); err != nil || task == nil {
			continue
		}
		t := vssInspectRegisteredTask(task)
		vssReleaseObject(task)
		if t != nil {
			out = append(out, *t)
		}
	}
	return out, nil
}

func vssInspectRegisteredTask(task unsafe.Pointer) *vssScheduleTask {
	var namePtr *uint16
	if _, err := vssComCall(task, vssTaskGetNameSlot, uintptr(unsafe.Pointer(&namePtr))); err != nil || namePtr == nil {
		return nil
	}
	name := windows.UTF16PtrToString(namePtr)
	vssFreeBSTRPtr(namePtr)

	var enabledRaw int16
	hasEnabled := false
	if _, err := vssComCall(task, vssTaskGetEnabledSlot, uintptr(unsafe.Pointer(&enabledRaw))); err == nil {
		hasEnabled = true
	}

	var xmlPtr *uint16
	xmlText := ""
	if _, err := vssComCall(task, vssTaskGetXmlSlot, uintptr(unsafe.Pointer(&xmlPtr))); err == nil && xmlPtr != nil {
		xmlText = windows.UTF16PtrToString(xmlPtr)
		vssFreeBSTRPtr(xmlPtr)
	}

	lowName := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasPrefix(lowName, "shadowcopyvolume") && !vssTaskNamePattern.MatchString(name) {
		return nil
	}
	parsed, ok := vssParseScheduleTaskXML(name, xmlText)
	if !ok {
		parsed = vssScheduleTask{
			TaskName: name,
			Enabled:  true,
		}
		if m := vssTaskNamePattern.FindStringSubmatch(name); len(m) > 1 {
			parsed.VolumeGUID = vssCanonicalVolumeGUID(m[1])
		}
	}
	if hasEnabled {
		parsed.Enabled = enabledRaw != 0
		parsed.Summary = vssFormatScheduleSummary(parsed.Triggers, parsed.Enabled)
	}
	return &parsed
}

func vssSetDiffAreaCapWithCOM(target *vssRemoteTarget, volume string, maxBytes int64) error {
	volGUID, totalBytes, err := vssResolveVolumeForCap(target, volume)
	if err != nil {
		return err
	}
	normalized, err := vssNormalizeCapBytes(maxBytes, totalBytes)
	if err != nil {
		return err
	}
	diffMgmt, err := vssOpenDiffMgmt(target)
	if err != nil {
		return err
	}
	defer vssReleaseObject(diffMgmt)

	origPtr, err := windows.UTF16PtrFromString(volGUID)
	if err != nil {
		return err
	}
	diffVol := volGUID
	existing, _ := vssQueryDiffAreaForVol(diffMgmt, target, &vssVolumeAudit{VolumeGUID: volGUID, Letter: vssDriveLetterUpper(volume)})
	hasExisting := existing != nil
	if hasExisting && existing.DiffVolume != "" {
		if canon := vssCanonicalVolumeGUID(existing.DiffVolume); canon != "" {
			diffVol = canon
		}
	}
	diffPtr, err := windows.UTF16PtrFromString(diffVol)
	if err != nil {
		return err
	}

	code, err := vssComCall(
		diffMgmt,
		vssDiffChangeMaxSizeSlot,
		uintptr(unsafe.Pointer(origPtr)),
		uintptr(unsafe.Pointer(diffPtr)),
		uintptr(normalized),
	)
	if err == nil {
		return nil
	}
	if code == vssErrObjectNotFound || !hasExisting {
		addCode, addErr := vssComCall(
			diffMgmt,
			vssDiffAddSlot,
			uintptr(unsafe.Pointer(origPtr)),
			uintptr(unsafe.Pointer(diffPtr)),
			uintptr(normalized),
		)
		if addErr == nil {
			return nil
		}
		if target != nil && target.server != "" {
			return vssFriendlyRemoteError(addCode, target.server)
		}
		return addErr
	}
	if target != nil && target.server != "" {
		return vssFriendlyRemoteError(code, target.server)
	}
	return err
}

func vssResolveVolumeForCap(target *vssRemoteTarget, volume string) (volGUID string, totalBytes int64, err error) {
	if g := vssCanonicalVolumeGUID(volume); g != "" {
		if target == nil || target.server == "" {
			localVols, err := vssEnumLocalVolumes()
			if err == nil {
				for _, v := range localVols {
					if v.VolumeGUID == g {
						return v.VolumeGUID, v.TotalBytes, nil
					}
				}
			}
			return g, 0, nil
		}
		remoteVols, err := vssEnumRemoteVolumes(target)
		if err == nil {
			for _, v := range remoteVols {
				if v.VolumeGUID == g {
					return v.VolumeGUID, v.TotalBytes, nil
				}
			}
		}
		return g, 0, nil
	}

	letter := vssDriveLetterUpper(volume)
	if letter == "" {
		return "", 0, errors.New("pick a drive letter or volume to configure shadow storage")
	}
	var vols []vssVolumeAudit
	if target != nil && target.server != "" {
		vols, err = vssEnumRemoteVolumes(target)
	} else {
		vols, err = vssEnumLocalVolumes()
	}
	if err != nil {
		return "", 0, err
	}
	for _, v := range vols {
		if vssDriveLetterUpper(v.Letter) == letter && v.VolumeGUID != "" {
			return v.VolumeGUID, v.TotalBytes, nil
		}
	}
	return "", 0, fmt.Errorf("drive %s: was not found as a fixed NTFS volume", letter)
}
