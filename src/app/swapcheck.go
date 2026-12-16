package main

import (
	"errors"
	"strings"
	"time"
)

// The files swap checked before the old server is shut down (rule 292).
// Prepare (sfPrepare) used to run Switch-ToCopy.ps1 -Mode CheckFiles only
// after the cutover had stopped the old server's services and shut it down,
// so a missing Windows Recovery image, BitLocker, a full C: or a missing
// boot.sdi stopped the cutover with the old server already off. The same
// check now runs on the computer that holds the stage whenever readiness is
// read, as part of the cutover's readiness, at the start of Cut over (before
// any service stops) and again right before the shutdown step.

// sfCheck is the last swap check of this computer.
type sfCheck struct {
	At     time.Time `json:"at"`
	Job    string    `json:"job,omitempty"`
	Stage  string    `json:"stage,omitempty"`
	Blocks []string  `json:"blocks,omitempty"`
	Notes  []string  `json:"notes,omitempty"`
	// Fix is the one fix the app can do itself: "drivers" downloads the
	// VirtIO drivers Prepare needs and finds no disc for.
	Fix string `json:"fix,omitempty"`
	// Error is set when the check itself could not run.
	Error string `json:"error,omitempty"`
	// Basis fingerprints what the check rests on (this computer's recovery
	// image, drivers, boot settings, pending restart) so the cutover can
	// reuse it while nothing changed (rule 306, ahSwapReuse).
	Basis string `json:"basis,omitempty"`
	// Storage and WinRE: the boot disk controllers and what the recovery
	// image holds (rule 306, sfStorageCheck).
	Storage []sfBootStorage `json:"storage,omitempty"`
	WinRE   *sfWinRE        `json:"winre,omitempty"`
	// Rehearsed: the check also rehearsed every write Prepare makes
	// (rule 307); its unfixable writes are among Blocks.
	Rehearsed        bool    `json:"rehearsed,omitempty"`
	RehearsalSeconds float64 `json:"rehearsalSeconds,omitempty"`
}

// sfRehearsalPrefix starts every block the Prepare rehearsal reports.
const sfRehearsalPrefix = "Prepare could not write "

// sfRehearsalFrom turns the last swap check into the cutover's Prepare
// rehearsal (rule 307), or says why there is none for job.
func sfRehearsalFrom(c *sfCheck, job string) (lcPrepRehearsal, error) {
	switch {
	case c == nil || c.At.IsZero():
		return lcPrepRehearsal{}, errors.New("Prepare was not rehearsed yet")
	case c.Job != "" && job != "" && c.Job != job:
		return lcPrepRehearsal{}, errors.New("the last Prepare rehearsal was for another job")
	case c.Error != "":
		return lcPrepRehearsal{}, errors.New("the Prepare rehearsal could not run: " + c.Error)
	case !c.Rehearsed:
		return lcPrepRehearsal{}, errors.New("Prepare was not rehearsed yet")
	}
	r := lcPrepRehearsal{At: c.At, OK: true, Seconds: c.RehearsalSeconds, InjectsStorage: true}
	var bad []string
	for _, b := range c.Blocks {
		if strings.HasPrefix(b, sfRehearsalPrefix) {
			bad = append(bad, b)
		}
	}
	if len(bad) > 0 {
		r.OK = false
		r.Detail = strings.Join(bad, " ")
	}
	return r, nil
}

// sfCheckFresh is how long a passed check counts; sfCheckEvery is how often
// readiness reads start a new one in the background.
const (
	sfCheckFresh = 45 * time.Minute
	sfCheckEvery = 15 * time.Minute
)

// sfCheckFrom turns CheckFiles' facts into the record. driversReady says the
// VirtIO drivers Prepare would download are already here.
func sfCheckFrom(facts *bhFacts, err error, job, stage string, driversReady bool, now time.Time) sfCheck {
	c := sfCheck{At: now.UTC(), Job: job, Stage: stage}
	if facts == nil {
		if err == nil {
			err = errors.New("the check wrote no result")
		}
		c.Error = err.Error()
		return c
	}
	c.Rehearsed, c.RehearsalSeconds = facts.Rehearsed, facts.RehearsalSeconds
	c.Blocks = append(c.Blocks, facts.Blocks...)
	c.Notes = append(c.Notes, facts.Notes...)
	c.Storage = append([]sfBootStorage(nil), facts.BootStorage...)
	if facts.BootStorage != nil && c.Storage == nil {
		c.Storage = []sfBootStorage{}
	}
	if facts.WinRE != nil {
		w := *facts.WinRE
		c.WinRE = &w
	}
	if bhWantsVirtIODownload(facts) && !driversReady {
		name := "a KVM platform"
		if facts.GuestDrivers != nil && facts.GuestDrivers.PlatformName != "" {
			name = facts.GuestDrivers.PlatformName
		}
		c.Blocks = append(c.Blocks, "This computer runs on "+name+" and the moved server needs its VirtIO drivers, which are not here yet.")
		c.Fix = "drivers"
	}
	if err != nil && len(c.Blocks) == 0 {
		c.Error = err.Error()
	}
	return c
}

// sfCheckProblem is why the check does not let the old server be stopped
// or shut down now, or "".
func sfCheckProblem(c *sfCheck, job string, now time.Time) string {
	switch {
	case c == nil || c.At.IsZero():
		return "This computer was not checked for the Windows swap yet."
	case c.Job != "" && job != "" && c.Job != job:
		return "The last Windows swap check was for another job."
	case c.Error != "":
		return "The Windows swap check could not run: " + strings.TrimSuffix(c.Error, ".") + "."
	case len(c.Blocks) > 0:
		return strings.Join(c.Blocks, " ")
	case now.Sub(c.At) > sfCheckFresh || c.At.After(now.Add(time.Minute)):
		return "The Windows swap check is out of date."
	}
	return ""
}

// sfCheckGateError is the error the cutover stops with before anything on
// either server changed.
func sfCheckGateError(c *sfCheck, why string, beforeShutdown bool) error {
	if why == "" {
		why = "the Windows swap check did not pass"
	}
	fix := " Fix this on this computer, then choose Cut over again."
	if c != nil && c.Fix == "drivers" {
		fix = " Choose Download the drivers in the job's readiness (or attach the platform's guest tools disc), then choose Cut over again."
	}
	if beforeShutdown {
		return errors.New("The old server was not shut down, because Windows here could not take it over at the restart: " + strings.TrimSuffix(why, ".") + "." + fix + " Its services are stopped; Roll back starts them again.")
	}
	return errors.New("Nothing was stopped or changed, because Windows here could not take the old server over at the restart: " + strings.TrimSuffix(why, ".") + "." + fix)
}

// rdySwapCheck is readiness' Windows swap check for a files-method plan; ok
// is false when the job does not swap files in.
func rdySwapCheck(in rdyInput, now time.Time) (rdyCheck, bool) {
	if !vsFilesSystem(in.Plan) {
		return rdyCheck{}, false
	}
	c := rdyCheck{ID: "swap", Title: "Windows swap at the restart", Required: true, Source: "This computer's Windows swap check"}
	if in.SwapRemote {
		c.Source = "The paired target's Windows swap check"
	}
	if !in.SwapSupported {
		c.Status, c.Detail = rdyNA, "The target's version checks this only when the cutover prepares the swap. Update it to check before the old server is shut down."
		return c, true
	}
	s := in.SwapCheck
	if s == nil || s.At.IsZero() || in.Plan != nil && s.Job != "" && in.Plan.Job != "" && s.Job != in.Plan.Job {
		c.Status, c.Detail, c.Fix, c.Action = rdyUnknown, "Not checked yet. The check runs by itself in a minute.", "Check again.", "swapcheck"
		return c, true
	}
	c.ObservedAt, c.ExpiresAt = s.At, s.At.Add(sfCheckFresh)
	switch why := sfCheckProblem(s, s.Job, now); {
	case s.Error != "":
		c.Status, c.Detail, c.Fix, c.Action = rdyUnknown, why, "Check again.", "swapcheck"
	case len(s.Blocks) > 0:
		c.Status, c.Detail = rdyFail, why
		if s.Fix == "drivers" {
			c.Fix, c.Action = "Download the drivers (about 700 MB), or attach the platform's guest tools disc and check again.", "swapdrivers"
		} else {
			c.Fix, c.Action = "Fix this on the target, then check again.", "swapcheck"
		}
	case why != "":
		c.Status, c.Detail, c.Fix, c.Action = rdyStale, "Checked "+replAge(now.Sub(s.At))+" ago. "+why, "Check again.", "swapcheck"
	default:
		c.Status = rdyPass
		c.Detail = "Windows Recovery, boot settings, space on the Windows drive, BitLocker and drivers allow the swap."
		if len(s.Notes) > 0 {
			c.Detail += " " + strings.Join(s.Notes, " ")
		}
	}
	return c, true
}
