//go:build windows
// +build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	vssRPCAuthnWinNT       uint32 = 10
	vssRPCAuthzNone        uint32 = 0
	vssRPCAuthnLevelPktPrv uint32 = 6
	vssRPCImpLevelImpers   uint32 = 3
	vssAuthIdentUnicode    uint32 = 2
	vssCLSCTXRemoteServer  uint32 = 0x10

	vssCtxClientAccessible     uint32 = 0x1d
	vssMgmtQueryVolumesSlot           = 4 // IVssSnapshotMgmt::QueryVolumesSupportedForSnapshots
	vssDiffQuerySupportedSlot         = 5 // IVssDifferentialSoftwareSnapshotMgmt::QueryVolumesSupportedForDiffAreas
	vssTaskFolderGetTaskSlot          = 13
	vssTaskFolderRegisterSlot         = 16
	vssTaskPutEnabledSlot             = 11
	vssTaskCreateOrUpdate             = 6
	vssTaskLogonServiceAccount        = 5
	vssMgmtObjVolume           int32  = 1
	vssMgmtObjDiffVol          int32  = 2
)

var (
	procVssCoSetProxyBlanket = modOle32Vss.NewProc("CoSetProxyBlanket")
)

type vssRemoteTarget struct {
	server    string
	user      string
	password  string
	authIdent *vssCoAuthIdentity
	userU16   []uint16
	domainU16 []uint16
	passU16   []uint16
}

type vssCoAuthIdentity struct {
	User           *uint16
	UserLength     uint32
	Domain         *uint16
	DomainLength   uint32
	Password       *uint16
	PasswordLength uint32
	Flags          uint32
}

type vssCoAuthInfo struct {
	AuthnSvc         uint32
	AuthzSvc         uint32
	ServerPrincName  *uint16
	AuthnLevel       uint32
	ImpersonationLvl uint32
	AuthIdentityData *vssCoAuthIdentity
	Capabilities     uint32
}

type vssCoServerInfo struct {
	Reserved1 uint32
	Name      *uint16
	AuthInfo  *vssCoAuthInfo
	Reserved2 uint32
}

type vssMultiQI struct {
	IID *windows.GUID
	Itf unsafe.Pointer
	HR  uint32
}

type vssDiffVolumeProp struct {
	VolumeName        *uint16
	VolumeDisplayName *uint16
	FreeSpace         int64
	TotalSpace        int64
}

func vssIsLocalComputer(target string) bool {
	t := strings.TrimSpace(asHostOf(target))
	if t == "" || strings.EqualFold(t, "localhost") || t == "127.0.0.1" || t == "::1" {
		return true
	}
	host, _ := os.Hostname()
	return host != "" && ffSameServer(t, host)
}

func vssBuildRemoteTarget(server, user, password string) *vssRemoteTarget {
	host := strings.TrimSpace(asHostOf(server))
	if host == "" || vssIsLocalComputer(host) {
		return nil
	}
	return &vssRemoteTarget{
		server:   host,
		user:     strings.TrimSpace(user),
		password: password,
	}
}

func (t *vssRemoteTarget) ensureAuthIdentity() (*vssCoAuthIdentity, error) {
	if t == nil || t.user == "" {
		return nil, nil
	}
	if t.authIdent != nil {
		return t.authIdent, nil
	}
	user, domain := vssSplitDomainUser(t.user)
	u16, err := windows.UTF16FromString(user)
	if err != nil {
		return nil, err
	}
	t.userU16 = u16
	id := &vssCoAuthIdentity{
		User:       &t.userU16[0],
		UserLength: uint32(len(t.userU16) - 1),
		Flags:      vssAuthIdentUnicode,
	}
	if domain != "" {
		d16, err := windows.UTF16FromString(domain)
		if err != nil {
			return nil, err
		}
		t.domainU16 = d16
		id.Domain = &t.domainU16[0]
		id.DomainLength = uint32(len(t.domainU16) - 1)
	}
	if t.password != "" {
		p16, err := windows.UTF16FromString(t.password)
		if err != nil {
			return nil, err
		}
		t.passU16 = p16
		id.Password = &t.passU16[0]
		id.PasswordLength = uint32(len(t.passU16) - 1)
	}
	t.authIdent = id
	return id, nil
}

func (t *vssRemoteTarget) clear() {
	if t == nil {
		return
	}
	for i := range t.passU16 {
		t.passU16[i] = 0
	}
	t.password = ""
	t.authIdent = nil
	t.userU16 = nil
	t.domainU16 = nil
	t.passU16 = nil
	runtime.KeepAlive(t)
}

func vssCreateRemoteCOM(target *vssRemoteTarget, clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	if target == nil || target.server == "" {
		return vssCreateLocalCOM(clsid, iid)
	}
	srvPtr, err := windows.UTF16PtrFromString(target.server)
	if err != nil {
		return nil, err
	}
	var authInfo *vssCoAuthInfo
	if identity, idErr := target.ensureAuthIdentity(); idErr != nil {
		return nil, idErr
	} else if identity != nil {
		authInfo = &vssCoAuthInfo{
			AuthnSvc:         vssRPCAuthnWinNT,
			AuthzSvc:         vssRPCAuthzNone,
			AuthnLevel:       vssRPCAuthnLevelPktPrv,
			ImpersonationLvl: vssRPCImpLevelImpers,
			AuthIdentityData: identity,
		}
	}
	si := vssCoServerInfo{
		Name:     srvPtr,
		AuthInfo: authInfo,
	}
	mqi := vssMultiQI{IID: iid}
	hr, _, _ := procVssCoCreateInstanceEx.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		uintptr(vssCLSCTXRemoteServer),
		uintptr(unsafe.Pointer(&si)),
		1,
		uintptr(unsafe.Pointer(&mqi)),
	)
	code := uint32(hr)
	if int32(code) < 0 {
		return nil, vssFriendlyRemoteError(code, target.server)
	}
	if int32(mqi.HR) < 0 {
		return nil, vssFriendlyRemoteError(mqi.HR, target.server)
	}
	if mqi.Itf == nil {
		return nil, errors.New("remote shadow copy management interface returned empty")
	}
	return mqi.Itf, nil
}

func vssApplyProxyBlanket(proxy unsafe.Pointer, target *vssRemoteTarget) error {
	if proxy == nil || target == nil || target.user == "" {
		return nil
	}
	identity, err := target.ensureAuthIdentity()
	if err != nil {
		return err
	}
	hr, _, _ := procVssCoSetProxyBlanket.Call(
		uintptr(proxy),
		uintptr(vssRPCAuthnWinNT),
		uintptr(vssRPCAuthzNone),
		0,
		uintptr(vssRPCAuthnLevelPktPrv),
		uintptr(vssRPCImpLevelImpers),
		uintptr(unsafe.Pointer(identity)),
		0,
	)
	if int32(uint32(hr)) < 0 {
		return fmt.Errorf("COM security setup failed (0x%08x)", uint32(hr))
	}
	return nil
}

func vssFriendlyRemoteError(code uint32, server string) error {
	switch code {
	case 0x800706ba:
		return fmt.Errorf("cannot reach RPC or Task Scheduler on %s; allow remote management in the firewall or open this app directly on %s under Make this computer the moved server", server, server)
	case 0x80070005:
		return fmt.Errorf("access denied on %s; enter an administrator account for %s or run Shadow copies directly on %s", server, server, server)
	case 0x8007052e:
		return fmt.Errorf("sign-in failed for %s; check the administrator user name and password", server)
	default:
		return fmt.Errorf("could not manage %s remotely (0x%08x)", server, code)
	}
}

func vssEnumRemoteVolumes(target *vssRemoteTarget) ([]vssVolumeAudit, error) {
	mgmt, err := vssCreateRemoteCOM(target, &clsidVssSnapshotMgmt, &iidVssSnapshotMgmt)
	if err != nil {
		return nil, err
	}
	defer vssReleaseObject(mgmt)
	_ = vssApplyProxyBlanket(mgmt, target)

	var enumVols unsafe.Pointer
	code, qErr := vssComCall(
		mgmt,
		vssMgmtQueryVolumesSlot,
		uintptr(unsafe.Pointer(&vssMicrosoftProvider)),
		uintptr(uint32(vssCtxClientAccessible)),
		uintptr(unsafe.Pointer(&enumVols)),
	)
	if qErr != nil {
		enumVols = nil
		code, qErr = vssComCall(
			mgmt,
			vssMgmtQueryVolumesSlot,
			uintptr(unsafe.Pointer(&vssMicrosoftProvider)),
			uintptr(uint32(vssCtxAll)),
			uintptr(unsafe.Pointer(&enumVols)),
		)
	}
	if qErr != nil {
		return nil, vssFriendlyRemoteError(code, target.server)
	}
	if enumVols == nil {
		return nil, nil
	}
	defer vssReleaseObject(enumVols)
	_ = vssApplyProxyBlanket(enumVols, target)

	// Read capacity/free bytes once from QueryVolumesSupportedForDiffAreas when available.
	diffCaps := map[string]struct{ total, free int64 }{}
	var diffMgmt unsafe.Pointer
	if _, dErr := vssComCall(
		mgmt,
		vssMgmtGetProviderSlot,
		uintptr(unsafe.Pointer(&vssMicrosoftProvider)),
		uintptr(unsafe.Pointer(&iidVssDiffSoftSnapMgmt)),
		uintptr(unsafe.Pointer(&diffMgmt)),
	); dErr == nil && diffMgmt != nil {
		defer vssReleaseObject(diffMgmt)
		_ = vssApplyProxyBlanket(diffMgmt, target)
	}

	var out []vssVolumeAudit
	for {
		var prop vssMgmtObjectProp
		var fetched uint32
		nextCode, nextErr := vssComCall(
			enumVols,
			vssEnumNextSlot,
			1,
			uintptr(unsafe.Pointer(&prop)),
			uintptr(unsafe.Pointer(&fetched)),
		)
		if nextErr != nil || fetched == 0 {
			break
		}
		origName := ""
		dispName := ""
		if prop.Diff.VolumeName != nil {
			origName = windows.UTF16PtrToString(prop.Diff.VolumeName)
			procVssCoTaskMemFree.Call(uintptr(unsafe.Pointer(prop.Diff.VolumeName)))
		}
		if prop.Diff.DiffAreaVolumeName != nil {
			dispName = windows.UTF16PtrToString(prop.Diff.DiffAreaVolumeName)
			procVssCoTaskMemFree.Call(uintptr(unsafe.Pointer(prop.Diff.DiffAreaVolumeName)))
		}
		if prop.Type == vssMgmtObjVolume {
			canon := vssCanonicalVolumeGUID(origName)
			letter := vssDriveLetterUpper(dispName)
			if canon != "" {
				if diffMgmt != nil && len(diffCaps) == 0 {
					vssReadRemoteDiffVolSizes(diffMgmt, target, canon, diffCaps)
				}
				totalBytes, freeBytes := diffCaps[canon].total, diffCaps[canon].free
				if totalBytes == 0 && letter != "" && target.server != "" {
					unc := fmt.Sprintf(`\\%s\%s$\`, target.server, letter)
					if uncPtr, uErr := windows.UTF16PtrFromString(unc); uErr == nil {
						var avail, total, free uint64
						if ok, _, _ := procVssGetDiskFreeSpaceExW.Call(
							uintptr(unsafe.Pointer(uncPtr)),
							uintptr(unsafe.Pointer(&avail)),
							uintptr(unsafe.Pointer(&total)),
							uintptr(unsafe.Pointer(&free)),
						); ok != 0 {
							totalBytes = int64(total)
							freeBytes = int64(free)
						}
					}
				}
				out = append(out, vssVolumeAudit{
					Letter:     letter,
					VolumeGUID: canon,
					FileSystem: "NTFS",
					TotalBytes: totalBytes,
					FreeBytes:  freeBytes,
				})
			}
		}
		if nextCode == vssSFalse {
			break
		}
	}
	return out, nil
}

func vssReadRemoteDiffVolSizes(diffMgmt unsafe.Pointer, target *vssRemoteTarget, sampleVolGUID string, sizes map[string]struct{ total, free int64 }) {
	volPtr, err := windows.UTF16PtrFromString(sampleVolGUID)
	if err != nil {
		return
	}
	var enumDiff unsafe.Pointer
	if _, err := vssComCall(
		diffMgmt,
		vssDiffQuerySupportedSlot,
		uintptr(unsafe.Pointer(volPtr)),
		uintptr(unsafe.Pointer(&enumDiff)),
	); err != nil || enumDiff == nil {
		return
	}
	defer vssReleaseObject(enumDiff)
	_ = vssApplyProxyBlanket(enumDiff, target)

	for {
		var prop vssMgmtObjectProp
		var fetched uint32
		code, err := vssComCall(
			enumDiff,
			vssEnumNextSlot,
			1,
			uintptr(unsafe.Pointer(&prop)),
			uintptr(unsafe.Pointer(&fetched)),
		)
		if err != nil || fetched == 0 {
			break
		}
		dv := (*vssDiffVolumeProp)(unsafe.Pointer(&prop.Diff))
		name := ""
		if dv.VolumeName != nil {
			name = vssCanonicalVolumeGUID(windows.UTF16PtrToString(dv.VolumeName))
			procVssCoTaskMemFree.Call(uintptr(unsafe.Pointer(dv.VolumeName)))
		}
		if dv.VolumeDisplayName != nil {
			procVssCoTaskMemFree.Call(uintptr(unsafe.Pointer(dv.VolumeDisplayName)))
		}
		if prop.Type == vssMgmtObjDiffVol && name != "" {
			sizes[name] = struct{ total, free int64 }{total: dv.TotalSpace, free: dv.FreeSpace}
		}
		if code == vssSFalse {
			break
		}
	}
}

func vssAuditRemote(server, user, password string) (*vssAuditReport, error) {
	target := vssBuildRemoteTarget(server, user, password)
	if target != nil {
		defer target.clear()
	}
	var report *vssAuditReport
	err := vssRunOnCOMThread(func() error {
		var innerErr error
		report, innerErr = vssInspectWithCOM(target)
		return innerErr
	})
	return report, err
}

func vssApplyPostCutoverPlan(req vssApplyRequest, expectedServer string) (vssApplyResult, error) {
	if err := vssValidateApplyRequest(&req, expectedServer); err != nil {
		return vssApplyResult{}, err
	}
	target := vssBuildRemoteTarget(req.Target, req.User, req.Password)
	if target != nil {
		defer target.clear()
	}
	host, _ := os.Hostname()
	if target != nil {
		host = target.server
	}
	res := vssApplyResult{Computer: host}

	err := vssRunOnCOMThread(func() error {
		for _, c := range req.SetCaps {
			volKey := c.VolumeGUID
			if volKey == "" {
				volKey = c.Letter
			}
			if err := vssSetDiffAreaCapWithCOM(target, volKey, c.MaxBytes); err != nil {
				label := volKey
				if l := vssDriveLetterUpper(c.Letter); l != "" {
					label = l + ":"
				}
				return fmt.Errorf("shadow storage cap for %s: %w", label, err)
			}
			label := c.VolumeGUID
			if l := vssDriveLetterUpper(c.Letter); l != "" {
				label = l + ":"
			}
			res.CapsApplied = append(res.CapsApplied, fmt.Sprintf("%s -> %s", label, vsGB(c.MaxBytes)))
		}
		for _, t := range req.CreateTasks {
			volKey := t.VolumeGUID
			if volKey == "" {
				volKey = t.Letter
			}
			volGUID, _, err := vssResolveVolumeForCap(target, volKey)
			if err != nil {
				return err
			}
			taskName := vssTaskNameForVolumeGUID(volGUID)
			xmlText, err := vssBuildTaskXML(volGUID, t.SourceXML)
			if err != nil {
				return err
			}
			if err := vssRegisterScheduleTaskWithCOM(target, taskName, xmlText); err != nil {
				return fmt.Errorf("shadow copy schedule for %s: %w", taskName, err)
			}
			label := taskName
			if l := vssDriveLetterUpper(t.Letter); l != "" {
				label = l + ":"
			}
			res.TasksRegistered = append(res.TasksRegistered, label)
		}
		for _, orphan := range req.DisableOrphans {
			name := strings.TrimSpace(orphan)
			if err := vssDisableOrphanTaskWithCOM(target, name); err != nil {
				return fmt.Errorf("disable old schedule %s: %w", name, err)
			}
			res.OrphansDisabled = append(res.OrphansDisabled, name)
		}
		return nil
	})
	return res, err
}

func vssRegisterScheduleTaskWithCOM(target *vssRemoteTarget, taskName, xmlText string) error {
	if strings.TrimSpace(taskName) == "" {
		return errors.New("task name is missing")
	}
	svc, err := vssOpenTaskService(target)
	if err != nil {
		return err
	}
	defer vssReleaseObject(svc)

	bstrRoot, err := vssAllocBSTR(`\`)
	if err != nil {
		return err
	}
	defer vssFreeBSTR(bstrRoot)

	var rootFolder unsafe.Pointer
	if _, err := vssComCall(svc, vssTaskServiceGetFolderSlot, bstrRoot, uintptr(unsafe.Pointer(&rootFolder))); err != nil {
		return err
	}
	if rootFolder == nil {
		return errors.New("Task Scheduler root folder unavailable")
	}
	defer vssReleaseObject(rootFolder)

	bstrTask, err := vssAllocBSTR(taskName)
	if err != nil {
		return err
	}
	defer vssFreeBSTR(bstrTask)

	bstrXML, err := vssAllocBSTR(xmlText)
	if err != nil {
		return err
	}
	defer vssFreeBSTR(bstrXML)

	vUser, freeUser, err := vssBSTRVariant("SYSTEM")
	if err != nil {
		return err
	}
	defer freeUser()

	var empty vssComVariant
	var regTask unsafe.Pointer
	code, err := vssComCall(
		rootFolder,
		vssTaskFolderRegisterSlot,
		bstrTask,
		bstrXML,
		uintptr(vssTaskCreateOrUpdate),
		uintptr(unsafe.Pointer(&vUser)),
		uintptr(unsafe.Pointer(&empty)),
		uintptr(vssTaskLogonServiceAccount),
		uintptr(unsafe.Pointer(&empty)),
		uintptr(unsafe.Pointer(&regTask)),
	)
	if regTask != nil {
		vssReleaseObject(regTask)
	}
	if err != nil {
		if target != nil && target.server != "" {
			return vssFriendlyRemoteError(code, target.server)
		}
		return err
	}
	return nil
}

func vssDisableOrphanTaskWithCOM(target *vssRemoteTarget, taskName string) error {
	if !vssTaskNamePattern.MatchString(taskName) {
		return errors.New("only ShadowCopyVolume tasks can be disabled")
	}
	svc, err := vssOpenTaskService(target)
	if err != nil {
		return err
	}
	defer vssReleaseObject(svc)

	folders := []string{`\`, `\Microsoft\Windows\ShadowCopy`}
	var lastErr error
	for _, folderPath := range folders {
		bstrFolder, err := vssAllocBSTR(folderPath)
		if err != nil {
			continue
		}
		var folder unsafe.Pointer
		_, fErr := vssComCall(svc, vssTaskServiceGetFolderSlot, bstrFolder, uintptr(unsafe.Pointer(&folder)))
		vssFreeBSTR(bstrFolder)
		if fErr != nil || folder == nil {
			lastErr = fErr
			continue
		}
		bstrTask, tErr := vssAllocBSTR(taskName)
		if tErr != nil {
			vssReleaseObject(folder)
			return tErr
		}
		var task unsafe.Pointer
		_, gErr := vssComCall(folder, vssTaskFolderGetTaskSlot, bstrTask, uintptr(unsafe.Pointer(&task)))
		vssFreeBSTR(bstrTask)
		vssReleaseObject(folder)
		if gErr != nil || task == nil {
			lastErr = gErr
			continue
		}
		_, pErr := vssComCall(task, vssTaskPutEnabledSlot, uintptr(0))
		vssReleaseObject(task)
		return pErr
	}
	if lastErr != nil {
		return lastErr
	}
	return fmt.Errorf("scheduled task %s was not found", taskName)
}

func vssOpenWindowsShadowCopiesUI() error {
	sysDir, err := windows.GetSystemDirectory()
	if err != nil || strings.TrimSpace(sysDir) == "" {
		sysDir = `C:\Windows\System32`
	}
	msc := filepath.Join(sysDir, "fsmgmt.msc")
	if _, statErr := os.Stat(msc); statErr != nil {
		return errors.New("Windows Shared Folders management console (fsmgmt.msc) is not installed on this edition of Windows")
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(msc)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(filePtr)),
		0,
		0,
		uintptr(windows.SW_SHOWNORMAL),
	)
	if ret <= 32 {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return callErr
		}
		return errors.New("Windows could not open Shadow Copies")
	}
	return nil
}
