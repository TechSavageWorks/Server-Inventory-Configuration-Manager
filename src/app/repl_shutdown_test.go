package main

import (
	"strings"
	"testing"
	"time"
)

// shutdownAgent opens an agent on dir whose server started at boot. now is
// its clock; nothing waits.
func shutdownAgent(t *testing.T, dir string, boot, now time.Time) (*replAgent, *replShutdownRecorder) {
	t.Helper()
	p := &replShutdownRecorder{requests: make(chan chan error, 4)}
	a, err := newReplAgent(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	a.now = func() time.Time { return now }
	a.bootedAt = func() time.Time { return boot }
	a.resumeShutdownDelay = 0
	return a, p
}

func shutdownStarted(a *replAgent) {
	a.mu.Lock()
	a.settleShutdownsLocked()
	a.mu.Unlock()
	a.Tick()
}

// shutdownNoted waits until the agent has saved that the server took its
// shutdown, so nothing is written after a test's folder is gone.
func shutdownNoted(t *testing.T, a *replAgent, id string) {
	t.Helper()
	for i := 0; i < 600; i++ {
		a.mu.Lock()
		plan := a.jobs[id].status.Shutdown
		a.mu.Unlock()
		if plan != nil && !plan.Asked.IsZero() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the agent did not note the shutdown")
}

func shutdownCount(p *replShutdownRecorder, wait time.Duration) int {
	n, end := 0, time.After(wait)
	for {
		select {
		case reply := <-p.requests:
			reply <- nil
			n++
		case <-end:
			return n
		}
	}
}

func shutdownSaved(t *testing.T, dir string, boot, cut time.Time, change func(*replJob)) {
	t.Helper()
	a, _ := shutdownAgent(t, dir, boot, cut)
	j := &replJob{spec: replJobSpec{ID: "srv", Name: "OAK-FS1", ShutdownAfterCutover: true}, status: replJobStatus{State: replStateCutDone, CutoverAt: cut, Message: "Verified. " + replShutdownNotice(false, 30*time.Second)}}
	a.jobs["srv"] = j
	a.mu.Lock()
	defer a.mu.Unlock()
	a.planShutdownLocked(j, 30*time.Second)
	if change != nil {
		change(j)
	}
	if err := a.saveLocked(); err != nil {
		t.Fatal(err)
	}
}

// Rule 686, lab finding 389: the agent was replaced by its update inside the
// 30 seconds before the shutdown, and the old server stayed on.
func TestASavedShutdownOutlivesTheAgent(t *testing.T) {
	cut := time.Date(2026, 12, 31, 11, 11, 22, 0, time.UTC)
	boot := cut.Add(-48 * time.Hour)
	for name, c := range map[string]struct {
		boot    time.Time
		after   time.Duration
		moved   bool
		change  func(*replJob)
		want    int
		stillOn bool
		kept    bool
	}{
		"agent restarted in the 30 s": {boot: boot, after: 10 * time.Second, want: 0, kept: true}, // 20 s are left
		"agent back after them":       {boot: boot, after: 2 * time.Minute, want: 1, kept: true},
		"agent back too late":         {boot: boot, after: 3 * time.Hour, stillOn: true, kept: true},
		"clock far back":              {boot: boot, after: -3 * time.Hour, kept: true},
		"server restarted since":      {boot: cut.Add(time.Minute), after: 2 * time.Minute},
		"the moved server":            {boot: boot, after: 2 * time.Minute, moved: true},
		"boot time unknown":           {after: 2 * time.Minute, kept: true},
		"unknown, and long since":     {after: 10 * time.Minute, stillOn: true, kept: true},
		"asked already": {boot: boot, after: 2 * time.Minute, kept: true, change: func(j *replJob) {
			p := *j.status.Shutdown
			p.Asked = p.Due
			j.status.Shutdown = &p
		}},
		"asked and still on": {boot: boot, after: 7 * time.Minute, stillOn: true, kept: true, change: func(j *replJob) {
			p := *j.status.Shutdown
			p.Asked = p.Due
			j.status.Shutdown = &p
		}},
		"an older version's, lost":       {boot: boot, after: 7 * time.Minute, stillOn: true, kept: true, change: func(j *replJob) { j.status.Shutdown = nil }},
		"an older version's, off and on": {boot: cut.Add(time.Hour), after: 2 * time.Hour, change: func(j *replJob) { j.status.Shutdown = nil }},
		"no shutdown was planned": {boot: boot, after: 7 * time.Minute, change: func(j *replJob) {
			j.status.Shutdown, j.status.Message = nil, "Verified. Shut down or isolate the source server before starting its copy."
		}},
		"rolled back before the new agent": {boot: boot, after: 2 * time.Minute, change: func(j *replJob) { j.status.State, j.status.Shutdown = replStatePaused, nil }},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			shutdownSaved(t, dir, boot, cut, c.change)
			a, p := shutdownAgent(t, dir, c.boot, cut.Add(c.after))
			if c.moved {
				a.moved = map[string]bool{"srv": true}
			}
			shutdownStarted(a)
			if n := shutdownCount(p, 60*time.Millisecond); n != c.want {
				t.Fatalf("%d shutdowns, want %d", n, c.want)
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			st := a.jobs["srv"].status
			if (st.Shutdown != nil) != c.kept {
				t.Fatalf("plan %+v", st.Shutdown)
			}
			on := st.Shutdown != nil && !st.Shutdown.StillOn.IsZero()
			if on != c.stillOn || on != strings.HasPrefix(st.Message, "The old server is still on") {
				t.Fatalf("still on %v: %s", on, st.Message)
			}
			alerts := 0
			for _, al := range a.alerts {
				if al.Kind == replShutdownAlert && !al.Cleared && al.Level == "error" {
					alerts++
				}
			}
			if (alerts == 1) != c.stillOn {
				t.Fatalf("%d alerts", alerts)
			}
		})
	}
}

// The whole way: the cutover's own shutdown is cut off by the agent's end.
func TestAnAgentThatEndsBeforeTheShutdownFinishesIt(t *testing.T) {
	dir, now := t.TempDir(), time.Now().UTC()
	boot := now.Add(-time.Hour)
	first, p1 := shutdownAgent(t, dir, boot, now)
	first.askedShutdownDelay = 40 * time.Millisecond
	first.jobs["srv"] = &replJob{spec: replJobSpec{ID: "srv", Name: "OAK-FS1"}, status: replJobStatus{State: replStateCutDone, CutoverAt: now, Message: "Verified."}}
	if err := first.Action("srv", "shutdown"); err != nil {
		t.Fatal(err)
	}
	if why := replAgentBusyReason(first); !strings.Contains(why, "shuts down after its cutover") {
		t.Fatalf("an agent update was let in before the shutdown: %q", why)
	}
	first.Stop()
	if n := shutdownCount(p1, 120*time.Millisecond); n != 0 {
		t.Fatal("a stopped agent shut the server down")
	}
	second, p2 := shutdownAgent(t, dir, boot, now.Add(time.Minute))
	shutdownStarted(second)
	if n := shutdownCount(p2, 200*time.Millisecond); n != 1 {
		t.Fatalf("%d shutdowns after the restart", n)
	}
	shutdownNoted(t, second, "srv") // saved, on a slow disk too
	// A third start of the same run never asks twice.
	third, p3 := shutdownAgent(t, dir, boot, now.Add(2*time.Minute))
	shutdownStarted(third)
	if n := shutdownCount(p3, 80*time.Millisecond); n != 0 {
		t.Fatal("the shutdown was asked for twice")
	}
	if replAgentBusyReason(third) == "" {
		t.Fatal("the server goes off now, yet an update may start")
	}
	// It stays on: red, free for an update, and it can be asked again.
	third.now = func() time.Time { return now.Add(10 * time.Minute) }
	third.Tick()
	if why := replAgentBusyReason(third); why != "" {
		t.Fatal(why)
	}
	third.askedShutdownDelay = 0
	if err := third.Action("srv", "shutdown"); err != nil {
		t.Fatal(err)
	}
	if n := shutdownCount(p3, 100*time.Millisecond); n != 1 {
		t.Fatalf("%d shutdowns after asking again", n)
	}
	third.mu.Lock()
	defer third.mu.Unlock()
	if st := third.jobs["srv"].status; st.Shutdown == nil || !st.Shutdown.StillOn.IsZero() || strings.HasPrefix(st.Message, "The old server is still on") {
		t.Fatalf("the red notice stayed: %+v %s", st.Shutdown, st.Message)
	}
}

// A person may leave the old server on: Clear alerts ends the notice for good.
func TestClearingTheStillOnNoticeKeepsItGone(t *testing.T) {
	dir, cut := t.TempDir(), time.Now().UTC().Add(-time.Hour)
	shutdownSaved(t, dir, cut.Add(-time.Hour), cut, nil)
	a, _ := shutdownAgent(t, dir, cut.Add(-time.Hour), cut.Add(time.Hour))
	shutdownStarted(a)
	if err := a.Action("srv", "clear"); err != nil {
		t.Fatal(err)
	}
	b, p := shutdownAgent(t, dir, cut.Add(-time.Hour), cut.Add(2*time.Hour))
	shutdownStarted(b)
	if n := shutdownCount(p, 50*time.Millisecond); n != 0 || b.jobs["srv"].status.Shutdown != nil {
		t.Fatalf("%d shutdowns, %+v", n, b.jobs["srv"].status.Shutdown)
	}
}

func TestAServerThatStayedOnIsRedInJobs(t *testing.T) {
	cut := time.Now().UTC().Add(-time.Hour)
	agent := replAgentRow{ID: "a", Name: "OAK-FS1", Address: "192.0.2.10:44390"}
	agent.Live.Reachable = true
	job := replJobView{Spec: replJobSpec{ID: "srv", Name: "OAK-FS1"}, Status: replJobStatus{State: replStateCutDone, CutoverAt: cut, Message: replStillOnText("OAK-FS1"), Shutdown: &replShutdownPlan{Cutover: cut, Due: cut, StillOn: cut.Add(time.Minute)}}}
	if row := asJobRow(agent, job, asInput{Now: time.Now()}); !row.StillOn || !strings.HasPrefix(row.Reason, "The old server is still on") {
		t.Fatalf("%v %s", row.StillOn, row.Reason)
	}
	agent.Live.Reachable = false // it went off, or nobody knows
	if row := asJobRow(agent, job, asInput{Now: time.Now()}); row.StillOn {
		t.Fatal("a server that does not answer is said to be on")
	}
}

// Rule 686, lab finding 388: the application's own update waits for a
// server's cutover, not only for a plan's.
func TestAServerCutoverHoldsTheUpdateBack(t *testing.T) {
	live := &replAgentLive{Reachable: true, Jobs: []replJobView{{Spec: replJobSpec{Name: "APP01"}, Status: replJobStatus{State: replStateSyncing}}}}
	console := &replConsole{live: map[string]*replAgentLive{"a": live}}
	if console.CuttingOver() {
		t.Fatal("a copy round is no cutover")
	}
	live.Jobs[0].Status.State = replStateCutover
	if !console.CuttingOver() {
		t.Fatal("the cutover was not seen")
	}
	// An agent that is silent for a moment counts by its last word.
	live.Reachable, live.Observed = false, time.Now().Add(-time.Minute)
	if !console.CuttingOver() {
		t.Fatal("a short break let the update in")
	}
	live.Observed = time.Now().Add(-time.Hour)
	if console.CuttingOver() {
		t.Fatal("an agent that is gone holds updates back for ever")
	}
	// The cutover was asked for; everything is compared first.
	live.Reachable, live.Observed = true, time.Now()
	for _, state := range []string{replStateSyncing, replStateIdle} {
		live.Jobs[0].Status = replJobStatus{State: state, CutoverAsked: time.Now()}
		if !console.CuttingOver() || replUpdateCutoverNear(live.Jobs, time.Now()) == "" {
			t.Fatalf("the cutover that is prepared was not seen (%s)", state)
		}
	}
	// It is finished, and the old server goes off in some seconds.
	live.Jobs[0].Status = replJobStatus{State: replStateCutDone, Shutdown: &replShutdownPlan{Due: time.Now()}}
	if !console.CuttingOver() {
		t.Fatal("the update did not wait for the old server's shutdown")
	}
	live.Reachable = false // it is off
	if console.CuttingOver() {
		t.Fatal("a server that went off holds the update back")
	}
}

// An agent update between the rounds before a cutover would drop the cutover.
func TestAnAgentUpdateWaitsForACutoverThatIsPrepared(t *testing.T) {
	agent := &replAgent{now: time.Now, jobs: map[string]*replJob{"j": {spec: replJobSpec{ID: "j"}, status: replJobStatus{State: replStateIdle}}}}
	if why := replAgentBusyReason(agent); why != "" {
		t.Fatal(why)
	}
	agent.jobs["j"].status.CutoverAsked = time.Now()
	if why := replAgentBusyReason(agent); !strings.Contains(why, "cutting over") {
		t.Fatalf("%q", why)
	}
}

func TestBootTimeOfALinuxServer(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	if got := replBootedFrom("3600.50 7000.00\n", now); !got.Equal(now.Add(-3600500 * time.Millisecond)) {
		t.Fatal(got)
	}
	for _, bad := range []string{"", "x", "0 0", "-4"} {
		if !replBootedFrom(bad, now).IsZero() {
			t.Fatal(bad)
		}
	}
}

// Rule 698, lab finding 398: the old server had gone off after its cutover
// and was turned on again. Its agent knew it and said nothing.
func TestAnOldServerThatIsTurnedOnAgainIsRed(t *testing.T) {
	cut := time.Date(2027, 1, 1, 18, 0, 0, 0, time.UTC)
	machine, disk, other := vrHash([]any{"m"}), vrHash([]any{"d"}), vrHash([]any{"x"})
	run := func(dir string, boot time.Time, change func(*replAgent)) (*replAgent, *replJob, *time.Time) {
		now := boot.Add(time.Minute)
		a, _ := shutdownAgent(t, dir, boot, now)
		a.now = func() time.Time { return now }
		a.machine, a.bootDisk = machine, disk
		if change != nil {
			change(a)
		}
		shutdownStarted(a)
		now = now.Add(replBackGrace + time.Second)
		a.Tick()
		return a, a.jobs["srv"], &now
	}
	saved := func() string {
		dir := t.TempDir()
		shutdownSaved(t, dir, cut.Add(-time.Hour), cut, func(j *replJob) {
			j.status.SourceWas = &replSourceWas{Cutover: cut, Machine: machine, Disk: disk}
		})
		return dir
	}
	open := func(a *replAgent) (n int) {
		for _, x := range a.alerts {
			if x.Kind == replShutdownAlert && !x.Cleared {
				n++
			}
		}
		return n
	}
	dir, boot := saved(), cut.Add(time.Hour)
	a, j, _ := run(dir, boot, nil)
	if p := j.status.Shutdown; p == nil || p.StillOn.IsZero() || !p.Back.Equal(boot) || !strings.Contains(j.status.Message, "on again") || open(a) != 1 {
		t.Fatalf("%+v %s", p, j.status.Message)
	}
	if replShuttingDown(j.status) {
		t.Fatal("it is not about to go off")
	}
	// The agent alone starts again: said once, not again.
	a, j, _ = run(dir, boot.Add(3*time.Second), nil)
	if p := j.status.Shutdown; p == nil || !p.Back.Equal(boot) || open(a) != 1 {
		t.Fatalf("%+v, %d alerts", p, open(a))
	}
	// A person lets it stay on: nothing more, also after another start.
	if err := a.Action("srv", "clear"); err != nil {
		t.Fatal(err)
	}
	a, j, _ = run(dir, boot.Add(5*time.Hour), nil)
	if j.status.Shutdown != nil || open(a) != 0 {
		t.Fatalf("%+v", j.status.Shutdown)
	}
	// Never on the new server, which would be shut down by its own button.
	for name, change := range map[string]func(*replAgent){
		"marked as moved": func(a *replAgent) { a.moved = map[string]bool{"srv": true} },
		"another disk":    func(a *replAgent) { a.bootDisk = other },
		"another machine": func(a *replAgent) { a.machine = other },
		"nothing known":   func(a *replAgent) { a.machine, a.bootDisk = "", "" },
		"a new cutover":   func(a *replAgent) { a.jobs["srv"].status.CutoverAt = cut.Add(10 * time.Minute) },
		"cut over by a version that did not note it": func(a *replAgent) { a.jobs["srv"].status.SourceWas = nil },
	} {
		if _, j, _ := run(saved(), boot, change); j.status.Shutdown != nil {
			t.Fatalf("%s: %+v", name, j.status.Shutdown)
		}
	}
	// Told about a roll back in time: no red in between.
	now := boot.Add(time.Minute)
	b, _ := shutdownAgent(t, saved(), boot, now)
	b.now = func() time.Time { return now }
	b.machine, b.bootDisk = machine, disk
	shutdownStarted(b)
	now = now.Add(time.Minute)
	b.Tick()
	if b.jobs["srv"].status.Shutdown != nil {
		t.Fatal("said before a roll back could be told")
	}
}

// The old and the new server share one address, so the order can reach either
// of them. Only the old computer itself carries it out (rule 698).
func TestOnlyTheOldComputerTakesTheShutdown(t *testing.T) {
	cut := time.Date(2027, 1, 1, 18, 0, 0, 0, time.UTC)
	machine, disk, other := vrHash([]any{"m"}), vrHash([]any{"d"}), vrHash([]any{"x"})
	was := &replSourceWas{Cutover: cut, Machine: machine, Disk: disk}
	for name, c := range map[string]struct {
		was    *replSourceWas
		boot   time.Time
		change func(*replAgent)
		want   int
	}{
		"the old one, on again":          {was: was, boot: cut.Add(time.Hour), want: 1},
		"the old one, never off":         {was: was, boot: cut.Add(-time.Hour), want: 1},
		"the new one, marked":            {was: was, boot: cut.Add(time.Hour), change: func(a *replAgent) { a.moved = map[string]bool{"srv": true} }},
		"the new one, mark lost":         {was: was, boot: cut.Add(time.Hour), change: func(a *replAgent) { a.bootDisk = other }},
		"the new one, disk unreadable":   {was: was, boot: cut.Add(time.Hour), change: func(a *replAgent) { a.bootDisk = "" }},
		"another computer, same disk":    {was: was, boot: cut.Add(time.Hour), change: func(a *replAgent) { a.machine = other }},
		"older cutover, same run":        {boot: cut.Add(-time.Hour), want: 1},
		"older cutover, started since":   {boot: cut.Add(time.Hour)},
		"older cutover, start not known": {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			shutdownSaved(t, dir, cut.Add(-time.Hour), cut, func(j *replJob) {
				j.status.SourceWas = c.was
				j.status.Shutdown = &replShutdownPlan{Cutover: cut, Due: cut, StillOn: cut.Add(time.Hour)}
			})
			a, p := shutdownAgent(t, dir, c.boot, cut.Add(2*time.Hour))
			a.machine, a.bootDisk, a.askedShutdownDelay = machine, disk, 0
			if c.change != nil {
				c.change(a)
			}
			err := a.Action("srv", "shutdown")
			if n := shutdownCount(p, 60*time.Millisecond); n != c.want || (err == nil) != (c.want == 1) {
				t.Fatalf("%d shutdowns, %v", n, err)
			}
			if c.want == 1 {
				shutdownNoted(t, a, "srv")
			}
		})
	}
}
