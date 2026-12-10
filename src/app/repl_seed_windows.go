//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// replSeedState holds the seed of an agent job that runs now or ran last
// (rule 222). One at a time on this computer.
type replSeedState struct {
	mu     sync.Mutex
	task   *replSeedTask
	cancel context.CancelFunc
}

var replSeeds replSeedState

// replSeedJob reads the agent's job and this computer's receiver.
func (a *application) replSeedJob(ctx context.Context, console *replConsole, agent, job string) (replAgentAPI, replJobView, *vmReceiver, error) {
	client, err := console.Client(agent)
	if err != nil {
		return nil, replJobView{}, nil, err
	}
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return nil, replJobView{}, nil, errors.New("the server's agent did not answer: " + err.Error())
	}
	var view *replJobView
	for i := range jobs.Jobs {
		if jobs.Jobs[i].Spec.ID == job {
			view = &jobs.Jobs[i]
		}
	}
	if view == nil {
		return nil, replJobView{}, nil, errors.New("the agent no longer has that job")
	}
	a.mu.Lock()
	receiver := a.vmReceive.receiver
	a.mu.Unlock()
	thumb := ""
	if receiver != nil {
		thumb = receiver.Thumbprint()
	}
	if problem := replSeedJobProblem(*view, thumb); problem != "" {
		return nil, replJobView{}, nil, errors.New(problem)
	}
	return client, *view, receiver, nil
}

// replSeedSizes fills each disk's size from the agent's disk list.
func replSeedSizes(ctx context.Context, client replAgentAPI, disks []replSeedDisk) {
	list, err := client.Disks(ctx)
	if err != nil {
		return
	}
	for i := range disks {
		for _, d := range list {
			if strings.EqualFold(d.ID, disks[i].Source) {
				disks[i].Size = d.Size
			}
		}
	}
}

func (a *application) handleReplSeed(response http.ResponseWriter, request *http.Request) {
	if !a.requireAuthorization(response, request) {
		return
	}
	fail := func(status int, say, do string) {
		writeUserError(response, status, &userMsg{Say: say, Do: do})
	}
	if request.Method == http.MethodGet {
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "task": replSeedSnapshot()})
		return
	}
	var input struct {
		Action  string         `json:"action"`
		Agent   string         `json:"agent"`
		Job     string         `json:"job"`
		Disks   []replSeedDisk `json:"disks"`
		Confirm string         `json:"confirm"`
	}
	if !decodeVMwareRequest(response, request, &input) {
		return
	}
	if input.Action == "stop" {
		replSeeds.mu.Lock()
		if replSeeds.cancel != nil && replSeedRunning(replSeeds.task) {
			replSeeds.cancel()
		}
		replSeeds.mu.Unlock()
		writeJSON(response, http.StatusOK, map[string]any{"ok": true})
		return
	}
	console := a.replConsoleFor(response)
	if console == nil {
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 30*time.Second)
	client, view, receiver, err := a.replSeedJob(ctx, console, input.Agent, input.Job)
	if err != nil {
		cancel()
		fail(http.StatusConflict, "This job can't start from a restored copy: "+err.Error()+".", "")
		return
	}
	if err := replSeedCheckDisks(view, input.Disks); err != nil {
		cancel()
		fail(http.StatusBadRequest, userSentence(err.Error()), "")
		return
	}
	replSeedSizes(ctx, client, input.Disks)
	cancel()
	folder := receiver.Folder()
	switch input.Action {
	case "check":
		checks := []vmSeedCheck{}
		for _, d := range input.Disks {
			target, err := replSeedTargetPath(folder, d.Target)
			if err != nil {
				checks = append(checks, vmSeedCheck{From: d.From, Target: d.Target, Problems: []string{err.Error()}, Notes: []string{}})
				continue
			}
			checks = append(checks, replSeedInspect(d.From, target, d.Size))
		}
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "checks": checks, "jobName": view.Spec.Name, "folder": folder})
	case "seed":
		if strings.TrimSpace(input.Confirm) != view.Spec.Name {
			fail(http.StatusBadRequest, "Confirm the job's name to start it from the restored copies.", "")
			return
		}
		for _, d := range input.Disks {
			target, err := replSeedTargetPath(folder, d.Target)
			if err != nil {
				fail(http.StatusBadRequest, userSentence(err.Error()), "")
				return
			}
			if check := replSeedInspect(d.From, target, d.Size); !check.OK {
				fail(http.StatusConflict, userSentence(d.Target+": "+strings.Join(check.Problems, "; ")), "Check the restored copy and try again.")
				return
			} else if d.InPlace && !check.CanInPlace {
				fail(http.StatusConflict, userSentence(d.Target+" can't be used as it is: "+check.InPlaceWhy), "Choose Copy it instead.")
				return
			}
		}
		replSeeds.mu.Lock()
		if replSeedRunning(replSeeds.task) {
			replSeeds.mu.Unlock()
			fail(http.StatusConflict, "A restored copy is being taken in already.", "Wait for it to finish, or stop it.")
			return
		}
		if !a.beginCriticalOperation() {
			replSeeds.mu.Unlock()
			fail(http.StatusConflict, "An update is being installed.", "Try again after it finishes.")
			return
		}
		task := &replSeedTask{Agent: input.Agent, Job: view.Spec.ID, JobName: view.Spec.Name, State: "running", Step: "Pausing the job", Started: time.Now().UTC()}
		for _, d := range input.Disks {
			task.Disks = append(task.Disks, replSeedResult{Target: d.Target, From: d.From, State: "waiting"})
		}
		runCtx, runCancel := context.WithCancel(context.Background())
		replSeeds.task, replSeeds.cancel = task, runCancel
		replSeeds.mu.Unlock()
		go a.runReplSeed(runCtx, runCancel, client, view, receiver, input.Disks)
		writeJSON(response, http.StatusOK, map[string]any{"ok": true, "task": task})
	default:
		fail(http.StatusBadRequest, "That action is not known.", "")
	}
}

// replSeedSnapshot copies the task for an answer.
func replSeedSnapshot() *replSeedTask {
	replSeeds.mu.Lock()
	defer replSeeds.mu.Unlock()
	if replSeeds.task == nil {
		return nil
	}
	task := *replSeeds.task
	task.Disks = append([]replSeedResult(nil), replSeeds.task.Disks...)
	return &task
}

// replSeedSet changes the running task under the lock.
func replSeedSet(change func(t *replSeedTask)) {
	replSeeds.mu.Lock()
	if replSeeds.task != nil {
		change(replSeeds.task)
	}
	replSeeds.mu.Unlock()
}

// runReplSeed pauses the job (unless it already was), holds the targets on
// the receiver, takes in each restored copy, then releases, resumes and
// asks for a round, which compares and sends only what differs.
func (a *application) runReplSeed(ctx context.Context, cancel context.CancelFunc, client replAgentAPI, view replJobView, receiver *vmReceiver, disks []replSeedDisk) {
	defer a.endCriticalOperation()
	defer cancel()
	name := view.Spec.Name
	logf := func(format string, args ...any) { a.vmwareLog("Replication job "+name+": "+format, args...) }
	finish := func(state, message string) {
		replSeedSet(func(t *replSeedTask) {
			t.State, t.Error, t.Ended, t.Step = state, message, time.Now().UTC(), ""
		})
	}
	callCtx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 30*time.Second)
	}
	paused := view.Status.State == replStatePaused
	if !paused {
		c, cc := callCtx()
		err := client.Action(c, view.Spec.ID, "pause")
		cc()
		if err != nil {
			finish("failed", "the job could not be paused: "+err.Error())
			return
		}
		replSeedSet(func(t *replSeedTask) { t.Paused = true })
	}
	resume := func() {
		if paused {
			return
		}
		c, cc := callCtx()
		defer cc()
		if err := client.Action(c, view.Spec.ID, "resume"); err != nil {
			logf("could not resume the job after taking in the restored copies: %v", err)
			return
		}
		if err := client.Action(c, view.Spec.ID, "sync"); err != nil {
			logf("could not start a round after taking in the restored copies: %v", err)
		}
	}
	names := make([]string, 0, len(disks))
	for _, d := range disks {
		names = append(names, d.Target)
	}
	// A round that was just stopped may still close its session.
	var holdErr error
	for try := 0; try < 30; try++ {
		if holdErr = receiver.Hold(names, "taking in a restored copy"); holdErr == nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			continue
		}
		break
	}
	if holdErr != nil {
		resume()
		finish("failed", holdErr.Error())
		return
	}
	defer receiver.Release(names)
	folder := receiver.Folder()
	failed := ""
	for i, d := range disks {
		if ctx.Err() != nil {
			replSeedSet(func(t *replSeedTask) { t.Disks[i].State = "skipped" })
			continue
		}
		target, err := replSeedTargetPath(folder, d.Target)
		if err == nil {
			err = replSeedClearPartial(target)
		}
		if err == nil {
			replSeedSet(func(t *replSeedTask) {
				t.Disks[i].State, t.Disk, t.Done, t.Total = "running", d.Target, 0, d.Size
				t.Step = "Taking in the restored copy of " + d.Target
			})
			logf("taking in %s as the copy %s (%s).", d.From, d.Target, map[bool]string{true: "used as it is", false: "copied"}[d.InPlace])
			_, err = vmSeedAdopt(ctx, d.From, target, d.Size, d.InPlace, func(phase string, done, total int64) {
				replSeedSet(func(t *replSeedTask) {
					t.Done, t.Total = done, total
					if phase == "hash" {
						t.Step = "Reading " + d.Target + " to know what it holds"
					} else {
						t.Step = "Copying the restored copy into " + d.Target
					}
				})
			})
		}
		if err != nil {
			if failed == "" {
				failed = d.Target + ": " + err.Error()
			}
			logf("%s was not started from the restored copy: %v", d.Target, err)
			replSeedSet(func(t *replSeedTask) { t.Disks[i].State, t.Disks[i].Note = "failed", err.Error() })
			continue
		}
		logf("%s now starts from the restored copy; the next round sends only what differs.", d.Target)
		replSeedSet(func(t *replSeedTask) { t.Disks[i].State = "done" })
	}
	receiver.Release(names)
	resume()
	switch {
	case ctx.Err() != nil:
		finish("stopped", "stopped; disks not taken in yet are copied in full by the job")
	case failed != "":
		finish("failed", failed)
	default:
		finish("done", "")
	}
}
