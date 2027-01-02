package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// A test VM that runs from a job's copies holds them (rule 707). The agent
// learned of it only when it tried its next round, so for up to a whole
// interval the job said "Ready to cut over", and a cutover stopped the
// server's services before the target refused its last copy.

// replHeldAskLimit is how long the target may take to say what it holds
// before a cutover starts. No answer never stops a cutover: the last copy
// finds out by itself.
const replHeldAskLimit = 15 * time.Second

// vmReceiverHolds asks a receiver which of its disks are held, and why.
func vmReceiverHolds(ctx context.Context, link replReceiverLink) (map[string]string, error) {
	client, err := newVMReceiverClient(ctx, link.Address, link.Thumbprint, link.Code)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Holds map[string]string `json:"holds"`
	}
	if err := client.call(http.MethodGet, "disks", nil, nil, &answer); err != nil {
		return nil, err
	}
	return answer.Holds, nil
}

// cutoverHeld asks the target, before a cutover stops anything, whether it
// holds a copy of the job. It returns why the cutover can't start, or "".
func (a *replAgent) cutoverHeld(ctx context.Context, spec replJobSpec) string {
	if a.heldCopies == nil || len(spec.Disks) == 0 {
		return ""
	}
	askCtx, cancel := context.WithTimeout(ctx, replHeldAskLimit)
	defer cancel()
	holds, err := a.heldCopies(askCtx, spec.Receiver)
	if err != nil {
		return ""
	}
	for _, disk := range spec.Disks {
		if why, held := holds[strings.ToLower(disk.Target)]; held {
			reason := disk.Target + " is held: " + why
			return "no service was stopped, because the target keeps the copy as it is (" + reason + "). " + replHeldMessage(errors.New(reason)) + " Then cut over again."
		}
	}
	return ""
}

// replJobsOnCopies are the jobs that a started or ended test VM concerns:
// those that send to one of the named copies, or, without names, every job
// that waits for its copies. Paused and finished jobs stay as they are.
func replJobsOnCopies(rows []replAgentRow, copies []string) map[string][]string {
	wanted := map[string]bool{}
	for _, name := range copies {
		wanted[strings.ToLower(name)] = true
	}
	out := map[string][]string{}
	for _, agent := range rows {
		if !agent.Live.Reachable {
			continue
		}
		for _, job := range agent.Live.Jobs {
			switch job.Status.State {
			case replStateHeld:
			case replStateIdle, replStateError:
				if len(copies) == 0 {
					continue
				}
			default:
				continue
			}
			match := len(copies) == 0
			for _, disk := range job.Spec.Disks {
				match = match || wanted[strings.ToLower(disk.Target)]
			}
			if match {
				out[agent.ID] = append(out[agent.ID], job.Spec.ID)
			}
		}
	}
	return out
}

// replDiskBytes is what a round sent for all of its disks.
func replDiskBytes(disks []replDiskStatus) int64 {
	total := int64(0)
	for _, disk := range disks {
		total += disk.Sent
	}
	return total
}

// replDiskRead is what a round read from all of its disks.
func replDiskRead(disks []replDiskStatus) int64 {
	total := int64(0)
	for _, disk := range disks {
		total += disk.Read
	}
	return total
}
