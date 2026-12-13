//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Renaming a moved server (rule 273). Windows' own calls only, never a
// PowerShell process: NetRenameMachineInDomain renames the computer and its
// domain account in one step; a workgroup computer only changes its name.
// shutdown.exe then restarts it in a minute, the way every other restart in
// the app is asked for.

var (
	netapi32Rename               = windows.NewLazySystemDLL("netapi32.dll")
	procNetRenameMachineInDomain = netapi32Rename.NewProc("NetRenameMachineInDomain")
	kernel32Rename               = windows.NewLazySystemDLL("kernel32.dll")
	procSetComputerNameExW       = kernel32Rename.NewProc("SetComputerNameExW")
)

const (
	netSetupAcctCreate              = 0x2
	computerNamePhysicalDNSHostname = 5
	nerrSetupDomainController       = 2731 // NERR_SetupDomainController
)

func init() { replAgentRenameFn = replRenameThisComputer }

func replRenameThisComputer(req replRenameRequest) error {
	var nameBuf *uint16
	var status uint32
	if err := windows.NetGetJoinInformation(nil, &nameBuf, &status); err != nil {
		return fmt.Errorf("Windows did not say whether this computer is in a domain: %v", err)
	}
	if nameBuf != nil {
		windows.NetApiBufferFree((*byte)(unsafe.Pointer(nameBuf)))
	}
	newName, err := windows.UTF16PtrFromString(req.Name)
	if err != nil {
		return errors.New("the new name could not be used")
	}
	if status == windows.NetSetupDomainName {
		var user, pass *uint16
		if req.User != "" {
			if user, err = windows.UTF16PtrFromString(req.User); err != nil {
				return errors.New("the account name could not be used")
			}
			if pass, err = windows.UTF16PtrFromString(req.Password); err != nil {
				return errors.New("the password could not be used")
			}
		}
		rc, _, _ := procNetRenameMachineInDomain.Call(0, uintptr(unsafe.Pointer(newName)), uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(pass)), netSetupAcctCreate)
		if rc != 0 {
			return replRenameError(syscall.Errno(rc), req.Name, req.User != "")
		}
	} else {
		r, _, callErr := procSetComputerNameExW.Call(computerNamePhysicalDNSHostname, uintptr(unsafe.Pointer(newName)))
		if r == 0 {
			return fmt.Errorf("Windows refused the new name %s: %v", req.Name, callErr)
		}
	}
	shutdown := filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe")
	command := exec.Command(shutdown, "/r", "/t", "60", "/d", "p:4:2", "/c", "Renamed to "+req.Name+" by Server Inventory and Migration Manager after the move.")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	if out, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("renamed to %s, but Windows did not accept the restart (%s); restart the moved server to finish", req.Name, strings.TrimSpace(string(out)))
	}
	return nil
}

// replRenameError says in plain words why the domain refused the rename.
func replRenameError(code syscall.Errno, name string, withAccount bool) error {
	switch code {
	case windows.ERROR_ACCESS_DENIED, windows.ERROR_LOGON_FAILURE:
		if withAccount {
			return errors.New("the domain refused the account. Check its name and password, and that it may rename computers in the domain")
		}
		return errors.New("the domain needs an account that may rename computers. Type one and press Rename again")
	case windows.ERROR_DUP_NAME, windows.Errno(2224) /* NERR_UserExists */, windows.ERROR_USER_EXISTS, windows.ERROR_ALREADY_EXISTS, windows.Errno(2714) /* NERR_DuplicateName */ :
		return fmt.Errorf("the domain already has a computer named %s, often the new server's own account from before the move. Delete that computer account in the domain, then press Rename again", name)
	case windows.Errno(nerrSetupDomainController):
		return errors.New("this server is a domain controller; Windows renames a domain controller only with netdom, so it is not renamed here")
	}
	return fmt.Errorf("the domain refused the rename to %s: %v", name, code)
}
