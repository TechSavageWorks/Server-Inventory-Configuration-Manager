//go:build windows

package main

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
	"regexp"
	"strings"
	"time"
)

//go:embed Read-HyperVHost.ps1
var hypervReadScriptData []byte

var hypervHostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$`)

// hypervIsLocal is true when name means the computer the application runs on.
func (a *application) hypervIsLocal(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || strings.EqualFold(name, "localhost") || name == "127.0.0.1" || name == "::1" {
		return true
	}
	if strings.Trim(name, "0123456789.") == "" {
		return false
	}
	return strings.EqualFold(strings.SplitN(name, ".", 2)[0], a.computerName)
}

// handleVMwareHyperV reads a Hyper-V host (this computer, or another one over
// CIM) into the Environment view. It replaces any vSphere session: a Hyper-V
// inventory cannot drive the vSphere steps (Prepare, Move), which need a
// vCenter password.
func (a *application) handleVMwareHyperV(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Host     string `json:"host"`
		User     string `json:"user"`
		Password string `json:"password"`
		// OnlyThisHost reads the host alone, not the other nodes of its
		// cluster (the tick Read every node of its cluster, on by default).
		OnlyThisHost bool `json:"onlyThisHost"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	host := strings.TrimSpace(input.Host)
	user := strings.TrimSpace(input.User)
	password := input.Password
	input.Password = ""
	if host != "" && !hypervHostPattern.MatchString(host) {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "Type the Hyper-V host's name or IP address, or leave it empty to read this computer."})
		return
	}
	local := a.hypervIsLocal(host)
	if local {
		host, user, password = "", "", ""
	}
	if user != "" && (!vmwareUserPattern.MatchString(user) || password == "" || len(password) > 256 || strings.ContainsRune(password, 0)) {
		writeJSON(response, http.StatusBadRequest, map[string]any{"ok": false, "error": "Type the password for " + user + ", or choose your current sign-in."})
		return
	}
	if status, message := a.startHyperVRead(host, user, password, input.OnlyThisHost, local, false); status != 0 {
		writeJSON(response, status, map[string]any{"ok": false, "error": message})
		return
	}
	password = ""
	writeJSON(response, http.StatusAccepted, map[string]any{"ok": true})
}

// startHyperVRead reads host (empty is this computer) in the background. A
// read behind the page's back (quiet) leaves the tab being shown as it is.
func (a *application) startHyperVRead(host, user, password string, onlyThisHost, local, quiet bool) (int, string) {
	// Reading a Hyper-V host already open refreshes its tab; any other
	// host opens in a tab of its own beside every connection already open
	// (rule 102), so nothing waits for a migration plan copy.
	if status, message := a.startVMwareActionWith("hyperv", func() string {
		return a.vmware.roomFor(vmNonEmpty(host, a.computerName), vmConnKindHyperV)
	}); status != 0 {
		return status, message
	}
	label := vmNonEmpty(host, a.computerName)
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	a.vmware.cancel = cancel
	a.vmware.status = "connecting"
	a.vmware.message = "Reading Hyper-V host " + label + "."
	a.appendVMwareLogLocked(uiLogStamp(time.Now()) + " " + a.vmware.message)
	a.mu.Unlock()
	go func() {
		defer cancel()
		report, err := a.runHyperVRead(ctx, host, user, password, onlyThisHost)
		password = ""
		if err != nil {
			a.mu.Lock()
			canceled := a.vmware.cancelRequested
			a.mu.Unlock()
			message := err.Error()
			if canceled {
				message = "Stopped. Nothing was read."
			}
			a.vmwareLog("%s", message)
			status := "connectfailed"
			if a.vmwareIdleStatus() == "connected" {
				status = "connected"
			}
			a.finishVMwareAction(status, message)
			return
		}
		inventory := hypervInventoryFromReport(*report, local, time.Now(), appVersion)
		hypervKeepKnownGuests(inventory, a.earlierRead(inventory.Server))
		a.applySavedPreflight(inventory)
		a.archiveInventory(inventory)
		root := a.vmwareOutputRoot()
		a.mu.Lock()
		folder := a.vmwareDiscoveryFolderLocked(root, "HyperV", inventory.Server)
		a.mu.Unlock()
		inventory.Customer = a.customerForServer(inventory.Server)
		reportPath, writeErr := writeDiscoveryOutputs(folder, inventory)
		plan := a.loadVMwarePlan(inventory)
		a.mu.Lock()
		if shown := a.vmware.activeConn(); quiet && !shown.empty() && !vmConnMatches(shown, inventory.Server, vmConnKindHyperV) {
			c := vmConnection{server: inventory.Server, inventory: inventory, plan: &plan}
			if writeErr == nil {
				c.outputFolder, c.reportPath = folder, reportPath
			}
			a.vmware.keepWaiting(c)
			a.mu.Unlock()
			message := fmt.Sprintf("Read %d VM(s) from Hyper-V host %s again, so its migration plans carry on.", len(inventory.VMs), inventory.Server)
			a.vmwareLog("%s", message)
			a.finishVMwareAction("connected", message)
			return
		}
		a.vmware.bringForward(inventory.Server, vmConnKindHyperV)
		a.vmware.server, a.vmware.account, a.vmware.password, a.vmware.thumbprint, a.vmware.certificate = inventory.Server, user, "", "", nil
		a.vmware.inventory = inventory
		a.vmware.inventorySerial++
		a.vmware.plan = &plan
		a.vmware.runbookPath, a.vmware.planCSVPath = "", ""
		if writeErr == nil {
			a.vmware.outputFolder, a.vmware.reportPath = folder, reportPath
		} else {
			a.vmware.outputFolder, a.vmware.reportPath = "", ""
		}
		kept := a.vmware.outputFolder
		a.mu.Unlock()
		_ = a.discoveryLastStore().Note(inventory.Server, "", kept, true, time.Now())
		message := fmt.Sprintf("Read %d VM(s) from Hyper-V host %s.", len(inventory.VMs), inventory.Server)
		if writeErr != nil {
			message += " The report files could not be written: " + writeErr.Error()
		}
		a.vmwareLog("%s", message)
		a.finishVMwareAction("connected", message)
	}()
	return 0, ""
}

// readWaitingHyperVHosts reads the old Hyper-V hosts plans wait for with the
// current sign-in, so copying carries on by itself after a restart that didn't open them again (rule 501).
func (a *application) readWaitingHyperVHosts(tried map[string]time.Time, now time.Time) {
	runner := a.plansRunner()
	if runner == nil {
		return
	}
	for _, server := range runner.WaitingHyperVSources() {
		key := "hyperv:" + strings.ToLower(server)
		a.mu.Lock()
		open := a.vmware.inventoryFor(server) != nil
		a.mu.Unlock()
		if open || now.Sub(tried[key]) < vcAutoSignInEvery || !hypervHostPattern.MatchString(server) {
			continue
		}
		host, local := server, a.hypervIsLocal(server)
		if local {
			host = ""
		}
		if status, _ := a.startHyperVRead(host, "", "", false, local, true); status == 0 {
			tried[key] = now
		}
		return
	}
}

// runHyperVRead runs Read-HyperVHost.ps1. The account, when given, reaches
// the script only as one JSON line on standard input.
func (a *application) runHyperVRead(ctx context.Context, host, user, password string, onlyThisHost bool) (*hypervReport, error) {
	runtimeRoot := filepath.Join(a.update.appDataRoot, "Runtime")
	if err := os.MkdirAll(runtimeRoot, 0700); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp(runtimeRoot, "HyperV-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	script := filepath.Join(directory, hypervReadScript)
	if err := os.WriteFile(script, hypervReadScriptData, 0600); err != nil {
		return nil, err
	}
	resultPath := filepath.Join(directory, "Result.json")
	arguments := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script, "-ResultPath", resultPath}
	if host != "" {
		arguments = append(arguments, "-ComputerName", kerberosName(host))
	}
	if onlyThisHost {
		arguments = append(arguments, "-SkipClusterNodes")
	}
	command := exec.CommandContext(ctx, a.powerShellPath, arguments...)
	if user != "" {
		line, _ := json.Marshal(map[string]string{"user": user, "password": password})
		command.Stdin = bytes.NewReader(append(line, '\n'))
	}
	waitErr := a.runEngineProcess(command, func(line string) {
		a.mu.Lock()
		a.appendVMwareLogLocked(line)
		a.mu.Unlock()
	}, func(*exec.Cmd) {})
	if ctx.Err() != nil {
		return nil, errors.New("Stopped. Nothing was read.")
	}
	data, readErr := os.ReadFile(resultPath)
	if readErr != nil {
		if waitErr != nil {
			return nil, fmt.Errorf("reading the Hyper-V host stopped: %v", waitErr)
		}
		return nil, errors.New("reading the Hyper-V host wrote no result")
	}
	if len(data) > hypervReportLimit {
		return nil, errors.New("the Hyper-V host's report is too large")
	}
	return parseHypervResult(data)
}
