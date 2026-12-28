//go:build windows

package main

// Files-and-folders replication jobs (filejobs.go, AGENTS.md rule 216): the
// Windows side. Copies run Migrate-FileShares.ps1 per job (inside the new
// server through Invoke-ShareMigrationRemote.ps1 when it is another
// computer, so files cross the network once); failover steps run
// Invoke-FileFailover.ps1 and, for the old name, the engine's own Alias
// mode on this computer. Passwords stay in the runner's memory, or sealed
// in the remembered sign-ins when the person turned those on, and reach
// PowerShell only as one JSON line on standard input.

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed Invoke-FileFailover.ps1
var fileFailoverScriptData []byte

const fileFailoverScriptName = "Invoke-FileFailover.ps1"

type fileJobsRuntime struct {
	mu     sync.Mutex
	runner *ffRunner
}

func (a *application) fileJobsRoot() string {
	return filepath.Join(a.update.appDataRoot, "FileJobs")
}

func (a *application) fileJobsRunner() *ffRunner {
	a.fileJobs.mu.Lock()
	defer a.fileJobs.mu.Unlock()
	return a.fileJobs.runner
}

// fileJobsBusy is true while a failover or undo runs (closing and update
// install wait for it through the critical operation it holds).
func (a *application) fileJobsBusy() bool {
	r := a.fileJobsRunner()
	return r != nil && r.Busy()
}

// fileJobsRefusal says why a failover or undo cannot start now: it changes
// shares, the network identity and DNS, so it never runs beside a
// collection, a restore or a file share migration step.
func (a *application) fileJobsRefusal() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.state.Running:
		return "A collection is running. Wait for it to finish first."
	case a.restoreBusyLocked():
		return "A restore is running. Wait for it to finish first."
	case a.migrateBusyLocked():
		return "A file share migration step is running. Wait for it to finish first."
	}
	return ""
}

// fileJobLog writes one line to the job's own log file.
func (a *application) fileJobLog(job, text string) {
	line := uiLogStamp(time.Now()) + " " + text
	path := filepath.Join(a.fileJobsRoot(), "Logs", safeName(job)+".log")
	if os.MkdirAll(filepath.Dir(path), 0700) == nil {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			_, _ = f.WriteString(line + "\r\n")
			_ = f.Close()
		}
	}
}

// startFileJobs loads the jobs and runs their schedule while the
// application is open.
func (a *application) startFileJobs() {
	r := newFFRunner(filepath.Join(a.fileJobsRoot(), "file-jobs.json"), ffWinEngine{a: a})
	r.log = a.fileJobLog
	r.onHistory = func(ev ffHistoryEvent) {
		mhRecordFileJob(mhStoreForDir(a.update.appDataRoot), ev, a.computerNameForJobs())
	}
	r.global = func() vmThrottleSchedule {
		if a.prodGuard == nil {
			return vmThrottleSchedule{}
		}
		return a.prodGuard.Settings().Bandwidth
	}
	if a.vcRemember != nil {
		r.remember = func(key, user, password string) { _ = a.vcRemember.Remember(key, user, password, "", time.Now()) }
		r.forget = func(key string) { _ = a.vcRemember.Forget(key, "") }
		r.Restore(func(key string) (string, string, bool) {
			user, password, _, ok := a.vcRemember.Get(key)
			return user, password, ok
		})
	}
	a.fileJobs.mu.Lock()
	a.fileJobs.runner = r
	a.fileJobs.mu.Unlock()
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			for _, id := range r.Due() {
				go a.runFileSync(r, id)
			}
		case <-a.shutdown:
			return
		}
	}
}

// runFileSync runs one copy as a critical operation, so an update install
// waits for it (and closing does too); none starts once an install began.
func (a *application) runFileSync(r *ffRunner, id string) {
	if !a.beginCriticalOperation() {
		return
	}
	defer a.endCriticalOperation()
	_ = r.RunSync(id)
}

// ffWinEngine runs the PowerShell engines for the runner.
type ffWinEngine struct{ a *application }

func ffInputLine(v any) []byte {
	line, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return append(line, '\n')
}

// watchCancel writes the engine's stop file when ctx ends, so the engine
// stops between Robocopy passes and saves where it got to.
func watchCancel(ctx context.Context, cancelPath string) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = os.WriteFile(cancelPath, []byte("stop"), 0600)
		case <-done:
		}
	}()
	return func() { close(done) }
}

func ffExitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

func (e ffWinEngine) Engine(ctx context.Context, j ffJob, mode string, plan []byte, c ffCreds, line func(string)) ([]byte, int, error) {
	a := e.a
	runtimeDir, script, err := a.prepareRestoreEngineNamed("FileJob-", migrateEngineName)
	if err != nil {
		return nil, -1, fmt.Errorf("the copy engine could not be prepared: %v", err)
	}
	defer os.RemoveAll(runtimeDir)
	work := filepath.Join(a.fileJobsRoot(), safeName(j.ID))
	_ = os.MkdirAll(work, 0700)
	resultPath := filepath.Join(runtimeDir, "Result.json")
	cancelPath := filepath.Join(runtimeDir, "Stop-Requested")
	remote := j.Target != "" && migrateRemoteModes[mode]
	var arguments []string
	var input []byte
	if remote {
		runner := filepath.Join(runtimeDir, migrateRemoteRunnerName)
		if _, err := writeEmbeddedFile(migrateRemoteRunnerName, runner); err != nil {
			return nil, -1, fmt.Errorf("the remote runner could not be prepared: %v", err)
		}
		arguments = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", runner, "-Target", kerberosName(j.Target), "-Mode", mode, "-EnginePath", script, "-ResultPath", resultPath, "-CancelPath", cancelPath, "-WorkName", "FJ-" + safeName(j.ID), "-Source", j.Source}
		input = ffInputLine(map[string]string{"targetUser": c.TargetUser, "targetPassword": c.TargetPassword, "sourceUser": c.SourceUser, "sourcePassword": c.SourcePassword})
	} else {
		arguments = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script, "-Mode", mode, "-ResultPath", resultPath, "-CancelPath", cancelPath, "-Source", j.Source, "-WorkPath", work}
		if j.Target != "" {
			arguments = append(arguments, "-TargetName", kerberosName(j.Target))
		}
		if migrateSourceModes[mode] && c.SourceUser != "" && c.SourcePassword != "" {
			input = ffInputLine(map[string]string{"user": c.SourceUser, "password": c.SourcePassword})
		}
	}
	if plan != nil {
		planPath := filepath.Join(runtimeDir, "Plan.json")
		if err := os.WriteFile(planPath, plan, 0600); err != nil {
			return nil, -1, err
		}
		arguments = append(arguments, "-PlanPath", planPath)
	}
	if input != nil {
		arguments = append(arguments, "-CredentialFromInput")
	}
	command := exec.Command(a.powerShellPath, arguments...)
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	stop := watchCancel(ctx, cancelPath)
	defer stop()
	waitErr := a.runEngineProcess(command, func(text string) {
		if !strings.Contains(text, "@@MIGRATE@@") {
			a.fileJobLog(j.Name, text)
		}
		if line != nil {
			line(text)
		}
	}, func(*exec.Cmd) {})
	code, err := ffExitCode(waitErr)
	if err != nil {
		return nil, -1, err
	}
	result, _ := os.ReadFile(resultPath)
	return stripUTF8BOM(result), code, nil
}

func (e ffWinEngine) Failover(ctx context.Context, j ffJob, mode string, request map[string]any, c ffCreds) (map[string]any, error) {
	if mode == "AddAlias" {
		return e.addAlias(ctx, j, c)
	}
	a := e.a
	runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(runtimeRoot, "FileFailover-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, fileFailoverScriptName)
	if err := os.WriteFile(script, fileFailoverScriptData, 0600); err != nil {
		return nil, err
	}
	resultPath := filepath.Join(dir, "Result.json")
	arguments := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", script, "-Mode", mode, "-Source", kerberosName(j.Source), "-ResultPath", resultPath}
	if j.Target != "" {
		arguments = append(arguments, "-Target", kerberosName(j.Target))
	}
	command := exec.CommandContext(ctx, a.powerShellPath, arguments...)
	command.Stdin = bytes.NewReader(ffInputLine(map[string]any{"sourceUser": c.SourceUser, "sourcePassword": c.SourcePassword, "targetUser": c.TargetUser, "targetPassword": c.TargetPassword, "request": request}))
	var tail []string
	waitErr := a.runEngineProcess(command, func(text string) {
		a.fileJobLog(j.Name, text)
		tail = append(tail, text)
		if len(tail) > 6 {
			tail = tail[1:]
		}
	}, func(*exec.Cmd) {})
	code, err := ffExitCode(waitErr)
	if err != nil {
		return nil, err
	}
	raw, _ := os.ReadFile(resultPath)
	out := map[string]any{}
	if len(stripUTF8BOM(raw)) > 0 {
		if err := json.Unmarshal(stripUTF8BOM(raw), &out); err != nil {
			return nil, fmt.Errorf("the failover step's answer could not be read: %v", err)
		}
	}
	if msg, _ := out["error"].(string); msg != "" {
		return nil, errors.New(msg)
	}
	if code != 0 {
		return nil, fmt.Errorf("the failover step ended with code %d: %s", code, strings.TrimSpace(strings.Join(tail, " ")))
	}
	return out, nil
}

// addAlias gives the new server the old server's name with the share
// engine's own Alias mode (netdom on this computer, this Windows account).
func (e ffWinEngine) addAlias(ctx context.Context, j ffJob, c ffCreds) (map[string]any, error) {
	fqdn := ""
	if strings.Contains(j.Source, ".") {
		fqdn = j.Source
	}
	taken := ""
	if j.Failover.TakeAddress {
		// The new server holds the old address now: the alias check must
		// not take its own answer there for the old server.
		taken = strings.SplitN(strings.TrimSpace(j.Failover.Address), "/", 2)[0]
	}
	plan, _ := json.Marshal(map[string]any{"source": j.Source, "sourceFqdn": fqdn, "shares": []any{}, "takenAddress": taken})
	lastError := ""
	raw, code, err := e.Engine(ctx, j, "Alias", plan, ffCreds{}, func(text string) {
		if i := strings.Index(text, "@@MIGRATE@@"); i >= 0 {
			var ev ffEvent
			if json.Unmarshal([]byte(text[i+len("@@MIGRATE@@"):]), &ev) == nil && ev.Event == "error" {
				lastError = ev.Message
			}
		}
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Added string `json:"added"`
		On    string `json:"on"`
	}
	_ = json.Unmarshal(raw, &res)
	if code != 0 || res.Added == "" {
		if lastError == "" {
			lastError = fmt.Sprintf("The old name could not be added (code %d). Open the job's log for why.", code)
		}
		return nil, errors.New(lastError)
	}
	return map[string]any{"alias": res.Added, "on": res.On}, nil
}

func (e ffWinEngine) DNSRead(server string, items []cxDNSItem) ([]cxDNSPreview, error) {
	return e.a.cxReadDNS(server, items)
}

func (e ffWinEngine) DNSApply(server string, changes []cxDNSChange) ([]cxDNSChange, error) {
	return e.a.cxApplyChanges(server, changes)
}

// handleFileJobs serves /api/filejobs.
func (a *application) handleFileJobs(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	fail := func(status int, message string) {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
	}
	r := a.fileJobsRunner()
	if r == nil {
		fail(http.StatusServiceUnavailable, "File replication is starting; try again in a moment.")
		return
	}
	state := func() map[string]any {
		return map[string]any{"ok": true, "jobs": r.View(), "thisComputer": a.computerNameForJobs(), "loadError": r.LoadError()}
	}
	if request.Method == http.MethodGet {
		writeJSON(response, http.StatusOK, state())
		return
	}
	var in struct {
		Action         string `json:"action"`
		ID             string `json:"id"`
		Job            ffJob  `json:"job"`
		SourcePassword string `json:"sourcePassword"`
		TargetPassword string `json:"targetPassword"`
		SourceDown     bool   `json:"sourceDown"`
		Hash           string `json:"hash"`
		Confirm        string `json:"confirm"`
		Source         string `json:"source"`
		SourceUser     string `json:"sourceUser"`
	}
	if !decodeVMwareRequest(response, request, &in) {
		return
	}
	ok := func(extra map[string]any) {
		out := state()
		for k, v := range extra {
			out[k] = v
		}
		writeJSON(response, http.StatusOK, out)
	}
	var err error
	switch in.Action {
	case "save":
		var job ffJob
		job, err = r.Save(in.Job, &ffCreds{SourceUser: in.Job.SourceUser, SourcePassword: in.SourcePassword, TargetUser: in.Job.TargetUser, TargetPassword: in.TargetPassword}, a.computerNameForJobs())
		if err == nil {
			ok(map[string]any{"id": job.ID})
			return
		}
	case "discover":
		// Lists the old server's shares for the What step (read only).
		var shares []migrateSourceShare
		password := in.SourcePassword
		if password == "" && in.ID != "" && in.SourceUser != "" {
			// Change keeps the job's password: use the one held for the
			// same job, user and old server.
			password = r.HeldSourcePassword(in.ID, in.Source, in.SourceUser)
		}
		shares, err = a.fileJobsDiscover(in.Source, in.SourceUser, password)
		if err == nil {
			ok(map[string]any{"shares": shares})
			return
		}
	case "check":
		go func(id string) { _ = r.RunCheck(id) }(in.ID)
		ok(nil)
		return
	case "sync":
		err = r.SyncNow(in.ID, in.Confirm)
		if err == nil {
			go a.runFileSync(r, in.ID)
		}
	case "pause", "resume":
		err = r.SetPaused(in.ID, in.Action == "pause", in.Confirm)
	case "stop":
		err = r.Stop(in.ID)
	case "passwords":
		err = r.SetPasswords(in.ID, in.SourcePassword, in.TargetPassword)
	case "forget":
		err = r.Forget(in.ID)
	case "delete":
		err = r.Delete(in.ID, in.Confirm)
	case "failoverPreview":
		var p *ffPreview
		p, err = r.Preview(in.ID, in.SourceDown)
		if err == nil {
			ok(map[string]any{"preview": p})
			return
		}
	case "failover":
		if !a.beginCriticalOperation() {
			fail(http.StatusConflict, "The application is closing or installing an update.")
			return
		}
		if why := a.fileJobsRefusal(); why != "" {
			a.endCriticalOperation()
			fail(http.StatusConflict, why)
			return
		}
		err = r.StartFailover(in.ID, in.Hash, in.Confirm, a.endCriticalOperation)
		if err != nil {
			a.endCriticalOperation()
		}
	case "undo":
		if !a.beginCriticalOperation() {
			fail(http.StatusConflict, "The application is closing or installing an update.")
			return
		}
		if why := a.fileJobsRefusal(); why != "" {
			a.endCriticalOperation()
			fail(http.StatusConflict, why)
			return
		}
		err = r.StartUndo(in.ID, in.Confirm, a.endCriticalOperation)
		if err != nil {
			a.endCriticalOperation()
		}
	default:
		fail(http.StatusBadRequest, "Unknown action.")
		return
	}
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	ok(nil)
}

// computerNameForJobs is this computer's name, used when a job's new
// server is this computer.
func (a *application) computerNameForJobs() string {
	return strings.ToUpper(replAgentDNSName())
}

// fileJobsDiscover lists an old server's shares with the share engine's
// Discover mode on this computer (read only).
func (a *application) fileJobsDiscover(source, user, password string) ([]migrateSourceShare, error) {
	source, err := ffCleanHost(source, "old server")
	if err != nil {
		return nil, err
	}
	j := ffJob{ID: "discover-" + ffNewID(), Name: "Discover " + source, Source: source}
	defer os.RemoveAll(filepath.Join(a.fileJobsRoot(), safeName(j.ID)))
	lastError := ""
	raw, code, err := ffWinEngine{a: a}.Engine(context.Background(), j, "Discover", nil, ffCreds{SourceUser: user, SourcePassword: password}, func(text string) {
		if i := strings.Index(text, "@@MIGRATE@@"); i >= 0 {
			var ev ffEvent
			if json.Unmarshal([]byte(text[i+len("@@MIGRATE@@"):]), &ev) == nil && ev.Event == "error" {
				lastError = ev.Message
			}
		}
	})
	if err != nil {
		return nil, err
	}
	var d migrateDiscovery
	if code != 0 || json.Unmarshal(raw, &d) != nil {
		if lastError == "" {
			lastError = fmt.Sprintf("%s could not be read (code %d). Check the account and that it is a Windows file server.", source, code)
		}
		return nil, errors.New(lastError)
	}
	return d.Shares, nil
}
