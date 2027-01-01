//go:build windows

package main

// Start the receiver on the new computer from Replicate servers (2026-12-08,
// owner: "replicate server has a set up receiver button that then jumps to
// an other tool. seems confusing"; AGENTS rule 200). The job editor's
// "Another computer" target posts the computer, its folder and an optional
// account here; Install-ReplicationAgent.ps1 (Receiver mode) sends this
// program through PowerShell remoting and runs its own
// --receiver-service-install there. The answer fills the job's receiver
// (address, thumbprint, pairing code) so nothing is typed or copied by hand.
// The account is used for this request only; the pairing code goes back to
// the page only and is never logged or saved.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *application) handleReplReceiverPush(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	var input struct {
		Computer string `json:"computer"`
		Folder   string `json:"folder"`
		Port     int    `json:"port"`
		User     string `json:"user"`
		Password string `json:"password"`
		HyperV   bool   `json:"hyperV"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	defer func() { input.Password = "" }()
	hosts, err := replSplitHosts(input.Computer)
	if err != nil || len(hosts) != 1 {
		a.replFail(response, http.StatusBadRequest, "Type the new computer's name.")
		return
	}
	host := hosts[0]
	folder := strings.TrimSpace(input.Folder)
	// An empty folder lets the new computer keep the copies in Received on
	// the drive its Windows runs from (rule 199), so nothing is typed.
	if why := vmReceiverInstallFolderProblem(folder); folder != "" && why != "" {
		a.replFail(response, http.StatusBadRequest, "The folder was not accepted: "+why+".")
		return
	}
	port := input.Port
	if port == 0 {
		port = vmReceiverDefaultPort
	}
	if port < 1024 || port > 65535 {
		a.replFail(response, http.StatusBadRequest, "Choose a receiver port from 1024 to 65535.")
		return
	}
	user := strings.TrimSpace(input.User)
	if user != "" && input.Password == "" {
		a.replFail(response, http.StatusBadRequest, "Type the account's password, or choose My current sign-in.")
		return
	}
	if !a.beginCriticalOperation() {
		a.replFail(response, http.StatusConflict, "An update is being installed.")
		return
	}
	defer a.endCriticalOperation()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	reply, address, targetID, m := a.replPushReceiver(ctx, host, folder, user, input.Password, port, input.HyperV)
	if m != nil {
		writeUserError(response, http.StatusBadGateway, m)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{
		"ok":         true,
		"targetId":   targetID,
		"computer":   reply.Computer,
		"address":    address,
		"addresses":  reply.Addresses,
		"port":       reply.Port,
		"folder":     reply.Folder,
		"thumbprint": reply.Thumbprint,
		"code":       reply.Code,
	})
	reply.Code = ""
}

// replPushReceiver starts the Target Service on host through PowerShell
// remoting (Receiver mode) and pairs it as a target. It is shared by Set up
// receiver and by Finish the move of a moved server that runs from a copy
// (rule 346). The caller holds a critical operation. With hyperV, a server
// that can't run VMs is refused before anything is sent to it (rule 706).
func (a *application) replPushReceiver(ctx context.Context, host, folder, user, password string, port int, hyperV bool) (replAgentScriptReply, string, string, *userMsg) {
	a.replLog(host + ": starting the receiver through PowerShell remoting.")
	lines := []string{}
	log := func(line string) {
		a.replLog(line)
		lines = append(lines, line)
	}
	extra := []string{}
	if folder != "" {
		extra = append(extra, "-ReceiverFolder", folder)
	}
	if hyperV {
		extra = append(extra, "-RequireHyperV")
	}
	before, known := a.replTargetOnHost(host)
	reach := host
	if known {
		reach = replReachName(kerberosName(host), before.Name, net.LookupHost)
	}
	reply, err := a.replAgentScript(ctx, "Receiver", reach, user, password, port, log, extra...)
	var post *replPostConnectError
	if err != nil && errors.As(err, &post) && !replReceiverRefused(err) {
		// The service may be installed and running although its answer got
		// lost. Asking it again restarts nothing (rule 376). A setup that
		// itself said why it failed is not asked: that reason stands.
		first := err
		a.replLog(host + ": " + first.Error() + ". Asking the Target Service itself.")
		again, askErr := a.replAgentScript(ctx, "ReceiverAnswer", reach, user, password, port, log, "-AppVersion", appVersion)
		if askErr == nil {
			reply, err = again, nil
		} else {
			err = &replPostConnectError{err: fmt.Errorf("%v; %v", first, askErr)}
		}
	}
	if err != nil && known && errors.As(err, &post) {
		// Last, over the pairing this console already has.
		if again, address, ok := a.replTargetCameBack(ctx, before); ok {
			a.replLog(host + ": the setup did not report back, but its Target Service answers with " + appVersion + ", so it is updated.")
			return again, address, before.ID, nil
		}
	}
	if err != nil {
		a.replLog(host + ": the receiver was not started: " + err.Error())
		if m := replNoHyperV(host, err); m != nil {
			return reply, "", "", m
		}
		if strings.Contains(err.Error()+strings.Join(lines, "\n"), lcRunningText) {
			return reply, "", "", &userMsg{
				Say: "Nothing was changed on " + host + ": a live cutover is running there.",
				Do:  "Wait for the cutover to finish or pause it, then press Start target service again.",
			}
		}
		return reply, "", "", &userMsg{
			Say:     "The receiver was not started on " + host + ".",
			Do:      replSetupReason(err),
			Details: err.Error() + "\n" + strings.Join(lines, "\n"),
		}
	}
	address := host
	if len(reply.Addresses) > 0 && !strings.Contains(host, ".") {
		// The name typed may not resolve from every server; its own
		// default-route address does.
		address = reply.Addresses[0]
	}
	if reply.Port == 0 {
		reply.Port = port
	}
	a.replLog(host + ": the receiver is running and ready for the job.")
	if strictSecurity.Load() && !validTargetKey(reply.TargetKey) {
		return replAgentScriptReply{}, "", "", &userMsg{Say: "The Target Service did not provide a separate administration key.", Do: "Update the target and set up receiving again."}
	}
	targetID := ""
	if targets := a.replTargets(); targets != nil {
		if rec, uErr := targets.Upsert(address, reply.Thumbprint, reply.Code, reply.TargetKey, reply.Computer, reply.Folder, true, nil); uErr == nil && rec != nil {
			targetID = rec.ID
			go targets.RefreshOne(context.Background(), rec.ID)
		}
	}
	reply.TargetKey = ""
	if targetID == "" {
		return replAgentScriptReply{}, "", "", &userMsg{Say: "The Target Service started, but its pairing could not be saved.", Do: "Check access to the replication settings folder and set up receiving again."}
	}
	return reply, address, targetID, nil
}

// replTargetOnHost finds the target this console already has on host.
func (a *application) replTargetOnHost(host string) (replTargetRow, bool) {
	targets := a.replTargets()
	if targets == nil {
		return replTargetRow{}, false
	}
	return replTargetForHost(targets.List(), host)
}

// replTargetCameBack waits for a target that ran an older version to answer
// with this console's version, which only a finished update brings.
func (a *application) replTargetCameBack(ctx context.Context, before replTargetRow) (replAgentScriptReply, string, bool) {
	targets := a.replTargets()
	if targets == nil || !replTargetWasOlder(before, appVersion) {
		return replAgentScriptReply{}, "", false
	}
	for deadline := time.Now().Add(time.Minute); ; {
		targets.RefreshOne(ctx, before.ID)
		for _, row := range targets.List() {
			if row.ID != before.ID || !replTargetUpdated(before, row, appVersion) {
				continue
			}
			record, ok := targets.Record(before.ID)
			if !ok {
				return replAgentScriptReply{}, "", false
			}
			reply := replAgentScriptReply{OK: true, Computer: row.Name, Folder: row.Folder, Thumbprint: record.Thumbprint, Code: record.code, Port: vmReceiverDefaultPort}
			address := record.Address
			if name, port, err := net.SplitHostPort(record.Address); err == nil {
				address = name
				reply.Port, _ = strconv.Atoi(port)
			}
			reply.Addresses = []string{address}
			return reply, address, true
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return replAgentScriptReply{}, "", false
		}
		time.Sleep(3 * time.Second)
	}
}
