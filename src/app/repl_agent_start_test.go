package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Rule 288: a Windows agent whose port refuses the console is started
// remotely, after Windows' own delayed start and recovery had their turn.
func TestStoppedAgentIsStartedAfterItsGracePeriod(t *testing.T) {
	now := time.Date(2026, 12, 16, 13, 0, 0, 0, time.UTC)
	refused := `Post "https://pcrodbrocnew.example.local:44390/agent/v1/action": dial tcp 192.0.2.20:44390: connectex: No connection could be made because the target machine actively refused it.`
	row := replAgentRow{ID: "a1", Address: "pcrodbrocnew.example.local:44390", OS: "Windows", Live: replAgentLive{Error: refused, LastContact: now.Add(-15 * time.Hour), Jobs: []replJobView{{}}}}
	if !replAgentNotRunning(row) {
		t.Fatal("a refused Windows agent was not seen as stopped")
	}
	state := &replAgentUpdateState{Tried: map[string]time.Time{}}
	if got, ok := replAgentStartNext([]replAgentRow{row}, state, now); !ok || got.ID != "a1" {
		t.Fatal("the stopped agent was not picked")
	}
	state.Tried["a1|start"] = now.Add(-time.Minute)
	if _, ok := replAgentStartNext([]replAgentRow{row}, state, now); ok {
		t.Fatal("the agent was tried again within the retry interval")
	}
	fresh := row
	fresh.Live.LastContact = now.Add(-time.Minute)
	if _, ok := replAgentStartNext([]replAgentRow{fresh}, &replAgentUpdateState{Tried: map[string]time.Time{}}, now); ok {
		t.Fatal("an agent that answered a minute ago was started before Windows could restart it")
	}
	linux := row
	linux.OS = "Linux"
	if replAgentNotRunning(linux) {
		t.Fatal("a Linux agent was offered a Windows service start")
	}
	timeout := row
	timeout.Live.Error = "dial tcp 192.0.2.20:44390: i/o timeout"
	if replAgentNotRunning(timeout) {
		t.Fatal("a timeout (server off or firewall) was taken for a stopped service")
	}
	key := row
	key.Live.Error = "the agent refused this console's agent key"
	if replAgentNotRunning(key) || !replAgentKeyRefused(key) {
		t.Fatal("a key refusal was taken for a stopped service")
	}
	up := row
	up.Live.Reachable = true
	if replAgentNotRunning(up) {
		t.Fatal("an answering agent was seen as stopped")
	}
}

// The agent ends itself when its own port stops taking connections, so the
// service manager's recovery restarts it instead of it staying deaf.
func TestAgentListenerWatchEndsADeafAgent(t *testing.T) {
	oldEvery, oldMisses := replListenerProbeEvery, replListenerProbeMisses
	replListenerProbeEvery, replListenerProbeMisses = 20*time.Millisecond, 2
	defer func() { replListenerProbeEvery, replListenerProbeMisses = oldEvery, oldMisses }()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &replAgentServer{listener: listener, server: &http.Server{TLSConfig: &tls.Config{}}, served: make(chan struct{})}
	go func() {
		s.serveErr = s.server.Serve(listener)
		close(s.served)
	}()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- replWatchListener(ctx, s) }()
	time.Sleep(80 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("a healthy listener was ended: %v", err)
	default:
	}
	listener.Close() // the port stops taking connections
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "Windows starts it again") {
			t.Fatalf("unexpected result: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a deaf agent was not ended")
	}
	cancel()

	// A stop asked for by the service manager is not a failure.
	listener2, _ := net.Listen("tcp", "127.0.0.1:0")
	s2 := &replAgentServer{listener: listener2, server: &http.Server{}, served: make(chan struct{})}
	go func() { s2.serveErr = s2.server.Serve(listener2); close(s2.served) }()
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- replWatchListener(ctx2, s2) }()
	cancel2()
	if err := <-done2; err != nil {
		t.Fatalf("a requested stop was reported as a failure: %v", err)
	}
	s2.server.Close()
}
