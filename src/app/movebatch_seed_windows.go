//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// Start from a restored copy for a migration plan's VM (movebatch_seed.go):
// each disk's copy goes where the plan's rounds write it, on this host or
// on the remote node through its administrative share with the connected
// account. Restored copies are paths on that same host.

var planSeedStops = struct {
	sync.Mutex
	cancels map[string]context.CancelFunc
}{cancels: map[string]context.CancelFunc{}}

// mbSeedSlot is one disk of a plan VM: where its copy goes.
type mbSeedSlot struct {
	Index  int    `json:"index"`
	Label  string `json:"label"`
	Size   int64  `json:"size"`
	Target string `json:"target"` // as the host sees it
	path   string // as this computer reaches it
}

// mbSeedPick is the restored copy the operator chose for one disk.
type mbSeedPick struct {
	Index   int    `json:"index"`
	From    string `json:"from"`
	InPlace bool   `json:"inPlace"`
}

// planSeedSlots works out each disk's copy path and, for a remote plan,
// the node and account that reach it.
func (a *application) planSeedSlots(runner *mbRunner, id, vmID string) (slots []mbSeedSlot, node, user, password string, err error) {
	plan, vm, err := runner.SeedTarget(id, vmID)
	if err != nil {
		return nil, "", "", "", err
	}
	host := &mbHostTarget{a: a}
	_, m, err := host.machine(plan, &vm)
	if err != nil {
		return nil, "", "", "", err
	}
	disks := vmCopiedDisks(m, mbLeavesRDM(&vm))
	if len(disks) == 0 {
		return nil, "", "", "", errors.New(vm.Name + " has no disks to copy")
	}
	folder := host.copyFolder(plan, &vm)
	if mbRemote(plan) {
		a.mu.Lock()
		hv := hvRemoteRuntime{}
		if c := a.hvConnLocked(plan.Settings.RemoteHost); c != nil {
			hv = *c
		}
		a.mu.Unlock()
		if hv.info == nil {
			return nil, "", "", "", errors.New("connect to the Hyper-V host " + plan.Settings.RemoteHost + " first; the restored copy is used through its administrative share")
		}
		if node, err = hvRemoteNodeFor(hv.info, plan.Settings.Node); err != nil {
			return nil, "", "", "", err
		}
		user, password = hv.user, hv.password
		if vm.CopyFolder == "" {
			if folder, err = mbRemoteCopyFolder(plan.Settings.CopyRoot, hv.info.VHDPath, vm.Name); err != nil {
				return nil, "", "", "", err
			}
		}
	}
	for index, disk := range disks {
		target := filepath.Join(folder, vmReplicaFileName(m.Name, index))
		if mbRemote(plan) {
			target = strings.TrimRight(folder, `\`) + `\` + vmReplicaFileName(m.Name, index)
		}
		slot := mbSeedSlot{Index: index, Label: disk.Label, Size: disk.CapacityBytes, Target: target, path: target}
		if node != "" {
			if slot.path, err = hvRemoteAdminPath(node, target); err != nil {
				return nil, "", "", "", err
			}
		}
		slots = append(slots, slot)
	}
	return slots, node, user, password, nil
}

// planSeedPath turns a restored copy's path on the host into one this
// computer reaches.
func planSeedPath(node, from string) (string, error) {
	if problem := vmSeedPathProblem(from); problem != "" {
		return "", errors.New(problem)
	}
	if node == "" || strings.HasPrefix(from, `\\`) {
		return from, nil
	}
	return hvRemoteAdminPath(node, from)
}

// planSeedCheck lists the VM's disks and, for each pick, what the restored
// copy holds and whether it fits. It only reads.
func (a *application) planSeedCheck(runner *mbRunner, id, vmID string, picks []mbSeedPick) (map[string]any, error) {
	slots, node, user, password, err := a.planSeedSlots(runner, id, vmID)
	if err != nil {
		return nil, err
	}
	checks := []vmSeedCheck{}
	if len(picks) > 0 && node != "" {
		closeIPC, err := replConnectIPCShared(node, user, password)
		if err != nil {
			return nil, errors.New("the Hyper-V host " + node + " could not be reached: " + err.Error())
		}
		defer closeIPC()
	}
	for _, pick := range picks {
		slot, ok := planSeedSlotOf(slots, pick.Index)
		if !ok {
			return nil, fmt.Errorf("disk %d is not one of this VM's disks", pick.Index+1)
		}
		check := vmSeedCheck{From: pick.From, Target: slot.Target, Problems: []string{}, Notes: []string{}}
		if from, perr := planSeedPath(node, strings.TrimSpace(pick.From)); perr != nil {
			check.Problems = append(check.Problems, perr.Error())
		} else {
			check = vmSeedInspect(from, slot.path, slot.Size)
			check.From, check.Target = strings.TrimSpace(pick.From), slot.Target
		}
		checks = append(checks, check)
	}
	return map[string]any{"disks": slots, "checks": checks, "node": node}, nil
}

func planSeedSlotOf(slots []mbSeedSlot, index int) (mbSeedSlot, bool) {
	for _, s := range slots {
		if s.Index == index {
			return s, true
		}
	}
	return mbSeedSlot{}, false
}

// startPlanSeed starts the chosen disks from their restored copies in the
// background, one disk after another.
func (a *application) startPlanSeed(runner *mbRunner, id, vmID string, picks []mbSeedPick) error {
	if len(picks) == 0 {
		return errors.New("choose a restored copy for at least one disk")
	}
	slots, node, user, password, err := a.planSeedSlots(runner, id, vmID)
	if err != nil {
		return err
	}
	seen := map[int]bool{}
	disks := []mbSeedDisk{}
	for _, pick := range picks {
		slot, ok := planSeedSlotOf(slots, pick.Index)
		if !ok || seen[pick.Index] {
			return fmt.Errorf("disk %d is not one of this VM's disks, or was chosen twice", pick.Index+1)
		}
		seen[pick.Index] = true
		if problem := vmSeedPathProblem(pick.From); problem != "" {
			return errors.New(problem)
		}
		disks = append(disks, mbSeedDisk{Index: pick.Index, From: strings.TrimSpace(pick.From), InPlace: pick.InPlace, Target: slot.Target})
	}
	if err := runner.BeginSeed(id, vmID, disks); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	key := id + "|" + vmID
	planSeedStops.Lock()
	planSeedStops.cancels[key] = cancel
	planSeedStops.Unlock()
	go func() {
		defer func() {
			planSeedStops.Lock()
			delete(planSeedStops.cancels, key)
			planSeedStops.Unlock()
			cancel()
		}()
		if node != "" {
			closeIPC, err := replConnectIPCShared(node, user, password)
			if err != nil {
				runner.EndSeed(id, vmID, errors.New("the Hyper-V host "+node+" could not be reached: "+err.Error()))
				return
			}
			defer closeIPC()
		}
		for n, disk := range disks {
			slot, _ := planSeedSlotOf(slots, disk.Index)
			from, err := planSeedPath(node, disk.From)
			if err == nil {
				var state *vmCopyState
				state, err = vmSeedAdopt(ctx, from, slot.path, slot.Size, disk.InPlace, func(phase string, done, total int64) {
					runner.SeedProgress(id, vmID, n+1, phase, done, total)
				})
				if err == nil {
					runner.SeedDiskDone(id, vmID, disk.Index, state.Seed.Format)
				}
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					err = errors.New("stopped")
				}
				runner.EndSeed(id, vmID, fmt.Errorf("%s: %w", slot.Label, err))
				return
			}
		}
		runner.EndSeed(id, vmID, nil)
	}()
	return nil
}

// stopPlanSeed stops a running seed; the disk it was on is put back.
func stopPlanSeed(id, vmID string) bool {
	planSeedStops.Lock()
	defer planSeedStops.Unlock()
	if cancel := planSeedStops.cancels[id+"|"+vmID]; cancel != nil {
		cancel()
		return true
	}
	return false
}
