package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReplicationRoundSurvivesAnInternalError(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	platform.panics = true
	agent.Tick()
	view = replWaitIdle(t, agent, view.Spec.ID)
	if view.Status.State != replStateError || view.Status.Failures != 1 || !strings.Contains(view.Status.LastError, "internal error") {
		t.Fatalf("an internal error should fail the round, not the agent: %+v", view.Status)
	}
	raw, err := os.ReadFile(filepath.Join(agent.dir, "Logs", replErrorLog))
	if err != nil || !strings.Contains(string(raw), "goroutine") {
		t.Fatalf("the stack was not saved: %v %q", err, raw)
	}
	// The next round runs normally.
	platform.panics = false
	agent.mu.Lock()
	agent.jobs[view.Spec.ID].status.NextRun = time.Time{}
	agent.mu.Unlock()
	agent.Tick()
	if view = replWaitIdle(t, agent, view.Spec.ID); view.Status.Rounds != 1 {
		t.Fatalf("the round after the internal error: %+v", view.Status)
	}
}

func TestReplicationAgentReportsHowItsLastRunEnded(t *testing.T) {
	dir := t.TempDir()
	if reason, _ := replCheckPreviousStop(dir, "", ""); reason != "" {
		t.Fatalf("a first start reported %q", reason)
	}
	if err := replMarkRunning(dir, "1.0", "", "", ""); err != nil {
		t.Fatal(err)
	}
	replMarkStopped(dir)
	if reason, _ := replCheckPreviousStop(dir, "", ""); reason != "" {
		t.Fatalf("a clean stop reported %q", reason)
	}

	// Ended from outside during a round (security software, Task Manager).
	agent, _, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	agent.jobs[view.Spec.ID].status.State = replStateSyncing
	agent.saveLocked()
	agent.mu.Unlock()
	if err := replMarkRunning(agent.dir, "1.0", "", "", ""); err != nil {
		t.Fatal(err)
	}
	reason, _ := replCheckPreviousStop(agent.dir, "", "")
	if !strings.Contains(reason, "from outside") && !strings.Contains(reason, "without stopping") || !strings.Contains(reason, "SentinelOne") {
		t.Fatalf("reason %q", reason)
	}
	restarted, err := newReplAgent(agent.dir, agent.platform)
	if err != nil {
		t.Fatal(err)
	}
	restarted.noteUncleanStop(reason)
	alerts := restarted.Jobs()
	if len(alerts) != 1 || alerts[0].Status.State != replStateIdle {
		t.Fatalf("the interrupted job should run again: %+v", alerts)
	}
	found := false
	for _, alert := range restarted.alerts {
		found = found || (alert.Kind == "stopped" && strings.Contains(alert.Text, "SentinelOne"))
	}
	if !found || restarted.lastStop == "" {
		t.Fatalf("no stopped alert: %+v", restarted.alerts)
	}

	// A crash: the runtime wrote the crash log after the run started.
	time.Sleep(20 * time.Millisecond)
	if err := os.MkdirAll(filepath.Join(dir, "Logs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := replMarkRunning(dir, "1.0", "", "", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(dir, "Logs", replCrashLog), []byte("fatal error: out of memory\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if reason, _ := replCheckPreviousStop(dir, "", ""); !strings.Contains(reason, "crashed") || !strings.Contains(reason, "out of memory") {
		t.Fatalf("crash reason %q", reason)
	}
}

// Rule 327: a disk copied while the agent ran (a cutover copy) carries the
// original's running marker. On the replacement that is not an unclean stop
// and must not blame security software; on the same disk it still is.
func TestReplicationAgentDoesNotBlameSecuritySoftwareForACopiedDisk(t *testing.T) {
	original := strings.Repeat("a1", 32)
	copied := strings.Repeat("b2", 32)
	dir := t.TempDir()
	if err := replMarkRunning(dir, "1.0", original, "", ""); err != nil {
		t.Fatal(err)
	}
	if !replReadCopied(dir, copied, "", "").Copied {
		t.Fatal("a marker from another boot disk was not seen as a copy")
	}
	if reason, _ := replCheckPreviousStop(dir, copied, ""); reason != "" {
		t.Fatalf("the copied disk reported %q", reason)
	}
	if replReadCopied(dir, original, "", "").Copied {
		t.Fatal("the same boot disk was seen as a copy")
	}
	if reason, _ := replCheckPreviousStop(dir, original, ""); !strings.Contains(reason, "SentinelOne") {
		t.Fatalf("an unclean stop on the same disk reported %q", reason)
	}
	// An older marker without a boot digest, or an unknown boot disk, keeps the warning.
	if err := replMarkRunning(dir, "1.0", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if replReadCopied(dir, copied, "", "").Copied {
		t.Fatal("a marker without a boot disk was seen as a copy")
	}
	if reason, _ := replCheckPreviousStop(dir, copied, ""); !strings.Contains(reason, "SentinelOne") {
		t.Fatalf("an older marker reported %q", reason)
	}
	if strings.Contains(strings.ToUpper(replMovedStart), "SIMM") || !strings.Contains(replMovedStart, "No action is needed") {
		t.Fatalf("the copied-disk message %q", replMovedStart)
	}
}

func TestConsoleExplainsAnAgentThatIsNotListening(t *testing.T) {
	hint := replAgentErrorHint(errors.New(`Get "https://server:44390/agent/v1/hello": dial tcp 192.0.2.20:44390: connectex: No connection could be made because the target machine actively refused it.`))
	if !strings.Contains(hint, "not running") || !strings.Contains(hint, "SentinelOne") {
		t.Fatalf("hint %q", hint)
	}
	if replAgentErrorHint(errors.New("something else")) != "" {
		t.Fatal("an unknown error got a hint")
	}
}

// The agent runs on customers' servers next to endpoint protection, which
// treats shadow copy deletion and hidden PowerShell as ransomware. Its code
// must take shadow copies only through the VSS requester interface
// (vss_windows.go) and start no PowerShell.
func TestAgentCodeStartsNoPowerShellAndDeletesNoShadowCopies(t *testing.T) {
	agentFiles := []string{"vmagent.go", "vmagent_windows.go", "vss_windows.go", "vss_callback_windows.go", "migration_preflight_windows.go", "vss_audit.go", "vss_audit_windows.go", "vss_audit_other.go", "repl_agent_windows.go", "repl_agent_server.go", "repl_job.go", "native_reservation.go", "native_preflight.go", "native_target_windows.go", "repl_rehearsal.go", "repl_services.go", "repl_resume.go", "repl_stop.go", "repl_track.go", "repl_track_windows.go", "repl_mft.go", "vmvolume_layout.go", "vmcopy_engine.go", "vmcopy_source.go", "vmcopy_raw_windows.go", "repl_machine.go", "repl_machine_windows.go", "vmreceiver_service_windows.go", "vmreceiver_identity.go", "prodguard.go", "prodguard_unix.go", "repl_lvm_track.go", "repl_lvm_track_linux.go", "repl_platform_linux.go", "repl_agent_linux.go", "agent_find.go", "repl_snapfiles.go", "repl_snapfiles_windows.go", "repl_snaplinks.go", "repl_snaplinks_windows.go", "repl_snaplinks_other.go", "repl_fanout.go", "vmreceiver_forward.go", "repl_selfupdate.go", "repl_selfupdate_windows.go", "repl_selfupdate_other.go", "repl_transfer.go", "vmcopy_receiver.go", "repl_rehearsal_windows.go", "repl_cutsvc.go", "repl_cutsvc_windows.go", "volsweep.go", "volfinal.go", "volfinal_windows.go", "voljournal_windows.go", "liverole_agent_windows.go", "dcmove_agent_windows.go", "vssd.go", "vssecsweep_windows.go", "vssecurity_windows.go", "repl_application_local.go", "repl_application_local_windows.go", "repl_join_windows.go", "repl_shares.go", "repl_shares_windows.go", "repl_movednet.go", "repl_movednet_windows.go"}
	banned := []string{"vmRunPowerShell(", "powershellPath(", "Win32_ShadowCopy", "vssadmin", "DeleteSnapshots", "-EncodedCommand", "wmic"}
	checked := 0
	for _, name := range agentFiles {
		raw, err := os.ReadFile(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		checked++
		code := string(raw)
		for _, word := range banned {
			if strings.Contains(code, word) {
				t.Errorf("%s uses %s", name, word)
			}
		}
	}
	if checked < 8 {
		t.Fatalf("only %d agent files were found", checked)
	}
}

// The owner had to press Change while a round ran, then Pause, then Save
// several times: Save refused while the cancelled round was still ending.
// One Save must now stop the round, apply the change and start again.
func TestReplicationJobChangeDuringARoundTakesOneSave(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	platform.gate = make(chan struct{})
	agent.Tick()
	agent.mu.Lock()
	running := agent.jobs[id].running
	agent.mu.Unlock()
	if !running {
		t.Fatal("the round did not start")
	}
	changed := replTestSpec(receiver)
	changed.ID, changed.IntervalMinutes, changed.Compress, changed.Receiver.Code = id, 10, false, ""
	view, err = agent.SaveJob(changed)
	if err != nil {
		t.Fatalf("a change during a round was refused: %v", err)
	}
	if view.Spec.IntervalMinutes != 10 || view.Spec.Receiver.Code != "" || !view.HasCode || !strings.Contains(view.Status.Message, "Stopping the current round") {
		t.Fatalf("the saved change was not reported: %+v", view)
	}
	close(platform.gate)
	view = replWaitIdle(t, agent, id)
	if view.Spec.IntervalMinutes != 10 || view.Spec.Compress || !view.HasCode {
		t.Fatalf("the change was not applied when the round ended: %+v", view.Spec)
	}
	if view.Status.State != replStateIdle || !view.Status.NextRun.IsZero() || !strings.Contains(view.Status.Message, "Changed") {
		t.Fatalf("a new round should start with the new settings: %+v", view.Status)
	}
	platform.gate = nil
	agent.Tick()
	if view = replWaitIdle(t, agent, id); view.Status.Rounds != 1 {
		t.Fatalf("the round with the new settings: %+v", view.Status)
	}

	// A paused job changes at once and stays paused.
	if err := agent.Action(id, "pause"); err != nil {
		t.Fatal(err)
	}
	changed.IntervalMinutes = 15
	if view, err = agent.SaveJob(changed); err != nil || view.Spec.IntervalMinutes != 15 || view.Status.State != replStatePaused {
		t.Fatalf("a paused job should change and stay paused: %v %+v", err, view.Status)
	}
}

// Saving a job whose disks, receiver and sending are unchanged (to press
// Copy now for the drive copies, or to change the schedule) must not stop
// the running round: the owner's 2.2 TB C: restarted every time.
func TestReplicationJobScheduleChangeKeepsTheRunningRound(t *testing.T) {
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	platform.gate = make(chan struct{})
	agent.Tick()
	changed := view.Spec
	changed.IntervalMinutes, changed.RPOMinutes, changed.Receiver.Code = 30, 120, ""
	view, err = agent.SaveJob(changed)
	if err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	job := agent.jobs[id]
	running, pending := job.running, job.pending
	agent.mu.Unlock()
	if !running || pending != nil || strings.Contains(view.Status.Message, "Stopping") || view.Spec.IntervalMinutes != 30 || !view.HasCode {
		t.Fatalf("the round should keep running with the change applied: running=%v pending=%v %+v", running, pending != nil, view)
	}
	close(platform.gate)
	if view = replWaitIdle(t, agent, id); view.Status.Rounds != 1 || view.Spec.RPOMinutes != 120 {
		t.Fatalf("the round should finish normally: %+v", view.Status)
	}
}

// A Change save of an unchanged job re-sends the same receiver (filled again
// with its addresses in another order and no code) and the same disks in
// another order; the running round must keep going (3.5.43: C: went from
// 89% back to 0% after such a save).
func TestReplicationJobSaveOfTheSameDisksAndReceiverKeepsTheRound(t *testing.T) {
	old := replJobSpec{
		Disks:    []replDiskMap{{Source: "0", Target: "C.vhdx"}, {Source: "1", Target: "D.vhdx"}},
		Receiver: replReceiverLink{Address: "172.16.2.200:44380", Thumbprint: "AA:BB", Code: "secret", Alternates: []string{"10.0.0.5:44380"}},
	}
	same := old
	same.Disks = []replDiskMap{{Source: "1", Target: "d.vhdx"}, {Source: "0", Target: "C.VHDX"}}
	same.Receiver = replReceiverLink{Address: "10.0.0.5:44380", Thumbprint: "aabb", Alternates: []string{"172.16.2.200:44380", "192.0.2.9:44380"}}
	same.Space = &replDefaultSpace
	if replSpecChangesCopy(old, same) {
		t.Fatal("the same disks and receiver should not stop the round")
	}
	for name, change := range map[string]func(*replJobSpec){
		"disk":       func(s *replJobSpec) { s.Disks = s.Disks[:1] },
		"thumbprint": func(s *replJobSpec) { s.Receiver.Thumbprint = "CC" },
		"code":       func(s *replJobSpec) { s.Receiver.Code = "other" },
		"address":    func(s *replJobSpec) { s.Receiver.Address, s.Receiver.Alternates = "192.0.2.1:44380", nil },
		"compress":   func(s *replJobSpec) { s.Compress = !s.Compress },
	} {
		next := same
		next.Disks = append([]replDiskMap(nil), same.Disks...)
		change(&next)
		if !replSpecChangesCopy(old, next) {
			t.Fatalf("a changed %s should stop the round", name)
		}
	}

	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	platform.gate = make(chan struct{})
	agent.Tick()
	resend := view.Spec
	resend.Receiver.Code = ""
	resend.Receiver.Alternates = append([]string{"192.0.2.9:44380"}, resend.Receiver.Alternates...)
	resend.Disks = []replDiskMap{view.Spec.Disks[1], view.Spec.Disks[0]}
	if _, err = agent.SaveJob(resend); err != nil {
		t.Fatal(err)
	}
	agent.mu.Lock()
	running, pending := agent.jobs[id].running, agent.jobs[id].pending
	kept := append([]replDiskMap(nil), agent.jobs[id].spec.Disks...)
	agent.mu.Unlock()
	if !running || pending != nil {
		t.Fatalf("the round should keep running: running=%v pending=%v", running, pending != nil)
	}
	// The running round writes each disk's status by its place, so the
	// saved order stays until the round ends.
	if len(kept) != 2 || kept[0].Source != view.Spec.Disks[0].Source || kept[1].Source != view.Spec.Disks[1].Source {
		t.Fatalf("a reordered save must keep the running round's disk order: %+v", kept)
	}
	close(platform.gate)
	replWaitIdle(t, agent, id)
}

// Lab, 3.6.170: the old server restarted in the middle of its cutover. The
// alert blamed security software, and nothing said the cutover was undone.
func TestACutoverCutShortByARestartSaysItWasUndone(t *testing.T) {
	old, platform, id := copiedAgent(t, replStateCutover, nil)
	reason, started := replCheckPreviousStop(old.dir, copiedOldDisk, copiedOldPC)
	if !strings.Contains(reason, "SentinelOne") {
		t.Fatalf("reason %q", reason)
	}
	if got := replStopReason(reason, started, started.Add(-time.Hour)); got != reason {
		t.Fatalf("no restart since, but %q", got)
	}
	reason = replStopReason(reason, started, started.Add(time.Minute))
	if reason != replRestarted {
		t.Fatalf("reason %q", reason)
	}
	for _, why := range []string{reason, ""} {
		a, err := newReplAgent(old.dir, &copiedPlatform{replFakePlatform: platform, boot: copiedOldDisk, machine: copiedOldPC})
		if err != nil {
			t.Fatal(err)
		}
		a.noteUncleanStop(why)
		var texts []string
		for _, x := range a.alerts {
			if x.Job == id && !x.Cleared && x.Kind != "failing" {
				texts = append(texts, x.Kind+": "+x.Text)
			}
		}
		if len(texts) != 1 || !strings.HasPrefix(texts[0], "cutover-undone: The cutover of ") || why != "" && !strings.Contains(texts[0], why) || strings.Contains(texts[0], "SentinelOne") {
			t.Fatalf("alerts %q", texts)
		}
		if m := a.jobs[id].status.Message; !strings.Contains(m, "rolled back") {
			t.Fatalf("message %q", m)
		}
		if err := old.saveJobsForTest(); err != nil {
			t.Fatal(err)
		}
	}
}

func (a *replAgent) saveJobsForTest() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveLocked()
}
