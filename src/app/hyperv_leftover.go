package main

// A round that was cut off while it had its checkpoint (the application was
// closed, or this computer restarted) leaves that checkpoint on the VM, which
// keeps running on a growing file. Until 3.6.131 every later round only named
// it and ended, so that VM was never copied again (lab, 2026-12-29). A round
// notes its checkpoint on this computer before it is made. When the note is
// still there at the next round, the checkpoint is removed and the round goes
// on. Without a note it may belong to a round another computer runs right
// now, so a person decides (rule 630).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// hypervOwnCheckpoint is a checkpoint with this application's name on the VM.
type hypervOwnCheckpoint struct {
	ID string `json:"id"`
	// Made is when Hyper-V made it, in UTC (RFC 3339); empty when not known.
	Made string `json:"made"`
}

// hypervPendingCheckpoint is the note a round keeps while its checkpoint is
// on the VM. Checkpoint is empty until Hyper-V has answered.
type hypervPendingCheckpoint struct {
	VMID       string    `json:"vmId"`
	Name       string    `json:"name"`
	Checkpoint string    `json:"checkpoint,omitempty"`
	Started    time.Time `json:"started"`
}

// hypervPendingSkew is how far the clocks of this computer and the host may
// be apart for a checkpoint whose ID was not noted yet.
const hypervPendingSkew = 10 * time.Minute

// hypervMergePoll is how often the end of a merge is looked for.
var hypervMergePoll = 5 * time.Second

const hypervMergeLimit = 30 * time.Minute

func hypervPendingPath(folder, vmID string) string {
	return filepath.Join(folder, strings.ToLower(vmUnsafeFileName.ReplaceAllString(vmID, "-"))+"-checkpoint.json")
}

// hypervNotePending keeps the note; without a folder there is none.
func hypervNotePending(folder string, note hypervPendingCheckpoint) error {
	if folder == "" {
		return nil
	}
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(note, "", "  ")
	if err != nil {
		return err
	}
	path := hypervPendingPath(folder, note.VMID)
	if err := os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func hypervPending(folder, vmID string) *hypervPendingCheckpoint {
	if folder == "" {
		return nil
	}
	data, err := os.ReadFile(hypervPendingPath(folder, vmID))
	if err != nil {
		return nil
	}
	var note hypervPendingCheckpoint
	if json.Unmarshal(data, &note) != nil || !strings.EqualFold(note.VMID, vmID) {
		return nil
	}
	return &note
}

func hypervForgetPending(folder, vmID string) {
	if folder != "" {
		os.Remove(hypervPendingPath(folder, vmID))
	}
}

// mine says that the note is about this checkpoint.
func (n *hypervPendingCheckpoint) mine(own hypervOwnCheckpoint) bool {
	if n == nil {
		return false
	}
	if n.Checkpoint != "" {
		return strings.EqualFold(n.Checkpoint, own.ID)
	}
	made, err := time.Parse(time.RFC3339, own.Made)
	if err != nil {
		return false
	}
	apart := made.Sub(n.Started)
	return apart > -hypervPendingSkew && apart < hypervPendingSkew
}

// hypervClearLeftover removes the checkpoint an earlier round left, when it is
// known to be this computer's or a person said so (request.RemoveLeftover),
// and returns the VM's state after Hyper-V has merged it.
func hypervClearLeftover(ctx context.Context, host hypervHost, request hypervMoveRequest, state *hypervVMState, log func(string)) (*hypervVMState, error) {
	named := 0
	for _, name := range state.Checkpoints {
		if name == hypervCheckpointName {
			named++
		}
	}
	if named == 0 {
		hypervForgetPending(request.TrackFolder, request.VMID)
		return state, nil
	}
	note := hypervPending(request.TrackFolder, request.VMID)
	if len(state.Own) != named {
		return nil, fmt.Errorf("the VM still has the checkpoint \"%s\" of an earlier copy, and Hyper-V did not say which one it is. Delete it in Hyper-V Manager (this merges it), then copy again", hypervCheckpointName)
	}
	for _, own := range state.Own {
		if !request.RemoveLeftover && !note.mine(own) {
			made := ""
			if at, err := time.Parse(time.RFC3339, own.Made); err == nil {
				made = ", made " + uiWhen(at)
			}
			return nil, fmt.Errorf("the VM still has the checkpoint \"%s\" of an earlier copy%s, and this computer has no record that its copy ended", hypervCheckpointName, made)
		}
	}
	log("An earlier copy was cut off and left its checkpoint \"" + hypervCheckpointName + "\" on " + request.Name + ". It is removed now; Hyper-V merges it into the disks.")
	for _, own := range state.Own {
		if err := host.RemoveCheckpoint(ctx, request.VMID, own.ID); err != nil {
			return nil, fmt.Errorf("the checkpoint \"%s\" of an earlier copy could not be removed; the next copy tries again: %w", hypervCheckpointName, err)
		}
	}
	// The disks are read through the checkpoint's files until the merge ends.
	limit := time.Now().Add(hypervMergeLimit)
	for {
		after, err := host.State(ctx, request.VMID)
		if err != nil {
			return nil, fmt.Errorf("the VM could not be read after its old checkpoint was removed: %w", err)
		}
		merging := len(after.Own) > 0
		if len(after.Checkpoints) == 0 {
			for _, disk := range after.Disks {
				merging = merging || strings.HasSuffix(strings.ToLower(disk.Path), ".avhdx") || strings.HasSuffix(strings.ToLower(disk.Path), ".avhd")
			}
		}
		if !merging {
			hypervForgetPending(request.TrackFolder, request.VMID)
			log("The old checkpoint is gone and merged.")
			return after, nil
		}
		if time.Now().After(limit) {
			return nil, fmt.Errorf("Hyper-V is still merging the old checkpoint of %s after %s; the next copy goes on when it is done", request.Name, vmPlural(int(hypervMergeLimit/time.Minute), "minute", "minutes"))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(hypervMergePoll):
		}
	}
}
