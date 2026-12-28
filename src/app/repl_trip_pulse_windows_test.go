//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pulseSample(t *testing.T) (tripBlockFixture, *tripRun, []tripObservation) {
	t.Helper()
	a, r := tripFixturePin(t)
	r.plan.TestIP, r.plan.ObserverIP = "192.168.1.5", "192.168.1.7"
	r.warm.plan = r.plan
	return a, r, []tripObservation{{IP: r.plan.TestIP, SMB: "timeout", SQL: "timeout"}, {IP: r.plan.ObserverIP, SMB: "timeout", SQL: "timeout"}}
}

func TestP7PulseReadOnlyAfterBothClients(t *testing.T) {
	a, r, ports := pulseSample(t)
	if r.startAfterClosed("move", a.src) == nil || r.early != nil {
		t.Fatal("read without observation")
	}
	tripFixtureLocks(t, a)
	if err := r.mark("move-closed-ports", ports); err != nil {
		t.Fatal(err)
	}
	if r.startAfterClosed("return", a.src) == nil || r.startAfterClosed("move", a.base) == nil || r.early != nil {
		t.Fatal("cross-leg read")
	}
	if err := r.startAfterClosed("move", a.src); err != nil {
		t.Fatal(err)
	}
	if r.startAfterClosed("move", a.src) == nil || r.warm != nil || r.early == nil {
		t.Fatal("duplicate")
	}
	tripFixtureLocks(t, a)
	if err := r.takeProof(a.src, a.out, a.sum); err != nil {
		t.Fatal(err)
	}
	if r.takeProof(a.src, a.out, a.sum) == nil {
		t.Fatal("reuse")
	}
}

func TestP7PulseUnsafeObservationBlocksRead(t *testing.T) {
	for _, mode := range []string{"test", "ordinary", "scope", "tag", "late", "partial", "extra", "reversed", "unclear", "changed"} {
		t.Run(mode, func(t *testing.T) {
			a, r, ports := pulseSample(t)
			rev := r.review
			name := "move-closed-ports"
			switch mode {
			case "test":
				ports[0].SMB = "open"
			case "ordinary":
				ports[1].SQL = "open"
			case "scope":
				r.review.Service = "other"
			case "tag":
				name = "return-closed-ports"
			case "late":
				rev.At = time.Now().Add(time.Hour)
			case "partial":
				ports = ports[:1]
			case "extra":
				ports = append(ports, ports[1])
			case "reversed":
				ports[0], ports[1] = ports[1], ports[0]
			case "unclear":
				ports[1].SQL = "refused"
			case "changed":
				ports[0].IP = "192.168.1.20"
			}
			if err := r.mark(name, ports); err != nil {
				t.Fatal(err)
			}
			r.review = rev
			if r.startAfterClosed("move", a.src) == nil || r.early != nil || r.warm == nil {
				t.Fatal("started without the closed pair")
			}
			if _, e := os.Stat(filepath.Join(r.dir, "return-check-started.json")); !os.IsNotExist(e) {
				t.Fatal("unexpected start record")
			}
			tripFixtureLocks(t, a)
		})
	}
}
func TestP7PulseObserverOneSession(t *testing.T) {
	for _, s := range []string{"New-PSSession -VMId $v.Id", "$clientSession.VMId -ne $v.Id", "Invoke-Command -Session $clientSession", "Remove-PSSession -Session $clientSession", "445,1433", "WaitAll([Threading.Tasks.Task[]]$tasks,8000)", "'ordinary client session'", "'ordinary client route and sockets'", "'independent client policy'"} {
		if strings.Count(tripObservePS, s) != 1 {
			t.Fatalf("observer session contract: %s", s)
		}
	}
	if strings.Contains(tripObservePS, "Start-Sleep") || strings.Contains(tripObservePS, "Invoke-Command -VMId") || strings.Contains(tripObservePS, "$_.Exception") {
		t.Fatal("delay, second login or raw exception")
	}
}
