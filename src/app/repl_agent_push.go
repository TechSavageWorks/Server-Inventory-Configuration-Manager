package main

// Rules for installing the replication agent on another Windows server
// through PowerShell remoting (Install-ReplicationAgent.ps1, AGENTS rule 123).

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

const (
	replAgentScriptName   = "Install-ReplicationAgent.ps1"
	replAgentAnswerPrefix = "@@AGENT@@"
)

// replAgentScriptReply is the script's one answer line. Key is the new
// agent key; it is never logged.
type replAgentScriptReply struct {
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	Key        string `json:"key"`
	Thumbprint string `json:"thumbprint"`
	Computer   string `json:"computer"`
	Removed    bool   `json:"removed"`
	// A receiver started by Receiver mode (rule 200). Code is its pairing
	// code; it is never logged.
	Code      string   `json:"code"`
	Port      int      `json:"port"`
	Folder    string   `json:"folder"`
	Addresses []string `json:"addresses"`
}

// replAgentScriptArguments builds the PowerShell command line. It never
// holds an account or password: those go on standard input.
func replAgentScriptArguments(runner, mode, target string, port int, folder, exe string) []string {
	return []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "RemoteSigned", "-File", runner,
		"-Target", target, "-Mode", mode, "-Port", strconv.Itoa(port),
		"-AgentFolder", folder, "-AgentExe", exe, "-InputFromStdin"}
}

// replParseAgentAnswer reads the script's answer line.
func replParseAgentAnswer(text string) (replAgentScriptReply, error) {
	var reply replAgentScriptReply
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &reply); err != nil {
		return reply, errors.New("the setup's answer could not be read")
	}
	if !reply.OK {
		if reply.Error == "" {
			reply.Error = "the setup failed without saying why"
		}
		return reply, errors.New(strings.TrimRight(reply.Error, ". "))
	}
	if reply.Code != "" {
		if vmNormalizeThumbprint(reply.Thumbprint) == "" || len(vmNormalizePairingCode(reply.Code)) != 20 {
			return reply, errors.New("the receiver did not report a valid certificate thumbprint and pairing code")
		}
		return reply, nil
	}
	if reply.Key != "" || reply.Thumbprint != "" {
		if reply.Key == "" || vmNormalizeThumbprint(reply.Thumbprint) == "" {
			return reply, errors.New("the agent setup did not report its key and certificate thumbprint")
		}
	}
	return reply, nil
}
