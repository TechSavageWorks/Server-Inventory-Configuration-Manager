//go:build windows

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	ioctlDiskGetDriveLayoutEx = 0x00070050

	virtualStorageTypeDeviceVHDX    = 3
	virtualDiskAccessAttachRO       = 0x00010000
	virtualDiskAccessDetach         = 0x00040000
	virtualDiskAccessGetInfo        = 0x00080000
	attachVirtualDiskFlagReadOnly   = 0x00000001
	attachVirtualDiskFlagNoDriveLtr = 0x00000002
)

var (
	permKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	permIsNativeVhdBootProc   = permKernel32.NewProc("IsNativeVhdBoot")
	permSetVolumeMountPointW  = permKernel32.NewProc("SetVolumeMountPointW")
	permGetTickCount64        = permKernel32.NewProc("GetTickCount64")
	permDelVolumeMountPointW  = permKernel32.NewProc("DeleteVolumeMountPointW")
	permAdvapi32              = windows.NewLazySystemDLL("advapi32.dll")
	permGetFileSecurityW      = permAdvapi32.NewProc("GetFileSecurityW")
	permSetFileSecurityW      = permAdvapi32.NewProc("SetFileSecurityW")
	permVirtdiskDLL           = windows.NewLazySystemDLL("virtdisk.dll")
	permOpenVirtualDiskProc   = permVirtdiskDLL.NewProc("OpenVirtualDisk")
	permAttachVirtualDiskProc = permVirtdiskDLL.NewProc("AttachVirtualDisk")
	permDetachVirtualDiskProc = permVirtdiskDLL.NewProc("DetachVirtualDisk")
	permGetVirtDiskPhysProc   = permVirtdiskDLL.NewProc("GetVirtualDiskPhysicalPath")
)

var permMicrosoftVendorGUID = windows.GUID{
	Data1: 0xEC984AEC,
	Data2: 0xA0F9,
	Data3: 0x47E9,
	Data4: [8]byte{0x90, 0x1F, 0x71, 0x41, 0x5A, 0x66, 0x34, 0x5B},
}

func permIsNativeVHDBoot() bool {
	if permIsNativeVhdBootProc.Find() != nil {
		return false
	}
	var native int32
	r, _, _ := permIsNativeVhdBootProc.Call(uintptr(unsafe.Pointer(&native)))
	return r != 0 && native != 0
}

func permNewMarker() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (a *application) bhPermanentRecordPath() string {
	return filepath.Join(a.update.appDataRoot, "Replication", "boothere-permanent.json")
}

func (a *application) bhLoadPermanentRecord() *bhPermanentRecord {
	data, err := os.ReadFile(a.bhPermanentRecordPath())
	if err != nil {
		return nil
	}
	var r bhPermanentRecord
	if json.Unmarshal(data, &r) != nil {
		return nil
	}
	return &r
}

func (a *application) bhSavePermanentRecord(r bhPermanentRecord) error {
	path := a.bhPermanentRecordPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tmp, path)
}

func permSystemDriveRoot() string {
	sys := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	if sys == "" {
		sys = "C:"
	}
	return sys + `\`
}

// bhRefreshPermanentRecord reconciles boothere-permanent.json with the WinRE
// permanent-done.json / permanent-failed.json markers on disk so booting into
// the physical OS or rolling back into the VHD updates state automatically.
func (a *application) bhRefreshPermanentRecord() *bhPermanentRecord {
	rec := a.bhLoadPermanentRecord()
	runningFromVHD := permIsNativeVHDBoot()

	if !runningFromVHD {
		sysRoot := permSystemDriveRoot()
		dir := permDir(sysRoot)
		donePath := filepath.Join(dir, "permanent-done.json")
		resPath := filepath.Join(dir, "permanent-result.json")
		if _, err := os.Stat(donePath); err == nil {
			var plan permPlan
			var res permResult
			if data, rErr := os.ReadFile(donePath); rErr == nil {
				_ = json.Unmarshal(trimBOM(data), &plan)
			}
			if data, rErr := os.ReadFile(resPath); rErr == nil {
				_ = json.Unmarshal(trimBOM(data), &res)
			}
			if rec == nil && plan.Marker != "" {
				// Recovered from another user profile on the newly booted physical server.
				rec = &bhPermanentRecord{
					State:       "booted",
					Marker:      plan.Marker,
					BootVHDX:    permUnderRoot(sysRoot, plan.BootVHDX),
					BootVHDXRel: plan.BootVHDX,
					HostVolume:  strings.TrimRight(sysRoot, `\`),
					VHDEntry:    plan.VHDEntry,
					PermEntry:   plan.PermEntry,
					PermOptions: plan.PermOptions,
					PhysEntry:   res.PhysEntry,
					Before:      res.Before,
					PreparedAt:  time.Now().UTC(),
					BootedAt:    permOSStartedAt(),
				}
				if at, pErr := time.Parse(time.RFC3339, plan.PreparedAt); pErr == nil {
					rec.PreparedAt = at
				}
				// Load any recorded data disk VHDX paths from ProgramData backup.
				undoPath := filepath.Join(os.Getenv("ProgramData"), permFinishFolder, "Backup", "undo-data.json")
				if uData, uErr := os.ReadFile(undoPath); uErr == nil {
					var mappings []bhPermDataMapping
					if json.Unmarshal(trimBOM(uData), &mappings) == nil {
						rec.DataDisks = mappings
					}
				}
				_ = a.bhSavePermanentRecord(*rec)
			} else if rec != nil && (rec.State == "prepared" || rec.State == "failed") && (plan.Marker == "" || strings.EqualFold(plan.Marker, rec.Marker)) && (res.OK || res.Marker == "") {
				rec.State = "booted"
				rec.Error = ""
				rec.PutBack = false
				if res.Before != "" {
					rec.Before = res.Before
				}
				if res.PhysEntry != "" {
					rec.PhysEntry = res.PhysEntry
				}
				// Rule 354: the start time comes from this Windows, not from the
				// Windows Recovery clock, which can be hours off.
				rec.BootedAt = permOSStartedAt()
				_ = a.bhSavePermanentRecord(*rec)
			}
		}
		return rec
	}

	// Running from VHD: if prepared, check whether WinRE wrote permanent-failed.json.
	if rec != nil && rec.State == "prepared" && !rec.Removed {
		var roots []string
		if rec.HostVolume != "" {
			roots = append(roots, strings.TrimRight(rec.HostVolume, `\`)+`\`)
		}
		for c := 'C'; c <= 'Z'; c++ {
			r := string(c) + `:\`
			if len(roots) == 0 || !strings.EqualFold(r, roots[0]) {
				roots = append(roots, r)
			}
		}
		for _, root := range roots {
			dir := permDir(root)
			failPath := filepath.Join(dir, "permanent-failed.json")
			if data, err := os.ReadFile(failPath); err == nil {
				var plan permPlan
				if json.Unmarshal(trimBOM(data), &plan) == nil && strings.EqualFold(plan.Marker, rec.Marker) {
					var res permResult
					if rData, rErr := os.ReadFile(filepath.Join(dir, "permanent-result.json")); rErr == nil {
						_ = json.Unmarshal(trimBOM(rData), &res)
					}
					rec.State = "failed"
					rec.Error = res.Error
					if rec.Error == "" {
						rec.Error = "The offline move in Windows Recovery did not complete."
					}
					rec.PutBack = res.PutBack
					rec.Before = res.Before
					_ = a.bhSavePermanentRecord(*rec)
					break
				}
			}
		}
	}
	return rec
}

// bhPermanentOldFiles resolves any recorded old .vhdx files that still exist on
// disk so the UI and cleanup-permanent know what remains.
func bhPermanentOldFiles(rec *bhPermanentRecord) []string {
	if rec == nil || rec.Cleaned {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || !strings.HasSuffix(strings.ToLower(p), ".vhdx") {
			return
		}
		low := strings.ToLower(p)
		if seen[low] {
			return
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			seen[low] = true
			out = append(out, p)
		}
	}
	sysRoot := strings.TrimRight(permSystemDriveRoot(), `\`)
	if rec.BootVHDXRel != "" {
		rel := strings.TrimLeft(strings.ReplaceAll(rec.BootVHDXRel, "/", `\`), `\`)
		add(filepath.Join(sysRoot+`\`, rel))
	}
	add(rec.BootVHDX)
	for _, d := range rec.DataDisks {
		if d.Relative != "" {
			rel := strings.TrimLeft(strings.ReplaceAll(d.Relative, "/", `\`), `\`)
			// Check SystemDrive first (same host volume) and all fixed drives.
			add(filepath.Join(sysRoot+`\`, rel))
		}
		add(d.Image)
	}
	return out
}

func (a *application) bhPermanentStateLocked() bhPermanentStateView {
	running := ""
	if strings.HasSuffix(a.boothere.running, "-permanent") {
		running = a.boothere.running
	}
	return bhPermanentStateView{
		Check:   a.boothere.permCheck,
		Running: running,
		Lines:   append([]string{}, a.boothere.permLines...),
		LastErr: a.boothere.permErr,
	}
}

func (a *application) bhPermLine(line string) {
	a.vmwareLog("Make permanent: %s", line)
	a.boothere.mu.Lock()
	a.boothere.permLines = append(a.boothere.permLines, line)
	if len(a.boothere.permLines) > 200 {
		a.boothere.permLines = a.boothere.permLines[len(a.boothere.permLines)-200:]
	}
	a.boothere.mu.Unlock()
}

func (a *application) bhPermFinish(check *bhPermCheckResult, message string) {
	a.boothere.mu.Lock()
	a.boothere.running = ""
	if check != nil {
		a.boothere.permCheck = check
	}
	a.boothere.permErr = message
	a.boothere.mu.Unlock()
}

func (a *application) bhRunPermanentCheck(folder string) {
	img := filepath.Join(folder, "check.vhdx")
	result, err := a.bhScript("CheckPermanent", img, "", "", nil)
	var check *bhPermCheckResult
	if result != nil && result.PermCheck != nil {
		check = result.PermCheck
	}
	a.bhPermFinish(check, errText(err))
}

func (a *application) bhStartPreparePermanent(mappings []bhPermMappingInput, confirmDisks []int) (int, *userMsg) {
	if !permIsNativeVHDBoot() {
		return http.StatusBadRequest, &userMsg{Say: "This computer is not running from a virtual disk copy now.", Do: "Start from the virtual disk copy first, then make it permanent."}
	}
	if rec := a.bhRefreshPermanentRecord(); rec != nil && rec.State == "prepared" && !rec.Removed {
		return http.StatusConflict, &userMsg{Say: "This computer is already prepared to make the move permanent.", Do: "Restart to finish moving onto its physical disks, or undo that preparation first."}
	}
	a.boothere.mu.Lock()
	if a.boothere.running != "" {
		a.boothere.mu.Unlock()
		return http.StatusConflict, &userMsg{Say: "Another operation on this computer's copy is running now.", Do: "Wait for it to finish."}
	}
	existingCheck := a.boothere.permCheck
	a.boothere.running, a.boothere.permLines, a.boothere.permErr = "prepare-permanent", nil, ""
	a.boothere.mu.Unlock()

	if existingCheck != nil {
		if _, m := bhPermValidateMappings(existingCheck, mappings, confirmDisks); m != nil {
			a.bhPermFinish(nil, m.Text())
			return http.StatusBadRequest, m
		}
	}
	if !a.beginCriticalOperation() {
		a.bhPermFinish(nil, "An update is being installed.")
		return http.StatusConflict, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."}
	}
	go a.bhRunPreparePermanent(mappings, confirmDisks)
	return 0, nil
}

func (a *application) bhRunPreparePermanent(mappings []bhPermMappingInput, confirmDisks []int) {
	defer a.endCriticalOperation()
	exe, err := os.Executable()
	if err != nil {
		a.bhPermFinish(nil, "This application's executable path could not be read: "+err.Error())
		return
	}
	marker, err := permNewMarker()
	if err != nil {
		a.bhPermFinish(nil, "Could not generate a move marker: "+err.Error())
		return
	}
	checkRes, checkErr := a.bhScript("CheckPermanent", exe, "", "", nil)
	if checkErr != nil {
		var chk *bhPermCheckResult
		if checkRes != nil {
			chk = checkRes.PermCheck
		}
		a.bhPermFinish(chk, checkErr.Error())
		return
	}
	if checkRes == nil || checkRes.PermCheck == nil {
		a.bhPermFinish(nil, "Checking this computer returned no result.")
		return
	}
	check := checkRes.PermCheck
	validated, msg := bhPermValidateMappings(check, mappings, confirmDisks)
	if msg != nil {
		a.bhPermFinish(check, msg.Text())
		return
	}

	input := map[string]any{
		"exe":          exe,
		"marker":       marker,
		"mappings":     mappings,
		"confirmDisks": confirmDisks,
	}
	result, err := a.bhScript("PreparePermanent", check.BootVHDX, "", "", input)
	if err != nil {
		a.bhPermFinish(check, err.Error())
		return
	}

	rec := bhPermanentRecord{
		State:       "prepared",
		Marker:      marker,
		BootVHDX:    check.BootVHDX,
		BootVHDXRel: check.BootVHDXRel,
		HostVolume:  check.HostVolume,
		VHDEntry:    check.VHDEntry,
		PermEntry:   result.Entry,
		PermOptions: result.Options,
		DataDisks:   validated,
		PreparedAt:  time.Now().UTC(),
		PreparedBy:  a.signedInAccount,
	}
	if len(result.DataMappings) > 0 {
		rec.DataDisks = result.DataMappings
	}
	if err := a.bhSavePermanentRecord(rec); err != nil {
		a.bhPermLine("Prepared, but the record of the permanent move could not be saved (" + err.Error() + "), so the finish and clean-up steps after the restart cannot run. Choose Prepare again to retry before you restart " + vmNonEmpty(a.computerName, "this computer") + ".")
	} else {
		a.bhPermLine("Ready. Restart " + vmNonEmpty(a.computerName, "this computer") + " to finish moving onto its physical disks.")
	}
	a.bhPermFinish(check, "")
}

func (a *application) bhUndoPermanent() (bool, *userMsg) {
	rec := a.bhRefreshPermanentRecord()
	runningFromVHD := permIsNativeVHDBoot()
	if m := bhPermUndoAllowed(rec, runningFromVHD); m != nil {
		return false, m
	}
	a.boothere.mu.Lock()
	if a.boothere.running != "" {
		a.boothere.mu.Unlock()
		return false, &userMsg{Say: "Another operation on this computer's copy is running now.", Do: "Wait for it to finish."}
	}
	a.boothere.running, a.boothere.permLines, a.boothere.permErr = "undo-permanent", nil, ""
	a.boothere.mu.Unlock()
	if !a.beginCriticalOperation() {
		a.bhPermFinish(nil, "An update is being installed.")
		return false, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."}
	}
	defer a.endCriticalOperation()

	input := map[string]any{
		"vhdEntry":    rec.VHDEntry,
		"permEntry":   rec.PermEntry,
		"permOptions": rec.PermOptions,
		"hostVolume":  rec.HostVolume,
		"dataDisks":   rec.DataDisks,
	}
	img := rec.BootVHDX
	if img == "" {
		img = "none"
	}
	result, err := a.bhScript("UndoPermanent", img, rec.PermEntry, "", input)
	if err != nil {
		a.bhPermFinish(nil, err.Error())
		return false, &userMsg{Say: "The permanent move preparation could not be undone.", Details: err.Error()}
	}
	rec.State = "undone"
	rec.Removed = true
	rec.Error = ""
	_ = a.bhSavePermanentRecord(*rec)
	a.bhPermFinish(nil, "")
	return result.Removed, nil
}

func (a *application) bhCleanupPermanent(receiver *vmReceiver) ([]string, bool, *userMsg) {
	perm := a.bhRefreshPermanentRecord()
	bhRec := a.bhLoadRecord()
	runningFromVHD := permIsNativeVHDBoot()
	if m := bhPermCleanupAllowed(perm, bhRec, runningFromVHD); m != nil {
		return nil, false, m
	}
	a.boothere.mu.Lock()
	if a.boothere.running != "" {
		a.boothere.mu.Unlock()
		return nil, false, &userMsg{Say: "Another operation on this computer's copy is running now.", Do: "Wait for it to finish."}
	}
	a.boothere.running, a.boothere.permLines, a.boothere.permErr = "cleanup-permanent", nil, ""
	a.boothere.mu.Unlock()
	if !a.beginCriticalOperation() {
		a.bhPermFinish(nil, "An update is being installed.")
		return nil, false, &userMsg{Say: "An update is being installed.", Do: "Try again after it finishes."}
	}
	defer a.endCriticalOperation()

	var vhdxPaths []string
	vhdxPaths = append(vhdxPaths, bhPermanentOldFiles(perm)...)
	var dataList []map[string]string
	for _, d := range perm.DataDisks {
		dataList = append(dataList, map[string]string{
			"image":        d.Image,
			"relative":     d.Relative,
			"hostVolumeId": d.HostVolumeID,
		})
	}
	input := map[string]any{
		"vhdEntry":    perm.VHDEntry,
		"bootVhdxRel": perm.BootVHDXRel,
		"vhdxPaths":   vhdxPaths,
		"dataDisks":   dataList,
	}
	result, err := a.bhScript("CleanupPermanent", perm.BootVHDX, perm.VHDEntry, "", input)
	if err != nil {
		a.bhPermFinish(nil, err.Error())
		return nil, false, &userMsg{Say: "The old virtual disk copies could not be removed.", Details: err.Error()}
	}
	perm.State = "cleaned"
	perm.Cleaned = true
	perm.Removed = true
	perm.CleanedAt = time.Now().UTC()
	_ = a.bhSavePermanentRecord(*perm)
	if bhRec != nil && !bhRec.Removed {
		bhRec.Removed = true
		_ = a.bhSaveRecord(*bhRec)
		if receiver != nil {
			receiver.Release(bhRec.Copies())
		}
	}
	a.bhPermFinish(nil, "")
	return result.Deleted, result.Removed, nil
}

// runPermanentSystem is `--permanent-system <marker>`, invoked inside Windows Recovery.
func runPermanentSystem(args []string) int {
	if len(args) < 1 || !sfMarkerPattern.MatchString(args[0]) {
		return 2
	}
	var roots []string
	for c := 'C'; c <= 'Z'; c++ {
		roots = append(roots, string(c)+`:\`)
	}
	root, _ := permFindRoot(roots, args[0])
	if root == "" {
		return 3
	}
	logPath := filepath.Join(permDir(root), "permanent.log")
	log := func(line string) {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			fmt.Fprintf(f, "%s %s\r\n", uiLogStamp(time.Now()), line)
			f.Close()
		}
	}
	ops := &permWindowsOps{log: log, dir: permDir(root)}
	if permRunOffline(root, args[0], time.Now(), ops, log).OK {
		return 0
	}
	return 1
}

type permWindowsOps struct {
	log func(string)
	dir string
}

type permVirtualStorageType struct {
	DeviceID uint32
	VendorID windows.GUID
}

type permOpenVirtualDiskParametersV1 struct {
	Version  uint32
	RWDepth  uint32
	Reserved [16]byte
}

type permAttachVirtualDiskParametersV1 struct {
	Version  uint32
	Reserved uint32
}

func (o *permWindowsOps) AttachVHDXReadOnly(vhdxPath string) (string, func(), error) {
	pathPtr, err := windows.UTF16PtrFromString(vhdxPath)
	if err != nil {
		return "", nil, err
	}
	storage := permVirtualStorageType{
		DeviceID: virtualStorageTypeDeviceVHDX,
		VendorID: permMicrosoftVendorGUID,
	}
	params := permOpenVirtualDiskParametersV1{Version: 1}
	var handle windows.Handle
	mask := uintptr(virtualDiskAccessAttachRO | virtualDiskAccessDetach | virtualDiskAccessGetInfo)
	r, _, _ := permOpenVirtualDiskProc.Call(
		uintptr(unsafe.Pointer(&storage)),
		uintptr(unsafe.Pointer(pathPtr)),
		mask,
		0,
		uintptr(unsafe.Pointer(&params)),
		uintptr(unsafe.Pointer(&handle)),
	)
	if r != 0 {
		return "", nil, fmt.Errorf("OpenVirtualDisk returned error %d", r)
	}

	attachParams := permAttachVirtualDiskParametersV1{Version: 1}
	r, _, _ = permAttachVirtualDiskProc.Call(
		uintptr(handle),
		0,
		uintptr(attachVirtualDiskFlagReadOnly|attachVirtualDiskFlagNoDriveLtr),
		0,
		uintptr(unsafe.Pointer(&attachParams)),
		0,
	)
	if r != 0 {
		_ = windows.CloseHandle(handle)
		return "", nil, fmt.Errorf("AttachVirtualDisk returned error %d", r)
	}

	cleanupHandle := func() {
		_, _, _ = permDetachVirtualDiskProc.Call(uintptr(handle), 0, 0)
		_ = windows.CloseHandle(handle)
	}

	buf := make([]uint16, 260)
	sizeBytes := uint32(len(buf) * 2)
	r, _, _ = permGetVirtDiskPhysProc.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&sizeBytes)),
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r != 0 {
		cleanupHandle()
		return "", nil, fmt.Errorf("GetVirtualDiskPhysicalPath returned error %d", r)
	}
	physPath := windows.UTF16ToString(buf)
	if !strings.HasPrefix(strings.ToLower(physPath), `\\.\physicaldrive`) {
		cleanupHandle()
		return "", nil, fmt.Errorf("unexpected virtual disk physical path %q", physPath)
	}
	diskNum, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(physPath), `\\.\physicaldrive`))
	if err != nil {
		cleanupHandle()
		return "", nil, err
	}

	// Ensure the read-only virtual disk is online so WinPE sees its volumes.
	if err := permBringDiskOnline(diskNum); err != nil && o.log != nil {
		o.log("Virtual disk online note: " + err.Error())
	}

	// Wait briefly for MountMgr / PnP to publish the volume(s) on this virtual
	// disk. Rule 347: the copy's volume gets a spare drive letter, never a
	// folder mount point. A folder mount point is a reparse point, and
	// Robocopy's /SJ copies it as a link, so nothing was copied (rehearsal
	// run 3, Part 7).
	if o.log != nil {
		o.log("Virtual disk attached as disk " + strconv.Itoa(diskNum) + ".")
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		vols, vErr := permVolumesOnDisk(diskNum)
		if vErr == nil {
			for _, vol := range vols {
				letter := permFreeDriveLetter()
				if letter == "" {
					cleanupHandle()
					return "", nil, errors.New("no drive letter is free to open the virtual disk copy")
				}
				mountRoot := letter + `\`
				if err := permSetMountPoint(mountRoot, vol); err != nil {
					continue
				}
				if _, sErr := os.Stat(filepath.Join(mountRoot, "Windows", "System32", "config", "SYSTEM")); sErr == nil {
					if o.log != nil {
						o.log("Virtual disk copy opened as " + letter + ".")
					}
					detach := func() {
						_ = permRemoveMountPoint(mountRoot)
						cleanupHandle()
					}
					return mountRoot, detach, nil
				}
				_ = permRemoveMountPoint(mountRoot)
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	cleanupHandle()
	return "", nil, fmt.Errorf("no Windows volume became readable on attached virtual disk %s", vhdxPath)
}

// permFreeDriveLetter returns a drive letter ("T:") no volume uses, from Z
// down to D, or "" when every letter is taken (rule 347).
func permFreeDriveLetter() string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return ""
	}
	return permPickFreeLetter(mask)
}

func permBringDiskOnline(number int) error {
	return vmSetDiskOnline(number, diskAttributeOffline, false)
}

// vmSetDiskOnline clears attributes of an offline disk. Windows takes the
// request only from a handle that may write. keep makes it last after a
// restart.
func vmSetDiskOnline(number int, clear uint64, keep bool) error {
	h, err := vmOpenDiskHandle(number, true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	attrs := make([]byte, 16)
	if _, err := vmDeviceIoControl(h, ioctlDiskGetDiskAttributes, nil, attrs); err != nil {
		return err
	}
	if binary.LittleEndian.Uint64(attrs[8:16])&diskAttributeOffline == 0 {
		return nil
	}
	set := make([]byte, 40)
	binary.LittleEndian.PutUint32(set[0:4], 40)
	if keep {
		set[4] = 1
	}
	binary.LittleEndian.PutUint64(set[8:16], 0)
	binary.LittleEndian.PutUint64(set[16:24], clear)
	if _, err = vmDeviceIoControl(h, ioctlDiskSetDiskAttributes, set, nil); err != nil {
		return err
	}
	_, _ = vmDeviceIoControl(h, ioctlDiskUpdateProperties, nil, nil)
	return nil
}

func permVolumesOnDisk(diskNum int) ([]string, error) {
	buf := make([]uint16, 260)
	h, err := windows.FindFirstVolume(&buf[0], uint32(len(buf)))
	if err != nil {
		return nil, err
	}
	defer windows.FindVolumeClose(h)

	var out []string
	for {
		vol := windows.UTF16ToString(buf)
		if nums, nErr := vmVolumeDiskNumbers(vol); nErr == nil {
			for _, n := range nums {
				if n == diskNum {
					out = append(out, vol)
					break
				}
			}
		}
		err = windows.FindNextVolume(h, &buf[0], uint32(len(buf)))
		if err != nil {
			break
		}
	}
	return out, nil
}

func permSetMountPoint(folder, volumeGUID string) error {
	mp := strings.TrimRight(folder, `\`) + `\`
	vol := strings.TrimRight(volumeGUID, `\`) + `\`
	mpPtr, err := windows.UTF16PtrFromString(mp)
	if err != nil {
		return err
	}
	volPtr, err := windows.UTF16PtrFromString(vol)
	if err != nil {
		return err
	}
	r, _, callErr := permSetVolumeMountPointW.Call(uintptr(unsafe.Pointer(mpPtr)), uintptr(unsafe.Pointer(volPtr)))
	if r == 0 {
		return callErr
	}
	return nil
}

func permRemoveMountPoint(folder string) error {
	mp := strings.TrimRight(folder, `\`) + `\`
	mpPtr, err := windows.UTF16PtrFromString(mp)
	if err != nil {
		return err
	}
	r, _, callErr := permDelVolumeMountPointW.Call(uintptr(unsafe.Pointer(mpPtr)))
	if r == 0 {
		return callErr
	}
	return nil
}

func permRobocopyPathArg(p string) string {
	p = strings.TrimSpace(p)
	if len(p) == 3 && p[1] == ':' && p[2] == '\\' {
		// Avoid trailing backslash quoting issues in robocopy while keeping drive root semantics.
		return p + "."
	}
	return strings.TrimRight(p, `\`)
}

func permRobocopySupportsLinks(robocopy string) bool {
	cmd := exec.Command(robocopy, "/?")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, _ := cmd.CombinedOutput()
	up := bytes.ToUpper(out)
	return bytes.Contains(up, []byte("/SJ")) && bytes.Contains(up, []byte("/SL"))
}

func (o *permWindowsOps) CopySystem(srcRoot, hostRoot string, protect []string) error {
	robocopy := filepath.Join(os.Getenv("SystemRoot"), "System32", "Robocopy.exe")
	args := []string{
		permRobocopyPathArg(srcRoot),
		permRobocopyPathArg(hostRoot),
		"/E", "/B", "/COPYALL", "/DCOPY:DAT",
	}
	if permRobocopySupportsLinks(robocopy) {
		args = append(args, "/SJ", "/SL")
	} else {
		args = append(args, "/XJ")
	}
	// Rule 349: root items are left out by full path. A bare name such as
	// "Boot" or "bootmgr" matches at every depth and dropped Windows\Boot,
	// which bcdboot needs.
	dirs, files := permRootExcludes(srcRoot, protect)
	args = append(args, "/R:1", "/W:1", "/MT:16", "/XD")
	args = append(args, dirs...)
	// Rule 348: App Execution Alias stubs cannot be read outside their own
	// Windows (error 1920); Windows creates them again.
	args = append(args, permAliasFolders(srcRoot)...)
	args = append(args, "/XF")
	args = append(args, files...)
	args = append(args, "/NP", "/NDL", "/NFL", "/BYTES")
	cmd := exec.Command(robocopy, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	runErr := cmd.Run()
	_ = os.WriteFile(filepath.Join(o.dir, "permanent-robocopy.log"), output.Bytes(), 0600)
	code := -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if code < 0 || code >= 8 {
		if runErr != nil {
			return fmt.Errorf("robocopy exited with code %d: %w", code, runErr)
		}
		return fmt.Errorf("robocopy exited with code %d", code)
	}
	// Rule 347: a copy that brought no Windows is a failure, whatever
	// Robocopy's exit code says.
	if _, err := os.Stat(filepath.Join(hostRoot, "Windows", "System32", "config", "SYSTEM")); err != nil {
		return errors.New("the copy did not bring the moved server's Windows onto " + strings.TrimRight(hostRoot, `\`) + " (see permanent-robocopy.log)")
	}
	// Rule 349: bcdboot copies the boot files from Windows\Boot.
	if _, err := os.Stat(filepath.Join(hostRoot, "Windows", "Boot", "EFI", "bootmgfw.efi")); err != nil {
		return errors.New("the copy did not bring the moved server's boot files (Windows\\Boot) onto " + strings.TrimRight(hostRoot, `\`) + " (see permanent-robocopy.log)")
	}
	return nil
}

func (o *permWindowsOps) CopyRootSecurity(srcRoot, hostRoot string) error {
	info := uint32(windows.DACL_SECURITY_INFORMATION)
	src, err := windows.UTF16PtrFromString(strings.TrimRight(srcRoot, `\`) + `\`)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(strings.TrimRight(hostRoot, `\`) + `\`)
	if err != nil {
		return err
	}
	var need uint32
	permGetFileSecurityW.Call(uintptr(unsafe.Pointer(src)), uintptr(info), 0, 0, uintptr(unsafe.Pointer(&need)))
	if need == 0 || need > 1<<20 {
		return errors.New("could not read source root security descriptor")
	}
	buf := make([]byte, need)
	if r, _, gErr := permGetFileSecurityW.Call(uintptr(unsafe.Pointer(src)), uintptr(info), uintptr(unsafe.Pointer(&buf[0])), uintptr(need), uintptr(unsafe.Pointer(&need))); r == 0 {
		return gErr
	}
	if r, _, sErr := permSetFileSecurityW.Call(uintptr(unsafe.Pointer(dst)), uintptr(info), uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
		return sErr
	}
	return nil
}

// permLiveVolumeID reads the host volume's MountedDevices binary ID directly
// from its disk extents and partition layout.
func permLiveVolumeID(root string) ([]byte, error) {
	volDev := `\\.\` + strings.TrimRight(strings.TrimSpace(root), `\`)
	volPtr, err := windows.UTF16PtrFromString(volDev)
	if err != nil {
		return nil, err
	}
	vh, err := windows.CreateFile(volPtr, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	extents := make([]byte, 8+24*4)
	_, extErr := vmDeviceIoControl(vh, ioctlVolumeGetVolumeDiskExtents, nil, extents)
	windows.CloseHandle(vh)
	if extErr != nil || binary.LittleEndian.Uint32(extents[0:4]) < 1 {
		return nil, fmt.Errorf("could not read volume extents for %s: %v", root, extErr)
	}
	diskNum := int(binary.LittleEndian.Uint32(extents[8:12]))
	partStart := int64(binary.LittleEndian.Uint64(extents[16:24]))

	dh, err := vmOpenDiskHandle(diskNum, false)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(dh)
	layout := make([]byte, 48+144*128)
	returned, err := vmDeviceIoControl(dh, ioctlDiskGetDriveLayoutEx, nil, layout)
	if err != nil || returned < 48 {
		return nil, fmt.Errorf("could not read partition layout of disk %d: %v", diskNum, err)
	}
	id, err := permVolumeIDFromLayout(layout[:returned], partStart)
	if err != nil {
		return nil, fmt.Errorf("disk %d: %v", diskNum, err)
	}
	return id, nil
}

func (o *permWindowsOps) SetMountedDevicesC(hostRoot, hostVolumeIDBase64 string) error {
	var wantID []byte
	if hostVolumeIDBase64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(hostVolumeIDBase64)
		if err != nil {
			return err
		}
		wantID = decoded
	}
	if liveID, err := permLiveVolumeID(hostRoot); err == nil && len(liveID) > 0 {
		if len(wantID) > 0 && !bytes.Equal(wantID, liveID) {
			return errors.New("the target host volume identity did not match permanent.json")
		}
		wantID = liveID
	}
	if len(wantID) == 0 {
		return errors.New("no host volume identity was available for MountedDevices")
	}

	regExe := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	hivePath := filepath.Join(hostRoot, "Windows", "System32", "config", "SYSTEM")
	hiveName := "SIMMPerm_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	loadCmd := exec.Command(regExe, "load", `HKLM\`+hiveName, hivePath)
	loadCmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if out, err := loadCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("reg load failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	defer func() {
		runtime.GC()
		for i := 0; i < 10; i++ {
			unload := exec.Command(regExe, "unload", `HKLM\`+hiveName)
			unload.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
			if unload.Run() == nil {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}()

	key, err := registry.OpenKey(registry.LOCAL_MACHINE, hiveName+`\MountedDevices`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("opening MountedDevices: %w", err)
	}
	defer key.Close()

	names, err := key.ReadValueNames(0)
	if err == nil {
		for _, n := range names {
			if len(n) != 14 || !strings.HasPrefix(n, `\DosDevices\`) || !strings.HasSuffix(n, `:`) {
				continue
			}
			if strings.EqualFold(n, `\DosDevices\C:`) {
				continue
			}
			if val, _, gErr := key.GetBinaryValue(n); gErr == nil && bytes.Equal(val, wantID) {
				_ = key.DeleteValue(n)
			}
		}
	}
	if err := key.SetBinaryValue(`\DosDevices\C:`, wantID); err != nil {
		return fmt.Errorf("setting \\DosDevices\\C: %w", err)
	}
	return nil
}

func (o *permWindowsOps) StageFinishScript(hostRoot string) error {
	permProgramData := filepath.Join(hostRoot, "ProgramData", permFinishFolder)
	policyBackup := filepath.Join(permProgramData, "Policy")
	if err := os.MkdirAll(policyBackup, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(permProgramData, "Finish-Permanent.ps1"), []byte("\ufeff"+bhFinishPermanentScript), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(permProgramData, "Finish-Permanent.cmd"), []byte(bhFinishPermanentCmd), 0600); err != nil {
		return err
	}

	gp := filepath.Join(hostRoot, "Windows", "System32", "GroupPolicy")
	scriptsDir := filepath.Join(gp, "Machine", "Scripts")
	if err := os.MkdirAll(filepath.Join(scriptsDir, "Startup"), 0700); err != nil {
		return err
	}
	iniPath := filepath.Join(scriptsDir, "scripts.ini")
	gptPath := filepath.Join(gp, "gpt.ini")

	// Save backup of scripts.ini and gpt.ini on first staging only.
	for _, item := range []struct{ src, name string }{
		{iniPath, "Machine_Scripts_scripts.ini"},
		{gptPath, "gpt.ini"},
	} {
		dst := filepath.Join(policyBackup, item.name)
		if data, err := os.ReadFile(item.src); err == nil {
			if _, statErr := os.Stat(dst); os.IsNotExist(statErr) {
				_ = os.WriteFile(dst, data, 0600)
			}
		}
	}

	cmdLine := `%ProgramData%\Server Inventory and Migration Manager\Permanent\Finish-Permanent.cmd`
	if err := permAddStartupLine(iniPath, cmdLine, `Finish-Permanent\.cmd`); err != nil {
		return err
	}
	return permUpdateGptIni(gptPath)
}

func permDecodeUTF16OrUTF8(data []byte) string {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE {
		u16 := make([]uint16, (len(data)-2)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(data[2+2*i:])
		}
		return windows.UTF16ToString(u16)
	}
	return string(trimBOM(data))
}

func permEncodeUTF16LE(text string) []byte {
	runes := windows.StringToUTF16(text)
	// Strip trailing NUL added by StringToUTF16
	if len(runes) > 0 && runes[len(runes)-1] == 0 {
		runes = runes[:len(runes)-1]
	}
	out := make([]byte, 2+2*len(runes))
	out[0], out[1] = 0xFF, 0xFE
	for i, r := range runes {
		binary.LittleEndian.PutUint16(out[2+2*i:], r)
	}
	return out
}

func permAddStartupLine(iniPath, command, pattern string) error {
	var lines []string
	if data, err := os.ReadFile(iniPath); err == nil {
		txt := strings.ReplaceAll(permDecodeUTF16OrUTF8(data), "\r\n", "\n")
		if strings.Contains(strings.ToLower(txt), strings.ToLower("Finish-Permanent.cmd")) {
			return nil
		}
		lines = strings.Split(strings.TrimSuffix(txt, "\n"), "\n")
	}
	var out []string
	section := ""
	index := 0
	added := false
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			if strings.EqualFold(section, "Startup") && !added {
				out = append(out, fmt.Sprintf("%dCmdLine=%s", index, command), fmt.Sprintf("%dParameters=", index))
				added = true
			}
			section = strings.TrimSpace(trim[1 : len(trim)-1])
		} else if strings.EqualFold(section, "Startup") {
			if idx := strings.Index(strings.ToLower(trim), "cmdline="); idx > 0 {
				if n, err := strconv.Atoi(trim[:idx]); err == nil && n+1 > index {
					index = n + 1
				}
			}
		}
		out = append(out, line)
	}
	if strings.EqualFold(section, "Startup") && !added {
		out = append(out, fmt.Sprintf("%dCmdLine=%s", index, command), fmt.Sprintf("%dParameters=", index))
		added = true
	}
	if !added {
		out = append(out, "[Startup]", "0CmdLine="+command, "0Parameters=")
	}
	return os.WriteFile(iniPath, permEncodeUTF16LE(strings.Join(out, "\r\n")+"\r\n"), 0600)
}

func permUpdateGptIni(gptPath string) error {
	text := "[General]\r\n"
	if data, err := os.ReadFile(gptPath); err == nil {
		text = permDecodeUTF16OrUTF8(data)
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	version := int64(0)
	hasVer := false
	hasExt := false
	pair := "[{42B5FAAE-6536-11D2-AE5A-0000F87571E3}{40B6664F-4972-11D1-A7CA-0000F87571E3}]"
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		low := strings.ToLower(trim)
		if strings.HasPrefix(low, "version=") {
			if v, err := strconv.ParseInt(strings.TrimSpace(trim[len("version="):]), 10, 64); err == nil {
				version = v
			}
			user := version / 65536
			mach := (version%65536 + 1) % 65536
			lines[i] = fmt.Sprintf("Version=%d", user*65536+mach)
			hasVer = true
		} else if strings.HasPrefix(low, "gpcmachineextensionnames=") {
			val := strings.TrimSpace(trim[len("gpcmachineextensionnames="):])
			if !strings.Contains(strings.ToUpper(val), strings.ToUpper(pair)) {
				val += pair
			}
			lines[i] = "gPCMachineExtensionNames=" + val
			hasExt = true
		}
	}
	if !hasVer {
		lines = append(lines, "Version=1")
	}
	if !hasExt {
		lines = append(lines, "gPCMachineExtensionNames="+pair)
	}
	joined := strings.TrimSpace(strings.Join(lines, "\r\n")) + "\r\n"
	return os.WriteFile(gptPath, permEncodeUTF16LE(joined), 0600)
}

func (o *permWindowsOps) InstallPhysicalBoot(hostRoot, vhdEntry, permEntry, permOptions string) (string, error) {
	bcd := filepath.Join(os.Getenv("SystemRoot"), "System32", "bcdedit.exe")
	bcdboot := filepath.Join(os.Getenv("SystemRoot"), "System32", "bcdboot.exe")
	runTool := func(exe string, args ...string) (string, error) {
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	beforeOut, err := runTool(bcd, "/enum", "osloader", "/v")
	if err != nil {
		return "", fmt.Errorf("bcdedit /enum before bcdboot failed: %v (%s)", err, beforeOut)
	}
	before := bhParseBcdOsloaderEntries(beforeOut)

	// Rule 353: "C:" joined with "Windows" is the drive-relative "C:Windows",
	// which bcdboot turned into a template path that does not exist.
	winDir := permUnderRoot(hostRoot, "Windows")
	if err := o.runBcdboot(runTool, bcdboot, winDir); err != nil {
		return "", err
	}

	afterOut, err := runTool(bcd, "/enum", "osloader", "/v")
	if err != nil {
		return "", fmt.Errorf("bcdedit /enum after bcdboot failed: %v (%s)", err, afterOut)
	}
	after := bhParseBcdOsloaderEntries(afterOut)

	physEntry, err := bhPickPhysicalBootEntry(before, after, hostRoot[:2], vhdEntry, permEntry)
	if err != nil {
		return "", err
	}

	// Keep the VHD fallback entry as {default} until physical boot succeeds!
	if out, err := runTool(bcd, "/default", vhdEntry); err != nil {
		return "", fmt.Errorf("bcdedit /default %s failed: %v (%s)", vhdEntry, err, out)
	}
	// Boot the new physical entry once on the next restart.
	if out, err := runTool(bcd, "/bootsequence", physEntry); err != nil {
		return "", fmt.Errorf("bcdedit /bootsequence %s failed: %v (%s)", physEntry, err, out)
	}

	// Clean up the temporary WinRE permanent-move boot entry now that it ran.
	if permEntry != "" && bhEntryPattern.MatchString(permEntry) {
		_, _ = runTool(bcd, "/delete", permEntry)
	}
	if permOptions != "" && bhEntryPattern.MatchString(permOptions) {
		_, _ = runTool(bcd, "/delete", permOptions)
	}
	return physEntry, nil
}

// runBcdboot writes the physical boot files (rule 352). Windows Recovery's
// own bcdboot may be older than the moved server's Windows; when it fails,
// the copied Windows' own bcdboot runs next. Every attempt runs verbose and
// goes into permanent-bcdboot.log with a test load of the template hive, so
// a failure in Windows Recovery can be read afterwards.
func (o *permWindowsOps) runBcdboot(runTool func(string, ...string) (string, error), recoveryBcdboot, winDir string) error {
	var report strings.Builder
	defer func() {
		if o.dir != "" {
			_ = os.WriteFile(filepath.Join(o.dir, "permanent-bcdboot.log"), []byte(report.String()), 0600)
		}
	}()
	template := filepath.Join(winDir, "System32", "config", "BCD-Template")
	if fi, err := os.Stat(template); err != nil {
		fmt.Fprintf(&report, "Template %s: %v\r\n", template, err)
	} else {
		fmt.Fprintf(&report, "Template %s: %d bytes\r\n", template, fi.Size())
	}
	var lastErr error
	for _, exe := range permBcdbootCandidates(recoveryBcdboot, winDir) {
		if _, err := os.Stat(exe); err != nil {
			continue
		}
		out, err := runTool(exe, winDir, "/d", "/v")
		fmt.Fprintf(&report, "\r\n> %s %s /d /v\r\n%s\r\n", exe, winDir, out)
		if err == nil {
			if exe != recoveryBcdboot && o.log != nil {
				o.log("Boot files written with the moved server's own bcdboot.")
			}
			return nil
		}
		fmt.Fprintf(&report, "Result: %v\r\n", err)
		lastErr = fmt.Errorf("bcdboot failed: %v (%s)", err, permLastLine(out))
		if o.log != nil {
			o.log("bcdboot " + exe + " did not finish: " + permLastLine(out))
		}
	}
	regExe := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	hive := "SIMMTpl_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	loadOut, loadErr := runTool(regExe, "load", `HKLM\`+hive, template)
	fmt.Fprintf(&report, "\r\n> reg load template: %v %s\r\n", loadErr, loadOut)
	if loadErr == nil {
		_, _ = runTool(regExe, "unload", `HKLM\`+hive)
	}
	if lastErr == nil {
		lastErr = errors.New("bcdboot was not found")
	}
	return fmt.Errorf("%w (see permanent-bcdboot.log)", lastErr)
}

// permOSStartedAt is when the running Windows started, from its uptime
// (rule 354).
func permOSStartedAt() time.Time {
	ms, _, _ := permGetTickCount64.Call()
	return permStartedAt(time.Now(), time.Duration(ms)*time.Millisecond)
}
