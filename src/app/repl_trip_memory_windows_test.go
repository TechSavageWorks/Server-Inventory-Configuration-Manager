//go:build windows

package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestP7StartupMemoryAccountsForAllThreeGuests(t *testing.T) {
	const mib = 1 << 20
	fixed := tripMemory{Original: 2048 * mib, Assigned: 2048 * mib, Replacement: 2048 * mib, Observer: 1024 * mib, Available: 2048, Balancing: 2048}
	if err := fixed.check(); err != nil {
		t.Fatal(err)
	}
	for i, change := range []func(*tripMemory){
		func(m *tripMemory) { m.Balancing = 2030 },
		func(m *tripMemory) { m.Available = 2030 },
		func(m *tripMemory) { m.Available = 0 },
		func(m *tripMemory) { m.Original++ },
		func(m *tripMemory) { m.Assigned-- },
		func(m *tripMemory) { m.Assigned = 0 },
		func(m *tripMemory) { m.Replacement++ },
		func(m *tripMemory) { m.Observer = 3072 * mib },
		func(m *tripMemory) { m.Original = 0 },
		func(m *tripMemory) { m.Replacement = 0 },
		func(m *tripMemory) { m.Observer = 0 },
		func(m *tripMemory) { m.Assigned = 4096 * mib; m.Balancing = 2030 },
	} {
		m := fixed
		change(&m)
		if m.check() == nil {
			t.Fatalf("accepted short or incomplete reading %d", i)
		}
	}
	// The largest pair may be the replacement plus the observer.
	m := tripMemory{Original: mib, Assigned: mib, Replacement: 6 * mib, Observer: 4 * mib, Available: 8, Balancing: 9}
	if err := m.check(); err == nil || !strings.Contains(err.Error(), "9 MiB") {
		t.Fatal("counted the wrong simultaneous guests", err)
	}
	m.Available++
	if err := m.check(); err != nil {
		t.Fatal(err)
	}
}

func TestP7StartupMemoryKeepsOtherPlansIndependent(t *testing.T) {
	for _, p := range []tripPlan{{}, {ClientDrain: true, Retirement: "earlier"}, {ClientDrain: true, ConfirmedReturn: "held"}} {
		r := &tripRun{plan: p}
		if err := r.checkStartupMemory(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestP7StartupMemoryReadsLiveBalancer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Exercise the production conversion in Windows PowerShell without
	// requiring Hyper-V or changing anything on the runner.
	const mock = `
function Read-FixtureVM([guid]$Id) {
 $i=[array]::IndexOf([object[]]$q.ids,[string]$Id)
 if($i -lt 0){throw 'wrong id'}
 $state=@('Running','Off','Off')[$i]
 if($i -eq 2 -and $q.changed){$state='Running'}
 [pscustomobject]@{Id=$Id;State=$state;MemoryAssigned=@(2GB,0,0)[$i];MemoryStartup=@(2GB,2GB,1GB)[$i]}
}
function Read-FixtureCounter([string]$ClassName) {
 if($ClassName -ne 'Win32_PerfFormattedData_BalancerStats_HyperVDynamicMemoryBalancer'){throw 'wrong counter'}
 if($q.missing){return}
 [pscustomobject]@{AvailableMemory=2030;AvailableMemoryForBalancing=2030}
}
`
	code := strings.Replace(tripMemoryPS, tripPSInput, tripPSInput+mock, 1)
	code = strings.ReplaceAll(code, `Hyper-V\Get-VM`, "Read-FixtureVM")
	code = strings.ReplaceAll(code, "Get-CimInstance", "Read-FixtureCounter")
	args := map[string]any{
		"ids":    []string{"00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003"},
		"states": []string{"Running", "Off", "Off"},
	}
	var m tripMemory
	if err := tripPS(ctx, code, args, &m); err != nil || m.Assigned != 2<<30 || m.Replacement != 2<<30 || m.Observer != 1<<30 || m.Available != 2030 || m.Balancing != 2030 || m.check() == nil {
		t.Fatal(m, err)
	}
	for _, field := range []string{"missing", "changed"} {
		args[field] = true
		if err := tripPS(ctx, code, args, &tripMemory{}); err == nil {
			t.Fatal("accepted invalid live sample", field)
		}
		delete(args, field)
	}
}
