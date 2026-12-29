package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// leftoverHost has a checkpoint of an earlier copy until it is removed, and
// merges it for one more read.
type leftoverHost struct {
	*fakeHyperVHost
	merging int
	reads   int
}

func (h *leftoverHost) State(ctx context.Context, vmID string) (*hypervVMState, error) {
	h.reads++
	state, _ := h.fakeHyperVHost.State(ctx, vmID)
	if len(h.removed) == 0 {
		return state, nil
	}
	state.Own, state.Checkpoints = nil, nil
	if h.merging > 0 {
		h.merging--
		state.Disks = append([]hypervDiskRef{}, state.Disks...)
		state.Disks[0].Path = `D:\VMs\APP01_0.avhdx`
	}
	return state, nil
}

// A round that was cut off leaves its checkpoint on the VM. The next round
// removes it when this computer noted it, or when a person said so, and never
// one that may belong to another computer's round (rule 630).
func TestALeftCheckpointIsRemovedByTheNextRound(t *testing.T) {
	old := hypervMergePoll
	hypervMergePoll = time.Millisecond
	defer func() { hypervMergePoll = old }()
	started := time.Date(2026, 12, 29, 19, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		note   *hypervPendingCheckpoint
		chosen bool
		fails  error
		want   string
	}{
		"noted with its ID":        {note: &hypervPendingCheckpoint{Checkpoint: "LEFT", Started: started.Add(-9 * time.Hour)}},
		"noted before it was made": {note: &hypervPendingCheckpoint{Started: started.Add(-time.Minute)}},
		"chosen by a person":       {chosen: true},
		"no note":                  {want: "no record that its copy ended"},
		"a note of another one":    {note: &hypervPendingCheckpoint{Checkpoint: "other", Started: started}, want: "no record that its copy ended"},
		"a note of another time":   {note: &hypervPendingCheckpoint{Started: started.Add(-time.Hour)}, want: "no record that its copy ended"},
		"cannot be removed":        {chosen: true, fails: os.ErrPermission, want: "the next copy tries again"},
	} {
		f := newHyperVMoveFixture(t)
		f.host.state.Checkpoints = []string{hypervCheckpointName}
		f.host.state.Own = []hypervOwnCheckpoint{{ID: "left", Made: started.Format(time.RFC3339)}}
		f.host.removeErr = c.fails
		host := &leftoverHost{fakeHyperVHost: f.host, merging: 1}
		request := f.request(false)
		request.TrackFolder, request.RemoveLeftover = t.TempDir(), c.chosen
		if c.note != nil {
			c.note.VMID = request.VMID
			if err := hypervNotePending(request.TrackFolder, *c.note); err != nil {
				t.Fatal(err)
			}
		}
		_, err := hypervMoveRound(context.Background(), host, request, nil)
		if c.want != "" {
			if err == nil || !strings.Contains(err.Error(), c.want) || len(host.created) != 0 || (c.fails == nil && len(host.removed) != 0) {
				t.Errorf("%s: %v, removed %v, created %v", name, err, host.removed, host.created)
			}
			continue
		}
		if err != nil || len(host.created) != 1 || host.removed[0] != "left" || host.reads != 3 {
			t.Errorf("%s: %v, removed %v, created %v, %d reads", name, err, host.removed, host.created, host.reads)
		}
		if hypervPending(request.TrackFolder, request.VMID) != nil {
			t.Errorf("%s: the note stays after the round", name)
		}
	}
}

// While a round copies, its note names the checkpoint; it stays when the
// checkpoint could not be removed.
func TestARoundNotesItsCheckpoint(t *testing.T) {
	f := newHyperVMoveFixture(t)
	request := f.request(false)
	request.TrackFolder = t.TempDir()
	request.Progress = func(string, vmCopyProgress) {
		if note := hypervPending(request.TrackFolder, request.VMID); note == nil || note.Checkpoint != f.host.created[0] {
			t.Errorf("while it copies: %+v", note)
		}
	}
	f.host.removeErr = os.ErrPermission
	if _, err := hypervMoveRound(context.Background(), f.host, request, nil); err != nil {
		t.Fatal(err)
	}
	if hypervPending(request.TrackFolder, request.VMID) == nil {
		t.Error("a checkpoint that is still there lost its note")
	}
}
