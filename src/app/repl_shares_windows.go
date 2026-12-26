package main

// Rule 338: the source's file shares are made read-only for clients during
// the final copy through the Server service's own API (NetShareEnum,
// NetShareSetInfo levels 1501 and 1004, NetShareGetInfo, NetFileEnum, NetFileClose): no PowerShell,
// no net.exe, nothing an endpoint product would flag (rule 185).

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	rsNetapi        = windows.NewLazySystemDLL("netapi32.dll")
	rsNetShareEnum  = rsNetapi.NewProc("NetShareEnum")
	rsNetShareSet   = rsNetapi.NewProc("NetShareSetInfo")
	rsNetShareGet   = rsNetapi.NewProc("NetShareGetInfo")
	rsNetFileEnum   = rsNetapi.NewProc("NetFileEnum")
	rsNetFileClose  = rsNetapi.NewProc("NetFileClose")
	rsNetBufferFree = rsNetapi.NewProc("NetApiBufferFree")
)

// rsShareInfo502 is SHARE_INFO_502.
type rsShareInfo502 struct {
	Name        *uint16
	Type        uint32
	Remark      *uint16
	Permissions uint32
	MaxUses     uint32
	CurrentUses uint32
	Path        *uint16
	Password    *uint16
	Reserved    uint32
	Security    *windows.SECURITY_DESCRIPTOR
}

// rsShareInfo1501 is SHARE_INFO_1501.
type rsShareInfo1501 struct {
	Reserved uint32
	Security *windows.SECURITY_DESCRIPTOR
}

// rsShareInfo1 is SHARE_INFO_1.
type rsShareInfo1 struct {
	Name   *uint16
	Type   uint32
	Remark *uint16
}

// rsShareInfo1004 is SHARE_INFO_1004.
type rsShareInfo1004 struct {
	Remark *uint16
}

// rsFileInfo3 is FILE_INFO_3.
type rsFileInfo3 struct {
	ID          uint32
	Permissions uint32
	Locks       uint32
	Path        *uint16
	User        *uint16
}

const (
	rsMaxPreferred     = 0xFFFFFFFF
	rsErrorMoreData    = 234
	rsNerrNameNotFound = 2310
	rsPermFileWrite    = 0x2
	rsPermFileCreate   = 0x4
)

func rsNetErr(call string, rc uintptr) error {
	return fmt.Errorf("%s answered %d (%s)", call, rc, syscall.Errno(rc).Error())
}

func (replWindowsPlatform) ShareLocks() ([]replShareLock, error) {
	var out []replShareLock
	var resume uint32
	for {
		var buf *byte
		var read, total uint32
		rc, _, _ := rsNetShareEnum.Call(0, 502, uintptr(unsafe.Pointer(&buf)), rsMaxPreferred,
			uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&resume)))
		if rc != 0 && rc != rsErrorMoreData {
			if buf != nil {
				rsNetBufferFree.Call(uintptr(unsafe.Pointer(buf)))
			}
			return nil, rsNetErr("NetShareEnum", rc)
		}
		if buf != nil {
			items := unsafe.Slice((*rsShareInfo502)(unsafe.Pointer(buf)), read)
			for _, item := range items {
				name := windows.UTF16PtrToString(item.Name)
				if !replShareLockable(name, item.Type) {
					continue
				}
				sddl := replShareNullDACL
				if item.Security != nil {
					sddl = item.Security.String()
				}
				out = append(out, replShareLock{Name: name, Path: windows.UTF16PtrToString(item.Path), SDDL: sddl})
			}
			rsNetBufferFree.Call(uintptr(unsafe.Pointer(buf)))
		}
		if rc != rsErrorMoreData {
			return out, nil
		}
	}
}

func rsShareComment(name string) (string, error) {
	netname, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	var buf *byte
	rc, _, _ := rsNetShareGet.Call(0, uintptr(unsafe.Pointer(netname)), 1, uintptr(unsafe.Pointer(&buf)))
	if buf != nil {
		defer rsNetBufferFree.Call(uintptr(unsafe.Pointer(buf)))
	}
	if rc != 0 {
		return "", rsNetErr("NetShareGetInfo for "+name, rc)
	}
	if buf == nil {
		return "", errors.New("NetShareGetInfo for " + name + " answered nothing")
	}
	return windows.UTF16PtrToString((*rsShareInfo1)(unsafe.Pointer(buf)).Remark), nil
}

func rsSetShareComment(name, comment string) error {
	netname, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	remark, err := windows.UTF16PtrFromString(comment)
	if err != nil {
		return err
	}
	info := rsShareInfo1004{Remark: remark}
	var parmErr uint32
	rc, _, _ := rsNetShareSet.Call(0, uintptr(unsafe.Pointer(netname)), 1004, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&parmErr)))
	if rc != 0 {
		return rsNetErr("NetShareSetInfo for "+name, rc)
	}
	return nil
}

// rsSetShareSDDL gives a share its permissions and keeps its comment, which
// Windows empties when only the permissions are set (rule 484). A comment that
// can't be kept is reported and never stops the change.
func rsSetShareSDDL(name, sddl string, log func(string)) error {
	comment, readErr := rsShareComment(name)
	if err := rsSetSharePermissions(name, sddl); err != nil {
		return err
	}
	if readErr != nil {
		log("The comment of the share " + name + " could not be read, so it may be empty now: " + readErr.Error())
		return nil
	}
	if comment == "" {
		return nil
	}
	err := rsSetShareComment(name, comment)
	if err != nil {
		err = rsSetShareComment(name, comment)
	}
	if err != nil {
		log("The share " + name + " lost its comment. It was: " + comment + ". Windows answered: " + err.Error())
	}
	return nil
}

func rsSetSharePermissions(name, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("the permissions of %s could not be built: %w", name, err)
	}
	netname, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	info := rsShareInfo1501{Security: sd}
	var parmErr uint32
	rc, _, _ := rsNetShareSet.Call(0, uintptr(unsafe.Pointer(netname)), 1501, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&parmErr)))
	if rc != 0 {
		return rsNetErr("NetShareSetInfo for "+name, rc)
	}
	return nil
}

func (replWindowsPlatform) LockShares(locks []replShareLock, log func(string)) (int, error) {
	for _, l := range locks {
		if err := rsSetShareSDDL(l.Name, replShareReadOnlySDDL(l.SDDL), log); err != nil {
			return 0, err
		}
	}
	closed := 0
	var failed []string
	for _, l := range locks {
		if strings.TrimSpace(l.Path) == "" {
			continue
		}
		n, err := rsCloseWriters(l.Path)
		closed += n
		if err != nil {
			failed = append(failed, l.Name+": "+err.Error())
		}
	}
	if len(failed) > 0 {
		return closed, errors.New("files open for writing could not all be closed (" + strings.Join(failed, "; ") + ")")
	}
	return closed, nil
}

// rsCloseWriters closes the files clients hold open for writing under path.
// Files open only for reading stay open.
func rsCloseWriters(path string) (int, error) {
	base, err := windows.UTF16PtrFromString(strings.TrimRight(path, `\`))
	if err != nil {
		return 0, err
	}
	var ids []uint32
	var resume uintptr
	for {
		var buf *byte
		var read, total uint32
		rc, _, _ := rsNetFileEnum.Call(0, uintptr(unsafe.Pointer(base)), 0, 3, uintptr(unsafe.Pointer(&buf)), rsMaxPreferred,
			uintptr(unsafe.Pointer(&read)), uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&resume)))
		if rc != 0 && rc != rsErrorMoreData {
			if buf != nil {
				rsNetBufferFree.Call(uintptr(unsafe.Pointer(buf)))
			}
			return 0, rsNetErr("NetFileEnum", rc)
		}
		if buf != nil {
			for _, f := range unsafe.Slice((*rsFileInfo3)(unsafe.Pointer(buf)), read) {
				if f.Permissions&(rsPermFileWrite|rsPermFileCreate) != 0 {
					ids = append(ids, f.ID)
				}
			}
			rsNetBufferFree.Call(uintptr(unsafe.Pointer(buf)))
		}
		if rc != rsErrorMoreData {
			break
		}
	}
	closed := 0
	for _, id := range ids {
		rc, _, _ := rsNetFileClose.Call(0, uintptr(id))
		if rc == 0 {
			closed++
		}
	}
	return closed, nil
}

func (replWindowsPlatform) UnlockShares(locks []replShareLock, log func(string)) error {
	var failed []string
	for _, l := range locks {
		err := rsSetShareSDDL(l.Name, l.SDDL, log)
		if err == nil {
			continue
		}
		if strings.Contains(err.Error(), fmt.Sprintf("answered %d ", rsNerrNameNotFound)) {
			log("The share " + l.Name + " no longer exists, so it was not given its permissions back.")
			continue
		}
		failed = append(failed, err.Error())
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}
	return nil
}
