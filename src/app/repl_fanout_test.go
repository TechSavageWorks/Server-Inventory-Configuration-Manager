package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// replTrackedPlatform is the fake platform with change tracking: each round
// reads only the ranges set in next (nil reads everything).
type replTrackedPlatform struct {
	*replFakePlatform
	next map[string][]vmCopyRange
}

func (p *replTrackedPlatform) OpenDisks(ctx context.Context, job string, sources []string, allowLive bool, log func(string)) (*replOpenedDisks, error) {
	opened, err := p.replFakePlatform.OpenDisks(ctx, job, sources, allowLive, log)
	if err != nil {
		return nil, err
	}
	if p.next != nil {
		opened.Ranges = map[string][]vmCopyRange{}
		for id, ranges := range p.next {
			opened.Ranges[id] = append([]vmCopyRange(nil), ranges...)
		}
	}
	return opened, nil
}

func replTestLink(r *vmReceiver) replReceiverLink {
	return replReceiverLink{Address: "127.0.0.1:" + strconv.Itoa(r.Port()), Thumbprint: r.Thumbprint(), Code: r.Code()}
}

func replStartTestReceiver(t *testing.T) (*vmReceiver, string) {
	folder := t.TempDir()
	receiver, err := startVMReceiver("127.0.0.1:0", folder, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { receiver.Stop() })
	return receiver, folder
}

func TestOneJobSendsEachRoundToEveryTargetAndCatchesUpAMissedOne(t *testing.T) {
	agent, base, clock, main, mainFolder := replTestSetup(t)
	platform := &replTrackedPlatform{replFakePlatform: base}
	agent.platform = platform
	other, otherFolder := replStartTestReceiver(t)
	spec := replTestSpec(main)
	spec.Also = []replExtraTarget{{Name: "DR site", Receiver: replTestLink(other)}}
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Spec.Also) != 1 || view.Spec.Also[0].Receiver.Code != "" || view.Spec.Also[0].ID == "" {
		t.Fatalf("the other target was not kept, or its code was shown: %+v", view.Spec.Also)
	}
	if len(view.Status.Also) != 1 || !view.Status.Also[0].FullNext || view.Status.Also[0].State != "new" {
		t.Fatalf("a new target starts with a full compare: %+v", view.Status.Also)
	}
	id := view.Spec.ID
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.Rounds != 1 || view.Status.Also[0].State != "ok" || view.Status.Also[0].FullNext || !view.Status.Also[0].RecoveryPoint.Equal(view.Status.RecoveryPoint) {
		t.Fatalf("first round: %+v %+v", view.Status, view.Status.Also)
	}
	for disk, name := range map[string]string{"0": "APP01-disk0.vhdx", "1": "APP01-disk1.vhdx"} {
		for _, folder := range []string{mainFolder, otherFolder} {
			if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, name)), base.disks[disk]) {
				t.Fatalf("%s in %s differs from disk %s", name, folder, disk)
			}
		}
	}

	// The other target is held (a test VM runs there): the round still
	// succeeds for the main target, and the other is marked behind.
	if err := other.Hold([]string{"APP01-disk1.vhdx"}, "a test VM runs from it"); err != nil {
		t.Fatal(err)
	}
	rand.Read(base.disks["1"][3<<20 : 3<<20+10])
	platform.next = map[string][]vmCopyRange{"0": {}, "1": {{Start: 3 << 20, Length: 4 << 20}}}
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if view.Status.State != replStateIdle || view.Status.Failures != 0 || view.Status.Rounds != 2 {
		t.Fatalf("another target being held failed the round: %+v", view.Status)
	}
	if s := view.Status.Also[0]; s.State != "held" || !s.FullNext || s.Error == "" {
		t.Fatalf("the held target is not marked behind: %+v", s)
	}
	if !bytes.Equal(vmReadVHDX(t, filepath.Join(mainFolder, "APP01-disk1.vhdx")), base.disks["1"]) {
		t.Fatal("the main target did not take the change")
	}

	// Released: the next round's changed areas name only a new change, but
	// the target that missed a round compares every chunk and catches up.
	other.Release([]string{"APP01-disk1.vhdx"})
	rand.Read(base.disks["1"][20<<20 : 20<<20+10])
	platform.next = map[string][]vmCopyRange{"0": {}, "1": {{Start: 20 << 20, Length: 4 << 20}}}
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if s := view.Status.Also[0]; s.State != "ok" || s.FullNext {
		t.Fatalf("the target did not catch up: %+v", s)
	}
	for _, folder := range []string{mainFolder, otherFolder} {
		if !bytes.Equal(vmReadVHDX(t, filepath.Join(folder, "APP01-disk1.vhdx")), base.disks["1"]) {
			t.Fatalf("%s is not the same recovery point as the source", folder)
		}
	}
	lines, _ := agent.Log(id)
	if !strings.Contains(strings.Join(lines, "\n"), "it missed a round: every chunk is compared") {
		t.Fatal("the log does not say why the target read in full")
	}

	// A rescan somebody asks for reads the other target's copy too: what
	// changed in it there is sent again (rule 718).
	file := filepath.Join(otherFolder, "APP01-disk1.vhdx")
	want := append([]byte(nil), base.disks["1"][20<<20:20<<20+10]...)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	where := bytes.Index(data, want)
	disk, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil || where < 0 {
		t.Fatal(err, where)
	}
	disk.WriteAt(make([]byte, 10), int64(where))
	disk.Close()
	platform.next = map[string][]vmCopyRange{"0": {}, "1": {}}
	if err := other.Hold([]string{"APP01-disk1.vhdx"}, "a test VM runs from it"); err != nil {
		t.Fatal(err)
	}
	if err := agent.Action(id, "rescan"); err != nil {
		t.Fatal(err)
	}
	clock.Add(6 * time.Minute)
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.Also[0].RescanID == "" || view.Status.RescanNext {
		t.Fatalf("a held target still owes its rescan: %+v", view.Status.Also[0])
	}
	other.Release([]string{"APP01-disk1.vhdx"})
	clock.Add(6 * time.Minute)
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.Also[0].RescanID != "" || view.Status.Also[0].State != "ok" {
		t.Fatalf("the rescan did not end: %+v", view.Status.Also[0])
	}
	if !bytes.Equal(vmReadVHDX(t, file), base.disks["1"]) {
		t.Fatal("the rescan left the other target's changed copy as it was")
	}

	// The statuses survive an agent restart, and no code is shown.
	again, err := newReplAgent(agent.dir, platform)
	if err != nil {
		t.Fatal(err)
	}
	got := again.Jobs()[0]
	if len(got.Status.Also) != 1 || got.Status.Also[0].State != "ok" || got.Spec.Also[0].Receiver.Code != "" || again.jobs[id].spec.Also[0].Receiver.Code == "" {
		t.Fatalf("reloaded: %+v", got.Status.Also)
	}
	raw, _ := json.Marshal(agent.Jobs())
	if strings.Contains(string(raw), other.Code()) || strings.Contains(string(raw), main.Code()) {
		t.Fatal("a pairing code reached the job view")
	}
}

func TestReceiverPassesFinishedCopiesOnToTheNextReceiver(t *testing.T) {
	agent, base, clock, b, _ := replTestSetup(t)
	platform := &replTrackedPlatform{replFakePlatform: base}
	agent.platform = platform
	c, cFolder := replStartTestReceiver(t)
	spec := replTestSpec(b)
	then := replTestLink(c)
	spec.Receiver.Then = &then
	view, err := agent.SaveJob(spec)
	if err != nil {
		t.Fatal(err)
	}
	if view.Spec.Receiver.Then == nil || view.Spec.Receiver.Then.Code != "" {
		t.Fatalf("the next receiver was not kept or its code was shown: %+v", view.Spec.Receiver.Then)
	}
	id := view.Spec.ID
	waitPassedOn := func(name string, want []byte) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			b.mu.Lock()
			f := b.forwards[strings.ToLower(name)]
			done := f != nil && !f.running && f.status.State == "done"
			b.mu.Unlock()
			if done {
				if !bytes.Equal(vmReadVHDX(t, filepath.Join(cFolder, name)), want) {
					t.Fatalf("%s on the next receiver differs from the source", name)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s was not passed on", name)
	}
	agent.Tick()
	replWaitIdle(t, agent, id)
	waitPassedOn("APP01-disk0.vhdx", base.disks["0"])
	waitPassedOn("APP01-disk1.vhdx", base.disks["1"])

	// A change: only that chunk travels on to the next receiver.
	rand.Read(base.disks["1"][9<<20 : 9<<20+10])
	platform.next = map[string][]vmCopyRange{"0": {}, "1": {{Start: 8 << 20, Length: 4 << 20}}}
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	waitPassedOn("APP01-disk1.vhdx", base.disks["1"])
	b.mu.Lock()
	f := b.forwards["app01-disk1.vhdx"]
	chunks, pending, full := f.status.Chunks, len(f.pending), f.full
	b.mu.Unlock()
	if pending != 0 || full {
		t.Fatalf("pending %d full %t after a pass on", pending, full)
	}
	if chunks == 0 {
		t.Fatal("the pass on reported no chunks")
	}
	// The sender learns how the last pass went at its next open.
	clock.Add(6 * time.Minute)
	agent.Tick()
	view = replWaitIdle(t, agent, id)
	if fw := view.Status.Disks[1].Forward; fw == nil || fw.State != "done" || fw.To != then.Address {
		t.Fatalf("the job does not show the pass on: %+v", view.Status.Disks[1].Forward)
	}
	found := false
	for _, tr := range b.Transfers() {
		if strings.HasPrefix(tr.ID, "forward:") && tr.Peer == then.Address {
			found = true
		}
	}
	if !found {
		t.Fatal("the receiver's panel does not list the pass on")
	}
	// The last round's close starts another pass on; let it end before the
	// next receiver stops, so no copy is left open when the test cleans up.
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		busy := false
		for _, f := range b.forwards {
			busy = busy || f.running || f.again
		}
		b.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a pass on did not end")
}

func TestOtherTargetsAndHopsAreChecked(t *testing.T) {
	_, _, _, main, _ := replTestSetup(t)
	other, _ := replStartTestReceiver(t)
	ok := replTestSpec(main)
	cases := map[string]func(s *replJobSpec){
		"same receiver twice": func(s *replJobSpec) { s.Also = []replExtraTarget{{Receiver: replTestLink(main)}} },
		"too many": func(s *replJobSpec) {
			for i := 0; i < replMaxExtraTargets+1; i++ {
				s.Also = append(s.Also, replExtraTarget{Receiver: replTestLink(other)})
			}
		},
		"no code":       func(s *replJobSpec) { l := replTestLink(other); l.Code = ""; s.Also = []replExtraTarget{{Receiver: l}} },
		"hop to itself": func(s *replJobSpec) { l := replTestLink(main); s.Receiver.Then = &l },
		"two hops": func(s *replJobSpec) {
			l, m := replTestLink(other), replTestLink(main)
			l.Then = &m
			s.Receiver.Then = &l
		},
		"hop from a disk target": func(s *replJobSpec) {
			l := replTestLink(other)
			s.Receiver.Then = &l
			s.Disks = []replDiskMap{{Source: "0", Target: "disk-1"}}
		},
	}
	for name, change := range cases {
		spec := ok
		spec.Disks = append([]replDiskMap(nil), ok.Disks...)
		change(&spec)
		if err := validateReplSpec(&spec, nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// An unchanged target keeps its code when the console sends none.
	spec := ok
	spec.Also = []replExtraTarget{{ID: "aaaaaaaaaaaaaaaa", Name: "DR", Receiver: replTestLink(other)}}
	if err := validateReplSpec(&spec, nil); err != nil {
		t.Fatal(err)
	}
	edit := spec
	edit.Also = []replExtraTarget{spec.Also[0]}
	edit.Also[0].Receiver.Code = ""
	edit.Receiver.Code = ""
	if err := validateReplSpec(&edit, &spec); err != nil || edit.Also[0].Receiver.Code != other.Code() {
		t.Fatalf("the unchanged target lost its code: %v", err)
	}
	// A raw-disk receiver refuses to pass copies on.
	if !strings.Contains(errVMForwardRaw.Error(), "VHDX") {
		t.Fatal("the refusal does not say why")
	}
}

func TestForwardRangesJoinWrittenChunks(t *testing.T) {
	got := vmForwardRanges(map[int]bool{0: true, 1: true, 3: true, 9: true}, 4, 38)
	want := []vmCopyRange{{0, 8}, {12, 4}, {36, 2}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%+v", got)
		}
	}
}

func TestSenderWaitsWhileTheReceiverPassesTheCopyOn(t *testing.T) {
	saved := vmForwardPoll
	vmForwardPoll = 20 * time.Millisecond
	defer func() { vmForwardPoll = saved }()
	receiver, _ := replStartTestReceiver(t)
	name := "APP01-disk0.vhdx"
	receiver.mu.Lock()
	receiver.holds = map[string]string{strings.ToLower(name): vmForwardHoldReason("10.0.0.9:44378")}
	receiver.mu.Unlock()
	sink, err := newVMRemoteSink(context.Background(), "127.0.0.1:"+strconv.Itoa(receiver.Port()), receiver.Thumbprint(), receiver.Code(), name)
	if err != nil {
		t.Fatal(err)
	}
	waited := 0
	sink.Waiting = func(reason string) {
		waited++
		if waited == 3 {
			receiver.Release([]string{name})
		}
	}
	if _, _, err := sink.Open("disk 0", 8<<20, vmCopyChunkSize); err != nil {
		t.Fatal(err)
	}
	sink.Close()
	if waited < 3 {
		t.Fatalf("the sender did not wait (%d)", waited)
	}
	// A hold for a VM is not waited out: the job shows it as held.
	receiver.Hold([]string{name}, "a test VM runs from it")
	if _, _, err := sink.Open("disk 0", 8<<20, vmCopyChunkSize); err == nil || vmIsForwardHold(err) {
		t.Fatalf("a hold for a VM was waited out: %v", err)
	}
}
