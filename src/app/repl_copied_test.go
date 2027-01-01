package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type copiedPlatform struct {
	*replFakePlatform
	boot, machine string
	disk          string
	booted        time.Time
	shares        []replShareLock // what the server shares now
	later         []replShareLock // what appears at the third look
	looks         int
	unlocked      []string
}

func (p *copiedPlatform) bootDeviceID() string { return p.boot }
func (p *copiedPlatform) bootDiskID() string   { return p.disk }
func (p *copiedPlatform) machineID() string    { return p.machine }
func (p *copiedPlatform) BootedAt() time.Time  { return p.booted }
func (p *copiedPlatform) ShareLocks() ([]replShareLock, error) {
	p.looks++
	if p.looks >= 3 {
		return append(append([]replShareLock(nil), p.shares...), p.later...), nil
	}
	return p.shares, nil
}
func (p *copiedPlatform) LockShares([]replShareLock, func(string)) (int, error) { return 0, nil }
func (p *copiedPlatform) UnlockShares(locks []replShareLock, log func(string)) error {
	for _, l := range locks {
		p.unlocked = append(p.unlocked, l.Name)
	}
	return nil
}

var (
	copiedOldDisk = strings.Repeat("a1", 32)
	copiedNewDisk = strings.Repeat("b2", 32)
	copiedOldPC   = strings.Repeat("c3", 32)
	copiedNewPC   = strings.Repeat("d4", 32)
)

// copiedAgent saves a job in a state and returns its folder as the copy of
// a running agent holds it.
func copiedAgent(t *testing.T, state string, change func(*replJob)) (*replAgent, *replFakePlatform, string) {
	t.Helper()
	agent, platform, _, receiver, _ := replTestSetup(t)
	view, err := agent.SaveJob(replTestSpec(receiver))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	agent.mu.Lock()
	job := agent.jobs[id]
	job.status.State = state
	job.spec.StopServices = []string{"MSSQLSERVER"}
	if change != nil {
		change(job)
	}
	agent.alertLocked(job, "warning", "failing", "The receiver's name could not be looked up.")
	if err := agent.saveLocked(); err != nil {
		t.Fatal(err)
	}
	agent.mu.Unlock()
	if err := replMarkRunning(agent.dir, "3.6.170", copiedOldDisk, copiedOldPC, ""); err != nil {
		t.Fatal(err)
	}
	return agent, platform, id
}

// Fault 390: a server started as a VM from the final copy took the cutover
// for an interrupted one, started the old services and replicated again.
func TestAServerStartedFromTheFinalCopyIsTheMovedServer(t *testing.T) {
	old, platform, id := copiedAgent(t, replStateCutover, func(j *replJob) { j.status.CutoverAttempt = 1 })
	moved, err := newReplAgent(old.dir, &copiedPlatform{replFakePlatform: platform, boot: copiedNewDisk, machine: copiedNewPC})
	if err != nil {
		t.Fatal(err)
	}
	check := func(a *replAgent) {
		t.Helper()
		j := a.jobs[id]
		if j.status.State != replStateCutDone || j.restartServices || j.interrupted || j.status.CutoverAt.IsZero() || j.status.Message != replMovedText || !a.moved[id] {
			t.Fatalf("job %+v restart=%v moved=%v", j.status, j.restartServices, a.moved)
		}
		for _, alert := range a.alerts {
			if alert.Job == id && !alert.Cleared {
				t.Fatalf("an alert of the old server is still open: %+v", alert)
			}
		}
	}
	check(moved)
	if err := moved.Action(id, "cutover"); err == nil {
		t.Fatal("the moved server offered its cutover again")
	}
	if err := moved.Action(id, "rollback"); err == nil {
		t.Fatal("the moved server resumed the old job")
	}
	at := moved.jobs[id].status.CutoverAt
	// Every later start is the same server on the same computer.
	if err := replMarkRunning(old.dir, "3.6.170", copiedNewDisk, copiedNewPC, ""); err != nil {
		t.Fatal(err)
	}
	again, err := newReplAgent(old.dir, &copiedPlatform{replFakePlatform: platform, boot: copiedNewDisk, machine: copiedNewPC})
	if err != nil {
		t.Fatal(err)
	}
	check(again)
	if !again.jobs[id].status.CutoverAt.Equal(at) || !replMovedByStart(old.dir) {
		t.Fatal("the cutover time or its mark changed at the second start")
	}
}

// The old server itself rolls an interrupted cutover back, as before, also
// when only its system disk was made larger.
func TestTheOldServerStillRollsAnInterruptedCutoverBack(t *testing.T) {
	for _, here := range []*copiedPlatform{{boot: copiedOldDisk, machine: copiedOldPC}, {boot: copiedNewDisk, machine: copiedOldPC}, {}} {
		old, platform, id := copiedAgent(t, replStateCutover, func(j *replJob) { j.status.CutoverAttempt = 1 })
		here.replFakePlatform = platform
		a, err := newReplAgent(old.dir, here)
		if err != nil {
			t.Fatal(err)
		}
		if j := a.jobs[id]; j.status.State != replStateIdle || !j.restartServices || len(a.moved) != 0 {
			t.Fatalf("boot %.4s machine %.4s: %+v restart=%v moved=%v", here.boot, here.machine, j.status, j.restartServices, a.moved)
		}
	}
}

// A test VM, or a server started from a normal round's copy, never runs the
// old server's job, and never cuts over at the time set for it.
func TestAJobThatCameWithANormalCopyIsPaused(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	for _, state := range []string{replStateSyncing, replStateIdle, replStateError, replStateCutover} {
		old, platform, id := copiedAgent(t, state, func(j *replJob) {
			j.spec.CutoverAt = &soon
			j.status.Rehearsing = state == replStateCutover
			j.recovery = &replServiceRecovery{Names: []string{"MSSQLSERVER"}, RestartPending: true}
		})
		here := &copiedPlatform{replFakePlatform: platform, machine: copiedNewPC}
		a, err := newReplAgent(old.dir, here)
		if err != nil {
			t.Fatal(err)
		}
		if err := replMarkRunning(old.dir, "3.6.170", "", copiedNewPC, ""); err != nil {
			t.Fatal(err)
		}
		next, err := newReplAgent(old.dir, here)
		if err != nil {
			t.Fatal(err)
		}
		for _, agent := range []*replAgent{a, next} {
			if j := agent.jobs[id]; j.status.State != replStatePaused || j.status.Message != replOnCopy || j.restartServices || j.spec.CutoverAt != nil || len(agent.moved) != 0 {
				t.Fatalf("%s: %+v restart=%v", state, j.status, j.restartServices)
			}
		}
		if err := next.Action(id, "resume"); err != nil {
			t.Fatalf("the person could not resume: %v", err)
		}
	}
	// An older marker without the computer, on another disk.
	old, platform, id := copiedAgent(t, replStateSyncing, nil)
	if err := replMarkRunning(old.dir, "3.6.166", copiedOldDisk, "", ""); err != nil {
		t.Fatal(err)
	}
	a, err := newReplAgent(old.dir, &copiedPlatform{replFakePlatform: platform, boot: copiedNewDisk, machine: copiedNewPC})
	if err != nil || a.jobs[id].status.State != replStatePaused {
		t.Fatalf("%v %+v", err, a.jobs[id].status)
	}
}

// The moved server's shares were read-only in its copy. They appear some
// time after the agent, and one that never does is said.
func TestTheMovedServersSharesGetTheirPermissionsBackOnceTheyAreThere(t *testing.T) {
	locks := []replShareLock{{Name: "Public", SDDL: "D:(A;;FA;;;WD)"}, {Name: "Finance", SDDL: "D:(A;;FA;;;BA)"}, {Name: "Gone", SDDL: "D:(A;;FA;;;BA)"}}
	for _, missing := range []bool{false, true} {
		old, platform, id := copiedAgent(t, replStateCutover, func(j *replJob) { j.status.ShareLocks = locks[:2] })
		if missing {
			old.jobs[id].status.ShareLocks = locks
			if err := old.saveLocked(); err != nil {
				t.Fatal(err)
			}
		}
		here := &copiedPlatform{replFakePlatform: platform, machine: copiedNewPC, booted: time.Now(), shares: locks[:1], later: locks[1:2]}
		a, err := newReplAgent(old.dir, here)
		if err != nil {
			t.Fatal(err)
		}
		a.shareLook = time.Millisecond
		a.restartInterruptedServices()
		a.wg.Wait()
		if strings.Join(here.unlocked, ",") != "Public,Finance" || len(a.jobs[id].status.ShareLocks) != 0 || a.jobs[id].recovering {
			t.Fatalf("unlocked %v, left %v", here.unlocked, a.jobs[id].status.ShareLocks)
		}
		said := false
		for _, alert := range a.alerts {
			said = said || !alert.Cleared && strings.Contains(alert.Text, "Gone are not on this server")
		}
		if said != missing {
			t.Fatalf("missing share said=%v, want %v: %+v", said, missing, a.alerts)
		}
	}
}

func TestMachineIdentityComesFromTheSMBIOSTable(t *testing.T) {
	uuid := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	system := append([]byte{1, 27, 1, 0, 1, 2, 3, 4}, uuid...)
	system = append(system, 6, 5, 0)
	table := append([]byte{0, 4, 0, 0, 0, 0}, system...) // a BIOS structure without strings first
	table = append(table, []byte("Example Maker\x00Model 1\x00v1\x00serial\x00\x00")...)
	table = append(table, 127, 4, 9, 9, 0, 0)
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw[4:], uint32(len(table)))
	raw = append(raw, table...)
	want := replMachineDigest("Example Maker", "Model 1", "01020304-0506-0708-090A-0B0C0D0E0F10")
	if got := replSMBIOSMachine(raw); got == "" || got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	for i := range raw {
		replSMBIOSMachine(raw[:i]) // a short table never panics
	}
	for _, bad := range []string{"", "00000000-0000-0000-0000-000000000000", "FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF", "03000200-0400-0500-0006-000700080009"} {
		if got := replMachineDigest("Maker", "Model", bad); got != "" {
			t.Fatalf("%q identified a computer: %s", bad, got)
		}
	}
}

func TestATargetsOwnMarkStaysAsItIs(t *testing.T) {
	old, platform, id := copiedAgent(t, replStateCutover, nil)
	mark := filepath.Join(old.dir, replMovedFile)
	text := `{"jobs":["` + id + `"],"at":"2027-01-01T12:00:00Z"}`
	if err := os.WriteFile(mark, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := newReplAgent(old.dir, &copiedPlatform{replFakePlatform: platform, boot: copiedNewDisk, machine: copiedNewPC})
	if err != nil || a.jobs[id].status.State != replStateCutDone {
		t.Fatalf("%v", err)
	}
	if raw, _ := os.ReadFile(mark); string(raw) != text || replMovedByStart(old.dir) {
		t.Fatalf("the target's mark was changed: %s", raw)
	}
}

// Fault 394: the new VM kept the old server's hardware identity, so only
// its system disk tells that it runs from a copy.
func TestAMovedServerWithTheOldIdentityIsKnownByItsDisk(t *testing.T) {
	oldID, newID := strings.Repeat("e5", 32), strings.Repeat("f6", 32)
	for _, c := range []struct {
		state, disk string
		want        string
	}{
		{replStateCutover, newID, replStateCutDone},
		{replStateIdle, newID, replStatePaused},
		// The old server, also with a larger system disk, and one whose disk
		// can't be read.
		{replStateCutover, oldID, replStateIdle},
		{replStateCutover, "", replStateIdle},
	} {
		old, platform, id := copiedAgent(t, c.state, nil)
		if err := replMarkRunning(old.dir, "3.6.173", copiedOldDisk, copiedOldPC, oldID); err != nil {
			t.Fatal(err)
		}
		a, err := newReplAgent(old.dir, &copiedPlatform{replFakePlatform: platform, boot: copiedNewDisk, machine: copiedOldPC, disk: c.disk})
		if err != nil {
			t.Fatal(err)
		}
		j := a.jobs[id]
		if j.status.State != c.want || j.restartServices != (c.want == replStateIdle) {
			t.Fatalf("%s on %.4s: %+v restart=%v", c.state, c.disk, j.status, j.restartServices)
		}
	}
}
