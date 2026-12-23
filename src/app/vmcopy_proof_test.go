package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"
)

// Rule 400: once the whole copy was read back, the last round reads back what
// was written since, and everything when anything else touched the file.
func TestTheLastRoundReadsBackWhatWasWrittenSince(t *testing.T) {
	const chunk, chunks = 1 << 20, 8
	target := t.TempDir() + "/proof.vhdx"
	round := func(ctx context.Context, verify bool, writes map[int]byte, spoil func(*vmLocalSink)) (*vmCopyState, error) {
		t.Helper()
		sink := &vmLocalSink{target: target}
		state, _, err := sink.Open("disk", chunk*chunks, chunk)
		if err != nil {
			t.Fatal(err)
		}
		defer sink.Close()
		if state.Complete {
			if err := sink.Checkpoint(&vmCopyState{Passes: state.Passes}); err != nil { // as the receiver does
				t.Fatal(err)
			}
		}
		for index, value := range writes {
			data := make([]byte, chunk)
			for i := range data {
				data[i] = value
			}
			sum := sha256.Sum256(data)
			hash := hex.EncodeToString(sum[:])
			if _, err := sink.Write(index, data, hash); err != nil {
				t.Fatal(err)
			}
			state.Hashes[index] = hash
		}
		if spoil != nil {
			spoil(sink)
		}
		if saved, err := loadVMCopyState(target); err != nil || saved.Proof != nil && saved.Complete {
			t.Fatal("the saved record claims a proof during a round", err)
		}
		return sink.Finish(ctx, state, verify)
	}
	plain, proved := context.Background(), vmWithProof(context.Background())
	first := map[int]byte{}
	for i := 0; i < chunks; i++ {
		first[i] = byte(i + 1)
	}
	want := func(state *vmCopyState, err error, checked, unproven int) {
		t.Helper()
		if err != nil || state.Proof == nil || state.Proof.Checked != checked || len(state.Proof.Unproven) != unproven {
			t.Fatalf("%v %+v", err, state)
		}
	}
	state, err := round(plain, false, first, nil)
	if err != nil || state.Proof != nil || state.Verified {
		t.Fatal("a copy that was never read back has a proof", err, state)
	}
	state, err = round(proved, true, map[int]byte{2: 9}, nil)
	want(state, err, chunks, 0) // no proof yet: all of it
	state, err = round(plain, false, map[int]byte{3: 9, 5: 9}, nil)
	want(state, err, chunks, 2)
	state, err = round(proved, true, map[int]byte{5: 8, 6: 8}, nil)
	want(state, err, 3, 0)
	if !state.Verified || !strings.Contains(replVerifiedWords(state), "3 chunks written since") {
		t.Fatal(replVerifiedWords(state))
	}
	// Who asks for the whole read-back gets it.
	state, err = round(plain, true, nil, nil)
	want(state, err, chunks, 0)

	// A chunk of this round that did not reach the disk as sent is found.
	_, err = round(proved, true, map[int]byte{4: 7}, func(s *vmLocalSink) {
		if _, err := s.disk.WriteAt([]byte{1}, 4*chunk); err != nil {
			t.Fatal(err)
		}
	})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatal("a wrong chunk passed", err)
	}
	state, err = round(proved, true, map[int]byte{4: 7}, nil)
	want(state, err, chunks, 0) // the failure left no proof

	// Something else wrote a chunk that no round wrote.
	disk, err := openVHDX(target, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disk.WriteAt([]byte{99}, 0); err != nil {
		t.Fatal(err)
	}
	disk.Close()
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err = round(proved, true, nil, nil); err == nil {
		t.Fatal("a file that was changed outside the copy was taken as read back")
	}
	state, err = round(proved, true, map[int]byte{0: 1}, nil)
	want(state, err, chunks, 0)

	// A proof ends after a day.
	saved, err := loadVMCopyState(target)
	if err != nil {
		t.Fatal(err)
	}
	saved.Proof.Whole = saved.Proof.Whole.Add(-vmProofFor)
	if err := saveVMCopyState(saved); err != nil {
		t.Fatal(err)
	}
	state, err = round(proved, true, nil, nil)
	want(state, err, chunks, 0)
}

// Rule 400, agent and receiver together.
func TestACutoverReadsTheCopyBackBeforeTheServicesStop(t *testing.T) {
	agent, platform, clock, receiver, folder := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	if err := agent.Action(id, "verify-ahead"); err != nil {
		t.Fatal(err)
	}
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateIdle || v.Status.LastError != "" || !v.Status.Disks[0].Verified {
		t.Fatalf("%+v", v.Status)
	}
	if len(platform.stopped) != 0 {
		t.Fatal("services were stopped", platform.stopped)
	}
	platform.disks["0"][5<<20] ^= 1
	clock.Add(time.Minute)
	if err := agent.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	agent.Tick()
	if v := replWaitIdle(t, agent, id); v.Status.State != replStateCutDone || !v.Status.Disks[0].Verified {
		t.Fatalf("%+v", v.Status)
	}
	for name, checked := range map[string]int{"APP01-disk0.vhdx": 1, "APP01-disk1.vhdx": 0} {
		state, err := loadVMCopyState(folder + "/" + name)
		if err != nil || state.Proof == nil || state.Proof.Checked != checked {
			t.Fatalf("%s: %v %+v", name, err, state)
		}
	}
	lines, _ := agent.Log(id)
	if text := strings.Join(lines, "\n"); !strings.Contains(text, "and now the 1 chunks written since") {
		t.Fatal(text)
	}
}

// Rule 400: a scheduled cutover has its copy read back before its time.
func TestAScheduledCutoverReadsTheCopyBackAhead(t *testing.T) {
	agent, _, clock, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.Tick()
	replWaitIdle(t, agent, id)
	at := clock.Now().Add(time.Hour)
	if err := agent.Schedule(id, &at); err != nil {
		t.Fatal(err)
	}
	ahead := func() int {
		lines, _ := agent.Log(id)
		return strings.Count(strings.Join(lines, "\n"), "reads the copy back before that")
	}
	agent.Tick()
	replWaitIdle(t, agent, id)
	if ahead() != 0 {
		t.Fatal("an hour before is too early for a small disk")
	}
	for i := 0; i < 2; i++ {
		clock.Add(51 * time.Minute / 2 * time.Duration(1-i) * 2)
		agent.Tick()
		if v := replWaitIdle(t, agent, id); ahead() != 1 || !v.Status.Disks[0].Verified && i == 0 || v.Spec.CutoverAt == nil {
			t.Fatalf("%d %d %+v", i, ahead(), v.Status)
		}
	}
}
