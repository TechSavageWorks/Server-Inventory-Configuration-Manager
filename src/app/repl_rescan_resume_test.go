package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// replPassPlatform keeps pass records as the Windows agent does: a disk
// without one is read whole, one with a checkpoint from there on.
type replPassPlatform struct {
	*replFakePlatform
	root   string
	starts int32
}

func (p *replPassPlatform) StartRescan(job string) error {
	atomic.AddInt32(&p.starts, 1)
	store, err := newReplTrackStore(p.root, job)
	if err != nil {
		return err
	}
	return store.StartRescan()
}

func (p *replPassPlatform) OpenDisks(ctx context.Context, job string, sources []string, allowLive bool, log func(string)) (*replOpenedDisks, error) {
	opened, err := p.replFakePlatform.OpenDisks(ctx, job, sources, allowLive, log)
	if err != nil {
		return nil, err
	}
	store, err := newReplTrackStore(p.root, job)
	if err != nil {
		return nil, err
	}
	opened.Ranges, opened.Passes, opened.ResumeDisks = map[string][]vmCopyRange{}, map[string]*replPassWriter{}, map[string]bool{}
	for _, id := range sources {
		size := opened.Sources[id].Size()
		pass := store.LoadPass(id)
		if pass.valid(size) {
			opened.Ranges[id], opened.ResumeDisks[id] = replResumeRanges(0, size, pass.Offset, nil), true
		} else {
			opened.Ranges[id] = nil
			pass = &replPassRecord{Disk: id, Started: time.Now().UTC(),
				Volumes: map[string]replVolumeTrack{"abc": {JournalID: 9, Mark: 53, ClusterSize: 4096, Clusters: size / 4096}},
				Layout:  map[string]replPassVolume{"abc": {Length: size, Digest: replVolumeProof([]byte{1}, []uint64{4})}}}
		}
		opened.Passes[id] = &replPassWriter{pass: pass, store: store, log: log}
	}
	opened.Commit = func(map[string]*vmCopyResult) error {
		for _, id := range sources {
			store.RemovePass(id)
		}
		return nil
	}
	return opened, nil
}

// Lab, 2026-12-23: after a rollback, every Pause started the comparison of
// the whole disk from 0% again (rule 406).
func TestAPausedComparisonAfterARollbackGoesOnWhereItStopped(t *testing.T) {
	agent, base, _, receiver, folder := replTestSetup(t)
	platform := &replPassPlatform{replFakePlatform: base, root: t.TempDir()}
	agent.platform = platform
	spec := replTestSpec(receiver)
	spec.Disks = spec.Disks[:1]
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.Rounds != 1 || platform.starts != 0 {
		t.Fatalf("first round: %+v", view.Status)
	}
	do := func(action string) {
		t.Helper()
		if err := agent.Action(id, action); err != nil {
			t.Fatal(action, err)
		}
	}
	// One slow read in the middle makes a checkpoint due (every 5 seconds);
	// the source then hangs until the job is paused.
	interrupt := func() {
		t.Helper()
		release, once := make(chan struct{}), int32(0)
		base.mu.Lock()
		base.wrap = func(source vmCopySource) vmCopySource {
			slow := &replHangSource{vmCopySource: source, from: 12 << 20, once: &once, pause: 5200 * time.Millisecond}
			return &replHangSource{vmCopySource: slow, from: 28 << 20, until: release}
		}
		base.mu.Unlock()
		do("sync")
		agent.Tick()
		store, _ := newReplTrackStore(platform.root, id)
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if pass := store.LoadPass("0"); pass != nil && pass.Offset >= 12<<20 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("no checkpoint was saved")
			}
		}
		do("pause")
		close(release)
		replWaitIdle(t, agent, id)
		base.mu.Lock()
		base.wrap = nil
		base.mu.Unlock()
	}
	finish := func() (int64, replJobView) {
		t.Helper()
		var counter *vmCountingSource
		base.mu.Lock()
		base.wrap = func(source vmCopySource) vmCopySource {
			counter = &vmCountingSource{vmCopySource: source}
			return counter
		}
		base.mu.Unlock()
		do("resume")
		agent.Tick()
		view := replWaitIdle(t, agent, id)
		return counter.read, view
	}

	base.disks["0"][30<<20] ^= 1
	base.disks["0"][5<<20] ^= 1
	do("rescan")
	interrupt()
	if v := agent.Jobs()[0]; !v.Status.RescanNext || !v.Status.RescanBegun || platform.starts != 1 {
		t.Fatalf("paused: %+v, %d starts", v.Status, platform.starts)
	}
	read, view := finish()
	if view.Status.State != replStateIdle || view.Status.Rounds != 2 || view.Status.RescanNext || view.Status.RescanBegun || platform.starts != 1 {
		t.Fatalf("resumed: %+v, %d starts", view.Status, platform.starts)
	}
	if read == 0 || read > 24<<20 {
		t.Fatalf("read %s again", vmFormatBytes(read))
	}
	if !strings.Contains(replJobLog(agent, id), "matched the receiver checkpoint") {
		t.Fatal(replJobLog(agent, id))
	}
	if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "APP01-disk0.vhdx")), base.disks["0"]) {
		t.Fatal("the copy differs from the source")
	}

	// Another rescan asked for in between belongs to a new state of the
	// target, so nothing earlier counts.
	do("rescan")
	interrupt()
	do("rescan")
	read, view = finish()
	if view.Status.Rounds != 3 || platform.starts != 3 || read < 36<<20 {
		t.Fatalf("read %s, %d starts, %+v", vmFormatBytes(read), platform.starts, view.Status)
	}
}

func TestStartingARescanKeepsOnlyWhatTurnedTrackingOff(t *testing.T) {
	store, err := newReplTrackStore(t.TempDir(), "0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	state := replTrackState{Volumes: map[string]replVolumeTrack{"v1": {JournalID: 7, Mark: 99}, "v2": {JournalID: 8, Mark: 5, Disabled: "the check found changes"}}}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveBitmap("v2", []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRescan(); err != nil {
		t.Fatal(err)
	}
	got := store.Load().Volumes
	if _, ok := got["v1"]; ok || len(got) != 1 || got["v2"].Disabled == "" {
		t.Fatalf("%+v", got)
	}
	if _, err := store.LoadBitmap("v2", 1); err == nil {
		t.Fatal("an old bitmap was kept")
	}
}
