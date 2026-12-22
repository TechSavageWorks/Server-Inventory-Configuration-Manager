package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A live server move's cutover at a set time (rule 386). The time is kept on
// the computer that holds the job's drive plan (its Target Service, or this
// window), because only that computer can cut the server over whole. The old
// server's agent never learns of it: an agent with a time of its own would
// stop the services alone (rule 382).

const (
	// lcActSchedule and lcActUnschedule are actions of the target/livecut
	// request. A target from before 3.6.51 answers "Unknown action.", so it
	// never cuts over now by mistake.
	lcActSchedule   = "schedule"
	lcActUnschedule = "unschedule"
	// lcTimeCapability is announced by a target that keeps a time.
	lcTimeCapability = "live-cutover-time"
	// lcTimeNone answers a cancel when no time is kept.
	lcTimeNone = "no cutover is scheduled"
	// lcTimeGrace is how late a scheduled cutover may still start: the
	// target was off or its old server did not answer at the time. After
	// that it is not started by itself, as people may be working again.
	lcTimeGrace = 15 * time.Minute
)

// lcTimed is the scheduled cutover of the drive plan on this computer.
type lcTimed struct {
	Agent string    `json:"agent"`
	Job   string    `json:"job"`
	At    time.Time `json:"at"`
	Set   time.Time `json:"set"`
	// Verify is the final copy's verification choice (rule 294).
	Verify string `json:"finalVerify,omitempty"`
	// Problem says why it was not started. Missed is when it was given up;
	// the record then only tells the page what happened.
	Problem string    `json:"problem,omitempty"`
	Missed  time.Time `json:"missed,omitempty"`
}

// Waiting says whether the cutover is still to come.
func (t *lcTimed) Waiting() bool { return t != nil && !t.At.IsZero() && t.Missed.IsZero() }

// For says whether the record is this job's.
func (t *lcTimed) For(agent, job string) bool {
	return t != nil && t.Agent == agent && t.Job == job
}

func lcTimeFile(root string) string {
	return filepath.Join(root, "Replication", "live-cutover-time.json")
}

func lcTimeLoad(path string) (*lcTimed, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var t lcTimed
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, err
	}
	if t.Job == "" || t.At.IsZero() {
		return nil, nil
	}
	return &t, nil
}

func lcTimeSave(path string, t *lcTimed) error {
	if t == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return replWriteFileAtomic(path, raw)
}

// lcTimeNew checks a new time.
func lcTimeNew(plan *vsPlan, agent, job string, at, now time.Time, verify string) (*lcTimed, error) {
	if plan == nil {
		return nil, errors.New("the drives of this job are not copied to this computer")
	}
	if !plan.Shutdown {
		return nil, errors.New("a cutover at a set time needs Shut down source server turned on in the Cut over window, because nobody may be there to shut the old server down")
	}
	if at.IsZero() {
		return nil, errors.New("choose the date and time to cut over")
	}
	if at.Before(now.Add(-time.Minute)) {
		return nil, errors.New("choose a cutover time in the future")
	}
	return &lcTimed{Agent: agent, Job: job, At: at.UTC(), Set: now.UTC(), Verify: verify}, nil
}

// lcTimeWhyNot says why a scheduled cutover must not start on what the old
// server's agent and the drive plan say now. later is true when it may pass
// by itself within the grace.
func lcTimeWhyNot(t *lcTimed, plan *vsPlan, job replJobView, now time.Time) (why string, later bool) {
	st := job.Status
	switch {
	case st.State == replStateCutDone:
		return "the server has been cut over already", false
	case st.State == replStateCutover:
		return "a cutover of the server runs already", false
	case st.State == replStatePaused:
		return "replication of the server is paused", false
	case !job.Spec.FilesOnly && st.InitialCopyAt.IsZero() && st.RecoveryPoint.IsZero():
		return "the first copy of the server has not finished", false
	case st.RecoveryPoint.After(now.Add(time.Minute)):
		return "the time of the last copy is in the future; check the clocks of both servers", false
	case st.Failures > 0 && st.LastEnd.After(t.Set):
		// Rule 260: approved for a copy that is no longer current.
		return "the latest round failed after the time was set (" + strings.TrimSuffix(st.LastError, ".") + ")", false
	}
	if plan == nil {
		return "the drives are no longer copied to this computer for this job", false
	}
	for _, p := range plan.Pairs {
		if p.Dest != "" && p.LastOK.IsZero() {
			return "drive " + p.Letter + ": has not been copied yet", true
		}
	}
	return "", false
}
