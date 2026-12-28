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

// agentPairMode says what a new pairing does to the other consoles' keys.
type agentPairMode int

const (
	// agentPairKeep keeps them (the oldest goes once there are more than
	// replAgentKeepKeys), so pairing one console never cuts off another.
	agentPairKeep agentPairMode = iota
	// agentPairAdd keeps them all and refuses when the agent has no room.
	agentPairAdd
	// agentPairReplace removes them all (Stricter security, rule 372).
	agentPairReplace
)

// agentReplaceKeysFlag asks --agent-pair and --agent-install to remove the
// other consoles' keys. Agents up to 3.6.46 do not know it.
const agentReplaceKeysFlag = "--replace-keys"

// replPairAgent gives an installed agent a new key, keeping its port,
// certificate, jobs and the other consoles, and returns the key (shown once,
// never saved). The running agent reads it on the next request.
func replPairAgent(dir, console string) (string, string, int, error) {
	return enrollAgentConsole(dir, console, agentPairKeep)
}
func enrollAgentConsole(dir, console string, mode agentPairMode) (key, thumb string, port int, err error) {
	err = editReplAgentConfig(dir, func() error {
		cfg, err := loadReplAgentConfig(dir)
		if err != nil {
			return fmt.Errorf("no agent is installed here (%v)", err)
		}
		if mode == agentPairAdd && len(cfg.KeyHashes) >= replAgentKeepKeys {
			return fmt.Errorf("the agent already has %d consoles. Revoke one before adding another", replAgentKeepKeys+1)
		}
		_, fp, err := replAgentCertificate(dir)
		if err != nil {
			return err
		}
		next, err := generateAgentKey()
		if err != nil {
			return err
		}
		if mode == agentPairAdd {
			cfg.KeyHashes = append(cfg.KeyHashes, replKeyHash(next))
		} else {
			hash := replKeyHash(next)
			if mode == agentPairReplace {
				cfg.KeyHashes = nil
			} else {
				cfg.KeyHashes = replPairKeys(cfg.KeyHash, cfg.KeyHashes, hash)
			}
			cfg.KeyHash = hash
			if console != "" {
				cfg.Console = console
			}
		}
		if err := storeReplConfigLocked(dir, cfg); err != nil {
			return err
		}
		key, thumb, port = next, vmNormalizeThumbprint(fp), cfg.Port
		return nil
	})
	return
}

func revokeAgentConsole(dir, id string) error {
	return editReplAgentConfig(dir, func() error {
		cfg, err := loadReplAgentConfig(dir)
		if err != nil {
			return err
		}
		var kept []string
		for _, h := range append([]string{cfg.KeyHash}, cfg.KeyHashes...) {
			if replConsoleID(h) != id {
				kept = append(kept, h)
			} else {
				cfg.Removed = append(cfg.Removed, h)
			}
		}
		if len(kept) == 1+len(cfg.KeyHashes) {
			return fmt.Errorf("that console was not found")
		}
		if len(kept) == 0 {
			return fmt.Errorf("use --agent-pair to replace the last console")
		}
		cfg.KeyHash, cfg.KeyHashes = kept[0], kept[1:]
		if n := len(cfg.Removed); n > 8 {
			cfg.Removed = cfg.Removed[n-8:]
		}
		return storeReplConfigLocked(dir, cfg)
	})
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
