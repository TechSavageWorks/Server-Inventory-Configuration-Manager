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
	// Started: it did start at its time, and ended before it was finished.
	Started bool `json:"started,omitempty"`
}

// MissedText says what became of a time that passed without a finished
// cutover, or "".
func (t *lcTimed) MissedText() string {
	if t == nil || t.Missed.IsZero() {
		return ""
	}
	what := " was not started: "
	if t.Started {
		what = " started and then stopped: "
	}
	return "The cutover scheduled for " + uiWhen(t.At) + what + strings.TrimSuffix(t.Problem, ".") + "."
}

// lcTimeEnded is the record to keep when a cutover that its time started has
// ended without finishing, so that the job says so when the application is
// opened later. It is nil for a finished one, and for one that a person
// started before the time.
func lcTimeEnded(t *lcTimed, v *lcView, started, now time.Time) *lcTimed {
	if t == nil || started.Before(t.At) || v == nil || v.Running || v.Done || !v.RolledBack.IsZero() || !t.For(v.Agent, v.Job) {
		return nil
	}
	if v.Error == "" && v.Paused == nil {
		return nil
	}
	out := *t
	out.Started, out.Missed, out.Problem = true, now.UTC(), firstNonEmpty(v.Error, "it waits for your answer")
	return &out
}

// lcMissedAlert is the open alert of a cutover that was not started at its
// time, or stopped (rule 410). It comes from the target's record, so it is
// there once, also when this application was closed at the time, until the
// missed time is cleared or the job is cut over.
func lcMissedAlert(t *lcTimed, job replJobView) (replAlert, bool) {
	text := t.MissedText()
	if text == "" || job.Status.State == replStateCutDone {
		return replAlert{}, false
	}
	return replAlert{Time: t.Missed, Job: job.Spec.ID, JobName: job.Spec.Name, Level: "warning", Kind: "missed", Text: text}, true
}

const (
	// lcTimeTellFor is how old a missed cutover may be when its alert is
	// sent: the application that sends it may have been closed all night.
	lcTimeTellFor = 72 * time.Hour
	// lcTimeToldFor is how long an alert that was sent is remembered.
	lcTimeToldFor = 30 * 24 * time.Hour
)

// lcTimeTellOnce says whether the alert named by key is still to be sent and
// writes down that it is, so that a restart does not send it again.
func lcTimeTellOnce(path, key string, now time.Time) (bool, error) {
	told := map[string]time.Time{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &told)
	}
	if _, ok := told[key]; ok {
		return false, nil
	}
	for k, at := range told {
		if now.Sub(at) > lcTimeToldFor {
			delete(told, k)
		}
	}
	if told == nil {
		told = map[string]time.Time{}
	}
	told[key] = now.UTC()
	raw, err := json.Marshal(told)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = replWriteFileAtomic(path, raw)
	}
	return true, err
}

// Waiting says whether the cutover is still to come.
func (t *lcTimed) Waiting() bool { return t != nil && !t.At.IsZero() && t.Missed.IsZero() }

// Shown is the record as the job's row shows it. A target that is off, or runs
// as the moved server, cannot say that its time is gone, so the console still
// holds its last answer: a time that waits is not shown for a job that is cut
// over or cutting over, nor once it is too late to start.
func (t *lcTimed) Shown(state string, now time.Time) *lcTimed {
	if t.Waiting() && (state == replStateCutDone || state == replStateCutover || now.Sub(t.At) > lcTimeGrace+time.Minute) {
		return nil
	}
	return t
}

// Ran says whether the cutover this time was set for has begun already, also
// when its record could not be removed then: it never starts a second one.
func (t *lcTimed) Ran(v *lcView) bool {
	return t.Waiting() && v != nil && t.For(v.Agent, v.Job) && v.Started.After(t.Set)
}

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
// by itself within the grace. A paused job is no reason: the cutover resumes
// it and sends what is missing before anything stops (rules 396 and 399).
func lcTimeWhyNot(t *lcTimed, plan *vsPlan, job replJobView, now time.Time) (why string, later bool) {
	st := job.Status
	switch {
	case st.State == replStateCutDone:
		return "the server has been cut over already", false
	case st.State == replStateCutover:
		return "a cutover of the server runs already", false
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
