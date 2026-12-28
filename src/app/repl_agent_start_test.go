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
	refused := `Post "https://depotmainnew.example.local:44390/agent/v1/action": dial tcp 192.0.2.20:44390: connectex: No connection could be made because the target machine actively refused it.`
	row := replAgentRow{ID: "a1", Address: "depotmainnew.example.local:44390", OS: "Windows", Live: replAgentLive{Error: refused, LastContact: now.Add(-15 * time.Hour), Jobs: []replJobView{{}}}}
	if !replAgentNotRunning(row) {
		t.Fatal("a refused Windows agent was not seen as stopped")
	}
	state := &replAgentUpdateState{Tried: map[string]time.Time{}}
	if got, ok := replAgentStartNext([]replAgentRow{row}, state, now, ""); !ok || got.ID != "a1" {
		t.Fatal("the stopped agent was not picked")
	}
	state.Tried["a1|start"] = now.Add(-time.Minute)
	if _, ok := replAgentStartNext([]replAgentRow{row}, state, now, ""); ok {
		t.Fatal("the agent was tried again within the retry interval")
	}
	fresh := row
	fresh.Live.LastContact = now.Add(-time.Minute)
	if _, ok := replAgentStartNext([]replAgentRow{fresh}, &replAgentUpdateState{Tried: map[string]time.Time{}}, now, ""); ok {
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

// Rule 519: the agent of the console's own computer is started directly.
func TestAgentOnThisComputerIsRecognized(t *testing.T) {
	own := []string{"10.0.0.5", "2001:db8::5"}
	for host, want := range map[string]bool{"10.0.0.5": true, "[2001:db8::5]": true, "127.0.0.1": true, "localhost": true, "app01": true, "APP01.example.com": true,
		"10.0.0.50": false, "app011": false, "": false} {
		if got := replAgentIsHere(host, "APP01", own); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
}

// A stopped agent behind Windows Firewall gives no answer instead of a
// refusal, and is started once its server is known to answer (rule 519).
func TestSilentAgentIsStartedWhenItsServerAnswers(t *testing.T) {
	now := time.Now()
	row := replAgentRow{ID: "a1", Address: "10.0.0.5:47110", Pushed: true}
	row.Live.LastContact = now.Add(-replAgentStartAfter - time.Minute)
	row.Live.Error = "dial tcp 10.0.0.5:47110: i/o timeout"
	state := &replAgentUpdateState{Tried: map[string]time.Time{}}
	if _, ok := replAgentStartNext([]replAgentRow{row}, state, now, ""); ok {
		t.Fatal("started without knowing that the server is up")
	}
	if got, ok := replAgentSilentNext([]replAgentRow{row}, state, now); !ok || got.ID != "a1" {
		t.Fatal("a silent agent is not checked")
	}
	if _, ok := replAgentStartNext([]replAgentRow{row}, state, now, "a1"); !ok {
		t.Fatal("not started although the server answers")
	}
	state.Tried["a1|silent"] = now
	if _, ok := replAgentSilentNext([]replAgentRow{row}, state, now.Add(time.Minute)); ok {
		t.Fatal("checked again at once")
	}
	// It ran again and stopped once more: no wait of half an hour (rule 528).
	again := row
	again.Live.LastContact = now.Add(time.Minute)
	if _, ok := replAgentSilentNext([]replAgentRow{again}, state, now.Add(2*time.Minute)); ok {
		t.Fatal("checked right after its last answer")
	}
	if _, ok := replAgentSilentNext([]replAgentRow{again}, state, now.Add(2*time.Minute+replAgentStartAfter)); !ok {
		t.Fatal("a second stop within half an hour is not checked")
	}
	// It was started two minutes ago, answered, and stopped at once: that
	// start is over, so nothing holds the next one back (rule 535).
	again.Live.LastContact = now.Add(-replAgentStartAfter - time.Second)
	state = &replAgentUpdateState{Tried: map[string]time.Time{"a1|start": now.Add(-replAgentStartAfter - time.Minute)}}
	if _, ok := replAgentSilentNext([]replAgentRow{again}, state, now); !ok {
		t.Fatal("a stop soon after a start is not checked")
	}
	if _, ok := replAgentStartNext([]replAgentRow{again}, state, now, "a1"); !ok {
		t.Fatal("a stop soon after a start is not started again")
	}
	// A start that did not help waits, and the server is not asked before it
	// can be tried again: that would cost half an hour.
	state = &replAgentUpdateState{Tried: map[string]time.Time{"a1|start": now.Add(-time.Minute)}}
	if _, ok := replAgentSilentNext([]replAgentRow{again}, state, now); ok {
		t.Fatal("asked although no start can follow")
	}
	if _, ok := replAgentSilentNext([]replAgentRow{again}, state, now.Add(replAgentStartEvery)); !ok {
		t.Fatal("not asked when the next start is due")
	}
	row.Live.LastContact = time.Time{}
	if _, ok := replAgentSilentNext([]replAgentRow{row}, &replAgentUpdateState{Tried: map[string]time.Time{}}, now); ok {
		t.Fatal("an agent that never answered was checked")
	}
}

func TestTheLogNamesTheServerOfALocalAgent(t *testing.T) {
	if got := replNamedLine("127.0.0.1: the agent service was stopped", "127.0.0.1", "SRV01"); got != "SRV01: the agent service was stopped" {
		t.Fatal(got)
	}
	for _, line := range []string{"Connecting to 127.0.0.1", "127.0.0.11: started"} {
		if got := replNamedLine(line, "127.0.0.1", "SRV01"); got != line {
			t.Fatal(got)
		}
	}
	if got := replNamedLine("10.0.0.5: started", "10.0.0.5", ""); got != "10.0.0.5: started" {
		t.Fatal(got)
	}
}

// Rule 553: Start agent takes any Windows agent without an answer, because a
// firewall can hide a stopped service; the automatic start does not.
func TestReplAgentSilent(t *testing.T) {
	row := replAgentRow{}
	row.Live.Error = "dial tcp 192.0.2.5:44390: i/o timeout"
	if !replAgentSilent(row) || replAgentNotRunning(row) {
		t.Fatal("a timeout is silent, but no proof that the service stopped")
	}
	row.Live.Platform = "Linux"
	if replAgentSilent(row) {
		t.Fatal("a Linux agent is started another way")
	}
	row = replAgentRow{}
	row.Live.Reachable = true
	if replAgentSilent(row) {
		t.Fatal("an agent that answers is not silent")
	}
}
