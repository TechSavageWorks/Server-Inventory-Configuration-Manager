//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The controller's free Windows pages include memory Hyper-V reserves
// for itself. Read the local balancer for every review and run. Never
// store a measurement in the approval or use it to authorize a start.
const tripMemoryPS = tripPSInput + `
$phase='isolated VM memory'
try{
 $v=@()
 foreach($id in $q.ids){
  $item=@(Hyper-V\Get-VM -Id ([guid]$id))
  if($item.Count -ne 1 -or $item[0].Id -ne [guid]$id -or $item[0].State -ne $q.states[$v.Count]){throw 'power'}
  $v+=$item[0]
 }
 if($v.Count -ne 3 -or $v[1].MemoryAssigned -ne 0 -or $v[2].MemoryAssigned -ne 0){throw 'changed'}
 $phase='Hyper-V assignable memory'
 $stats=@(Get-CimInstance -ClassName Win32_PerfFormattedData_BalancerStats_HyperVDynamicMemoryBalancer)
 if($stats.Count -ne 1 -or $null -eq $stats[0].AvailableMemory -or $null -eq $stats[0].AvailableMemoryForBalancing){throw 'counter'}
 @{Original=$v[0].MemoryStartup;Assigned=$v[0].MemoryAssigned;Replacement=$v[1].MemoryStartup;Observer=$v[2].MemoryStartup
   Available=$stats[0].AvailableMemory;Balancing=$stats[0].AvailableMemoryForBalancing}|ConvertTo-Json -Compress
}catch{@{TripError=$phase}|ConvertTo-Json -Compress}
`

type tripMemory struct {
	Original, Assigned, Replacement, Observer int64 // bytes
	Available, Balancing                      int64 // MiB
}

func (m tripMemory) check() error {
	if m.Original <= 0 || m.Assigned <= 0 || m.Replacement <= 0 || m.Observer <= 0 || m.Available < 0 || m.Balancing < 0 {
		return errors.New("check the three isolated VM memory settings and local Hyper-V counters")
	}
	// At most two guests run together. Do not count the original's
	// currently assigned RAM twice or assume a dynamic VM will shrink.
	const mib = 1 << 20
	ceil := func(n int64) int64 { return 1 + (n-1)/mib }
	a, b, o := ceil(m.Original), ceil(m.Replacement), ceil(m.Observer)
	if held := ceil(m.Assigned); held > a {
		a = held
	}
	pair := a + b
	if a+o > pair {
		pair = a + o
	}
	if b+o > pair {
		pair = b + o
	}
	// Round down the credit for memory we already hold.
	need := pair - m.Assigned/mib
	room := m.Available
	if m.Balancing < room {
		room = m.Balancing
	}
	if room < need {
		return fmt.Errorf("Hyper-V can assign %d MiB. The isolated guests need at least %d MiB more than the original already holds. Free memory on the controller and review the plan again", room, need)
	}
	return nil
}

func (t *tripRun) checkStartupMemory() error {
	if !t.plan.ClientDrain || t.plan.Retirement != "" || t.plan.ConfirmedReturn != "" {
		return nil
	}
	h := t.initial
	args := map[string]any{
		"ids":    []string{h.Pair.Original.VM, h.Pair.Replacement.VM, h.Observer.ID},
		"states": []string{"Running", "Off", "Off"},
	}
	ctx, cancel := context.WithTimeout(t.ctx, time.Minute)
	defer cancel()
	var m tripMemory
	if err := tripPS(ctx, tripMemoryPS, args, &m); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.check()
}
