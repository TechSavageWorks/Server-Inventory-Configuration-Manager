//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTripBootObserverGuard(t *testing.T) {
	for _, back := range []bool{false, true} {
		leg := "move"
		host := tripHost{
			Pair: accessPair{Host: "lab",
				Original:    accessNode{Name: "a", VM: "1", Adapter: "eth1", Disk: "d1", Size: 4096, Power: "Off", MAC: "00155D010801", Switch: "s", Network: "n"},
				Replacement: accessNode{Name: "b", VM: "2", Adapter: "eth2", Disk: "d2", Size: 4096, Power: "Running", MAC: "00155D010802", Switch: "s", Network: "n"}},
			Observer: tripObserver{Name: "client", ID: "3", Adapter: "eth3", MAC: "00155D010803", State: "Off"}, SourcePath: "one", TargetPath: "two",
		}
		if back {
			leg = "return"
			host.Pair.Original.Power, host.Pair.Replacement.Power = "Running", "Off"
		}
		a := &clientAccess{Hardware: host.Pair.pin(), State: accessClosed, Resources: host.Pair.resources(), Choice: accessChoice{Original: "a", Replacement: "b", TCP: "445,1433", TestIP: "192.168.9.4"}}
		r := rvRecord{ID: "rvabcdefgh123456", Access: a}
		host.Pair = a.desired(host.Pair, r.ID, accessClosed)
		run := tripRun{hardware: host.key()}
		allowed := func(h tripHost) bool { return run.observerStartAllowed(h, r, back, leg) }
		if !allowed(host) || run.observerStartAllowed(host, r, !back, leg) || run.observerStartAllowed(host, r, back, "setup") {
			t.Fatal("incorrect role", leg)
		}
		for name, alter := range map[string]func(*tripHost){
			"both running":        func(h *tripHost) { h.Pair.Original.Power = "Running"; h.Pair.Replacement.Power = "Running" },
			"both off":            func(h *tripHost) { h.Pair.Original.Power = "Off"; h.Pair.Replacement.Power = "Off" },
			"old approval":        func(h *tripHost) { h.Pair = a.desired(h.Pair, "rvanother0000000", accessClosed) },
			"observer already on": func(h *tripHost) { h.Observer.State = "Running" },
			"observer changed":    func(h *tripHost) { h.Observer.ID = "different" },
			"disk changed":        func(h *tripHost) { h.TargetPath = "other" },
			"wrong rule":          func(h *tripHost) { h.Pair.Original.Rules = nil },
			"test access":         func(h *tripHost) { h.Pair = a.desired(h.Pair, r.ID, accessTestReplacement) },
			"wrong owner": func(h *tripHost) {
				h.Pair.Original.Power, h.Pair.Replacement.Power = h.Pair.Replacement.Power, h.Pair.Original.Power
			},
		} {
			h := host
			alter(&h)
			if allowed(h) {
				t.Errorf("accepted %s on %s", name, leg)
			}
		}
		a.Pending = accessClosed
		if allowed(host) {
			t.Fatal("unconfirmed change")
		}
		a.Pending = ""
		a.State = accessOriginal
		if allowed(host) {
			t.Fatal("ordinary access already granted")
		}
		r.Access = nil
		if allowed(host) {
			t.Fatal("missing policy")
		}
	}
}

func TestTripBootConcurrentlyObservesBothPorts(t *testing.T) {
	p := tripPlan{TestIP: "192.168.9.4", ObserverIP: "192.168.9.5", ServerIP: "192.168.9.6"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, window := range []string{"closed", "test", "open"} {
		entered := make(chan int, 4)
		release := make(chan struct{})
		client := func(ip string) string {
			if window == "open" || (window == "test" && ip == p.TestIP) {
				return "open"
			}
			return "timeout"
		}
		dial := func(c context.Context, ip, dst string, port int) string {
			if ip != p.TestIP || dst != p.ServerIP {
				t.Error("wrong endpoint")
			}
			entered <- port
			select {
			case <-c.Done():
				return "failed"
			case <-release:
			}
			return client(ip)
		}
		observe := func(c context.Context) (tripObservation, error) {
			entered <- 0
			select {
			case <-c.Done():
				return tripObservation{}, c.Err()
			case <-release:
			}
			result := client(p.ObserverIP)
			return tripObservation{p.ObserverIP, result, result}, nil
		}
		seen := map[int]int{}
		proof := func() error {
			defer close(release)
			for i := 0; i < 3; i++ {
				select {
				case k := <-entered:
					seen[k]++
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
		a, b, e := tripObserveBoth(ctx, p, dial, observe, proof)
		if e != nil || seen[445] != 1 || seen[1433] != 1 || seen[0] != 1 || len(entered) != 0 || !tripPorts(a, b, p, window) {
			t.Fatalf("incorrect observations %s %v %v %v %v", window, a, b, e, seen)
		}
		for _, s := range []string{"unknown", "failed", ""} {
			bad := b
			bad.SQL = s
			if tripPorts(a, bad, p, window) {
				t.Fatal("inconclusive SQL")
			}
			bad = a
			bad.SMB = s
			if tripPorts(bad, b, p, window) {
				t.Fatal("inconclusive SMB")
			}
		}
	}
}

func TestTripBootNoAdmissionOnFailedOrLateCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := tripPlan{}
	var done int32
	dial := func(c context.Context, ip, dst string, port int) string {
		<-c.Done()
		atomic.AddInt32(&done, 1)
		return "failed"
	}
	observer := func(c context.Context) (tripObservation, error) {
		<-c.Done()
		atomic.AddInt32(&done, 1)
		return tripObservation{}, c.Err()
	}
	errProbe := errors.New("probe uncertain")
	_, _, e := tripObserveBoth(ctx, p, dial, observer, func() error { return errProbe })
	if !errors.Is(e, errProbe) || atomic.LoadInt32(&done) != 3 {
		t.Fatal("did not join failed proof", e)
	}
	cancel()
	_, _, e = tripObserveBoth(ctx, p, dial, observer, func() error { t.Fatal("proof called after cancellation"); return nil })
	if !errors.Is(e, context.Canceled) || atomic.LoadInt32(&done) != 3 {
		t.Fatal("cancelled read began")
	}
	_, _, e = tripObserveBoth(context.Background(), p, func(context.Context, string, string, int) string { return "open" }, func(context.Context) (tripObservation, error) { return tripObservation{}, errProbe }, nil)
	if !errors.Is(e, errProbe) {
		t.Fatal("observation error lost")
	}
}

func TestTripBootPulseNeedsTheApprovedIPAndAdapter(t *testing.T) {
	// Substitute the Hyper-V read only. Use the actual readiness expression.
	begin := strings.Index(tripPulsePS, "if($v.Name")
	end := strings.Index(tripPulsePS, "}catch")
	if begin < 0 || end <= begin {
		t.Fatal("missing readiness check")
	}
	probe := tripPulsePS[begin:end]
	body := "$ErrorActionPreference='Stop'\n$q=@{name='client';ip='192.168.9.4';mac='00155D010801'}\n" +
		"$n=@{MacAddress=$q.mac;IPAddresses=@($q.ip);Connected=$true}\n$v=@{Name='client';State='Running';DvdDrives=@(@{Path=$null});NetworkAdapters=@($n);Heartbeat='OkApplicationsHealthy'}\n" +
		"function Read-Pulse {try{\n" + probe + "\n}catch{'held'}}\n" +
		"Read-Pulse;$v.State='Starting';Read-Pulse;$v.State='Running';$v.Heartbeat='NoContact';Read-Pulse;$v.Heartbeat='Ok';$n.IPAddresses=@();Read-Pulse;" +
		"$n.IPAddresses=@('192.168.9.8');Read-Pulse;$n.IPAddresses=@($q.ip,'192.168.9.8');Read-Pulse;" +
		"$n.IPAddresses=@($q.ip,'fe80::1');Read-Pulse;$n.Connected=$false;Read-Pulse;$n.Connected=$true;$n.MacAddress='00155D010802';Read-Pulse"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, powershellPath(), "-NoProfile", "-NonInteractive", "-Command", body)
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("pulse fixture %v %s", e, out)
	}
	var states []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) == "held" {
			states = append(states, "held")
			continue
		}
		var v struct{ OK bool }
		if e = json.Unmarshal([]byte(line), &v); e != nil {
			t.Fatalf("pulse output %q", line)
		}
		states = append(states, fmt.Sprint(v.OK))
	}
	if strings.Join(states, ",") != "true,false,false,false,held,held,true,held,held" {
		t.Fatalf("pulse evidence %v", states)
	}
}

// Exercise the actual ordinary-client PowerShell with two listeners bound
// only to loopback. Do not change an adapter, a rule or a service.
func TestTripBootOrdinaryProbeLoopback(t *testing.T) {
	begin := strings.Index(tripObservePS, "$clients=@()")
	if begin < 0 {
		t.Fatal("no ordinary probes")
	}
	end := strings.Index(tripObservePS[begin:], "\n }\n [Console]::WriteLine")
	if end < 0 {
		t.Fatal("no observation end")
	}
	part := tripObservePS[begin : begin+end]
	if strings.Count(part, "445,1433") != 1 {
		t.Fatal("port set changed")
	}
	part = strings.Replace(part, "445,1433", "$p1,$p2", 1)
	fixture := `$ErrorActionPreference='Stop'
$ip='127.0.0.1'
$server=$ip
$address=[Net.IPAddress]::Parse($ip)
$one=[Net.Sockets.TcpListener]::new($address,0)
$two=[Net.Sockets.TcpListener]::new($address,0)
try{
 $one.Start()
 $two.Start()
 $p1=$one.LocalEndpoint.Port
 $p2=$two.LocalEndpoint.Port
 if($p1 -eq $p2){throw 'invalid ports'}
 function Read-Ports {
` + part + `
 }
 $good=Read-Ports|ConvertFrom-Json
 if(!$one.Pending() -or !$two.Pending() -or $good.IP -ne $ip -or $good.SMB -ne 'open' -or $good.SQL -ne 'open'){throw 'wrong observations'}
 $a=$one.AcceptTcpClient()
 $b=$two.AcceptTcpClient()
 $a.Dispose()
 $b.Dispose()
 if($one.Pending() -or $two.Pending()){throw 'duplicate observations'}
 $two.Stop()
 $held=$false
 try{$null=Read-Ports}catch{$held=$true}
 if(!$held){throw 'refused socket was counted as a policy timeout'}
 'passed'
}finally{$one.Stop();$two.Stop()}`
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, e := exec.CommandContext(ctx, powershellPath(), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", fixture).CombinedOutput()
	if e != nil || strings.TrimSpace(string(out)) != "passed" {
		t.Fatalf("ordinary loopback %v %s", e, out)
	}
}
