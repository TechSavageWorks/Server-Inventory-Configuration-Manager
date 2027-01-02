package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type replLookFake struct {
	replFakePlatform
	lmu     sync.Mutex
	marks   int
	changes [][]vsChange // one answer per look; the last one stays
	looks   int
}

func (p *replLookFake) LookMarks(disks []string) []replLookDrive {
	p.lmu.Lock()
	defer p.lmu.Unlock()
	p.marks++
	return []replLookDrive{{Letter: "C", System: true, Mark: vsCursor{ID: "j", Next: int64(p.marks)}}}
}

func (p *replLookFake) LookChanges(ctx context.Context, d replLookDrive) ([]vsChange, string) {
	p.lmu.Lock()
	defer p.lmu.Unlock()
	i := p.looks
	p.looks++
	if i >= len(p.changes) {
		i = len(p.changes) - 1
	}
	return p.changes[i], ""
}

// Rule 734: the last round of a server that shuts itself down is made again
// while something new is there, and what comes later is named.
func TestTheLastRoundIsRepeatedBeforeTheServerGoesOff(t *testing.T) {
	file := []vsChange{{Path: `Data\late.txt`, Reason: vsUsnFileCreate}}
	own := []vsChange{{Path: `Windows\System32\winevt\Logs\System.evtx`, Reason: 1}}
	for _, c := range []struct {
		name    string
		changes [][]vsChange
		rounds  int // the repeats
		late    int
	}{
		{"nothing new", [][]vsChange{own}, 0, 0},
		{"once", [][]vsChange{file, own}, 1, 0},
		{"always", [][]vsChange{file}, lcLookRounds, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, base, _, recv, _ := replTestSetup(t)
			p := &replLookFake{changes: c.changes}
			p.disks, p.serials, p.snapshot = base.disks, base.serials, base.snapshot
			a.platform = p
			a.shutdownDelay = 0
			spec := replTestSpec(recv)
			spec.ShutdownAfterCutover, spec.FullReadAtCutover = true, true
			view, err := a.SaveJob(spec)
			if err != nil {
				t.Fatal(err)
			}
			id := view.Spec.ID
			a.Tick()
			before := replWaitIdle(t, a, id).Status.Rounds
			if err := a.Action(id, "cutover"); err != nil {
				t.Fatal(err)
			}
			a.Tick()
			after := replWaitIdle(t, a, id).Status
			if after.State != replStateCutDone || after.Rounds != before+1+c.rounds {
				t.Fatalf("%s: %d rounds after %d: %s", after.State, after.Rounds, before, after.LastError)
			}
			for i := 0; i < 400; i++ {
				p.mu.Lock()
				n := p.shutdown
				p.mu.Unlock()
				if n == 1 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			a.mu.Lock()
			job := a.jobs[id]
			late, message, alerts := job.status.Late, job.status.Message, 0
			for _, x := range a.alerts {
				if x.Kind == replLateAlert && !x.Cleared {
					alerts++
				}
			}
			a.stopping = true // ends the reading on
			a.mu.Unlock()
			if p.shutdown != 1 || late == nil || late.Count != c.late || alerts != c.late || strings.Contains(message, `C:\Data\late.txt`) != (c.late > 0) {
				t.Fatalf("off %d, late %+v, alerts %d, %s", p.shutdown, late, alerts, message)
			}
			if rows := acLateRows(late); len(rows) != c.late || c.late > 0 && !strings.Contains(rows[0].Evidence, "The old server still has it") {
				t.Fatalf("%+v", rows)
			}
		})
	}
}

func TestWhenALastRoundIsMadeAgain(t *testing.T) {
	some, none := &replLate{Count: 1}, &replLate{}
	for _, c := range []struct {
		name       string
		done       int
		spent, age time.Duration
		usual      float64
		late       *replLate
		again      bool
		tell       bool
	}{
		{"an older round, nothing known", 0, 0, 40 * time.Second, 20, nil, true, false},
		{"an older round, files left open", 0, 0, 40 * time.Second, 20, none, true, false},
		{"second look finds nothing", 1, 20 * time.Second, 20 * time.Second, 20, none, false, false},
		{"something new", 1, 20 * time.Second, 20 * time.Second, 20, some, true, false},
		{"often enough", lcLookRounds, 30 * time.Second, 20 * time.Second, 20, some, false, false},
		{"long enough", 1, 3 * time.Minute, 20 * time.Second, 20, some, false, false},
		{"a round takes long", 0, 0, time.Hour, 900, some, false, true},
		{"fresh and nothing new", 0, 0, time.Second, 900, none, false, false},
	} {
		if again, tell := replRoundAgain(c.done, c.spent, c.age, c.usual, c.late); again != c.again || (tell != "") != c.tell {
			t.Errorf("%s: %v %q", c.name, again, tell)
		}
	}
	job := &replJob{}
	spec := replJobSpec{ShutdownAfterCutover: true, Disks: make([]replDiskMap, 1)}
	if !replRepeatsLast(job, spec) {
		t.Error("an ordinary move isn't repeated")
	}
	for _, change := range []func(*replJobSpec){func(s *replJobSpec) { s.ReturnID = "rv1" }, func(s *replJobSpec) { s.ReviewOnInterrupt = true }, func(s *replJobSpec) { s.ShutdownAfterCutover = false }, func(s *replJobSpec) { s.Disks = nil }} {
		x := spec
		change(&x)
		if replRepeatsLast(job, x) {
			t.Errorf("%+v is repeated", x)
		}
	}
}

// The console keeps what the old server said: the new server's copy of the job
// doesn't know it.
func TestTheConsoleKeepsWhatCameLate(t *testing.T) {
	seen := map[string]*replSeenJob{}
	j := replJobView{Spec: replJobSpec{ID: "j1", Name: "APP01"}}
	j.Status.State, j.Status.CutoverAt = replStateCutDone, time.Now()
	j.Status.Late = &replLate{Since: time.Now(), Count: 2, Names: []string{`C:\a`, `C:\b`}}
	if !replNoteSeen(seen, "a1", []replJobView{j}) || replNoteSeen(seen, "a1", []replJobView{j}) {
		t.Fatal("not kept once")
	}
	j.Status.State, j.Status.Late = replStateCutover, nil
	replNoteSeen(seen, "a1", []replJobView{j})
	if l := seen["a1|j1"].Late; l == nil || l.Count != 2 {
		t.Fatalf("%+v", l)
	}
}

// Rule 735: a cutover that the new server runs asks for the shutdown itself;
// the old server still tells what came after its last round.
func TestAnAskedShutdownTellsWhatCameLate(t *testing.T) {
	a, base, _, recv, _ := replTestSetup(t)
	p := &replLookFake{changes: [][]vsChange{{{Path: `Data\late.txt`, Reason: vsUsnFileCreate}}}}
	p.disks, p.serials, p.snapshot = base.disks, base.serials, base.snapshot
	a.platform = p
	a.askedShutdownDelay = 0
	view, err := a.SaveJob(replTestSpec(recv))
	if err != nil {
		t.Fatal(err)
	}
	id := view.Spec.ID
	a.Tick()
	before := replWaitIdle(t, a, id).Status.Rounds
	if err := a.Action(id, "cutover"); err != nil {
		t.Fatal(err)
	}
	a.Tick()
	done := replWaitIdle(t, a, id)
	if l := done.Status.Late; done.Status.Rounds != before+1 || l == nil || l.Count != 1 || strings.Contains(done.Status.Message, "late.txt") {
		t.Fatalf("%d rounds after %d, %+v, %s", done.Status.Rounds, before, l, done.Status.Message)
	}
	if !lcDisksNew(done, 1, time.Second) || lcDisksNew(done, lcLookRounds, time.Second) || lcDisksNew(done, 1, lcLookWait) || lcDisksNew(replJobView{}, 1, 0) {
		t.Fatal("when the disks are sent yet another time")
	}
	if err := a.Action(id, "shutdown"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400; i++ {
		p.mu.Lock()
		n := p.shutdown
		p.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.mu.Lock()
	message := a.jobs[id].status.Message
	a.stopping = true
	a.mu.Unlock()
	if p.shutdown != 1 || !strings.HasPrefix(message, replShutdownAsked) || !strings.Contains(message, `C:\Data\late.txt`) {
		t.Fatal(p.shutdown, message)
	}
}

type replGoneFake struct {
	replLookFake
	gone string
}

func (p *replGoneFake) LookGone(path string) bool { return path == p.gone }

// Rule 748: a file deleted since it changed is not one that anyone misses.
func TestADeletedFileIsNotLate(t *testing.T) {
	p := &replGoneFake{gone: `D:\Shared\upload.tmp`}
	p.changes = [][]vsChange{{{Path: `Shared\upload.tmp`, Reason: vsUsnFileCreate}, {Path: `Shared\order.txt`, Reason: vsUsnFileCreate}}}
	a := &replAgent{platform: p}
	late := a.lookLate(context.Background(), []replLookDrive{{Letter: "D"}}, time.Now(), false)
	if late == nil || late.Count != 1 || len(late.Names) != 1 || late.Names[0] != `D:\Shared\order.txt` {
		t.Fatalf("%+v", late)
	}
}
