package main

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Start from a restored copy for a migration plan's VM (vmseed.go, AGENTS
// rule 222): before its first copy, each disk can start from a restored
// copy already on the Hyper-V host (a backup restore, a disk shipped by
// hand), so the first round reads the source and sends only what differs.
// While it runs, that VM syncs, tests and cuts over nothing.

// mbSeedDisk is one disk's restored copy.
type mbSeedDisk struct {
	Index   int    `json:"index"`
	From    string `json:"from"`
	InPlace bool   `json:"inPlace"`
	Target  string `json:"target,omitempty"`
	Format  string `json:"format,omitempty"`
	Done    bool   `json:"done,omitempty"`
}

type mbSeed struct {
	Running bool         `json:"running,omitempty"`
	Started time.Time    `json:"started"`
	Ended   time.Time    `json:"ended,omitempty"`
	Passed  bool         `json:"passed"`
	Summary string       `json:"summary,omitempty"`
	Disks   []mbSeedDisk `json:"disks,omitempty"`
	// Phase ("copy" or "hash"), Disk (1-based) and the bytes are in
	// memory only while it runs.
	Phase          string `json:"phase,omitempty"`
	Disk           int    `json:"disk,omitempty"`
	Percent        int    `json:"percent"`
	Bytes          int64  `json:"bytes,omitempty"`
	TotalBytes     int64  `json:"totalBytes,omitempty"`
	BytesPerSecond int64  `json:"bytesPerSecond,omitempty"`
	SecondsLeft    int64  `json:"secondsLeft,omitempty"`
}

// mbSeedRunning says whether a VM's copies are being started from
// restored copies now.
func mbSeedRunning(vm *mbVM) bool { return vm.Seed != nil && vm.Seed.Running }

// mbSeedRefusal says why a VM cannot start from restored copies now.
func mbSeedRefusal(vm *mbVM) string {
	switch {
	case vm == nil:
		return "that VM is no longer in the plan"
	case mbSeedRunning(vm):
		return vm.Name + " is already starting from a restored copy"
	case mbVerifyRunning(vm):
		return vm.Name + "'s copies are being verified; try again when that ends"
	case vm.State == mbCopying || vm.State == mbCutting:
		return vm.Name + " is being copied now; a restored copy is used only before the first copy"
	case vm.State == mbDone:
		return vm.Name + " is cut over"
	case vm.Test != nil || vm.State == mbTesting:
		return vm.Name + " has a test VM; end the test first"
	case vm.Seeded:
		return vm.Name + " already has a whole copy, so later rounds send only changes anyway"
	}
	return ""
}

// SeedTarget returns the plan's server and settings and a copy of the VM,
// for working out where its copies go.
func (r *mbRunner) SeedTarget(id, vmID string) (*mbPlan, mbVM, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return nil, mbVM{}, err
	}
	vm := mbFindVM(plan, vmID)
	if why := mbSeedRefusal(vm); why != "" {
		return nil, mbVM{}, errors.New(why)
	}
	if r.active[plan.ID+"|"+vm.ID].VM != nil {
		return nil, mbVM{}, errors.New(vm.Name + " is being copied now; a restored copy is used only before the first copy")
	}
	return &mbPlan{ID: plan.ID, Name: plan.Name, Server: plan.Server, Settings: plan.Settings}, *vm, nil
}

// BeginSeed marks a VM as starting from restored copies.
func (r *mbRunner) BeginSeed(id, vmID string, disks []mbSeedDisk) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	plan, err := r.planLocked(id)
	if err != nil {
		return err
	}
	vm := mbFindVM(plan, vmID)
	if why := mbSeedRefusal(vm); why != "" {
		return errors.New(why)
	}
	if r.active[plan.ID+"|"+vm.ID].VM != nil {
		return errors.New(vm.Name + " is being copied now; a restored copy is used only before the first copy")
	}
	vm.Seed = &mbSeed{Running: true, Started: r.now().UTC(), Disks: append([]mbSeedDisk(nil), disks...)}
	names := []string{}
	for _, d := range disks {
		how := "copied into a new VHDX"
		if d.InPlace {
			how = "used as it is"
		}
		names = append(names, d.From+" ("+how+")")
	}
	r.logFor(vm.Name, "starting from restored copies: "+strings.Join(names, "; ")+". Its first round then reads the source and sends only what differs.")
	r.saveLocked()
	return nil
}

// SeedProgress records how far a seed has read (not saved).
func (r *mbRunner) SeedProgress(id, vmID string, disk int, phase string, done, total int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if plan, err := r.planLocked(id); err == nil {
		if vm := mbFindVM(plan, vmID); vm != nil && mbSeedRunning(vm) {
			s := vm.Seed
			s.Disk, s.Phase = disk, phase
			if total > 0 {
				s.Percent = int(done * 100 / total)
			}
			s.Bytes, s.TotalBytes = done, total
			s.BytesPerSecond, s.SecondsLeft = vmVerifyRate(done, total, s.Started, r.now())
		}
	}
}

// SeedDiskDone marks one disk as started from its restored copy.
func (r *mbRunner) SeedDiskDone(id, vmID string, index int, format string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if plan, err := r.planLocked(id); err == nil {
		if vm := mbFindVM(plan, vmID); vm != nil && vm.Seed != nil {
			for i := range vm.Seed.Disks {
				if vm.Seed.Disks[i].Index == index {
					vm.Seed.Disks[i].Done, vm.Seed.Disks[i].Format = true, format
				}
			}
			r.saveLocked()
		}
	}
}

// EndSeed records how a seed ended; a VM that was waiting to copy is
// asked for its first round at once.
func (r *mbRunner) EndSeed(id, vmID string, failure error) {
	r.mu.Lock()
	plan, err := r.planLocked(id)
	if err != nil {
		r.mu.Unlock()
		return
	}
	vm := mbFindVM(plan, vmID)
	if vm == nil || vm.Seed == nil {
		r.mu.Unlock()
		return
	}
	done := 0
	for _, d := range vm.Seed.Disks {
		if d.Done {
			done++
		}
	}
	result := &mbSeed{Started: vm.Seed.Started, Ended: r.now().UTC(), Disks: vm.Seed.Disks, Percent: 100, Passed: failure == nil}
	switch {
	case failure != nil && done > 0:
		result.Summary = "Started " + mbCount(done, "disk") + " from restored copies, then stopped: " + failure.Error() + "."
	case failure != nil:
		result.Summary = "The restored copy could not be used: " + failure.Error() + "."
	default:
		result.Summary = "Started " + mbCount(done, "disk") + " from restored copies. The first copy reads the source and sends only what differs."
	}
	vm.Seed = result
	r.logFor(vm.Name, "restored copy: "+result.Summary)
	offline := mbOffline(vm)
	r.saveLocked()
	r.mu.Unlock()
	if failure == nil && !offline {
		r.SyncRequest(id, []string{vmID})
	}
}

// mbSeedInterrupted is a seed left running when the application stopped.
func mbSeedInterrupted(s *mbSeed) *mbSeed {
	out := &mbSeed{Started: s.Started, Ended: s.Started, Disks: s.Disks}
	out.Summary = "The application stopped while a restored copy was being prepared. Start from the restored copy again"
	for _, d := range s.Disks {
		if d.InPlace && !d.Done && d.Target != "" {
			out.Summary += "; if " + d.From + " is gone, it is at " + d.Target + " (move it back, then try again)"
		}
	}
	out.Summary += "."
	return out
}

func mbCount(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
