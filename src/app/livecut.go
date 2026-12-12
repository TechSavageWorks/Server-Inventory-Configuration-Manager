package main

import (
	"errors"
	"strings"
	"sync"
	"time"
)

// A live target move (rule 195, rule 197) is one replication job: the old
// server's system disk replicates into this computer's receiver as a copy it
// can start from, and its other drives are copied into volumes of this
// computer (volsync). The job's one Cut over runs every remaining step in
// order: the job's own cutover (its services stopped and a verified final
// round), the last copy of every other drive, shutting the old server down,
// preparing this computer to start from the copy (drivers, IP settings,
// drive letters) and, when chosen, the restart. Each step is skipped when it
// is already done, so Cut over again after a failure carries on where it
// stopped.

// lcStep is one step of the cutover as the page shows it.
type lcStep struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	State  string `json:"state"` // pending, running, done, failed, skipped
	Detail string `json:"detail,omitempty"`
}

// lcView is the state of the job's cutover.
type lcView struct {
	Agent    string    `json:"agent"`
	Job      string    `json:"job"`
	Running  bool      `json:"running"`
	Done     bool      `json:"done"`
	Error    string    `json:"error,omitempty"`
	Steps    []lcStep  `json:"steps"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
}

// lcOps is what the cutover does; livecut_windows.go implements it and the
// tests replace it.
type lcOps interface {
	// JobCutDone reports whether the job is cut over; failed is the job's
	// message when a cutover ran and rolled back.
	JobCutDone() (done bool, err error)
	// Cutover asks the job to cut over and waits for it to finish.
	Cutover() error
	// DrivesDone reports whether every other drive had its last copy.
	DrivesDone() bool
	// FinalPass copies every other drive a last time.
	FinalPass() error
	// Shutdown asks the old server to shut down.
	Shutdown() error
	// Prepared reports whether this computer already starts from the copy.
	Prepared() bool
	// Prepare prepares this computer to start from the copy and waits.
	Prepare() error
	// Restart restarts this computer into the copy.
	Restart() error
}

// lcDNSOps changes the job's DNS records (rule 223); a failure or a list
// waiting for approval never stops the cutover.
type lcDNSOps interface {
	DNS() (state, detail string)
}

// lcSteps lists the steps for a plan.
func lcSteps(plan *vsPlan) []lcStep {
	files := vsFilesSystem(plan)
	first := "Stop the old server's services and copy the system disk a last time"
	if files {
		first = "Stop the old server's services and end its replication"
	}
	steps := []lcStep{{ID: "cutover", Title: first}}
	if drives := vsDriveNames(plan); drives != "" {
		title := "Copy " + drives + " a last time"
		if files {
			title += " and verify shares, ownership, access and auditing"
		}
		steps = append(steps, lcStep{ID: "drives", Title: title})
	}
	if plan != nil && plan.Shutdown {
		steps = append(steps, lcStep{ID: "shutdown", Title: "Shut the old server down"})
	}
	dns := lcStep{ID: "dns", Title: "Point the server's DNS records at its new address"}
	if files {
		steps = append(steps, lcStep{ID: "prepare", Title: "Prepare the old server's Windows to start here (drivers, IP settings, drive letters) and the swap at the restart"})
		if plan.DNS {
			steps = append(steps, dns)
		}
		steps = append(steps, lcStep{ID: "restart", Title: "Restart: Windows Recovery swaps the files in, then the moved server starts"})
		return steps
	}
	steps = append(steps, lcStep{ID: "prepare", Title: "Prepare this computer to start as the old server (drivers, IP settings, drive letters)"})
	if plan != nil && plan.DNS {
		steps = append(steps, dns)
	}
	if plan != nil && plan.Restart {
		steps = append(steps, lcStep{ID: "restart", Title: "Restart this computer into it"})
	}
	return steps
}

// vsDriveNames lists the drives that get a volume of this computer, "D:, E:".
func vsDriveNames(plan *vsPlan) string {
	if plan == nil {
		return ""
	}
	var names []string
	for _, p := range plan.Pairs {
		if p.Dest != "" {
			names = append(names, strings.ToUpper(p.Letter)+":")
		}
	}
	return strings.Join(names, ", ")
}

// lcRunner holds the one cutover that runs at a time.
type lcRunner struct {
	mu   sync.Mutex
	view *lcView
}

func (r *lcRunner) View() *lcView {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view == nil {
		return nil
	}
	v := *r.view
	v.Steps = append([]lcStep(nil), r.view.Steps...)
	return &v
}

// Begin starts a cutover's record; it refuses while one runs.
func (r *lcRunner) Begin(agent, job string, plan *vsPlan, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil && r.view.Running {
		return errors.New("the cutover is running now")
	}
	r.view = &lcView{Agent: agent, Job: job, Running: true, Steps: lcSteps(plan), Started: now}
	return nil
}

// BeginFailover starts a failover's record (rule 215): the old server
// stopped answering, so there is no cutover round and no last drive copy;
// this computer starts from the copy as it is.
func (r *lcRunner) BeginFailover(agent, job string, restart bool, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view != nil && r.view.Running {
		return errors.New("the cutover is running now")
	}
	steps := []lcStep{{ID: "prepare", Title: "Prepare this computer to start as the old server from its last copy (drivers, IP settings, drive letters)"}}
	if restart {
		steps = append(steps, lcStep{ID: "restart", Title: "Restart this computer into it"})
	}
	r.view = &lcView{Agent: agent, Job: job, Running: true, Steps: steps, Started: now}
	return nil
}

func (r *lcRunner) set(id, state, detail string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.view.Steps {
		if r.view.Steps[i].ID == id {
			r.view.Steps[i].State, r.view.Steps[i].Detail = state, detail
		}
	}
}

// Run runs the steps Begin listed, in order, and stops at the first failure.
func (r *lcRunner) Run(ops lcOps, log func(string), now func() time.Time) {
	steps := r.View().Steps
	finish := func(err error) {
		r.mu.Lock()
		r.view.Running, r.view.Finished = false, now()
		if err != nil {
			r.view.Error = err.Error()
		} else {
			r.view.Done = true
		}
		r.mu.Unlock()
	}
	for _, step := range steps {
		var skip bool
		var run func() error
		switch step.ID {
		case "cutover":
			done, err := ops.JobCutDone()
			if err != nil {
				r.set(step.ID, "failed", err.Error())
				finish(err)
				return
			}
			skip, run = done, ops.Cutover
		case "drives":
			skip, run = ops.DrivesDone(), ops.FinalPass
		case "shutdown":
			run = ops.Shutdown
		case "prepare":
			skip, run = ops.Prepared(), ops.Prepare
		case "restart":
			run = ops.Restart
		case "dns":
			d, ok := ops.(lcDNSOps)
			if !ok {
				r.set(step.ID, "skipped", "")
				continue
			}
			r.set(step.ID, "running", "")
			log(step.Title + ".")
			state, detail := d.DNS()
			if state == cxWaiting || state == cxFailed {
				log(step.Title + ": " + detail)
			}
			shown := map[string]string{cxDone: "done", cxFailed: "failed"}[state]
			if shown == "" {
				// Off, or waiting for approval in the job's DNS panel.
				shown = "skipped"
			}
			r.set(step.ID, shown, detail)
			continue
		}
		if skip {
			r.set(step.ID, "done", "Already done.")
			continue
		}
		r.set(step.ID, "running", "")
		log(step.Title + ".")
		if err := run(); err != nil {
			r.set(step.ID, "failed", err.Error())
			log(step.Title + " failed: " + err.Error())
			finish(err)
			return
		}
		r.set(step.ID, "done", "")
	}
	log("The cutover finished.")
	finish(nil)
}
