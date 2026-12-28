package main

// Rules for installing the replication agent on another Windows server
// through PowerShell remoting (Install-ReplicationAgent.ps1, AGENTS rule 123).

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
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
	Reach  string `json:"reach"`
	Paired bool   `json:"paired"`
	// Started is true when Start mode found the agent service stopped and
	// started it (rule 288).
	Started bool   `json:"started"`
	Version string `json:"version"`
	// A receiver started by Receiver mode (rule 200). Code is its pairing
	// code; it is never logged.
	Code      string   `json:"code"`
	TargetKey string   `json:"targetKey,omitempty"`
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

// replReadAnswerFile reads the answer the setup script kept in its answer
// file: ConvertFrom-SecureString's hexadecimal, which holds UTF-16 text
// protected for this Windows user (rule 376).
func replReadAnswerFile(path string, unseal func([]byte) ([]byte, error)) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sealed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return "", errors.New("it is not complete")
	}
	plain, err := unseal(sealed)
	if err != nil {
		return "", err
	}
	if len(plain) == 0 || len(plain)%2 != 0 {
		return "", errors.New("it is not complete")
	}
	units := make([]uint16, len(plain)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(plain[2*i:])
	}
	return string(utf16.Decode(units)), nil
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

var replComputerNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

// replUninstallTarget picks how to reach a server to remove its agent. An
// agent added by address is reached by the computer name it reported,
// because the remoting push signs in with Kerberos, which needs a name
// (AGENTS rule 185).
func replUninstallTarget(address, name string) string {
	host := strings.TrimSpace(address)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	name = strings.TrimSpace(name)
	if net.ParseIP(host) != nil && name != "" && net.ParseIP(name) == nil && replComputerNamePattern.MatchString(name) {
		return name
	}
	return host
}

// replUninstall is one agent removal running in the background, shown in
// the Uninstall agent window.
type replUninstall struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Target  string    `json:"target"`
	Running bool      `json:"running"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitempty"`
	Log     []string  `json:"log"`
	OK      bool      `json:"ok"`
	// Say, Do and Fix explain a failure (replUninstallExplain); Details is
	// the setup's own words.
	Say     string `json:"say,omitempty"`
	Do      string `json:"do,omitempty"`
	Fix     string `json:"fix,omitempty"`
	Details string `json:"details,omitempty"`
	// Leftover says the agent was removed but its folder stayed.
	Leftover bool `json:"leftover,omitempty"`
}

// replUninstallAdvice is a failed removal in plain words. Fix is the page's
// button: "account" (use a different account) or "retry".
type replUninstallAdvice struct {
	Say, Do, Fix string
}

func replUninstallExplain(server, text string) replUninstallAdvice {
	lower := strings.ToLower(text)
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(lower, word) {
				return true
			}
		}
		return false
	}
	switch {
	case has("type the dns name"):
		return replUninstallAdvice{"Windows could only reach " + server + " by its address, and removing the agent signs in by the server's name.", "Check that the server's name resolves on this computer, then try again.", "retry"}
	case has("is not an administrator", "access is denied", "access denied", "logon failure", "user name or password is incorrect", "password is incorrect", "unknown user name"):
		return replUninstallAdvice{"That account could not sign in to " + server + " as an administrator.", "Use an account that is an administrator on " + server + ".", "account"}
	case has("32-bit"):
		return replUninstallAdvice{server + " runs 32-bit Windows, so no agent can be on it.", "Remove it from the list only.", "forget"}
	case has("winrm", "cannot connect", "client cannot connect", "cannot find the computer", "network path was not found", "kerberos", "did not finish", "returned nothing"):
		return replUninstallAdvice{"PowerShell remoting on " + server + " did not answer.", "Check that the server is on and reachable from here and that PowerShell remoting is on there, then try again.", "retry"}
	case has("the agent was not removed"):
		return replUninstallAdvice{"The agent's own uninstall on " + server + " failed.", "Try again. If it fails again, Details shows what it said.", "retry"}
	}
	return replUninstallAdvice{"The agent was not removed from " + server + ".", "Try again, or use a different account.", "retry"}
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
