package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Finding and pairing replication agents that are already installed
// (2026-12-08, owner: "i'd like auto detection of installed agents"; AGENTS
// rule 202). Each running agent answers a find request on UDP agentFindPort
// with its computer name, DNS name, port, certificate thumbprint and
// version, the same way receivers answer theirs (rule 37): one request per
// network adapter, answered only to the asker and rate limited, never a
// sweep of addresses or ports. The answer holds no key and is never trusted:
// pairing re-keys the agent through PowerShell remoting by its DNS name
// (Install-ReplicationAgent.ps1, which runs the installed agent's own
// --agent-pair), and the console then pins the thumbprint that pairing
// reports, not the one heard on the network.

const (
	agentFindPort  = 44391
	agentFindQuery = "SIMM-FIND-AGENT/1 "
	agentFindKind  = "agent"
)

// replAgentDNSName is the agent computer's full DNS name; Windows replaces
// it with GetComputerNameEx.
var replAgentDNSName = func() string {
	name, _ := os.Hostname()
	return name
}

// agentAnnouncement is what a running agent answers to a find request.
func agentAnnouncement(port int, thumbprint, version string) vmReceiverAnnouncement {
	name, _ := os.Hostname()
	dns := replAgentDNSName()
	if short := strings.SplitN(dns, ".", 2)[0]; short != "" && strings.EqualFold(short, name) {
		name = short
	}
	return vmReceiverAnnouncement{Kind: agentFindKind, Name: strings.ToUpper(name), DNS: strings.ToLower(dns), OS: runtime.GOOS, Port: port, Thumbprint: thumbprint, Version: version}
}

// startAgentFindResponder answers agent find requests on address (":44391").
func startAgentFindResponder(address string, info func() vmReceiverAnnouncement) (*vmDiscoveryResponder, error) {
	return startDiscoveryResponderFor(address, agentFindQuery, info)
}

// agentFindTargets is where one search goes: every adapter's broadcast
// address, or the one computer typed (never a range).
func agentFindTargets(host string) ([]string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return vmBroadcastTargets(agentFindPort), nil
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" || len(host) > 253 || strings.ContainsAny(host, "/*, \t") {
		return nil, errors.New("Type one computer name or address, not a range.")
	}
	return []string{net.JoinHostPort(host, strconv.Itoa(agentFindPort))}, nil
}

// findAgents sends one find request to each target and lists the agents
// that answer; answers that are not an agent's are dropped.
func findAgents(ctx context.Context, targets []string, wait time.Duration) ([]vmReceiverAnnouncement, error) {
	found, err := findDiscovered(ctx, targets, wait, agentFindQuery)
	out := []vmReceiverAnnouncement{}
	for _, answer := range found {
		if answer.Kind == agentFindKind {
			out = append(out, answer)
		}
	}
	return out, err
}

// agentFoundHost is the name to pair a found agent by: its DNS name, so
// Windows signs in with Kerberos (rule 185), else its computer name. An
// address is never returned.
func agentFoundHost(answer vmReceiverAnnouncement) string {
	for _, name := range []string{answer.DNS, answer.Name} {
		name = strings.TrimSpace(name)
		if name == "" || net.ParseIP(name) != nil || strings.ContainsAny(name, " /\\:*") {
			continue
		}
		return name
	}
	return ""
}

// replPairAgent gives an installed agent a new key, keeping its port,
// certificate and jobs, and returns the key (shown once, never saved).
// The running agent reads the new key from its settings on the next
// request (replAgentServer.authorized), so its jobs keep running.
func replPairAgent(dir, console string) (key, thumbprint string, port int, err error) {
	config, err := loadReplAgentConfig(dir)
	if err != nil {
		return "", "", 0, fmt.Errorf("no agent is installed here (%v)", err)
	}
	_, thumbprint, err = replAgentCertificate(dir)
	if err != nil {
		return "", "", 0, err
	}
	key = replNewAgentKey()
	next := replKeyHash(key)
	config.KeyHashes = replPairKeys(config.KeyHash, config.KeyHashes, next)
	config.KeyHash = next
	if console != "" {
		config.Console = console
	}
	if err := saveReplAgentConfig(dir, config); err != nil {
		return "", "", 0, err
	}
	return key, vmNormalizeThumbprint(thumbprint), config.Port, nil
}

// agentFound is one found agent as the page lists it.
type agentFound struct {
	vmReceiverAnnouncement
	// Host is the name Install agents pairs it by (agentFoundHost).
	Host string `json:"host"`
	// Known is the console's record ID when this console already has it.
	Known string `json:"known,omitempty"`
}

// agentFoundList joins the answers with what the console already has.
func agentFoundList(found []vmReceiverAnnouncement, known map[string]string) []agentFound {
	byThumb := map[string]string{}
	for thumb, id := range known {
		byThumb[vmNormalizeThumbprint(thumb)] = id
	}
	out := make([]agentFound, 0, len(found))
	for _, answer := range found {
		out = append(out, agentFound{vmReceiverAnnouncement: answer, Host: agentFoundHost(answer), Known: byThumb[vmNormalizeThumbprint(answer.Thumbprint)]})
	}
	return out
}
