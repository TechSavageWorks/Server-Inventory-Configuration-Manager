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
	// Port, Paired and Version describe an agent that was already installed
	// and only got a new key (rule 202); Port is the port it listens on.
	Port int `json:"port"`
	// Reach is the name the session reached the server by: the typed name,
	// or that name completed with the account's domain (rule 202), so
	// registration uses a name this console can resolve.
	Reach   string `json:"reach"`
	Paired  bool   `json:"paired"`
	Version string `json:"version"`
	// A receiver started by Receiver mode (rule 200). Code is its pairing
	// code; it is never logged.
	Code      string   `json:"code"`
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
	if reply.Port != 0 && (reply.Port < 1024 || reply.Port > 65535) {
		return reply, errors.New("the agent reported a port that is not valid")
	}
	return reply, nil
}

// replRegisterPort is the port to add a pushed agent on: the one an agent
// already installed reported, else the one asked for.
func replRegisterPort(reply replAgentScriptReply, asked int) int {
	if reply.Port >= 1024 && reply.Port <= 65535 {
		return reply.Port
	}
	return asked
}

// replRegisterHost is the name to add a pushed agent by: the name the push
// reached it by when the script completed a short name, else the typed one.
func replRegisterHost(reply replAgentScriptReply, typed string) string {
	reach := strings.TrimSpace(reply.Reach)
	if reach == "" || strings.Trim(reach, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-") != "" {
		return typed
	}
	return reach
}
