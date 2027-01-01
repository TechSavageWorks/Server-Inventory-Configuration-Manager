//go:build windows

package main

// The replication agent on Windows: the same executable installed as the
// service "SIMMReplicationAgent" (LocalSystem) on each source server. It
// reads disks through shadow copies (vmagent_windows.go), keeps its data in
// %ProgramData%\Server Inventory and Migration Manager Agent with an ACL
// limited to SYSTEM and Administrators, opens only its own firewall rule,
// and reports alerts to the Application event log so monitoring tools see
// them.
//
//	Server-Inventory-Configuration-Manager.exe --agent-install [--port 44390]
//	Server-Inventory-Configuration-Manager.exe --agent-uninstall
//	Server-Inventory-Configuration-Manager.exe --agent-pair (new key for an installed agent, rule 202)
//	Server-Inventory-Configuration-Manager.exe --agent-service   (run by the service manager)
//	Server-Inventory-Configuration-Manager.exe --agent           (in a console, for testing)

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	replServiceName      = "SIMMReplicationAgent"
	replServiceDisplay   = "Server Inventory and Migration Manager replication agent"
	replEventSource      = "SIMM Replication Agent"
	replFirewallRule     = "Server Inventory and Migration Manager replication agent"
	replFindFirewallRule = "Server Inventory and Migration Manager replication agent discovery"
	replAgentFolderName  = "Server Inventory and Migration Manager Agent"
	replAgentExeName     = "SIMM-Agent.exe"
	replProtectedSDDL    = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
)

func replAgentVersion() string { return appVersion }

// replAgentDataDir is the agent's data folder.
func replAgentDataDir() string {
	root := os.Getenv("ProgramData")
	if root == "" {
		root = `C:\ProgramData`
	}
	return filepath.Join(root, replAgentFolderName)
}

// replProtectFolder limits a folder to SYSTEM and Administrators, without
// inherited entries, so the agent key hash, certificate key and receiver
// pairing codes are not readable by users.
func replProtectFolder(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString(replProtectedSDDL)
	if err != nil {
		return err
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// replWindowsPlatform reads this computer's disks and controls its services.
type replWindowsPlatform struct {
	// TrackDir holds each job's change tracking state; empty reads every
	// used cluster each round.
	TrackDir string
}

func (replWindowsPlatform) Name() string { return "Windows" }

// AttachedDisks lists the disks with their partition tables, offline ones too.
func (replWindowsPlatform) AttachedDisks() []replAttachedDisk {
	var out []replAttachedDisk
	for _, d := range vmListPhysicalDisks("") {
		out = append(out, replAttachedDisk{Number: d.Number, Identity: d.TableID, Size: d.Size, Offline: d.Offline})
	}
	return out
}

func (replWindowsPlatform) DiskOnline(number int) error {
	if err := vmSetDiskOnline(number, diskAttributeOffline|diskAttributeReadOnly, true); err != nil {
		return err
	}
	handle, err := vmOpenDiskHandle(number, false)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	if info, err := vmQueryDiskInfo(handle, number); err != nil {
		return err
	} else if info.Offline {
		return errors.New("Windows keeps it offline")
	}
	return nil
}

func (replWindowsPlatform) ListDisks() ([]replDiskInfo, error) {
	disks, err := vmListAgentDisks()
	if err != nil {
		return nil, err
	}
	list := []replDiskInfo{}
	for _, disk := range disks {
		info := replDiskInfo{ID: strconv.Itoa(disk.Number), Size: disk.Size, Model: disk.Model, Serial: disk.Serial, Removable: disk.Removable, Bus: disk.Bus, System: disk.System, Identity: disk.Identity}
		for _, volume := range disk.Volumes {
			info.Volumes = append(info.Volumes, replVolumeInfo{Name: volume.Name, Mounts: volume.Mounts, FileSystem: volume.FileSystem, Length: volume.Length, Kind: volume.Kind})
		}
		list = append(list, info)
	}
	return list, nil
}

func (p replWindowsPlatform) OpenDisks(ctx context.Context, job string, sources []string, allowLive bool, log func(string)) (*replOpenedDisks, error) {
	opened := &replOpenedDisks{Sources: map[string]vmCopySource{}, Snapshot: time.Now()}
	closers := []io.Closer{}
	opened.Close = func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i].Close()
		}
	}
	numbers := []int{}
	for _, id := range sources {
		number, err := strconv.Atoi(id)
		if err != nil || number < 0 || number > 63 || strconv.Itoa(number) != id {
			opened.Close()
			return nil, fmt.Errorf("%q is not a disk number", id)
		}
		numbers = append(numbers, number)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Change journal positions are read before the shadow copies, so
	// anything written in between is counted again next round, never lost.
	marks := replJournalMarks(numbers)
	if replMayGrowJournals(ctx) {
		replGrowJournals(job, marks, log)
	}
	idle := replIdleFiles(ctx, p.TrackDir, job, marks)
	set, err := openVMAgentDisks(numbers, allowLive, log)
	if err != nil {
		return nil, err
	}
	closers = append(closers, set)
	for _, number := range numbers {
		id := strconv.Itoa(number)
		opened.Sources[id] = set.Sources[number]
		shadowed, kinds := 0, map[string]int{}
		for _, volume := range set.Volumes[number] {
			if volume.Shadowed {
				shadowed++
			}
			if volume.Kind != "" && volume.Kind != "simple" {
				kinds[volume.Kind]++
			}
		}
		note := fmt.Sprintf("Disk %d: %s from shadow copies", number, vmPlural(shadowed, "volume", "volumes"))
		for _, kind := range []string{"spanned", "striped", "mirrored"} {
			if kinds[kind] > 0 {
				note += fmt.Sprintf(", %d %s", kinds[kind], kind)
			}
		}
		opened.Notes = append(opened.Notes, note+".")
	}
	if err := replPlanTrackedRound(ctx, p.TrackDir, job, numbers, set, marks, idle, opened, log); err != nil {
		log("Change tracking is unavailable this round, so every disk is read in full: " + err.Error())
		opened.Ranges, opened.Used, opened.Commit = nil, nil, nil
		opened.Passes, opened.ResumeDisks = nil, nil
	}
	if replMayGrowJournals(ctx) {
		replGrowShortJournals(opened, log)
	}
	return opened, nil
}

// StartRescan drops what earlier rounds knew of a job's disks (rule 406).
func (p replWindowsPlatform) StartRescan(job string) error {
	if p.TrackDir == "" {
		return errors.New("no tracking folder")
	}
	store, err := newReplTrackStore(p.TrackDir, job)
	if err != nil {
		return err
	}
	return store.StartRescan()
}

// Forget removes a deleted job's change tracking state.
func (p replWindowsPlatform) Forget(job string) {
	if p.TrackDir == "" {
		return
	}
	if store, err := newReplTrackStore(p.TrackDir, job); err == nil {
		store.Forget()
	}
}

// replServiceWait waits for a service to reach a state.
func replServiceWait(service *mgr.Service, want svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		status, err := service.Query()
		if err != nil {
			return err
		}
		if status.State == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("it did not reach the wanted state within %s", timeout)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// CutoverServices uses the local SCM on the paired source only. Request
// query rights rather than full control for a read-only picker.
func (replWindowsPlatform) CutoverServices() ([]replServiceInfo, error) {
	manager, err := mgr.Connect()
	if err != nil {
		return nil, err
	}
	defer manager.Disconnect()
	names, err := manager.ListServices()
	if err != nil {
		return nil, err
	}
	rows := make([]replServiceInfo, 0, len(names))
	for _, name := range names {
		row := replServiceInfo{Name: name, State: "Unknown"}
		n, err := windows.UTF16PtrFromString(name)
		if err != nil {
			continue
		}
		h, err := windows.OpenService(manager.Handle, n, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG|windows.SERVICE_ENUMERATE_DEPENDENTS)
		if err != nil {
			row.Blocked = "The source could not inspect this service."
		} else {
			service := &mgr.Service{Name: name, Handle: h}
			cfg, configErr := service.Config()
			row.Display = cfg.DisplayName
			if configErr == nil {
				row.About = replServiceAbout(cfg.Description)
				row.StartType = replWindowsStartType(cfg.StartType, cfg.DelayedAutoStart)
			}
			status, queryErr := service.Query()
			switch {
			case queryErr != nil:
				row.Blocked = "The service state is unavailable."
			case status.State == svc.Stopped:
				row.State = "Stopped"
			case status.State == svc.Running:
				row.State = "Running"
				row.Dependents, err = service.ListDependentServices(svc.Active)
				switch {
				case err != nil:
					row.Blocked = "Could not check dependent services."
				case status.Accepts&svc.AcceptStop == 0:
					row.Blocked = "Windows does not allow this service to stop."
				case configErr != nil || cfg.StartType == mgr.StartDisabled:
					row.Blocked = "Could not confirm this service can restart."
				}
			default:
				row.State = "Pending or paused"
				row.Blocked = "Wait for a stable service state."
			}
			service.Close()
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// replWindowsStartType uses the words Services shows in its Startup type
// column.
func replWindowsStartType(start uint32, delayed bool) string {
	switch start {
	case mgr.StartAutomatic:
		if delayed {
			return "Automatic (delayed)"
		}
		return "Automatic"
	case mgr.StartManual:
		return "Manual"
	case mgr.StartDisabled:
		return "Disabled"
	case windows.SERVICE_BOOT_START, windows.SERVICE_SYSTEM_START:
		return "Starts with Windows"
	}
	return ""
}

// Query again on the same handle used to stop the service. A service that
// became inactive since the inventory must not be started by rollback.
func (p replWindowsPlatform) StopServices(names []string, log func(string)) error {
	for _, name := range names {
		if _, err := p.stopTrackedService(name, func() error { return nil }, log); err != nil {
			return err
		}
	}
	return nil
}

func (replWindowsPlatform) stopTrackedService(name string, record func() error, log func(string)) (bool, error) {
	if why := replCutoverBlock(name); why != "" {
		return false, errors.New(why)
	}
	manager, err := mgr.Connect()
	if err != nil {
		return false, err
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(name)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	defer service.Close()
	status, err := service.Query()
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	if status.State == svc.Stopped {
		return false, nil
	}
	cfg, err := service.Config()
	if status.State != svc.Running || status.Accepts&svc.AcceptStop == 0 || err != nil || cfg.StartType == mgr.StartDisabled {
		return false, fmt.Errorf("recheck %s before stopping it. Its state or startup settings changed", name)
	}
	if err := record(); err != nil {
		return false, err
	}
	if _, err := service.Control(svc.Stop); err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return false, nil
		}
		return false, fmt.Errorf("%s: %w", name, err)
	}
	// A timeout after SCM accepted the request still needs recovery.
	if err := replServiceWait(service, svc.Stopped, 3*time.Minute); err != nil {
		return true, fmt.Errorf("%s: %w", name, err)
	}
	log("Stopped " + name + ".")
	return true, nil
}

// StartServices starts the services in reverse order, reporting every
// failure but trying them all.
func (replWindowsPlatform) StartServices(names []string, log func(string)) error {
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	failures := []string{}
	for i := len(names) - 1; i >= 0; i-- {
		service, err := manager.OpenService(names[i])
		if err != nil {
			failures = append(failures, names[i]+": "+err.Error())
			continue
		}
		if status, queryErr := service.Query(); queryErr == nil {
			if status.State == svc.Running {
				service.Close()
				continue
			}
			if status.State == svc.StopPending {
				if err := replServiceWait(service, svc.Stopped, 3*time.Minute); err != nil {
					failures = append(failures, names[i]+": "+err.Error())
					service.Close()
					continue
				}
			}
		}
		if err := service.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			failures = append(failures, names[i]+": "+err.Error())
		} else if err := replServiceWait(service, svc.Running, 3*time.Minute); err != nil {
			failures = append(failures, names[i]+": "+err.Error())
		} else {
			log("Started " + names[i] + ".")
		}
		service.Close()
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func (replWindowsPlatform) Shutdown(log func(string)) error {
	log("Shutting this server down after cutover.")
	// Any time above 0 also closes programs that would hold the shutdown up.
	command := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe"), "/s", "/t", "2", "/d", "p:4:1", "/c", "Replication cutover finished; the new server takes over.")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func replAddFirewallRule(port int) error {
	_ = vmFirewall("delete", "rule", "name="+replFirewallRule) // only this agent's own rule
	_ = vmFirewall("delete", "rule", "name="+replFindFirewallRule)
	// Lets consoles find the agent (rule 202): one fixed UDP rule, removed
	// with the agent. A failure only means it is not found automatically.
	_ = vmFirewall("add", "rule", "name="+replFindFirewallRule, "dir=in", "action=allow", "protocol=UDP", "localport="+strconv.Itoa(agentFindPort), "profile=domain,private")
	return vmFirewall("add", "rule", "name="+replFirewallRule, "dir=in", "action=allow", "protocol=TCP", "localport="+strconv.Itoa(port), "profile=any")
}

func init() {
	replAgentDNSName = func() string {
		if name, err := replComputerNameEx(windows.ComputerNameDnsFullyQualified); err == nil && name != "" {
			return name
		}
		name, _ := os.Hostname()
		return name
	}
}

func replComputerNameEx(format uint32) (string, error) {
	size := uint32(256)
	buffer := make([]uint16, size)
	if err := windows.GetComputerNameEx(format, &buffer[0], &size); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buffer[:size]), nil
}

// replAgentService is the Windows service handler.
type replAgentService struct{}

func (replAgentService) Execute(args []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	replRedirectCrashOutput(replAgentDataDir())
	events, _ := eventlog.Open(replEventSource)
	logLine := func(text string) {
		if events != nil {
			events.Info(1000, text)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- replRunWindowsAgent(ctx, events, logLine) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			cancel()
			if err != nil && events != nil {
				events.Error(1010, "The replication agent stopped: "+err.Error())
			}
			updated := err == nil && atomic.SwapInt32(&replSelfUpdateRestart, 0) == 1
			if updated {
				logLine("The agent was updated and restarts now. Windows records this restart in the System log as an unexpected stop of the service; it is part of the update.")
			}
			if events != nil {
				events.Close()
			}
			if err != nil {
				return true, 1
			}
			if updated {
				return true, 1
			}
			return false, 0
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				status <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
			}
		}
	}
}

func replRunWindowsAgent(ctx context.Context, events *eventlog.Log, log func(string)) error {
	replCleanupAfterSelfUpdate()
	dir := replAgentDataDir()
	if err := replProtectFolder(dir); err != nil {
		return fmt.Errorf("the data folder could not be protected: %w", err)
	}
	config, err := loadReplAgentConfig(dir)
	if err != nil {
		return err
	}
	eventlog.InstallAsEventCreate(replEventSource, eventlog.Error|eventlog.Warning|eventlog.Info) // fails harmlessly when it exists
	releaseWriters := startAgentWriters(log)
	defer releaseWriters()
	if err := replAddFirewallRule(config.Port); err != nil {
		log("The firewall rule could not be added: " + err.Error())
	}
	notify := func(alert replAlert) {
		if events == nil {
			return
		}
		id := map[string]uint32{"rpo": 1001, "failing": 1002, "cutover": 1003, "stopped": 1004, "seeded": 1005}[alert.Kind]
		if alert.Level == "info" {
			events.Info(id, alert.Text)
		} else if alert.Level == "error" {
			events.Error(id, alert.Text)
		} else {
			events.Warning(id, alert.Text)
		}
	}
	err = runReplAgentWith(ctx, dir, replWindowsPlatform{TrackDir: filepath.Join(dir, "Tracking")}, replAgentVersion(), log, notify)
	if _, statErr := os.Stat(filepath.Join(dir, replUninstallTag)); statErr == nil {
		// The console is removing the agent: remove what it added here.
		vmFirewall("delete", "rule", "name="+replFirewallRule)
		vmFirewall("delete", "rule", "name="+replFindFirewallRule)
		eventlog.Remove(replEventSource)
	}
	return err
}

// replInstallLocal installs this executable as the agent service on this
// computer and prints the key and thumbprint to enter in the console.
func replInstallLocal(port int, replaceKeys bool, out io.Writer) error {
	if !isAdministrator() {
		return errors.New("run the command from an administrator prompt")
	}
	key, thumbprint, err := replInstallHere(port, replaceKeys)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "The replication agent is installed and running on port %d.\n\nIn the console's Migration and replication tab, Replicate servers, add this server with:\n  Agent key:              %s\n  Certificate thumbprint: %s\n\nThe key is shown only now; it is not saved on this server.\n", port, key, vmNormalizeThumbprint(thumbprint))
	return nil
}

// replInstallHere installs this executable as the agent service on this
// computer and returns the new agent key (shown once, only its hash is kept)
// and the agent's certificate thumbprint. The window's one-click install and
// --agent-install both use it (AGENTS rule 123).
func replInstallHere(port int, replaceKeys bool) (string, string, error) {
	if !isAdministrator() {
		return "", "", errors.New("administrator rights are needed")
	}
	self, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	folder := filepath.Join(programFiles, replAgentFolderName)
	if err := os.MkdirAll(folder, 0755); err != nil {
		return "", "", err
	}
	target := filepath.Join(folder, replAgentExeName)
	if !strings.EqualFold(filepath.Clean(self), filepath.Clean(target)) {
		replStopAgentService() // a running agent holds its program open
		if err := replCopyFile(self, target); err != nil {
			return "", "", fmt.Errorf("copying the agent: %w", err)
		}
	}
	key, err := generateAgentKey()
	if err != nil {
		return "", "", err
	}
	dir := replAgentDataDir()
	if err := replProtectFolder(dir); err != nil {
		return "", "", err
	}
	os.Remove(filepath.Join(dir, replUninstallTag))
	if err := saveReplAgentConfig(dir, replInstallConfig(dir, port, key, replaceKeys)); err != nil {
		return "", "", err
	}
	_, thumbprint, err := replAgentCertificate(dir)
	if err != nil {
		return "", "", err
	}
	if err := replCreateService(target); err != nil {
		return "", "", err
	}
	return key, vmNormalizeThumbprint(thumbprint), nil
}

// replStopAgentService stops the agent service when it is installed, so its
// program can be replaced. It changes nothing else.
func replStopAgentService() {
	manager, err := mgr.Connect()
	if err != nil {
		return
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(replServiceName)
	if err != nil {
		return
	}
	defer service.Close()
	service.Control(svc.Stop)
	replServiceWait(service, svc.Stopped, time.Minute)
}

// replStartAgentService starts the installed agent service on this
// computer and checks that it still runs after settle (rule 288). was says
// it already ran; changed says its start type was set back to automatic.
func replStartAgentService(settle time.Duration) (was, changed bool, err error) {
	manager, err := mgr.Connect()
	if err != nil {
		return false, false, err
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(replServiceName)
	if err != nil {
		return false, false, errors.New("the agent service is not installed on this server")
	}
	defer service.Close()
	if config, cerr := service.Config(); cerr == nil && config.StartType != mgr.StartAutomatic {
		config.StartType = mgr.StartAutomatic
		config.DelayedAutoStart = true
		if service.UpdateConfig(config) == nil {
			changed = true
		}
	}
	replSetRecovery(service)
	status, err := service.Query()
	if err != nil {
		return false, changed, err
	}
	if status.State == svc.Running {
		return true, changed, nil
	}
	if status.State == svc.StopPending {
		replServiceWait(service, svc.Stopped, time.Minute)
	}
	if err := service.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return false, changed, fmt.Errorf("the agent service did not start: %w", err)
	}
	if err := replServiceWait(service, svc.Running, 90*time.Second); err != nil {
		return false, changed, fmt.Errorf("the agent service did not reach running: %w", err)
	}
	// An agent that fails at start ends within seconds.
	time.Sleep(settle)
	if status, err := service.Query(); err != nil || status.State != svc.Running {
		return false, changed, errors.New("the agent service started but stopped again")
	}
	return false, changed, nil
}

// replAgentHere says whether the agent service is installed and running on
// this computer, and its port, for the window's "This server" card.
func replAgentHere() map[string]any {
	state := map[string]any{"installed": false, "running": false}
	manager, err := mgr.Connect()
	if err != nil {
		return state
	}
	defer manager.Disconnect()
	service, err := manager.OpenService(replServiceName)
	if err != nil {
		return state
	}
	defer service.Close()
	state["installed"] = true
	if status, err := service.Query(); err == nil {
		state["running"] = status.State == svc.Running
	}
	if config, err := loadReplAgentConfig(replAgentDataDir()); err == nil && config.Port > 0 {
		state["port"] = config.Port
	}
	return state
}

func replCopyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	temporary := to + ".new"
	out, err := os.Create(temporary)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(temporary)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return replReplaceFile(temporary, to)
}

// replReplaceFile moves a new agent executable into place. A running
// agent's file cannot be overwritten, but it can be renamed aside.
func replReplaceFile(temporary, to string) error {
	if err := os.Rename(temporary, to); err == nil {
		return nil
	}
	old := to + ".old"
	os.Remove(old)
	if err := os.Rename(to, old); err != nil && !os.IsNotExist(err) {
		os.Remove(temporary)
		return err
	}
	return os.Rename(temporary, to)
}

// replCreateService creates (or updates) and starts the agent on this
// computer only. It cannot receive a remote service-manager connection.
func replCreateService(binary string) error {
	manager, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer manager.Disconnect()
	eventlog.InstallAsEventCreate(replEventSource, eventlog.Error|eventlog.Warning|eventlog.Info)
	command := `"` + binary + `" --agent-service`
	service, err := manager.OpenService(replServiceName)
	if err == nil {
		// Already installed: stop it, point it at this binary, start it.
		service.Control(svc.Stop)
		replServiceWait(service, svc.Stopped, time.Minute)
		config, err := service.Config()
		if err == nil {
			config.BinaryPathName = command
			config.StartType = mgr.StartAutomatic
			config.DisplayName = replServiceDisplay
			service.UpdateConfig(config)
		}
	} else {
		service, err = manager.CreateService(replServiceName, binary, mgr.Config{
			DisplayName:      replServiceDisplay,
			Description:      "Replicates this server's disks for migration. Installed and managed by Server Inventory and Migration Manager.",
			StartType:        mgr.StartAutomatic,
			DelayedAutoStart: true,
		}, "--agent-service")
		if err != nil {
			return fmt.Errorf("creating the service: %w", err)
		}
	}
	defer service.Close()
	replSetRecovery(service)
	if err := service.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return fmt.Errorf("starting the service: %w", err)
	}
	return replServiceWait(service, svc.Running, 2*time.Minute)
}

// replSetRecovery makes Windows restart the agent after every failure,
// including an exit with an error, not only the first two crashes of a day.
// The last action repeats, so a failing agent is retried every five
// minutes. Set on every install so an upgraded agent gets it too.
func replSetRecovery(service *mgr.Service) {
	service.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: time.Minute}, {Type: mgr.ServiceRestart, Delay: 2 * time.Minute}, {Type: mgr.ServiceRestart, Delay: 5 * time.Minute}}, 24*60*60)
	service.SetRecoveryActionsOnNonCrashFailures(true)
}

// replRedirectCrashOutput points standard error at the crash log, where
// the Go runtime writes a fatal error's details. A service has no console,
// so they were lost before. The file is only opened here; it changes only
// when the process crashes.
func replRedirectCrashOutput(dir string) {
	logs := filepath.Join(dir, "Logs")
	if os.MkdirAll(logs, 0700) != nil {
		return
	}
	path := filepath.Join(logs, replCrashLog)
	if info, err := os.Stat(path); err == nil && info.Size() > 4<<20 {
		os.Rename(path, path+".old")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	if windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd())) == nil {
		os.Stderr = file
	}
}

// replRemoveService stops and deletes the agent service; the data folder's
// uninstall flag tells the stopping agent to remove its firewall rule.
func replRemoveService(manager *mgr.Mgr, dataDir string) error {
	os.WriteFile(filepath.Join(dataDir, replUninstallTag), []byte("uninstall"), 0600)
	service, err := manager.OpenService(replServiceName)
	if err != nil {
		return nil // not installed
	}
	defer service.Close()
	service.Control(svc.Stop)
	replServiceWait(service, svc.Stopped, 2*time.Minute)
	return service.Delete()
}

func runReplAgentCommand(args []string) int {
	if args[0] != "--agent-service" {
		vmReceiverConsole()
	}
	switch args[0] {
	case "--agent-service":
		if inService, _ := svc.IsWindowsService(); inService {
			if err := svc.Run(replServiceName, replAgentService{}); err != nil {
				return 1
			}
			return 0
		}
		fmt.Fprintln(os.Stderr, "The service manager starts --agent-service. To try the agent in this window, use --agent.")
		return 2
	case "--agent":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		var mu sync.Mutex
		log := func(text string) { mu.Lock(); fmt.Println(uiClockSec(time.Now()), text); mu.Unlock() }
		releaseWriters := startAgentWriters(log)
		defer releaseWriters()
		if err := runReplAgentWith(ctx, replAgentDataDir(), replWindowsPlatform{TrackDir: filepath.Join(replAgentDataDir(), "Tracking")}, replAgentVersion(), log, func(alert replAlert) { log("ALERT: " + alert.Text) }); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "--agent-install":
		flags := flag.NewFlagSet("agent-install", flag.ContinueOnError)
		port := flags.Int("port", replAgentPort, "TCP port")
		replaceKeys := flags.Bool("replace-keys", false, "remove the other consoles' keys")
		if err := flags.Parse(args[1:]); err != nil {
			return 2
		}
		if *port < 1024 || *port > 65535 {
			fmt.Fprintln(os.Stderr, "Choose a port from 1024 to 65535.")
			return 2
		}
		if err := replInstallLocal(*port, *replaceKeys, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "The agent was not installed:", err)
			return 1
		}
		return 0
	case "--agent-pair", "--agent-add-console", "--agent-list-consoles", "--agent-revoke-console":
		// Gives the installed agent a new key for a console (rule 202). The
		// service keeps running and reads the key on the next request.
		if !isAdministrator() {
			fmt.Fprintln(os.Stderr, "The agent was not paired: run the command from an administrator prompt.")
			return 1
		}
		return runAgentEnrollment(replAgentDataDir(), args)
	case "--agent-start":
		// Starts the installed agent service through this server's own
		// service manager (rule 288): a console runs it over PowerShell
		// remoting when the agent's port refuses it. It sets a Manual or
		// Disabled service back to automatic and renews its recovery.
		if !isAdministrator() {
			fmt.Fprintln(os.Stderr, "The agent was not started: run the command from an administrator prompt.")
			return 1
		}
		was, changed, err := replStartAgentService(15 * time.Second)
		if changed {
			fmt.Println("Start type changed: yes")
		}
		if was {
			fmt.Println("Was running: yes")
		} else {
			fmt.Println("Was running: no")
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("Agent running: yes")
		return 0
	case "--agent-uninstall":
		manager, err := mgr.Connect()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer manager.Disconnect()
		if err := replRemoveService(manager, replAgentDataDir()); err != nil {
			fmt.Fprintln(os.Stderr, "The agent was not removed:", err)
			return 1
		}
		os.RemoveAll(replAgentDataDir())
		fmt.Println("The replication agent was removed. Its program folder can now be deleted.")
		return 0
	}
	fmt.Fprintln(os.Stderr, "Use --agent-install [--port N], --agent-pair, --agent-add-console, --agent-list-consoles, --agent-revoke-console ID, --agent-start, --agent-uninstall or --agent.")
	return 2
}

// LeaveMovedServer switches a moved server (rule 259) back to the computer's
// own Windows: that entry becomes the default and the computer restarts in
// a minute. The copy and its entry stay, so Prepare can start it again.
func (replWindowsPlatform) LeaveMovedServer(log func(string)) error {
	bcd := filepath.Join(os.Getenv("SystemRoot"), "System32", "bcdedit.exe")
	run := func(args ...string) (string, error) {
		command := exec.Command(bcd, args...)
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		out, err := command.CombinedOutput()
		return string(out), err
	}
	all, err := run("/enum", "osloader", "/v")
	if err != nil {
		return fmt.Errorf("the boot entries could not be read: %v", err)
	}
	cur, err := run("/enum", "{current}", "/v")
	if err != nil {
		return fmt.Errorf("the running Windows' boot entry could not be read: %v", err)
	}
	current := ""
	if list := bhParseBcdOsloaderEntries(cur); len(list) == 1 {
		current = list[0].ID
		if !list[0].IsVHD {
			// A files swap (rule 215) has no other Windows entry: undo the
			// swap itself in Windows Recovery (rule 292).
			return swapRequestUndo("replication agent", log)
		}
	}
	own, err := lmPickOwnEntry(bhParseBcdOsloaderEntries(all), current)
	if err != nil {
		return err
	}
	if out, err := run("/default", own); err != nil {
		return fmt.Errorf("the computer's own Windows could not be made the default: %v (%s)", err, strings.TrimSpace(out))
	}
	log("The computer's own Windows (" + own + ") starts by default again; the moved server's entry " + current + " is kept.")
	command := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "shutdown.exe"), "/r", "/t", "60", "/d", "p:4:1", "/c", "Rolling the move back: this computer restarts into its own Windows.")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := command.CombinedOutput(); err != nil {
		_, _ = run("/default", current)
		return fmt.Errorf("the restart could not be started (%v: %s); the moved server stays the default", err, strings.TrimSpace(string(out)))
	}
	log("Restarting into the computer's own Windows in one minute.")
	return nil
}

func lockAgentConfig(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}
