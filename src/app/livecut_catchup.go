package main

import (
	"errors"
	"fmt"
	"time"
)

// What a live cutover still has to send or compare is done while the old
// server works, never during the downtime (rule 396).

const (
	// lcCatchUpAge is how old the last disk round may be before a cutover
	// sends another one first; readiness calls an older one outstanding.
	lcCatchUpAge = 15 * time.Minute
	// lcCatchUpIdle is how long that round may send nothing, lcCatchUpStart
	// how long the agent may take to start it, lcCatchUpMax how long it may
	// run. After the first two the cutover goes on as before.
	lcCatchUpIdle  = 10 * time.Minute
	lcCatchUpStart = 3 * time.Minute
	lcCatchUpMax   = 48 * time.Hour
)

// lcCatchUp talks to the old server's agent about one job.
type lcCatchUp struct {
	Status func() (replJobView, error)
	Act    func(action string) error
	Say    func(detail string)
	Sleep  func()
	Now    func() time.Time
}

// Resume resumes a paused job: a paused job sends no round and lets no drive
// copy start. It says whether it did.
func (c lcCatchUp) Resume() (bool, error) {
	j, err := c.Status()
	if err != nil || j.Status.State != replStatePaused {
		return false, nil // what follows says why
	}
	c.Say("The job is paused. It is resumed, so that what changed since is sent while the old server still works. Nothing is stopped yet.")
	if err := c.Act("resume"); err != nil {
		return false, fmt.Errorf("the paused job could not be resumed (%v). Nothing was stopped. Resume it, then Cut over again", err)
	}
	return true, nil
}

// lcOldDrives are the drives copied as files whose last pass is older than
// lcCatchUpAge, as after a long pause (rule 406). Those in skip were compared
// just now, and one that never finished a pass has its own checks.
func lcOldDrives(plan *vsPlan, skip []string, now time.Time) []string {
	if plan == nil || plan.Native != nil {
		return nil
	}
	var out []string
	for _, p := range plan.Pairs {
		if p.Dest != "" && !p.LastPass.IsZero() && now.Sub(p.LastPass) >= lcCatchUpAge && !containsFold(skip, p.Letter) {
			out = append(out, p.Letter)
		}
	}
	return out
}

// Round sends one disk round first when the last one is older than
// lcCatchUpAge or was stopped in the middle, and waits for it.
func (c lcCatchUp) Round() error {
	start := c.Now()
	var asked, lost time.Time
	var before time.Time
	for ; ; c.Sleep() {
		now := c.Now()
		if now.Sub(start) >= lcCatchUpMax {
			return errors.New("the copy round before the cutover did not finish within 48 hours. Nothing was stopped")
		}
		j, err := c.Status()
		if err != nil {
			if lost.IsZero() {
				lost = now
			}
			if now.Sub(lost) >= lcCatchUpStart {
				return fmt.Errorf("the old server's agent stopped answering before anything was stopped (%v). Check that the old server is on, then Cut over again", err)
			}
			continue
		}
		lost = time.Time{}
		s := j.Status
		switch {
		case len(j.Spec.Disks) == 0:
			return nil // the target copies every drive as files
		case s.State == replStateSyncing:
			if s.Phase != "finishing" && s.Phase != "verifying" && time.Duration(j.IdleSeconds)*time.Second >= lcCatchUpIdle {
				return nil
			}
			c.Say("A copy round sends what changed while the old server still works. Nothing is stopped yet.")
		case !asked.IsZero() && !s.LastEnd.Equal(before):
			if s.LastError != "" {
				return fmt.Errorf("the copy round before the cutover failed (%s). Nothing was stopped. Fix it, then Cut over again", s.LastError)
			}
			return nil
		case !asked.IsZero():
			if now.Sub(asked) >= lcCatchUpStart {
				return nil // no round may start now; the final one sends it
			}
		case s.State == replStateCutover || s.State == replStateCutDone || now.Sub(s.RecoveryPoint) < lcCatchUpAge && !rdyPartRound(j):
			return nil
		default:
			before = s.LastEnd
			if err := c.Act("sync"); err != nil {
				return nil // the request right after this says why
			}
			asked = now
			why := "The last copy round is older than " + vsSpanText(lcCatchUpAge)
			if rdyPartRound(j) {
				why = "The last copy round was stopped in the middle"
			}
			c.Say(why + ", so one runs first while the old server still works. Nothing is stopped yet.")
		}
	}
}

// Prove sends one round whose copy is read back whole while the old server
// works, so that the final round reads back only what it writes itself (rule
// 400). An agent or a job that cannot is left as it was: then the final round
// reads the whole copy back.
func (c lcCatchUp) Prove() error {
	const text = "The disk copy is read back and checked while the old server still works. Nothing is stopped yet."
	var problem string
	start := c.Now()
	for try := 0; try < 2; try++ {
		var before time.Time
		asked := time.Time{}
		for ; ; c.Sleep() {
			now := c.Now()
			if now.Sub(start) >= lcCatchUpMax {
				return errors.New("reading the copy back before the cutover did not finish within 48 hours. Nothing was stopped")
			}
			j, err := c.Status()
			if err != nil {
				if !asked.IsZero() && now.Sub(asked) < lcCatchUpStart {
					continue
				}
				return nil // Round says why when it lasts
			}
			s := j.Status
			if len(j.Spec.Disks) == 0 || s.State == replStateCutover || s.State == replStateCutDone {
				return nil
			}
			if s.State == replStateSyncing {
				if s.Phase != "finishing" && s.Phase != "verifying" && time.Duration(j.IdleSeconds)*time.Second >= lcCatchUpIdle {
					return nil
				}
				asked = lcLater(asked, now)
				c.Say(text)
				continue
			}
			if asked.IsZero() {
				before = s.LastEnd
				if err := c.Act("verify-ahead"); err != nil {
					return nil
				}
				asked = now
				c.Say(text)
				continue
			}
			if s.LastEnd.Equal(before) {
				if now.Sub(asked) >= lcCatchUpStart {
					return nil
				}
				continue
			}
			if s.LastError == "" {
				return nil
			}
			problem = s.LastError
			break
		}
	}
	return fmt.Errorf("the copy could not be checked before the cutover (%s). Nothing was stopped. Fix it, then Cut over again", problem)
}

// lcLater is now once a request was made, and zero before.
func lcLater(asked, now time.Time) time.Time {
	if asked.IsZero() {
		return asked
	}
	return now
}

// lcCompareChoice settles which drives a cutover compares whole before
// anything stops, and the verification that remains for the final copy. auto
// says that the person left the choice alone: then only the drives whose
// final copy would otherwise compare every file, listed in need. The read
// after the restart that the window showed stays part of it (rule 429).
func lcCompareChoice(mode string, auto bool, all, need []string) (compare []string, final string) {
	if !auto {
		if vsVerifyMode(mode) == vsVerifyBefore {
			return all, vsVerifyBefore
		}
		return nil, vsVerifyMode(mode)
	}
	if vsVerifyMode(mode) == vsVerifyBefore && len(need) > 0 && len(need) == len(all) {
		return need, vsVerifyBefore
	}
	return need, vsVerifyAfter
}
