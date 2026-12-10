package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAgentAnswersAFindRequestAndReceiversDoNot(t *testing.T) {
	agent, err := startAgentFindResponder("127.0.0.1:0", func() vmReceiverAnnouncement {
		return vmReceiverAnnouncement{Kind: agentFindKind, Name: "APP01", DNS: "app01.example.com", OS: "windows", Port: 44390, Thumbprint: strings.Repeat("ab", 32), Version: "3.5.29"}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	receiver, err := startVMDiscoveryResponder("127.0.0.1:0", func() vmReceiverAnnouncement {
		return vmReceiverAnnouncement{Name: "HV01", Port: 44380, Thumbprint: strings.Repeat("cd", 32)}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	found, err := findAgents(ctx, []string{agent.Addr().String(), receiver.Addr().String()}, 700*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Name != "APP01" || found[0].DNS != "app01.example.com" || found[0].OS != "windows" || found[0].Port != 44390 {
		t.Fatalf("found %+v, want only the agent", found)
	}
	list := agentFoundList(found, map[string]string{strings.Repeat("ab", 32): "agent-1"})
	if list[0].Host != "app01.example.com" || list[0].Known != "agent-1" {
		t.Fatalf("list %+v", list)
	}
	// A receiver search never lists the agent.
	receivers, _ := vmFindReceivers(ctx, []string{agent.Addr().String()}, 500*time.Millisecond)
	if len(receivers) != 0 {
		t.Fatalf("a receiver search heard the agent: %+v", receivers)
	}
}

func TestAgentFoundHostIsNeverAnAddress(t *testing.T) {
	cases := map[string]vmReceiverAnnouncement{
		"app01.example.com": {DNS: "app01.example.com", Name: "APP01"},
		"APP01":             {DNS: "192.0.2.10", Name: "APP01"},
		"":                  {DNS: "192.0.2.10", Name: "198.51.100.4"},
	}
	for want, answer := range cases {
		if got := agentFoundHost(answer); got != want {
			t.Errorf("agentFoundHost(%+v) = %q, want %q", answer, got, want)
		}
	}
	if _, err := agentFindTargets("10.0.0.0/24"); err == nil {
		t.Error("a range was accepted")
	}
	if targets, err := agentFindTargets("app01.example.com"); err != nil || len(targets) != 1 || !strings.HasSuffix(targets[0], ":44391") {
		t.Errorf("targets %v %v", targets, err)
	}
}

func TestPairingReKeysTheRunningAgentWithoutARestart(t *testing.T) {
	dir := t.TempDir()
	if _, _, _, err := replPairAgent(dir, "console"); err == nil {
		t.Fatal("pairing with no agent installed was accepted")
	}
	oldKey := replNewAgentKey()
	if err := saveReplAgentConfig(dir, replAgentConfig{Port: 44395, KeyHash: replKeyHash(oldKey)}); err != nil {
		t.Fatal(err)
	}
	_, thumbprint, err := replAgentCertificate(dir)
	if err != nil {
		t.Fatal(err)
	}
	server := &replAgentServer{keyHash: replKeyHash(oldKey), configDir: dir}
	ask := func(key string) bool {
		r := httptest.NewRequest("GET", "/agent/v1/hello", nil)
		r.Header.Set("Authorization", "Bearer "+key)
		return server.authorized(r)
	}
	if !ask(oldKey) {
		t.Fatal("the old key was refused before pairing")
	}
	key, thumb, port, err := replPairAgent(dir, "ADMIN01")
	if err != nil {
		t.Fatal(err)
	}
	if port != 44395 || thumb != vmNormalizeThumbprint(thumbprint) || key == oldKey {
		t.Fatalf("pair gave port %d thumb %q", port, thumb)
	}
	// The old console keeps its key (two consoles never take the agent from
	// each other), and the running agent takes the new one at once.
	server.reloaded = time.Time{}
	if !ask(oldKey) {
		t.Fatal("pairing another console dropped the first console's key")
	}
	if !ask(key) {
		t.Fatal("the running agent did not take the new key")
	}
	// Once replAgentKeepKeys more consoles have paired, the oldest key goes.
	for i := 0; i < replAgentKeepKeys; i++ {
		if _, _, _, err := replPairAgent(dir, "ADMIN01"); err != nil {
			t.Fatal(err)
		}
	}
	server.reloaded = time.Time{}
	if ask(oldKey) {
		t.Fatal("the oldest key still works after more pairings than are kept")
	}
	config, _ := loadReplAgentConfig(dir)
	if config.Console != "ADMIN01" || config.Port != 44395 {
		t.Fatalf("config %+v", config)
	}
}

func TestPairedAnswerKeepsTheAgentsOwnPort(t *testing.T) {
	reply, err := replParseAgentAnswer(`{"ok":true,"key":"abc","thumbprint":"` + strings.Repeat("AB", 32) + `","computer":"APP01","port":44395,"paired":true,"version":"3.5.29"}`)
	if err != nil || !reply.Paired || replRegisterPort(reply, 44390) != 44395 {
		t.Fatalf("reply %+v %v", reply, err)
	}
	if _, err := replParseAgentAnswer(`{"ok":true,"key":"abc","thumbprint":"` + strings.Repeat("AB", 32) + `","port":80}`); err == nil {
		t.Fatal("a port below 1024 was accepted")
	}
	plain, _ := replParseAgentAnswer(`{"ok":true,"key":"abc","thumbprint":"` + strings.Repeat("AB", 32) + `"}`)
	if replRegisterPort(plain, 44390) != 44390 {
		t.Fatal("an install without a reported port lost the asked port")
	}
}
