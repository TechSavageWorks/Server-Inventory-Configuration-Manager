//go:build windows

package main

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// An ordinary COM process can miss callbacks from service identities. In
// particular, GatherWriterMetadata can succeed without the System Writer.
// Configure only the dedicated replication agent, before it serves requests.
// Keep the apartment alive while other threads take and release snapshots.
// https://learn.microsoft.com/windows/win32/vss/security-considerations-for-requestors
var errAgentWriterAccess = errors.New("Windows could not confirm access for snapshot writers")

// Protected by vssCreateMu. A setup failure must remain visible to inventory
// and copy requests. The service stays reachable for diagnosis and updates.
var agentWriterProblem error

func startAgentWriters(log func(string)) func() {
	runtime.LockOSThread()
	release := runtime.UnlockOSThread
	hr, _, _ := procVssCoInitializeEx.Call(0, uintptr(vssCOINITMultiThreaded))
	var err error
	if int32(hr) < 0 {
		err = fmt.Errorf("COM startup returned 0x%08X", uint32(hr))
	} else {
		release = func() {
			procVssCoUninitialize.Call()
			runtime.UnlockOSThread()
		}
		err = setAgentWriterAccess()
	}
	if err != nil {
		problem := fmt.Errorf("%w. %v. Review the Windows VSS access settings and restart the replication agent", errAgentWriterAccess, err)
		vssCreateMu.Lock()
		agentWriterProblem = problem
		vssCreateMu.Unlock()
		log(problem.Error())
	}
	return release
}

func setAgentWriterAccess() error {
	rules, err := readWriterAccess()
	if err != nil {
		return err
	}
	sddl, err := writerCallbackSDDL(rules)
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return errors.New("Windows could not build the local writer permissions")
	}
	abs, err := sd.ToAbsolute()
	if err != nil {
		return errors.New("Windows could not prepare the local writer permissions")
	}
	// COM selects the authentication services. Require packet privacy and
	// allow identification only. No remote execution or activation rights.
	const (
		packetPrivacy = 6
		identify      = 2
	)
	hr, _, _ := modOle32Vss.NewProc("CoInitializeSecurity").Call(uintptr(unsafe.Pointer(abs)), 0xffffffff, 0, 0, packetPrivacy, identify, 0, 0, 0)
	runtime.KeepAlive(abs)
	if int32(hr) < 0 {
		return fmt.Errorf("COM callback security returned 0x%08X", uint32(hr))
	}
	return nil
}

type writerAccessRule struct {
	sid    *windows.SID
	user   bool
	access uint64
}

// The existing VSS account list belongs to Windows. Read it once, without
// changing it or disclosing account names in logs or migration evidence.
func readWriterAccess() ([]writerAccessRule, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\VSS\VssAccessControl`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("Windows could not read the VSS access list")
	}
	defer key.Close()
	names, err := key.ReadValueNames(-1)
	if err != nil {
		return nil, errors.New("Windows could not list the VSS access entries")
	}
	var rules []writerAccessRule
	for _, name := range names {
		value, kind, err := key.GetIntegerValue(name)
		if err != nil || kind != registry.DWORD || value > 3 || name == "" {
			return nil, errors.New("The VSS access list contains an invalid entry")
		}
		if value == 2 { // Requester only. It adds no writer callback rights.
			continue
		}
		sid, _, account, err := windows.LookupSID("", name)
		if err != nil || sid == nil {
			return nil, errors.New("Windows could not identify an account in the VSS access list")
		}
		rules = append(rules, writerAccessRule{sid, account == windows.SidTypeUser, value})
	}
	return rules, nil
}

func writerCallbackSDDL(rules []writerAccessRule) (string, error) {
	// Local System, Local Service, Network Service, Administrators and
	// Backup Operators. Use canonical SIDs to combine aliases and denials.
	allow := map[string]bool{"S-1-5-18": true, "S-1-5-19": true, "S-1-5-20": true, "S-1-5-32-544": true, "S-1-5-32-551": true}
	for _, r := range rules {
		if r.sid == nil || !r.sid.IsValid() || r.access > 3 {
			return "", errors.New("The VSS access list contains an invalid account or setting")
		}
		sid := r.sid.String()
		if sid == "" {
			return "", errors.New("Windows could not read a VSS account identifier")
		}
		switch r.access {
		case 0:
			allow[sid] = false
		case 1, 3:
			// Never turn a broad group into a COM grant. Named Windows
			// services have five subauthorities after S-1-5-80.
			if _, set := allow[sid]; set {
				continue
			}
			service := strings.HasPrefix(sid, "S-1-5-80-") && strings.Count(sid, "-") == 8
			if !r.user && !service {
				return "", errors.New("A VSS callback grant must name an individual account or service")
			}
			allow[sid] = true
		}
	}
	var deny, grant []string
	for sid, permitted := range allow {
		// COM_RIGHTS_EXECUTE | COM_RIGHTS_EXECUTE_LOCAL. The deny entries
		// precede all grants, including grants through group membership.
		if permitted {
			grant = append(grant, "(A;;0x3;;;"+sid+")")
		} else {
			deny = append(deny, "(D;;0x3;;;"+sid+")")
		}
	}
	sort.Strings(deny)
	sort.Strings(grant)
	return "O:SYG:SYD:P" + strings.Join(deny, "") + strings.Join(grant, ""), nil
}
