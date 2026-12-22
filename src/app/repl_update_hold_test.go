package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// replHoldAPI is an agent whose jobs follow the real rules of the actions the
// hold uses.
type replHoldAPI struct {
	replAgentAPI
	caps    []string
	jobs    []replJobView
	actions []string
	down    bool
	// onAction runs after an action, for a round that starts meanwhile.
	onAction func()
}

func (f *replHoldAPI) Hello(context.Context) (replAgentHello, error) {
	return replAgentHello{Capabilities: f.caps}, nil
}

func (f *replHoldAPI) Jobs(context.Context) (replAgentJobs, error) {
	if f.down {
		return replAgentJobs{}, errors.New("no answer")
	}
	return replAgentJobs{Jobs: append([]replJobView(nil), f.jobs...)}, nil
}

func (f *replHoldAPI) Action(_ context.Context, id, action string) error {
	f.actions = append(f.actions, id+" "+action)
	for i := range f.jobs {
		if f.jobs[i].Spec.ID != id {
			continue
		}
		st := &f.jobs[i].Status
		switch {
		case action == "resume":
			if st.State == replStatePaused {
				st.State = replStateIdle
			}
			st.PauseAfterRound = false
		case st.State == replStateSyncing:
			st.PauseAfterRound = true
		default:
			st.State = replStatePaused
		}
	}
	if f.onAction != nil {
		f.onAction()
	}
	return nil
}

func holdJob(id, state string) replJobView {
	job := replJobView{}
	job.Spec.ID, job.Spec.Name = id, id
	job.Status.State, job.Status.Consistent = state, true
	job.Status.InitialCopyAt = time.Now().Add(-time.Hour)
	return job
}

// A job that copies all the time with a short pause between rounds (the lab,
// 2026-12-22): one press must end in an updated agent, and the job goes on.
func TestAgentUpdateTakesTheGapOfAContinuousJob(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	path := filepath.Join(t.TempDir(), "update-holds.json")
	api := &replHoldAPI{jobs: []replJobView{holdJob("c", replStateSyncing), holdJob("p", replStatePaused)}}
	holds := loadReplUpdateHolds(path)
	sent := 0
	send := func() error {
		sent++
		if api.jobs[0].Status.State != replStatePaused {
			t.Fatal("a round could start while the update was sent")
		}
		if again := loadReplUpdateHolds(path); !again.has("a", "c") || again.has("a", "p") {
			t.Fatal("the held job was not written down, or a person's pause was")
		}
		return nil
	}
	if err := replSendHeldUpdate(ctx, api, holds, "a", now, send); !replUpdateIsBusy(err) || sent != 0 || len(api.actions) != 0 {
		t.Fatalf("a running round was touched: %v %v", err, api.actions)
	}
	api.jobs[0].Status.State = replStateIdle
	if err := replSendHeldUpdate(ctx, api, holds, "a", now, send); err != nil || sent != 1 {
		t.Fatalf("the update did not take the gap: %v", err)
	}
	// The console closed before it could resume the job.
	holds = loadReplUpdateHolds(path)
	api.down = true
	if err := holds.release(ctx, api, "a"); err == nil || !holds.has("a", "c") {
		t.Fatal("a job of a restarting agent was forgotten")
	}
	api.down = false
	if err := holds.release(ctx, api, "a"); err != nil {
		t.Fatal(err)
	}
	if api.jobs[0].Status.State != replStateIdle || api.jobs[1].Status.State != replStatePaused || len(loadReplUpdateHolds(path).Jobs) != 0 {
		t.Fatal("the held job did not go on, or a person's pause was undone")
	}
}

func TestAgentUpdateLetsARoundThatJustStartedFinish(t *testing.T) {
	ctx := context.Background()
	api := &replHoldAPI{jobs: []replJobView{holdJob("c", replStateIdle)}}
	api.onAction = func() {
		api.onAction = nil
		api.jobs[0].Status.State, api.jobs[0].Status.PauseAfterRound = replStateSyncing, true
	}
	holds := loadReplUpdateHolds(filepath.Join(t.TempDir(), "h.json"))
	err := replSendHeldUpdate(ctx, api, holds, "a", time.Now(), func() error { t.Fatal("sent during a round"); return nil })
	if !replUpdateIsBusy(err) || !strings.Contains(replUpdateBusyLog("srv", err), "runs by itself") {
		t.Fatal(err)
	}
	if err = holds.release(ctx, api, "a"); err != nil || api.jobs[0].Status.State != replStateSyncing || api.jobs[0].Status.PauseAfterRound {
		t.Fatal("the round was stopped or stays set to pause", err)
	}
}

func TestAgentUpdateNeverHoldsWhatResumingWouldChange(t *testing.T) {
	now := time.Now()
	at := now.Add(time.Hour)
	job := func(change func(*replJobView)) replJobView {
		j := holdJob("j", replStateIdle)
		change(&j)
		return j
	}
	if !replUpdateHoldable(job(func(*replJobView) {}), now) {
		t.Fatal("an ordinary idle job is not held")
	}
	for name, j := range map[string]replJobView{
		"plan start":    job(func(j *replJobView) { j.Status.State = replStateNeverRun; j.Spec.FirstRoundAt = &at }),
		"return job":    job(func(j *replJobView) { j.Spec.ReturnID = "r" }),
		"reviewed job":  job(func(j *replJobView) { j.Spec.ReviewOnInterrupt = true }),
		"later round":   job(func(j *replJobView) { j.Status.NextRun = at }),
		"person paused": job(func(j *replJobView) { j.Status.State = replStatePaused }),
		"cutting over":  job(func(j *replJobView) { j.Status.State = replStateCutover }),
	} {
		if replUpdateHoldable(j, now) {
			t.Error(name, "would be held")
		}
	}
	// A cutover that is due soon comes first.
	soon := now.Add(5 * time.Minute)
	api := &replHoldAPI{jobs: []replJobView{job(func(j *replJobView) { j.Spec.CutoverAt = &soon })}}
	holds := loadReplUpdateHolds(filepath.Join(t.TempDir(), "h.json"))
	if err := replSendHeldUpdate(context.Background(), api, holds, "a", now, func() error { return nil }); !replUpdateIsBusy(err) || len(api.actions) != 0 {
		t.Fatal("an update came before a scheduled cutover", err)
	}
	// An agent that holds its rounds by itself is not paused.
	api = &replHoldAPI{caps: []string{replUpdateHoldCapability}, jobs: []replJobView{holdJob("c", replStateIdle)}}
	if err := replSendHeldUpdate(context.Background(), api, holds, "a", now, func() error { return nil }); err != nil || len(api.actions) != 0 {
		t.Fatal(err, api.actions)
	}
}

func TestAgentUpdateGetsATurnWhenJobsTakeTurns(t *testing.T) {
	now := time.Now()
	row := replAgentRow{ID: "a"}
	row.Live.Reachable = true
	row.Live.Jobs = []replJobView{holdJob("c", replStateSyncing), holdJob("i", replStateIdle)}
	if replUpdateDrain(row, now.Add(-time.Minute), now) {
		t.Fatal("held jobs before an ordinary gap had a chance")
	}
	if !replUpdateDrain(row, now.Add(-time.Hour), now) {
		t.Fatal("jobs that take turns never let the update in")
	}
	row.Live.Jobs[0].Status.InitialCopyAt = time.Time{}
	if replUpdateDrain(row, now.Add(-time.Hour), now) {
		t.Fatal("a job was held for another job's first copy")
	}
}

// While an update arrives the agent starts no round, and it goes on when the
// update was refused.
func TestAgentStartsNoRoundWhileAnUpdateArrives(t *testing.T) {
	agent, err := newReplAgent(t.TempDir(), &replFakePlatform{})
	if err != nil {
		t.Fatal(err)
	}
	view, err := agent.SaveJob(replJobSpec{Name: "Held", FilesOnly: true, Receiver: replReceiverLink{Address: "localhost:44380", Thumbprint: strings.Repeat("a", 64), Code: strings.Repeat("A", 20)}})
	if err != nil {
		t.Fatal(err)
	}
	started := func() bool {
		agent.Tick()
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return !agent.jobs[view.Spec.ID].status.LastStart.IsZero()
	}
	agent.holdForUpdate(true)
	if started() {
		t.Fatal("a round started while an update arrived")
	}
	agent.mu.Lock()
	if left := time.Until(agent.updateHold); left <= 0 || left > replUpdateHoldLimit {
		t.Errorf("the hold does not end by itself in time: %s", left)
	}
	agent.updateHold = time.Now().Add(-time.Second) // the console never came back
	agent.mu.Unlock()
	if !started() {
		t.Fatal("the round did not start after the hold ran out")
	}
	agent.Stop()
}

func TestTargetUpdateIsJudgedByTheServiceItself(t *testing.T) {
	const console = "3.6.49"
	row := func(version string, reachable bool) replTargetRow {
		return replTargetRow{ID: "t", Name: "TGT01", Address: "192.0.2.7:44380", Thumbprint: "aa", Live: replTargetLive{Reachable: reachable, Info: &replTargetInfo{Version: version}}}
	}
	old := row("3.6.44", true)
	if !replTargetUpdated(old, row(console, true), console) {
		t.Fatal("an updated target counts as failed")
	}
	if replTargetUpdated(old, row(console, false), console) || replTargetUpdated(old, row("3.6.44", true), console) {
		t.Fatal("a target that did not come back updated counts as updated")
	}
	if replTargetUpdated(row(console, true), row(console, true), console) {
		t.Fatal("a target that already ran this version proves nothing")
	}
	other := row(console, true)
	other.Thumbprint = "bb"
	if replTargetUpdated(old, other, console) {
		t.Fatal("another certificate was accepted")
	}
	if got, ok := replTargetForHost([]replTargetRow{old}, "tgt01"); !ok || got.ID != "t" {
		t.Fatal("the target was not found by its name")
	}
	if _, ok := replTargetForHost([]replTargetRow{old, old}, "tgt01"); ok {
		t.Fatal("a name two targets share picked one")
	}
}

// A setup that says why it failed is believed; only a lost answer makes the
// console ask the service again (rule 376).
func TestARefusedSetupIsNotALostAnswer(t *testing.T) {
	if !replReceiverRefused(errors.New("The receiver was not started: the folder could not be made")) {
		t.Error("a refusal was taken for a lost answer")
	}
	for _, text := range []string{"the setup on APP01 returned nothing", "the setup on APP01 did not finish: exit status 1", "The receiver started but did not report its certificate and pairing code"} {
		if replReceiverRefused(errors.New(text)) {
			t.Errorf("%q was taken for a refusal", text)
		}
	}
}

func TestATargetSetupSaysItsOwnReason(t *testing.T) {
	if got := replSetupReason(errors.New("Type the DNS name of 192.0.2.7 instead of its address")); got != "Type the DNS name of 192.0.2.7 instead of its address" {
		t.Error(got)
	}
	if got := replSetupReason(&replPostConnectError{err: errors.New("The receiver was not started: the folder could not be made")}); got != "The folder could not be made" {
		t.Error(got)
	}
	for _, err := range []error{&replPostConnectError{err: errors.New("the setup on APP01 returned nothing")}, errors.New(strings.Repeat("long ", 60))} {
		if got := replSetupReason(err); !strings.HasPrefix(got, "Check that PowerShell remoting") {
			t.Error(got)
		}
	}
}

func TestATargetRecordedByAddressIsReachedByName(t *testing.T) {
	lookup := func(name string) ([]string, error) {
		if name == "TGT01" {
			return []string{"192.0.2.7"}, nil
		}
		return nil, errors.New("not found")
	}
	for _, c := range [][3]string{{"192.0.2.7", "TGT01", "TGT01"}, {"192.0.2.8", "TGT01", "192.0.2.8"}, {"192.0.2.7", "OTHER", "192.0.2.7"}, {"192.0.2.7", "", "192.0.2.7"}, {"app01", "TGT01", "app01"}} {
		if got := replReachName(c[0], c[1], lookup); got != c[2] {
			t.Errorf("%v gave %s", c, got)
		}
	}
}

// Closing the application while jobs are held resumes them, also when the
// agent needs a moment to answer (rule 375).
func TestClosingResumesTheHeldJobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "update-holds.json")
	api := &replHoldAPI{jobs: []replJobView{holdJob("c", replStateIdle)}}
	if err := loadReplUpdateHolds(path).hold(context.Background(), api, "a", api.jobs, time.Now()); err != nil || api.jobs[0].Status.State != replStatePaused {
		t.Fatalf("not held: %v", err)
	}
	api.down = true
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	client := func(string) (replAgentAPI, error) { return api, nil }
	if left := replResumeHeldNow(ctx, path, time.Millisecond, client); left != 1 || !loadReplUpdateHolds(path).has("a", "c") {
		t.Fatal("a job of an agent that does not answer was forgotten")
	}
	asked := 0
	wakes := func(string) (replAgentAPI, error) {
		asked++
		api.down = asked < 3
		return api, nil
	}
	if left := replResumeHeldNow(context.Background(), path, time.Millisecond, wakes); left != 0 || api.jobs[0].Status.State != replStateIdle || len(loadReplUpdateHolds(path).Jobs) != 0 {
		t.Fatalf("the job stayed paused: %d %s", left, api.jobs[0].Status.State)
	}
}
