//go:build windows

package main

// Rule 302 on the console: the restored flag written into a staged copy's
// offline SYSTEM hive, the moved DC's first-start files, and the two
// after-cutover fixes (make SYSVOL authoritative, remove stale DNS
// records).

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

//go:embed Complete-DcMove.ps1
var dcMoveScript []byte

// dcMoveCmd is the moved DC's permanent startup line (local Group Policy):
// it starts Complete-DcMove.ps1 in the background and never fails the start.
const dcMoveCmd = "@echo off\r\n\"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe\" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy RemoteSigned -File \"%ProgramData%\\Server Inventory and Migration Manager\\DC-Move\\Complete-DcMove.ps1\" -Mode Startup\r\nexit /b 0\r\n"

// dcMoveFiles are the files Prepare writes into a copy that is a DC
// (Switch-ToCopy.ps1 installs them only when the copy's hive says so).
func dcMoveFiles(job string, authoritative bool) map[string]string {
	opts, _ := json.Marshal(dcMoveOptions{Job: job, Authoritative: authoritative, PreparedAt: time.Now().UTC()})
	return map[string]string{
		"Complete-DcMove.ps1": bhB64(append([]byte("\ufeff"), dcMoveScript...)),
		"Complete-DcMove.cmd": bhB64([]byte(dcMoveCmd)),
		"dc-move.json":        bhB64(opts),
	}
}

// dcSourceGenID reads whether the job's old DC ran its VM-Generation ID
// driver (rule 313), from the reading kept at the cutover's start, else the
// latest readiness reading of any agent of the job.
func (a *application) dcSourceGenID(job string) (running, known bool) {
	s := a.lrStore()
	if s == nil || job == "" {
		return false, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.load() {
		if !strings.HasSuffix(k, "|"+job) {
			continue
		}
		for _, f := range []*lrFacts{e.Before, e.Facts} {
			if f != nil && f.DomainDC {
				return f.GenIDRunning, f.GenIDRead
			}
		}
	}
	return false, false
}

// dcAuthoritativeFor reads the job's "Make SYSVOL authoritative" choice
// (on unless the operator turned it off) from any agent's entry.
func (a *application) dcAuthoritativeFor(job string) bool {
	s := a.lrStore()
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.load() {
		if strings.HasSuffix(k, "|"+job) && e.SysvolAuthOff {
			return false
		}
	}
	return true
}

// dcRegHive is dcHive on a hive loaded under HKLM\<root>.
type dcRegHive struct{ root string }

func (h dcRegHive) open(path string, access uint32) (registry.Key, error) {
	return registry.OpenKey(registry.LOCAL_MACHINE, h.root+`\`+path, access)
}

func (h dcRegHive) KeyExists(path string) bool {
	k, err := h.open(path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

func (h dcRegHive) GetDWORD(path, name string) (uint32, bool, error) {
	k, err := h.open(path, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, err
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return uint32(v), true, nil
}

func (h dcRegHive) GetString(path, name string) (string, bool, error) {
	k, err := h.open(path, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (h dcRegHive) DeleteValue(path, name string) error {
	k, err := h.open(path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.DeleteValue(name)
}

// dcGenIDHereNow reads this computer's VM-Generation ID device (rule 313):
// whether the gencounter driver runs, and the device instances it serves
// (the volatile Services\gencounter\Enum key Windows keeps while it runs).
func dcGenIDHereNow() dcGenIDHere {
	var g dcGenIDHere
	m, err := mgr.Connect()
	if err == nil {
		if s, err := m.OpenService("gencounter"); err == nil {
			if st, err := s.Query(); err == nil && st.State == svc.Running {
				g.Running = true
			}
			s.Close()
		}
		m.Disconnect()
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\gencounter\Enum`, registry.QUERY_VALUE); err == nil {
		n, _, _ := k.GetIntegerValue("Count")
		for i := uint64(0); i < n && i < 16; i++ {
			if v, _, err := k.GetStringValue(fmt.Sprint(i)); err == nil && strings.TrimSpace(v) != "" {
				g.Devices = append(g.Devices, v)
			}
		}
		k.Close()
	}
	return g
}

func (h dcRegHive) SetDWORD(path, name string, value uint32) error {
	k, err := h.open(path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetDWordValue(name, value)
}

// dcPrepareOfflineSystem loads <root>\Windows\System32\config\SYSTEM under
// a temporary HKLM key (RegLoadKey with SeBackup and SeRestore enabled),
// runs dcPrepareHive on it and always unloads it, also on failure.
func dcPrepareOfflineSystem(root string) (res dcPrepareResult, err error) {
	return dcPrepareOfflineSystemFor(root, nil)
}

// dcPrepareOfflineSystemFor is dcPrepareOfflineSystem with the
// VM-Generation ID proof (rule 313, dcPrepareHiveFor).
func dcPrepareOfflineSystemFor(root string, sg *dcSafeguardInput) (res dcPrepareResult, err error) {
	path := filepath.Join(root, `Windows\System32\config\SYSTEM`)
	if _, serr := os.Stat(path); serr != nil {
		return res, fmt.Errorf("the copy's registry (%s) was not found: %v", path, serr)
	}
	vsEnableBackupRestorePrivileges()
	var id [8]byte
	if _, err = rand.Read(id[:]); err != nil {
		return res, err
	}
	name := fmt.Sprintf("SIMMDcMove%x", id)
	n, _ := windows.UTF16PtrFromString(name)
	file, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return res, e
	}
	dll := windows.NewLazySystemDLL("advapi32.dll")
	if rc, _, _ := dll.NewProc("RegLoadKeyW").Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(file))); rc != 0 {
		return res, fmt.Errorf("the copy's registry could not be opened: %w", syscall.Errno(rc))
	}
	defer func() {
		var rc uintptr
		for i := 0; i < 10; i++ {
			if rc, _, _ = dll.NewProc("RegUnLoadKeyW").Call(uintptr(registry.LOCAL_MACHINE), uintptr(unsafe.Pointer(n))); rc == 0 {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		if err == nil {
			err = fmt.Errorf("the copy's registry could not be closed, so the change may not be saved: %w", syscall.Errno(rc))
		}
	}()
	return dcPrepareHiveFor(dcRegHive{root: name}, sg)
}

// dcRunRemote runs Complete-DcMove.ps1 -Mode <mode> on the moved DC with
// this console's Windows account: here when this computer is the moved DC,
// otherwise through PowerShell remoting (Invoke-Command -FilePath). It
// returns the script's result line.
func (a *application) dcRunRemote(ctx context.Context, computer, mode string) (map[string]any, error) {
	runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(runtimeRoot, "DcMove-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "Complete-DcMove.ps1")
	if err := os.WriteFile(script, append([]byte("\ufeff"), dcMoveScript...), 0600); err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	var command *exec.Cmd
	if computer == "" || strings.EqualFold(acShort(computer), acShort(host)) {
		command = exec.CommandContext(ctx, a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script, "-Mode", mode)
	} else {
		text := "$ErrorActionPreference='Stop'; Invoke-Command -ComputerName " + vmPSQuote(computer) + " -FilePath " + vmPSQuote(script) + " -ArgumentList " + vmPSQuote(mode)
		command = exec.CommandContext(ctx, a.powerShellPath, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-Command", text)
	}
	var out bytes.Buffer
	waitErr := a.runEngineProcess(command, func(line string) {
		out.WriteString(line + "\n")
		a.replLog("DC on " + computer + ": " + line)
	}, func(*exec.Cmd) {})
	for _, line := range strings.Split(out.String(), "\n") {
		if rest := strings.TrimPrefix(strings.TrimSpace(line), "DCMOVE-RESULT "); rest != strings.TrimSpace(line) {
			var r map[string]any
			if json.Unmarshal([]byte(rest), &r) == nil {
				if ok, _ := r["ok"].(bool); !ok {
					msg, _ := r["message"].(string)
					return r, errors.New(orText(msg, "the step did not finish"))
				}
				return r, nil
			}
		}
	}
	if waitErr != nil {
		return nil, fmt.Errorf("it could not run on %s (%v); PowerShell remoting with this console's Windows account is needed, or run Complete-DcMove.ps1 -Mode %s on the moved DC itself", computer, waitErr, mode)
	}
	return nil, errors.New("it gave no result")
}

// dcAfterFix runs one of rule 302's after-cutover fixes and says how it went
// as a row: "dcsysvol" makes SYSVOL authoritative on an only DC (the
// script refuses when another DC exists), "dcdns" removes exactly the
// stale A records of the moved DC's name on its own DNS server.
func (a *application) dcAfterFix(ctx context.Context, console *replConsole, agent, job, target, action string) acCheck {
	row := acCheck{ID: "role:dc-fix", Area: "roles"}
	switch action {
	case "dcsysvol":
		row.Name = "Make SYSVOL authoritative"
		a.replLog("Cutover of " + job + ": making SYSVOL authoritative on the moved DC " + target + ".")
		r, err := a.dcRunRemote(ctx, target, "Authoritative")
		if err != nil {
			row.Result, row.Evidence = "fail", "Not done: "+strings.TrimSuffix(err.Error(), ".")+". The steps by hand on the moved DC: Complete-DcMove.ps1 -Mode Authoritative in ProgramData\\Server Inventory and Migration Manager\\DC-Move, or Microsoft's authoritative SYSVOL restore (msDFSR-Enabled=FALSE and msDFSR-Options=1 on its SYSVOL subscription, dfsrdiag pollad, msDFSR-Enabled=TRUE, dfsrdiag pollad, wait for event 4602)."
			return row
		}
		msg, _ := r["message"].(string)
		row.Result, row.Evidence = "pass", orText(msg, "Done.")
	case "dcpartner":
		// Rule 359: start SYSVOL replication on the moved DC's partners.
		row.Name = "Start SYSVOL replication on the other DCs"
		client, err := console.Client(agent)
		if err != nil {
			row.Result, row.Evidence = "fail", "The moved server's agent did not answer: "+err.Error()+"."
			return row
		}
		rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		after, err := a.lrReadNow(rctx, client, agent, job)
		cancel()
		if err != nil || after == nil || after.DC == nil {
			row.Result, row.Evidence = "fail", "The moved DC's partners could not be read again"+lrWhy(errText(err))+"."
			return row
		}
		started, failed := dcStartPartners(ctx, after)
		title := dcServiceTitle(dcPartnerService(after.DC))
		switch {
		case len(failed) > 0:
			row.Result, row.Evidence = "fail", title+" was not started on "+strings.Join(failed, ", ")+". Start it there by hand (services.msc)."
		case len(started) == 0:
			row.Result, row.Evidence = "pass", title+" was not stopped on any other DC any more; nothing was started."
		default:
			a.replLog("Cutover of " + job + ": started " + title + " on " + strings.Join(started, ", ") + ".")
			row.Result, row.Evidence = "pass", "Started "+title+" on "+strings.Join(started, ", ")+". The moved DC's SYSVOL syncs from it within minutes (DFS Replication event 4604)."
		}
	case "dcdns":
		row.Name = "Remove old addresses from DNS"
		client, err := console.Client(agent)
		if err != nil {
			row.Result, row.Evidence = "fail", "The moved server's agent did not answer: "+err.Error()+"."
			return row
		}
		rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		after, err := a.lrReadNow(rctx, client, agent, job)
		cancel()
		if err != nil {
			row.Result, row.Evidence = "fail", "The moved DC's DNS records could not be read: "+err.Error()+"."
			return row
		}
		changes := dcDNSRemovals(after)
		if len(changes) == 0 {
			row.Result, row.Evidence = "pass", "DNS holds no old or automatic address of the moved DC's name any more; nothing was removed."
			return row
		}
		a.replLog(fmt.Sprintf("Cutover of %s: removing %d stale A record(s) of %s on %s.", job, len(changes), after.Computer, target))
		done, err := a.cxApplyChanges(target, changes)
		if err != nil {
			row.Result, row.Evidence = "fail", "Not removed: "+err.Error()+". Remove them by hand: "+dcStaleText(orText(after.DC.SelfName, after.Computer), after.DC.Domain, dcStaleRecords(after.DC.SelfRecords, after.DC.Local))
			return row
		}
		var names []string
		for _, c := range done {
			names = append(names, c.Data+" ("+orText(c.State, "done")+")")
		}
		row.Result, row.Evidence = "pass", "Removed the A records "+strings.Join(names, ", ")+" of "+after.Computer+" on "+target+"'s DNS server. Other DNS servers get the change through directory replication."
	}
	return row
}
