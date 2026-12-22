//go:build windows

package main

// The Replication tab's handlers: the central console that installs agents
// on many servers at once, adds agents installed by hand, and creates,
// watches and controls their replication jobs.
//
// Push install (AGENTS rule 123) uses only PowerShell remoting: WinRM with
// Kerberos by DNS name runs Install-ReplicationAgent.ps1, which sends this
// executable inside the session, checks its SHA-256 and signature on the
// server and runs the agent's own local setup there, which prints the new
// key and certificate thumbprint the console pins. No administrative
// share, remote service manager, WMI process start or scheduled task is
// used. The account is used for that push only and is never saved or
// logged. Linux servers are reached over SSH (repl_ssh.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	replMpr                   = windows.NewLazySystemDLL("mpr.dll")
	replWNetAddConnection2    = replMpr.NewProc("WNetAddConnection2W")
	replWNetCancelConnection2 = replMpr.NewProc("WNetCancelConnection2W")
	replHostPattern           = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
)

type replRuntime struct {
	// The console and a Target Service can use different data roots. A
	// process-wide store would bind every profile to the first one read.
	readinessOnce sync.Once
	readiness     *rdyStore
	dnsOnce       sync.Once
	dns           *jdStore

	console *replConsole
	loadErr string
	pushing bool
	failing bool // a VM is being started from copies, or a test ended
	// Test failover on a target platform (repl_targettest_windows.go).
	ttRunning   bool
	ttOperation string
	ttAgent     string
	ttJob       string
	ttLog       []string
	ttError     string
	ttCancel    context.CancelFunc
	runbook     string
	pushLog     []string
	pushDone    []replPushResult
	serial      int
	cancel      context.CancelFunc
	refreshed   time.Time
	// uninstall is the agent removal running or last finished, and
	// uninstallCancel stops it.
	uninstall       *replUninstall
	uninstallCancel context.CancelFunc
	// installingHere is set while the window installs the agent on this computer.
	installingHere bool
	// update is what automatic agent updates did this run.
	update replAgentUpdateState
	// holds are the jobs paused while their agent is updated (rule 375).
	holds *replUpdateHolds
	// monitor is failover monitoring of the jobs (repl_monitor.go).
	monitor     *rmStore
	service     *rmWindowsService
	localTarget replTargetRow
	// targets holds paired target services (repl_targets_windows.go).
	targets        *replTargetConsole
	targetsLoadErr string
}

type replPushResult struct {
	Host  string `json:"host"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// HostKey is an SSH host key to trust before retrying, and Changed
	// says it differs from the one trusted.
	HostKey string `json:"hostKey,omitempty"`
	Changed bool   `json:"changed,omitempty"`
	// Waiting: the agent copies, so its update runs by itself later.
	Waiting bool `json:"waiting,omitempty"`
}

func replSeal(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("nothing to protect")
	}
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func replUnseal(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, errors.New("nothing to read")
	}
	in := windows.DataBlob{Size: uint32(len(sealed)), Data: &sealed[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

// replConsoleLocked opens the console's records the first time. Caller holds a.mu.
func (a *application) replConsoleLocked() *replConsole {
	if a.repl.console == nil && a.repl.loadErr == "" {
		seal := replSeal
		if a.serviceMode {
			seal = vmSealMachine
		}
		console, err := newReplConsole(filepath.Join(a.update.appDataRoot, "Replication", "agents.json"), seal, replUnseal)
		if err != nil {
			a.repl.loadErr = err.Error()
			return nil
		}
		console.onHistory = func(agent replAgentRecord, prev, cur *replAgentLive) {
			mhIngestReplLive(mhStoreForDir(a.update.appDataRoot), agent, prev, cur)
		}
		a.repl.console = console
		if !a.serviceMode {
			go a.replPoll()
			go a.watchBoots(console)
		}
	}
	return a.repl.console
}

// replPoll refreshes every agent while the application runs.
func (a *application) replPoll() {
	observed := map[string]trendSample{}
	for {
		a.mu.Lock()
		console, closing := a.repl.console, a.closing
		a.mu.Unlock()
		if closing {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		console.Refresh(ctx)
		cancel()
		if targets := a.replTargets(); targets != nil {
			tCtx, tCancel := context.WithTimeout(context.Background(), 45*time.Second)
			targets.Refresh(tCtx)
			tCancel()
		}
		a.refreshLocalTarget(context.Background())
		a.replKeepLocalReceiver(console)
		a.replAutoUpdateAgents(console)
		a.rmTick(console)
		a.msTick(console)
		observed = a.trendPoll(console, observed)
		a.mu.Lock()
		a.repl.refreshed = time.Now()
		a.mu.Unlock()
		time.Sleep(replPollInterval)
	}
}

type replNetResource struct {
	Scope, Type, DisplayType, Usage          uint32
	LocalName, RemoteName, Comment, Provider *uint16
}

// replConnectIPC opens an authenticated session to \\host\IPC$ with the
// account given; the returned function closes it.
func replConnectIPC(host, user, password string) (func(), error) {
	if user == "" {
		return func() {}, nil
	}
	remote, _ := windows.UTF16PtrFromString(`\\` + host + `\IPC$`)
	userPtr, _ := windows.UTF16PtrFromString(user)
	passPtr, _ := windows.UTF16PtrFromString(password)
	resource := replNetResource{RemoteName: remote}
	result, _, _ := replWNetAddConnection2.Call(uintptr(unsafe.Pointer(&resource)), uintptr(unsafe.Pointer(passPtr)), uintptr(unsafe.Pointer(userPtr)), 0)
	switch windows.Errno(result) {
	case 0:
	case windows.Errno(1219):
		return nil, errors.New("this computer already has a connection to " + host + " under another account; leave the account blank to use it, or close that connection (net use) first")
	case windows.ERROR_ACCESS_DENIED, windows.Errno(1326):
		return nil, errors.New("the account or password was refused by " + host)
	default:
		return nil, fmt.Errorf("could not connect to %s: %w", host, windows.Errno(result))
	}
	return func() { replWNetCancelConnection2.Call(uintptr(unsafe.Pointer(remote)), 0, 1) }, nil
}

// replIPCShared counts the users of each run-scoped IPC$ connection, so
// several copy rounds to the same host (a migration plan copies VMs in
// parallel) share one connection and the last to finish removes it.
var replIPCShared = struct {
	sync.Mutex
	hosts map[string]*replIPCEntry
}{hosts: map[string]*replIPCEntry{}}

type replIPCEntry struct {
	user  string
	count int
	close func()
}

// replConnectIPCShared is replConnectIPC for callers that may overlap.
func replConnectIPCShared(host, user, password string) (func(), error) {
	if user == "" {
		return func() {}, nil
	}
	key := strings.ToLower(strings.TrimSpace(host))
	replIPCShared.Lock()
	defer replIPCShared.Unlock()
	entry := replIPCShared.hosts[key]
	if entry != nil && !strings.EqualFold(entry.user, user) {
		return nil, errors.New("this computer is already connected to " + host + " under another account for another copy; wait for it to finish")
	}
	if entry == nil {
		closer, err := replConnectIPC(host, user, password)
		if err != nil {
			return nil, err
		}
		entry = &replIPCEntry{user: user, close: closer}
		replIPCShared.hosts[key] = entry
	}
	entry.count++
	var once sync.Once
	return func() {
		once.Do(func() {
			replIPCShared.Lock()
			defer replIPCShared.Unlock()
			entry.count--
			if entry.count == 0 {
				entry.close()
				if replIPCShared.hosts[key] == entry {
					delete(replIPCShared.hosts, key)
				}
			}
		})
	}, nil
}

// replAgentScript runs Install-ReplicationAgent.ps1 for one server and
// returns its @@AGENT@@ answer. Other lines go to log; the answer line
// carries the agent key, so it is never logged.
func (a *application) replAgentScript(ctx context.Context, mode, host, user, password string, port int, log func(string), extra ...string) (replAgentScriptReply, error) {
	var reply replAgentScriptReply
	directory, runner, err := a.prepareRestoreEngineNamed("Agent-Setup-", replAgentScriptName)
	if err != nil {
		return reply, err
	}
	defer os.RemoveAll(directory)
	folderName, exeName := replAgentFolderName, replAgentExeName
	if mode == "ReceiverAnswer" {
		folderName, exeName = vmReceiverServiceFolder, vmReceiverServiceExe
	}
	arguments := replAgentScriptArguments(runner, mode, kerberosName(host), port, folderName, exeName)
	arguments = append(arguments, extra...)
	// The answer also goes to a file in this private folder, protected for
	// this Windows user, so it is not lost with the script's output
	// (rule 376). The folder is removed when this returns.
	answerFile := filepath.Join(directory, "answer.dat")
	arguments = append(arguments, "-AnswerFile", answerFile)
	if mode == "Pair" {
		arguments = append(arguments, "-AppVersion", appVersion)
	}
	if strictSecurity.Load() {
		// Stricter security (rule 372): one console per agent, and a Target
		// Service that needs its separate administration key.
		if mode == "Install" || mode == "Pair" {
			arguments = append(arguments, "-ReplaceKeys")
		} else if mode == "Receiver" {
			arguments = append(arguments, "-RequireTargetKey")
		}
	}
	if mode == "Install" || mode == "Receiver" {
		self, err := os.Executable()
		if err != nil {
			return reply, err
		}
		// An agent already installed at this version or newer is only
		// paired (rule 202).
		arguments = append(arguments, "-AgentPath", self, "-AppVersion", appVersion)
	}
	input, _ := json.Marshal(map[string]string{"user": user, "password": password})
	input = append(input, '\n')
	defer func() {
		for i := range input {
			input[i] = 0
		}
	}()
	command := exec.CommandContext(ctx, a.powerShellPath, arguments...)
	command.Stdin = bytes.NewReader(input)
	var answer string
	connected := false
	runErr := a.runEngineProcess(command, func(line string) {
		if rest, ok := strings.CutPrefix(line, replAgentAnswerPrefix); ok {
			answer = rest
			return
		}
		if strings.TrimSpace(line) != "" {
			low := strings.ToLower(line)
			if strings.Contains(low, ": found an agent") ||
				strings.Contains(low, ": found the agent") ||
				strings.Contains(low, ": sending the agent") ||
				strings.Contains(low, ": checking the copy") ||
				strings.Contains(low, ": removing the agent") ||
				strings.Contains(low, ": asking the target service") ||
				strings.Contains(low, ": starting the agent") {
				connected = true
			}
			log(line)
		}
	}, func(*exec.Cmd) {})
	if answer == "" {
		if kept, err := replReadAnswerFile(answerFile, replUnseal); err == nil {
			answer = kept
			log(host + ": the setup's answer did not arrive on its output, so it was read from its answer file.")
		} else if !os.IsNotExist(err) {
			log(host + ": the setup's answer file could not be read: " + err.Error())
		}
	}
	if answer == "" {
		if runErr != nil {
			err := fmt.Errorf("the setup on %s did not finish: %v", host, runErr)
			if connected {
				return reply, &replPostConnectError{err: err}
			}
			return reply, err
		}
		err := errors.New("the setup on " + host + " returned nothing")
		if connected {
			return reply, &replPostConnectError{err: err}
		}
		return reply, err
	}
	reply, err = replParseAgentAnswer(answer)
	answer = ""
	if err != nil && connected {
		return reply, &replPostConnectError{err: err}
	}
	return reply, err
}

// replDirectUpdateOne updates an already-paired Windows agent (3.5.54+) by
// streaming this console's signed executable directly over its pinned TLS +
// API-key connection and waiting for SCM to restart the service into appVersion.
func (a *application) replDirectUpdateOne(ctx context.Context, console *replConsole, agentID, host string, log func(string)) error {
	if console == nil || agentID == "" {
		return errReplAgentNoDirectUpdate
	}
	rawClient, err := console.Client(agentID)
	if err != nil {
		return err
	}
	client, ok := rawClient.(*replAgentClient)
	if !ok {
		return errReplAgentNoDirectUpdate
	}
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}
	holds := a.replHolds()
	holds.mu.Lock()
	defer holds.mu.Unlock()
	defer func() {
		// Also after a failure: its jobs never stay paused for an update.
		// The agent may still be restarting; the poll then tries again.
		releaseCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := holds.release(releaseCtx, client, agentID); err != nil && log != nil {
			log(host + ": its jobs are resumed as soon as the agent answers: " + err.Error())
		}
	}()
	err = replSendHeldUpdate(ctx, client, holds, agentID, time.Now(), func() error {
		return client.UpdateAgent(ctx, selfPath, appVersion, log)
	})
	if err != nil {
		return err
	}
	if log != nil {
		log(fmt.Sprintf("%s: the verified update is staged; waiting for the agent service to restart into %s.", host, appVersion))
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		hello, err := client.Hello(callCtx)
		cancel()
		if err == nil && strings.EqualFold(strings.TrimSpace(hello.Version), strings.TrimSpace(appVersion)) {
			console.RefreshOne(ctx, agentID)
			if log != nil {
				log(fmt.Sprintf("%s: the agent is updated to %s.", host, hello.Version))
			}
			return nil
		}
	}
	console.RefreshOne(ctx, agentID)
	return fmt.Errorf("the agent on %s restarted for the update but did not answer with %s within 90 seconds", host, appVersion)
}

func (a *application) replHolds() *replUpdateHolds {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.repl.holds == nil {
		a.repl.holds = loadReplUpdateHolds(filepath.Join(a.update.appDataRoot, "Replication", "update-holds.json"))
	}
	return a.repl.holds
}

// replResumeHeldOnClose lets jobs held for an agent update go on when the
// application closes, so they do not wait for its next start (rule 375). It
// returns at once when none is held.
func (a *application) replResumeHeldOnClose() {
	path := filepath.Join(a.update.appDataRoot, "Replication", "update-holds.json")
	if len(loadReplUpdateHolds(path).Jobs) == 0 {
		return
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if left := replResumeHeldNow(ctx, path, 2*time.Second, console.Client); left > 0 {
		a.logUpdate("Jobs of %d agent(s) held for an update are resumed when the application opens again.", left)
	}
}

// replQueueUpdateLocked keeps an update the agent was too busy for, so it
// runs by itself in the next gap. An earlier request keeps its time. Caller
// holds a.mu.
func (a *application) replQueueUpdateLocked(id string, wait replDeferredUpdate) {
	if a.repl.update.Waiting == nil {
		a.repl.update.Waiting = map[string]replDeferredUpdate{}
	}
	if wait.At.IsZero() {
		wait.At = time.Now().UTC()
	}
	a.repl.update.Waiting[id] = wait
	delete(a.repl.update.Errors, id)
	a.repl.serial++
}

// replPushOne installs or updates the agent on one server through
// PowerShell remoting (Install-ReplicationAgent.ps1), then pairs it.
func (a *application) replPushOne(ctx context.Context, host, user, password string, port int, log func(string)) error {
	return a.replPushOneMode(ctx, "Install", host, user, password, port, log)
}

// replPushOneMode runs the push in one mode: Install installs, updates or
// pairs; Pair only gives a running agent a new key and never restarts it.
func (a *application) replPushOneMode(ctx context.Context, mode, host, user, password string, port int, log func(string)) error {
	return a.replPushOneModeAuth(ctx, mode, host, user, password, port, log, nil)
}

// replPushOneModeAuth is replPushOneMode with an optional callback invoked as
// soon as Install-ReplicationAgent.ps1 authenticates and finishes on the
// remote server, before replRegister waits for the restarted agent to answer.
func (a *application) replPushOneModeAuth(ctx context.Context, mode, host, user, password string, port int, log func(string), onAuthOK func()) error {
	reply, err := a.replAgentScript(ctx, mode, host, user, password, port, log)
	if err != nil && mode == "Start" && strings.Contains(err.Error(), "NOSTART:") {
		// An agent older than rule 288 cannot start itself: install this
		// console's version over it, which keeps its port, certificate and
		// jobs and starts its service (the reinstall James did by hand).
		log(host + ": its agent is too old to start itself, so this console's version is installed over it; its jobs carry on.")
		mode = "Install"
		reply, err = a.replAgentScript(ctx, mode, host, user, password, port, log)
	}
	if err != nil {
		return err
	}
	if onAuthOK != nil {
		onAuthOK()
	}
	if mode == "Start" {
		// Start keeps the agent's key and certificate: nothing to register,
		// only check that its port answers this computer now (rule 288).
		if reply.Port >= 1024 && reply.Port <= 65535 {
			port = reply.Port
		}
		return replWaitAgentPort(ctx, replRegisterHost(reply, host), port, reply.Started, log)
	}
	_, err = a.replRegister(ctx, replRegisterHost(reply, host), replRegisterPort(reply, port), reply.Thumbprint, reply.Key, log)
	reply.Key = ""
	if err != nil {
		return &replPostConnectError{err: err}
	}
	return nil
}

// replWaitAgentPort waits up to two minutes for the agent's port to take a
// connection from this computer after Start mode.
func replWaitAgentPort(ctx context.Context, host string, port int, started bool, log func(string)) error {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	var last error
	for attempt := 0; attempt < 24; attempt++ {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", address)
		if err == nil {
			conn.Close()
			if started {
				log(fmt.Sprintf("%s: the agent service was stopped; it is started and answering again. Its jobs carry on where they stopped.", host))
			} else {
				log(fmt.Sprintf("%s: the agent service was already running and answers now.", host))
			}
			return nil
		}
		last = err
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("the agent service runs on %s but its port %d does not answer this computer (%v); check that a firewall between them allows the port", host, port, last)
}

// replRegister adds a newly installed agent to the console, waiting for it
// to answer.
func (a *application) replRegister(ctx context.Context, host string, port int, thumbprint, key string, log func(string)) (*replAgentRecord, error) {
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console == nil {
		return nil, errors.New("the console's records could not be opened")
	}
	var last error
	for attempt := 0; attempt < 15; attempt++ {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		record, err := console.Add(callCtx, net.JoinHostPort(host, strconv.Itoa(port)), thumbprint, key, true)
		cancel()
		if err == nil {
			log(fmt.Sprintf("%s: the agent is installed and answering.", host))
			return record, nil
		}
		last = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		time.Sleep(4 * time.Second)
	}
	return nil, fmt.Errorf("the agent is installed but does not answer on port %d (%v); check that the port is open between this computer and %s", port, last, host)
}

// replPushLinux installs the agent on a Linux server over SSH.
func (a *application) replPushLinux(ctx context.Context, target replSSHTarget, agent []byte, missing error, port int, log func(string)) error {
	key, thumbprint, port, err := replSSHInstallAgent(ctx, target, agent, missing, appVersion, port, log)
	if err != nil {
		return err
	}
	record, err := a.replRegister(ctx, target.Host, port, thumbprint, key, log)
	if err != nil {
		return err
	}
	a.mu.Lock()
	console := a.replConsoleLocked()
	a.mu.Unlock()
	if console != nil {
		console.SetSSH(record.ID, target.Port, target.HostKey)
	}
	return nil
}

// startReplUninstall removes one agent in the background: Windows through
// PowerShell remoting (the server runs the agent's own --agent-uninstall),
// Linux over SSH. The Uninstall agent window shows its steps live from
// /api/repl/state; on success the agent leaves the list.
func (a *application) startReplUninstall(record replAgentRecord, user, password, hostKey string) error {
	target := replUninstallTarget(record.Address, record.Name)
	if record.OS == "Linux" {
		// SSH pins the host key, not a name: keep the address it was added by.
		target = replUninstallTarget(record.Address, "")
	}
	name := record.Name
	if name == "" {
		name = target
	}
	a.mu.Lock()
	if a.repl.uninstall != nil && a.repl.uninstall.Running {
		running := a.repl.uninstall.Name
		a.mu.Unlock()
		return errors.New("The agent is already being removed from " + running + ". Wait for it to finish.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	a.repl.uninstall = &replUninstall{ID: record.ID, Name: name, Target: target, Running: true, Started: time.Now().UTC(), Log: []string{}}
	a.repl.uninstallCancel = cancel
	a.mu.Unlock()
	log := func(text string) {
		line := uiClockSec(time.Now()) + "  " + text
		a.mu.Lock()
		if u := a.repl.uninstall; u != nil && u.ID == record.ID {
			u.Log = append(u.Log, line)
			if len(u.Log) > 200 {
				u.Log = u.Log[len(u.Log)-200:]
			}
		}
		a.mu.Unlock()
		a.replLog(text)
	}
	go func() {
		defer cancel()
		var err error
		var reply replAgentScriptReply
		if record.OS == "Linux" {
			key := record.SSHHostKey
			if hostKey != "" {
				key = hostKey
			}
			log(target + ": connecting over SSH to remove the agent.")
			err = replSSHUninstallAgent(ctx, replSSHTarget{Host: target, Port: record.SSHPort, User: user, Password: password, HostKey: key})
			reply.Removed = err == nil
		} else {
			reply, err = a.replAgentScript(ctx, "Uninstall", target, user, password, replAgentPort, log)
		}
		password = ""
		done := &replUninstall{}
		if err != nil {
			text := err.Error()
			if ctx.Err() == context.Canceled {
				text = "stopped before it finished"
			}
			advice := replUninstallExplain(name, text)
			if ctx.Err() == context.Canceled {
				advice = replUninstallAdvice{"Removing the agent from " + name + " was stopped.", "Try again to finish removing it.", "retry"}
			}
			done.Say, done.Do, done.Fix, done.Details = advice.Say, advice.Do, advice.Fix, text
			log(target + ": the agent was not removed: " + text)
		} else {
			done.OK = true
			done.Leftover = record.OS != "Linux" && !reply.Removed
			a.mu.Lock()
			console := a.replConsoleLocked()
			a.mu.Unlock()
			if console != nil {
				console.Forget(record.ID)
			}
			log(target + ": the agent was removed and taken off the list.")
		}
		a.mu.Lock()
		if u := a.repl.uninstall; u != nil && u.ID == record.ID {
			u.Running, u.Ended = false, time.Now().UTC()
			u.OK, u.Leftover, u.Say, u.Do, u.Fix, u.Details = done.OK, done.Leftover, done.Say, done.Do, done.Fix, done.Details
		}
		a.repl.uninstallCancel = nil
		a.mu.Unlock()
	}()
	return nil
}

func replSplitHosts(text string) ([]string, error) {
	hosts := []string{}
	seen := map[string]bool{}
	for _, field := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' ' || r == '\t' }) {
		host := strings.TrimPrefix(strings.TrimSpace(field), `\\`)
		if host == "" {
			continue
		}
		if !replHostPattern.MatchString(host) {
			return nil, fmt.Errorf("%q is not a server name or IPv4 address", host)
		}
		if !seen[strings.ToLower(host)] {
			seen[strings.ToLower(host)] = true
			hosts = append(hosts, host)
		}
	}
	if len(hosts) == 0 {
		return nil, errors.New("enter at least one server name")
	}
	if len(hosts) > 100 {
		return nil, errors.New("install on at most 100 servers at a time")
	}
	return hosts, nil
}

func (a *application) replLog(text string) {
	a.mu.Lock()
	line := uiClockSec(time.Now()) + "  " + text
	a.repl.pushLog = append(a.repl.pushLog, line)
	if len(a.repl.pushLog) > 300 {
		a.repl.pushLog = a.repl.pushLog[len(a.repl.pushLog)-300:]
	}
	serviceLog := a.serviceLog
	a.mu.Unlock()
	if serviceLog != nil {
		serviceLog(text)
	}
}

func (a *application) handleReplState(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	// The account the drive copies hold, name only: Pair again and Update
	// agent use it (never the password).
	heldAgent, heldUser, _, heldSource := a.vsHeldInfo()
	a.mu.Lock()
	console := a.replConsoleLocked()
	state := map[string]any{"ok": true, "pushing": a.repl.pushing, "pushLog": append([]string(nil), a.repl.pushLog...), "pushResults": a.repl.pushDone, "serial": a.repl.serial, "isAdministrator": isAdministrator(), "error": a.repl.loadErr, "defaultPort": replAgentPort, "local": a.replLocalStateLocked(), "here": replAgentHere(), "computer": replThisComputer(), "agentUpdates": a.repl.update}
	if !a.repl.refreshed.IsZero() {
		state["refreshed"] = a.repl.refreshed.UTC()
	}
	if u := a.repl.uninstall; u != nil {
		copied := *u
		copied.Log = append([]string(nil), u.Log...)
		state["uninstall"] = copied
	}
	if heldUser != "" {
		state["heldAccount"] = map[string]string{"agent": heldAgent, "user": heldUser, "source": heldSource}
	}
	if driveAgent, driveUser, driveSource := a.vsDriveAccount(); driveUser != "" {
		state["driveAccount"] = map[string]string{"agent": driveAgent, "user": driveUser, "source": driveSource}
	}
	a.mu.Unlock()
	rows, summary := []replAgentRow{}, replSummary{}
	if console != nil {
		rows, summary = console.Rows()
	}
	if remembered := replRememberedPushAccountsForRows(a.vcRememberStore(), rows, os.Getenv("COMPUTERNAME"), appVersion); len(remembered) > 0 {
		state["rememberedAccounts"] = remembered
	}
	now := time.Now().UTC()
	a.decorateRecovery(rows, &summary, now)
	state["agents"], state["summary"], state["now"] = rows, summary, now
	state["consoleVersion"] = appVersion
	state["monitors"] = a.rmViews(rows)
	if !a.serviceMode {
		if current := a.rvStoreGet().accessIndex(); len(current) > 0 {
			state["isolation"] = current
		}
	}
	state["readiness"] = a.rdyForRows(rows)
	if targets := a.replTargets(); targets != nil {
		state["targets"] = targets.List()
	} else {
		state["targets"] = []replTargetRow{}
	}
	if task := replSeedSnapshot(); task != nil {
		state["seed"] = task
	}
	writeJSON(response, http.StatusOK, state)
}

// handleReplRunbook writes the replication runbook (HTML and Word) for every
// job the console sees into a new folder in the output folder.
func (a *application) handleReplRunbook(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) || !decodeVMwareRequest(response, request, nil) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	rows, _ := console.Rows()
	folder := a.vmwareOutputFolder("Replication")
	var plans []*vsPlan
	if targets := a.replTargets(); targets != nil {
		plans = targets.VolSyncPlans()
	}
	local := a.vsPlanCopy()
	if svc, ok := a.localTargetServiceClient(); ok {
		ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
		info, err := svc.Info(ctx)
		cancel()
		local = nil
		if err == nil {
			local = info.VolSyncPlan
		}
	}
	if local != nil {
		plans = append(plans, local)
	}
	now := time.Now()
	a.decorateRecovery(rows, nil, now)
	htmlPath, docxPath, err := writeReplRunbookWithVSS(folder, rows, a.vssProfiles().AllByServer(), now, appVersion, plans...)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, "The runbook could not be written: "+err.Error()+".")
		return
	}
	a.mu.Lock()
	a.repl.runbook = htmlPath
	a.mu.Unlock()
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "runbookPath": htmlPath, "docxPath": docxPath})
}

func (a *application) replFail(response http.ResponseWriter, status int, message string) {
	writeJSON(response, status, map[string]any{"ok": false, "error": message})
}

func (a *application) replConsoleFor(response http.ResponseWriter) *replConsole {
	a.mu.Lock()
	console, loadErr := a.replConsoleLocked(), a.repl.loadErr
	a.mu.Unlock()
	if console == nil {
		a.replFail(response, http.StatusInternalServerError, "The console's records could not be opened: "+loadErr)
	}
	return console
}

func (a *application) handleReplPush(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Hosts    string `json:"hosts"`
		User     string `json:"user"`
		Password string `json:"password"`
		Port     int    `json:"port"`
		// Linux servers are reached over SSH.
		Platform string            `json:"platform"`
		SSHPort  int               `json:"sshPort"`
		HostKeys map[string]string `json:"hostKeys"`
		// Now updates an agent even while one of its jobs copies; the
		// round then resumes from where the receiver saved it.
		Now bool `json:"now"`
		// Remember turns on Remember sign-ins (rule 25) once authentication
		// succeeds, so the password is sealed and an update never asks again.
		Remember bool `json:"remember"`
		// Held pushes with the domain account already held in memory for
		// the server's drive copies even when this computer uses a domain
		// sign-in or the drive plan is not bound to an agent ID yet.
		Held bool `json:"held"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	hosts, err := replSplitHosts(input.Hosts)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, "The servers were not accepted: "+err.Error()+".")
		return
	}
	port := input.Port
	if port == 0 {
		port = replAgentPort
	}
	if port < 1024 || port > 65535 {
		a.replFail(response, http.StatusBadRequest, "Choose an agent port from 1024 to 65535.")
		return
	}
	user, password := strings.TrimSpace(input.User), input.Password
	linux := input.Platform == "linux"
	var linuxAgent []byte
	var linuxMissing error
	sshPort := input.SSHPort
	if linux {
		if user == "" || password == "" {
			a.replFail(response, http.StatusBadRequest, "Type the Linux account (root, or an account that may use sudo) and its password.")
			return
		}
		if sshPort == 0 {
			sshPort = 22
		}
		if sshPort < 1 || sshPort > 65535 {
			a.replFail(response, http.StatusBadRequest, "Choose an SSH port from 1 to 65535.")
			return
		}
		self, err := os.Executable()
		if err == nil {
			linuxAgent, err = replLoadLinuxAgent(filepath.Join(filepath.Dir(self), replLinuxAgentName))
		}
		if err != nil {
			// Without the installer a current agent can still be paired;
			// the push says so for a server that needs the install.
			linuxAgent, linuxMissing = nil, err
		}
	} else if user != "" && password == "" {
		a.replFail(response, http.StatusBadRequest, "Type the account's password, or leave the account blank to use your own sign-in.")
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	// Restarting an agent ends the round it copies, so a Windows agent
	// whose job copies now is updated once that round ends (James,
	// 2026-12-09), unless the request asks for now.
	// When Held is asked for, or on a local sign-in (a workgroup target
	// running the console), a server whose drive copies hold its domain
	// account is reached with that account, so Pair again and Update agent
	// ask for nothing (James, 2026-12-09).
	type replHostMeta struct {
		id           string
		computer     string
		directUpdate bool
	}
	hostMeta := map[string]replHostMeta{}
	var rows []replAgentRow
	if !linux {
		rows, _ = console.Rows()
		for _, host := range hosts {
			if row, ok := replAgentForHost(request.Context(), rows, host, replLookupHost); ok {
				canDirect := replAgentSupportsDirectUpdate(row) && replAgentOlder(row.Live.Version, appVersion)
				hostMeta[host] = replHostMeta{id: row.ID, computer: replAgentComputer(row), directUpdate: canDirect}
			}
		}
	}
	accounts := map[string][2]string{}
	remKeys := map[string]string{}
	if !linux && user == "" && (input.Held || replSignInIsLocal(os.Getenv("USERDOMAIN"), os.Getenv("COMPUTERNAME"))) {
		if heldAgent, heldUser, heldPassword, heldSource := a.vsHeldInfo(); heldUser != "" {
			for _, host := range hosts {
				meta := hostMeta[host]
				if vsHeldMatch(heldAgent, heldUser, heldSource, host, meta.id, meta.computer) {
					accounts[host] = [2]string{heldUser, heldPassword}
				}
			}
		}
		store := a.vcRememberStore()
		computer := os.Getenv("COMPUTERNAME")
		for _, host := range hosts {
			if _, ok := accounts[host]; ok {
				continue
			}
			meta := hostMeta[host]
			if ru, rp, rk, ok := replFindRememberedPushAccount(store, host, meta.computer, computer); ok {
				accounts[host] = [2]string{ru, rp}
				remKeys[host] = rk
			}
		}
	}
	if !linux && input.Held && user == "" {
		missing := false
		for _, host := range hosts {
			if _, ok := accounts[host]; !ok && !hostMeta[host].directUpdate {
				missing = true
				break
			}
		}
		if missing {
			a.replFail(response, http.StatusBadRequest, "The saved account password is no longer held for this server. Type the account and password again.")
			return
		}
	}
	accountFor := func(host string) (string, string) {
		if held, ok := accounts[host]; ok {
			return held[0], held[1]
		}
		return user, password
	}
	// An agent that refuses this console's key is paired again without
	// being installed or updated (Mode Pair), so its running round carries
	// on (James, 2026-12-09: Pair again on a 3.5.43 agent would have
	// updated it and ended C:'s round at 41%).
	modes := map[string]string{}
	if !linux {
		for _, host := range hosts {
			if row, ok := replAgentForHost(request.Context(), rows, host, replLookupHost); ok && replAgentKeyRefused(row) {
				modes[host] = "Pair"
			} else if ok && replAgentNotRunning(row) {
				// A stopped agent is only started (rule 288): no program
				// is sent and its key, port and jobs stay as they are.
				modes[host] = "Start"
			}
		}
	}
	deferred := []string{}
	if !linux && !input.Now {
		keep := hosts[:0]
		a.mu.Lock()
		for _, host := range hosts {
			row, ok := replAgentForHost(request.Context(), rows, host, replLookupHost)
			if !ok || !replAgentCopying(row) || modes[host] == "Pair" || modes[host] == "Start" {
				keep = append(keep, host)
				continue
			}
			if a.repl.update.Waiting == nil {
				a.repl.update.Waiting = map[string]replDeferredUpdate{}
			}
			hu, hp := accountFor(host)
			meta := hostMeta[host]
			a.repl.update.Waiting[row.ID] = replDeferredUpdate{
				Host:          host,
				User:          hu,
				Password:      hp,
				Port:          port,
				Remember:      input.Remember && hu == user && user != "" && password != "",
				Typed:         user != "" && hu == user,
				DirectUpdate:  meta.directUpdate,
				AgentComputer: meta.computer,
				At:            time.Now().UTC(),
			}
			deferred = append(deferred, host)
		}
		if len(deferred) > 0 {
			a.repl.serial++
		}
		a.mu.Unlock()
		hosts = keep
		for _, host := range deferred {
			a.replLog(host + ": a job of this agent is copying now, so its update waits until that round ends and then runs by itself.")
		}
		if len(hosts) == 0 {
			writeJSON(response, http.StatusAccepted, map[string]any{"ok": true, "deferred": deferred})
			return
		}
	}
	if !a.beginCriticalOperation() {
		a.replFail(response, http.StatusConflict, "An update is being installed.")
		return
	}
	a.mu.Lock()
	if a.repl.pushing || a.closing {
		a.mu.Unlock()
		a.endCriticalOperation()
		a.replFail(response, http.StatusConflict, "Agents are already being installed.")
		return
	}
	if a.repl.update.Errors == nil {
		a.repl.update.Errors = map[string]string{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.repl.pushing, a.repl.cancel, a.repl.pushDone, a.repl.pushLog = true, cancel, nil, nil
	if len(hosts) > 0 {
		a.repl.update.Running = hostMeta[hosts[0]].id
	}
	a.repl.serial++
	a.mu.Unlock()
	a.replLog(fmt.Sprintf("Installing the agent on %s.", vmPlural(len(hosts), "server", "servers")))
	go func() {
		defer a.endCriticalOperation()
		defer cancel()
		results := []replPushResult{}
		rememberLogged := false
		computer := os.Getenv("COMPUTERNAME")
		for _, host := range hosts {
			if ctx.Err() != nil {
				results = append(results, replPushResult{Host: host, Error: "Stopped before this server."})
				continue
			}
			meta := hostMeta[host]
			if meta.id != "" {
				a.mu.Lock()
				a.repl.update.Running = meta.id
				a.repl.serial++
				a.mu.Unlock()
			}
			var err error
			if linux {
				err = a.replPushLinux(ctx, replSSHTarget{Host: host, Port: sshPort, User: user, Password: password, HostKey: input.HostKeys[host]}, linuxAgent, linuxMissing, port, a.replLog)
			} else {
				mode := "Install"
				if modes[host] == "Pair" || modes[host] == "Start" {
					mode = modes[host]
				}
				usedDirect := false
				if mode == "Install" && meta.directUpdate && meta.id != "" {
					a.replLog(host + ": updating the agent directly over its paired TLS connection (no Windows password needed).")
					err = a.replDirectUpdateOne(ctx, console, meta.id, host, a.replLog)
					if err == nil || !errors.Is(err, errReplAgentNoDirectUpdate) {
						usedDirect = true
					} else if hu, hp := accountFor(host); hu == "" && hp == "" && replSignInIsLocal(os.Getenv("USERDOMAIN"), computer) {
						usedDirect = true
					}
				}
				if !usedDirect {
					hu, hp := accountFor(host)
					if _, held := accounts[host]; held {
						if remKeys[host] != "" {
							a.replLog(host + ": using remembered account " + hu + ".")
						} else {
							a.replLog(host + ": using " + hu + ", the account its drive copies use.")
						}
					}
					if mode == "Pair" {
						a.replLog(host + ": pairing its agent again without reinstalling or restarting it, so its jobs carry on.")
					} else if mode == "Start" {
						a.replLog(host + ": its agent refuses connections, so its service is started without reinstalling it.")
					}
					saveCreds := func() {
						if hu == "" || hp == "" {
							return
						}
						store := a.vcRememberStore()
						if hu == user && user != "" && password != "" && input.Remember {
							if serr := store.SetEnabled(true); serr != nil {
								a.replLog(host + ": Remember sign-ins could not be enabled: " + serr.Error())
							}
						}
						if store.Enabled() {
							if replRememberPushAccount(store, host, hu, hp, computer, time.Now()) {
								if hu == user && input.Remember && !rememberLogged {
									rememberLogged = true
									a.replLog("Remember sign-ins is on, so the password typed for " + hu + " is kept encrypted for this Windows account and an update never asks for it again.")
								}
							} else if hu == user && input.Remember {
								if !vsDomainAccount(hu, host, computer) {
									a.replLog(host + ": " + hu + " was not remembered because only domain accounts (DOMAIN\\user or user@domain.tld) are saved for remote pushes.")
								} else {
									a.replLog(host + ": the remembered sign-in for " + hu + " could not be saved to Settings\\vcenter-signins.json.")
								}
							}
						}
					}
					err = a.replPushOneModeAuth(ctx, mode, host, hu, hp, port, a.replLog, saveCreds)
					if err == nil {
						if meta.id == "" || meta.computer == "" {
							rowsAfter, _ := console.Rows()
							if row, ok := replAgentForHost(ctx, rowsAfter, host, replLookupHost); ok {
								meta = replHostMeta{id: row.ID, computer: replAgentComputer(row)}
							}
						}
						if hu == user && a.vsOfferAgentPassword(host, meta.id, meta.computer, hu, hp) {
							a.replLog(host + ": the drive copies use " + hu + " too, so they have its password now.")
						}
					} else if rk := remKeys[host]; rk != "" && replPushAuthRefused(err) {
						_ = a.vcRememberStore().Forget(rk, "The remembered account "+hu+" for "+host+" was refused, so it was forgotten. Type the account again.")
					}
				}
			}
			if meta.id != "" {
				a.mu.Lock()
				if replUpdateIsBusy(err) {
					hu, hp := accountFor(host)
					a.replQueueUpdateLocked(meta.id, replDeferredUpdate{Host: host, User: hu, Password: hp, Port: port, DirectUpdate: true, AgentComputer: meta.computer, Retry: time.Now().Add(replBusyRetry)})
				} else if err != nil {
					a.repl.update.Errors[meta.id] = err.Error()
				} else {
					delete(a.repl.update.Errors, meta.id)
				}
				a.mu.Unlock()
			}
			result := replPushResult{Host: host, OK: err == nil}
			if err != nil {
				result.Error = err.Error()
				var untrusted *replUntrustedHostKey
				if errors.As(err, &untrusted) {
					result.HostKey, result.Changed = untrusted.Fingerprint, untrusted.Changed
				}
				if replUpdateIsBusy(err) && meta.id != "" {
					result.Error, result.Waiting = "", true
					a.replLog(replUpdateBusyLog(host, err))
				} else {
					a.replLog(host + ": " + err.Error())
				}
			}
			results = append(results, result)
		}
		a.mu.Lock()
		a.repl.pushing, a.repl.cancel, a.repl.pushDone, a.repl.update.Running = false, nil, results, ""
		a.repl.serial++
		a.mu.Unlock()
		a.replLog("Finished installing agents.")
	}()
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true, "deferred": deferred})
}

func (a *application) handleReplAgent(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Action     string `json:"action"` // add, forget, uninstall, stop-push, refresh, disks
		LayoutOnly bool   `json:"layoutOnly"`
		ID         string `json:"id"`
		Address    string `json:"address"`
		Thumbprint string `json:"thumbprint"`
		Key        string `json:"key"`
		Code       string `json:"code"`
		User       string `json:"user"`
		Password   string `json:"password"`
		HostKey    string `json:"hostKey"`
		// Alternates are the receiver's other addresses (receiverdisks).
		Alternates []string `json:"alternates"`
		// Target identifies a paired Target Service (receiverdisks) so its
		// pairing code stays server-side.
		Target string `json:"target"`
		// Port is the agent's port for install-here (0 is the default).
		Port int `json:"port"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	defer func() { input.Code, input.Password = "", "" }()
	if input.Action == "install-here" {
		a.replInstallHereRequest(response, input.Port)
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	parent, timeout := context.Background(), 45*time.Second
	if input.Action == "disks" && input.LayoutOnly || input.Action == "migration-evidence" {
		parent, timeout = request.Context(), replLayoutTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	if input.Action == "forget" || input.Action == "uninstall" {
		if !a.reverse.operation.TryLock() {
			a.replFail(response, http.StatusConflict, "Wait for the current return check to finish.")
			return
		}
		defer a.reverse.operation.Unlock()
		if _, active := a.rvStoreGet().accessFor(input.ID, ""); active {
			a.replFail(response, http.StatusConflict, "Keep the paired agent until its client isolation plan is retired. Review Isolated jobs.")
			return
		}
	}
	switch input.Action {
	case "add":
		record, err := console.Add(ctx, input.Address, input.Thumbprint, input.Key, false)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The agent was not added: "+err.Error()+".")
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "id": record.ID, "name": record.Name})
	case "forget":
		if err := console.Forget(input.ID); err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "uninstall":
		record, ok := console.Record(input.ID)
		if !ok {
			a.replFail(response, http.StatusBadRequest, "That agent is no longer listed. Refresh the list.")
			return
		}
		if err := a.startReplUninstall(record, strings.TrimSpace(input.User), input.Password, input.HostKey); err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		writeJSON(response, http.StatusAccepted, map[string]any{"ok": true, "started": true})
	case "stop-uninstall":
		a.mu.Lock()
		if a.repl.uninstallCancel != nil {
			a.repl.uninstallCancel()
		}
		a.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "clear-uninstall":
		a.mu.Lock()
		if a.repl.uninstall != nil && !a.repl.uninstall.Running {
			a.repl.uninstall = nil
		}
		a.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "stop-push":
		a.mu.Lock()
		if a.repl.cancel != nil {
			a.repl.cancel()
		}
		a.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "refresh":
		if input.ID != "" {
			console.RefreshOne(ctx, input.ID)
		} else {
			console.Refresh(ctx)
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "receiverdisks":
		if targetID := strings.TrimSpace(input.Target); targetID != "" {
			targets := a.replTargets()
			if targets == nil {
				a.replFail(response, http.StatusInternalServerError, "The paired target list could not be opened.")
				return
			}
			rec, ok := targets.Record(targetID)
			if !ok {
				a.replFail(response, http.StatusBadRequest, "That target service is not listed.")
				return
			}
			if strings.TrimSpace(input.Address) == "" {
				input.Address = rec.Address
			}
			input.Thumbprint = rec.Thumbprint
			input.Code = rec.code
		}
		address, err := vmReceiverAddress(input.Address)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The receiver was not accepted: "+err.Error()+".")
			return
		}
		// The agent sends the copies, so the agent checks: this console may
		// reach an address (a storage or cluster network) the server cannot.
		if input.ID != "" {
			if client, err := console.Client(input.ID); err == nil {
				check, err := client.CheckReceiver(ctx, replReceiverLink{Address: address, Alternates: input.Alternates, Thumbprint: input.Thumbprint, Code: input.Code})
				if err == nil {
					writeJSON(response, http.StatusOK, map[string]any{"ok": true, "folder": check.Folder, "disks": check.Disks, "address": check.Address, "from": "agent", "tried": check.Tried})
					return
				}
				if !errors.Is(err, errReplAgentNoReceiverCheck) {
					a.replFail(response, http.StatusBadRequest, "The server could not reach the receiver: "+err.Error())
					return
				}
			}
		}
		folder, disks, err := vmReceiverDescribe(ctx, address, input.Thumbprint, input.Code)
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The receiver could not be reached from this computer: "+err.Error())
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "folder": folder, "disks": disks, "address": address, "from": "console"})
	case "migration-evidence":
		raw, err := console.Client(input.ID)
		if err == nil {
			reader, ok := raw.(interface {
				migrationEvidence(context.Context) (pfSource, error)
			})
			if ok {
				facts, readErr := reader.migrationEvidence(ctx)
				if readErr == nil {
					writeJSON(response, http.StatusOK, map[string]any{"ok": true, "agent": input.ID, "facts": facts, "received": time.Now().UTC()})
					return
				}
			}
		}
		a.replFail(response, http.StatusBadGateway, "Windows preflight is unavailable. Check the paired source and update its agent before trying again.")
	case "services":
		raw, err := console.Client(input.ID)
		if err == nil {
			client, ok := raw.(interface {
				CutoverServices(context.Context) ([]replServiceInfo, error)
			})
			if !ok {
				a.replFail(response, http.StatusBadRequest, "Update the source agent to list services.")
				return
			}
			var rows []replServiceInfo
			var restores bool
			if rows, restores, err = replServicesFull(ctx, client); err == nil {
				writeJSON(response, http.StatusOK, map[string]any{"ok": true, "agent": input.ID, "services": rows, "restoresStopped": restores})
				return
			}
		}
		a.replFail(response, http.StatusBadRequest, "Could not read services from the source: "+err.Error())
	case "disks":
		client, err := console.Client(input.ID)
		if err == nil {
			read := client.Disks
			if layout, ok := client.(interface {
				DiskLayout(context.Context) ([]replDiskInfo, error)
			}); input.LayoutOnly && ok {
				read = layout.DiskLayout
			}
			var disks []replDiskInfo
			if disks, err = read(ctx); err == nil {
				// Keep the server's drive letters from before any cutover
				// for the after-cutover checks (rule 258).
				if !acAgentCutOver(console, input.ID) {
					acSaveDrives(console.path, input.ID, acDriveLetters(disks))
					go lmRecordPower(console, input.ID)
				}
				writeJSON(response, http.StatusOK, map[string]any{"ok": true, "disks": disks})
				return
			}
		}
		a.replFail(response, http.StatusBadRequest, "The agent's disks could not be listed: "+err.Error())
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
	}
}

func (a *application) handleReplJob(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Agent  string       `json:"agent"`
		Action string       `json:"action"` // save, pause, resume, sync, rescan, cutover, delete, clear, schedule, cancel-cutover, log
		ID     string       `json:"id"`
		Spec   *replJobSpec `json:"spec"`
		At     *time.Time   `json:"at"`
		Typed  string       `json:"typed"`
		// Refuse the old option even when a stale page submits it with cutover.
		RehearseFailFinal bool `json:"rehearseFailFinal"`
		// FinalVerify is the live cutover's verification choice (rule 294).
		FinalVerify string `json:"finalVerify"`
		// OffStayed: see targetLiveCutRequest.
		OffStayed bool `json:"offStayed"`
		// Local sends the job to this computer's receiver (started when
		// needed) in Folder; the pairing code never reaches the page.
		Local  bool   `json:"local"`
		Folder string `json:"folder"`
		// Target sends the job to a paired Target Service; its pairing code
		// stays server-side.
		Target     string `json:"target"`
		DriveFiles bool   `json:"driveFiles"`
		// Reviewed is the readiness revision the page showed when the
		// operator confirmed a cutover (AGENTS rule 260).
		Reviewed      string `json:"reviewed"`
		Isolation     string `json:"isolation"`
		AccessVersion int    `json:"accessVersion"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	client, err := console.Client(input.Agent)
	if err != nil {
		a.replFail(response, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// The answer leaves when this returns: a server that is off must not
	// hold it back while it is read again (rule 379).
	defer func() {
		read := make(chan struct{})
		go func() {
			console.RefreshOne(context.Background(), input.Agent)
			close(read)
		}()
		select {
		case <-read:
		case <-time.After(3 * time.Second):
		}
	}()
	// Serialize plan changes with enrollment.
	if input.Action == "save" || input.Action == "delete" || input.Action == "finish-by-hand" || input.Action == "schedule" {
		id := input.ID
		if input.Action == "save" && input.Spec != nil {
			id = input.Spec.ID
		}
		if id != "" {
			if !a.reverse.operation.TryLock() {
				a.replFail(response, http.StatusConflict, "Wait for the current return check to finish.")
				return
			}
			defer a.reverse.operation.Unlock()
			if _, ok := a.rvStoreGet().accessFor(input.Agent, id); ok && !(input.Action == "schedule" && input.At == nil) {
				a.replFail(response, http.StatusConflict, "This job is bound to a client isolation plan. Use Cut over now or review Client isolation.")
				return
			}
		}
	}
	switch input.Action {
	case "save":
		if input.Spec == nil {
			a.replFail(response, http.StatusBadRequest, "The job is missing.")
			return
		}
		if input.Spec.NoStopFor != "" && (input.Spec.NoStopFor != input.Agent || len(input.Spec.StopServices) > 0) {
			a.replFail(response, http.StatusBadRequest, "Review which services to stop on this source.")
			return
		}
		if err := checkCutoverServices(input.Spec.StopServices); err != nil {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		if err := mcBeforeSave(ctx, client, *input.Spec); err != nil {
			a.replFail(response, http.StatusBadRequest, "The job was not saved. "+err.Error()+".")
			return
		}
		if input.Local {
			record, _ := console.Record(input.Agent)
			link, err := a.replLocalReceiver(record.Address, input.Folder)
			if err != nil {
				a.replFail(response, http.StatusBadRequest, "The job was not saved: "+err.Error()+".")
				return
			}
			link.Then = input.Spec.Receiver.Then // a hop from this computer's receiver
			input.Spec.Receiver = link
		} else if targetID := strings.TrimSpace(input.Target); targetID != "" {
			targets := a.replTargets()
			if targets == nil {
				a.replFail(response, http.StatusInternalServerError, "The paired target list could not be opened.")
				return
			}
			rec, ok := targets.Record(targetID)
			if !ok {
				a.replFail(response, http.StatusBadRequest, "That target service is not listed.")
				return
			}
			if rec.code == "" {
				a.replFail(response, http.StatusBadRequest, "The target pairing code could not be read; add or install the target service again.")
				return
			}
			if err := mcBeforeTargetSave(ctx, targets, targetID, *input.Spec, input.DriveFiles); err != nil {
				a.replFail(response, http.StatusBadRequest, "The job was not saved. "+err.Error()+".")
				return
			}
			addrText := strings.TrimSpace(input.Spec.Receiver.Address)
			if addrText == "" {
				addrText = rec.Address
			}
			addr, err := vmReceiverAddress(addrText)
			if err != nil {
				a.replFail(response, http.StatusBadRequest, "The target receiver was not accepted: "+err.Error()+".")
				return
			}
			input.Spec.Receiver = replReceiverLink{
				Address:    addr,
				Alternates: input.Spec.Receiver.Alternates,
				Thumbprint: rec.Thumbprint,
				Code:       rec.code,
				Then:       input.Spec.Receiver.Then,
			}
		}
		view, err := client.SaveJob(ctx, *input.Spec)
		input.Spec.Receiver.Code = ""
		if err != nil {
			a.replFail(response, http.StatusBadRequest, "The job was not saved: "+err.Error()+".")
			return
		}
		if input.Spec.FilesOnly && strings.TrimSpace(input.Target) == "" {
			// Every drive now goes as files: the virtual disk copy of the
			// system drive is no longer needed (rule 226).
			go a.vsReclaimSystemCopy(input.Spec.ID)
		}
		answer := map[string]any{"ok": true, "job": view}
		if dropped := replSettingsNotKept(*input.Spec, view.Spec); len(dropped) > 0 {
			version := ""
			if hello, herr := client.Hello(ctx); herr == nil {
				version = hello.Version
			}
			answer["notKept"] = replNotKeptText(dropped, version)
			a.replLog("Job " + view.Spec.Name + ": " + replNotKeptText(dropped, version))
		}
		writeJSON(response, http.StatusOK, answer)
	case "log":
		// Rule 300: the old server's lines merged with the target side's
		// cutover and drive-copy lines; the target side still shows while
		// the old server is off.
		lctx, lcancel := context.WithTimeout(ctx, 20*time.Second)
		lines, err := client.Log(lctx, input.ID)
		lcancel()
		answer := a.jlJobLog(ctx, input.ID, lines, err)
		if err != nil && len(answer["lines"].([]string)) == 0 {
			a.replFail(response, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(response, http.StatusOK, answer)
	case "schedule", "cutover", "rehearse", "delete", "finish-by-hand":
		if input.RehearseFailFinal {
			a.replFail(response, http.StatusConflict, "Reopen the job and use Rehearse service recovery. No cutover was requested.")
			return
		}
		// Changing steps need the job's name typed, as elsewhere.
		var held *lcView
		seenOff := false
		jctx, jcancel := ctx, context.CancelFunc(func() {})
		if input.Action == "cutover" {
			held = a.lcHeldCutover(ctx, input.Target, input.ID)
			if seenOff = lcShutdownSeen(held, input.Agent, input.ID); seenOff {
				jctx, jcancel = context.WithTimeout(ctx, lcOffAsk)
			}
		}
		jobs, err := client.Jobs(jctx)
		jcancel()
		if err != nil {
			// A live target move whose old server is already off: its agent
			// cannot answer, so Finish the cutover uses the job as last
			// reported, but only for a job reported cut over with a live plan
			// bound on this computer (PCRODBROCNEW, 2026-12-16).
			// Rule 337: with a paired Target Service the bound plan lives on
			// that target, so it counts the same as one bound here.
			holds := input.Action == "cutover" && (seenOff || a.lcBoundPlan(input.Agent, input.ID) != nil || a.lcTargetHoldsPlan(ctx, input.Target, input.Agent, input.ID))
			cached, usable := lcOffJobs(console.CachedJobs(input.Agent), input.ID, holds, seenOff)
			if !usable {
				a.replFail(response, http.StatusBadRequest, err.Error())
				return
			}
			if seenOff {
				// Ask the person now rather than after the target has
				// waited for that server as well.
				if _, why := lcCarriedState(held, input.Agent, input.ID, "", time.Time{}, input.OffStayed); why != "" {
					a.replFail(response, http.StatusConflict, why)
					return
				}
			}
			a.vmwareLog("Live cutover: the old server's agent does not answer (%v); finishing the cutover from the job as last reported, cut over.", err)
			jobs.Jobs = cached
		}
		name := ""
		var matchedJob replJobView
		for _, job := range jobs.Jobs {
			if job.Spec.ID == input.ID {
				name = job.Spec.Name
				matchedJob = job
			}
		}
		if name == "" {
			a.replFail(response, http.StatusBadRequest, "That job no longer exists.")
			return
		}
		if (input.Action != "schedule" || input.At != nil) && !strings.EqualFold(strings.TrimSpace(input.Typed), name) {
			a.replFail(response, http.StatusBadRequest, "Type the job's name, "+name+", to confirm.")
			return
		}
		if input.Action == "rehearse" {
			if err := a.rehearseLive(ctx, client, input.Agent, strings.TrimSpace(input.Target), matchedJob, strings.TrimSpace(input.Reviewed)); err != nil {
				a.replFail(response, http.StatusConflict, err.Error())
				return
			}
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "rehearsal": true})
			return
		}
		// Finish the cutover: the source agent has already cut the job over,
		// so the readiness gate (which refuses a cut-over job) must not block
		// the live target move's remaining steps. Every path below still
		// needs a live plan bound to the job; without one the agent refuses
		// a cut-over job itself.
		finishLive := input.Action == "cutover" && matchedJob.Status.State == replStateCutDone
		if !finishLive && (input.Action == "cutover" || (input.Action == "schedule" && input.At != nil)) {
			// One readiness decision for immediate, scheduled and bulk
			// cutovers, read from the agent's answer just now.
			if err := a.rdyGateCutover(input.Agent, matchedJob, input.Action, strings.TrimSpace(input.Reviewed)); err != nil {
				var refusal *rdyGateError
				if errors.As(err, &refusal) {
					// The page draws the readiness read just now and what
					// changed (rule 292).
					writeJSON(response, http.StatusConflict, map[string]any{"ok": false, "error": "The cutover was not started: " + err.Error() + ".", "readiness": refusal.Result, "changed": refusal.Changed})
					return
				}
				a.replFail(response, http.StatusConflict, "The cutover was not started: "+err.Error()+".")
				return
			}
		}
		if input.Action == "cutover" {
			if !a.reverse.operation.TryLock() {
				a.replFail(response, http.StatusConflict, "Wait for the current return check to finish.")
				return
			}
			defer a.reverse.operation.Unlock()
			if err := a.rvStoreGet().accessCutover(input.Agent, matchedJob.Spec, input.Action); err != nil {
				a.replFail(response, http.StatusConflict, err.Error())
				return
			}
			enrolled, managed := a.rvStoreGet().accessFor(input.Agent, input.ID)
			if managed && (enrolled.ID != input.Isolation || enrolled.accessCurrent(input.AccessVersion) != nil) || !managed && input.Isolation != "" {
				a.replFail(response, http.StatusConflict, "Nothing was stopped: client isolation changed after this window was read. The page has read it again; choose Cut over again to review the current plan.")
				return
			}
			if matchedJob.Spec.ReturnID != "" {
				if err := a.rvReviewedCutover(ctx, client, input.Agent, matchedJob); err != nil {
					a.replFail(response, http.StatusConflict, err.Error())
					return
				}
				writeJSON(response, http.StatusOK, map[string]any{"ok": true})
				return
			}
			if managed {
				if err := a.accessForward(ctx, console, client, enrolled, matchedJob); err != nil {
					a.replFail(response, http.StatusConflict, err.Error())
					return
				}
				writeJSON(response, http.StatusOK, map[string]any{"ok": true})
				return
			}
			// Remote Target Service live-target move: trigger and run cutover
			// directly on the paired Target Service when it holds the live plan.
			targets := a.replTargets()
			targetID := strings.TrimSpace(input.Target)
			if targets != nil {
				rows := targets.List()
				var matchedRow replTargetRow
				hasRow := false
				if targetID != "" {
					for _, row := range rows {
						if row.ID == targetID {
							matchedRow, hasRow = row, true
							break
						}
					}
					if !hasRow {
						a.replFail(response, http.StatusBadRequest, "That target service is not listed.")
						return
					}
				} else if row, ok := targets.FindByReceiver(matchedJob.Spec.Receiver.Address, matchedJob.Spec.Receiver.Thumbprint); ok && row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, input.Agent, input.ID) {
					matchedRow, hasRow = row, true
				} else {
					for _, row := range rows {
						if row.Live.Info != nil && volSyncPlanMatchesJob(row.Live.Info.VolSyncPlan, input.Agent, input.ID) {
							matchedRow, hasRow = row, true
							break
						}
					}
				}
				if hasRow {
					tClient, tErr := targets.Client(matchedRow.ID)
					if tErr != nil {
						a.replFail(response, http.StatusConflict, tErr.Error())
						return
					}
					ownsPlan := matchedRow.Live.Info != nil && volSyncPlanMatchesJob(matchedRow.Live.Info.VolSyncPlan, input.Agent, input.ID)
					if !ownsPlan && targetID != "" {
						if liveInfo, iErr := tClient.Info(ctx); iErr == nil {
							ownsPlan = volSyncPlanMatchesJob(liveInfo.VolSyncPlan, input.Agent, input.ID)
						}
					}
					if ownsPlan || matchedJob.Spec.FilesOnly {
						req := targetLiveCutRequest{Agent: input.Agent, Job: input.ID, FinalVerify: input.FinalVerify, OffStayed: input.OffStayed}
						if link, ok := a.sourceLinkForAgent(input.Agent); ok {
							req.SourceLink = &link
						}
						cStatus, cBody, cErr := tClient.StartLiveCutover(ctx, req)
						if req.SourceLink != nil {
							req.SourceLink.Key = ""
						}
						if cErr != nil {
							a.replFail(response, http.StatusBadGateway, "The target service did not start the cutover: "+cErr.Error())
							return
						}
						if cStatus < 200 || cStatus >= 300 {
							var problem struct {
								Error string `json:"error"`
							}
							_ = json.Unmarshal(cBody, &problem)
							msg := problem.Error
							if msg == "" {
								msg = "The target service refused the cutover."
							}
							a.replFail(response, cStatus, msg)
							return
						}
						go targets.RefreshOne(context.Background(), matchedRow.ID)
						if entry := a.jobDNS().Get(input.Agent, input.ID); entry != nil && entry.Settings.Enabled {
							go a.watchRemoteLiveCutDNS(matchedRow.ID, input.Agent, input.ID)
						}
						writeJSON(response, http.StatusOK, map[string]any{"ok": true, "live": true, "target": matchedRow.ID})
						return
					}
				}
			}
			// Local SIMMReceiver service live-target move when this window is running alongside SIMMReceiver.
			if targetID == "" {
				if loc, ok := a.localTargetServiceClient(); ok {
					if liveInfo, iErr := loc.Info(ctx); iErr == nil && volSyncPlanMatchesJob(liveInfo.VolSyncPlan, input.Agent, input.ID) {
						req := targetLiveCutRequest{Agent: input.Agent, Job: input.ID, FinalVerify: input.FinalVerify, OffStayed: input.OffStayed}
						if link, ok := a.sourceLinkForAgent(input.Agent); ok {
							req.SourceLink = &link
						}
						cStatus, cBody, cErr := loc.StartLiveCutover(ctx, req)
						if req.SourceLink != nil {
							req.SourceLink.Key = ""
						}
						if cErr != nil {
							a.replFail(response, http.StatusBadGateway, "The local receiver service did not start the cutover: "+cErr.Error())
							return
						}
						if cStatus < 200 || cStatus >= 300 {
							var problem struct {
								Error string `json:"error"`
							}
							_ = json.Unmarshal(cBody, &problem)
							msg := problem.Error
							if msg == "" {
								msg = "The local receiver service refused the cutover."
							}
							a.replFail(response, cStatus, msg)
							return
						}
						if entry := a.jobDNS().Get(input.Agent, input.ID); entry != nil && entry.Settings.Enabled {
							go a.watchTargetClientLiveCutDNS(loc, input.Agent, input.ID)
						}
						writeJSON(response, http.StatusOK, map[string]any{"ok": true, "live": true})
						return
					}
				}
			}
			// A live target move: the whole cutover runs on this computer
			// (livecut_windows.go), the job's final round first.
			if plan := a.lcBoundPlan(input.Agent, input.ID); plan != nil {
				if err := a.startLiveCutover(client, input.Agent, input.ID, plan, false, input.OffStayed, input.FinalVerify); err != nil {
					a.replFail(response, http.StatusConflict, err.Error())
					return
				}
				writeJSON(response, http.StatusOK, map[string]any{"ok": true, "live": true})
				return
			}
		}
		if (input.Action == "cutover" || input.Action == "schedule" && input.At != nil) && matchedJob.Status.State != replStateCutover && matchedJob.Status.State != replStateCutDone {
			if why := a.lcAgentAloneWhyNot(ctx, input.Target, input.Agent, matchedJob.Spec); why != "" {
				a.replLog("Cutover of " + name + " refused: " + why)
				a.replFail(response, http.StatusConflict, why)
				return
			}
			// The server's roles (rule 298): checked, and the services a
			// role needs stopped added, before the agent cuts over.
			if err := a.lrGateBefore(client, input.Agent, input.ID, nil, false, nil); err != nil {
				a.replFail(response, http.StatusConflict, err.Error())
				return
			}
		}
		if input.Action == "schedule" {
			err = client.Schedule(ctx, input.ID, input.At)
		} else {
			err = client.Action(ctx, input.ID, input.Action)
		}
		if err != nil {
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	case "pause", "pause-anyway", "resume", "sync", "rescan", "verify-copy", "clear", "cancel-cutover", "take-over-cutover", cfActRetry, cfActRollBack:
		if err := a.replCopyAction(ctx, client, input.Agent, input.ID, input.Action); err != nil {
			var msg *userMsg
			if errors.As(err, &msg) {
				writeUserError(response, http.StatusConflict, msg)
				return
			}
			a.replFail(response, http.StatusConflict, err.Error())
			return
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
	default:
		a.replFail(response, http.StatusBadRequest, "Unknown action.")
	}
}

// replInstallHereRequest installs the replication agent service on the
// computer this window runs on: the one-click form of --agent-install
// (AGENTS rule 123). The key is answered once and never logged or saved; the
// agent keeps only its hash.
func (a *application) replInstallHereRequest(response http.ResponseWriter, port int) {
	if port == 0 {
		port = replAgentPort
	}
	if port < 1024 || port > 65535 {
		writeUserError(response, http.StatusBadRequest, &userMsg{Say: "That port can't be used.", Do: "Use a port from 1024 to 65535, or leave it empty for " + strconv.Itoa(replAgentPort) + "."})
		return
	}
	if !isAdministrator() {
		writeUserError(response, http.StatusForbidden, &userMsg{Say: "Installing the agent needs administrator rights on this computer.", Do: "Close the application and open it again with Run as administrator, then try again."})
		return
	}
	a.mu.Lock()
	if a.repl.installingHere {
		a.mu.Unlock()
		writeUserError(response, http.StatusConflict, &userMsg{Say: "The agent is already being installed on this computer.", Do: "Wait for it to finish."})
		return
	}
	a.repl.installingHere = true
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.repl.installingHere = false; a.mu.Unlock() }()
	a.replLog("Installing the replication agent on this computer.")
	key, thumbprint, err := replInstallHere(port, strictSecurity.Load())
	if err != nil {
		a.replLog("The agent was not installed on this computer: " + err.Error())
		writeUserError(response, http.StatusInternalServerError, &userMsg{Say: "The agent was not installed on this computer.", Do: "Check that no other program uses port " + strconv.Itoa(port) + " and that security software allowed the service, then try again.", Fix: &userFix{Label: "Try again", Action: "retry"}, Details: err.Error()})
		return
	}
	a.replLog("The replication agent is installed and running on this computer.")
	address := vmDefaultRouteAddress()
	server := replThisComputer()
	if port != replAgentPort {
		server += ":" + strconv.Itoa(port)
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "computer": replThisComputer(), "server": server, "address": address, "port": port, "thumbprint": thumbprint, "key": key})
}

// replThisComputer is this computer's DNS name when it has one, else its
// NetBIOS name: the name a console reaches it by with Kerberos (rule 185).
func replThisComputer() string {
	name, _ := os.Hostname()
	if full, err := net.LookupCNAME(name); err == nil {
		if full = strings.TrimSuffix(full, "."); strings.Contains(full, ".") && strings.HasPrefix(strings.ToLower(full), strings.ToLower(name)+".") {
			return full
		}
	}
	return name
}
