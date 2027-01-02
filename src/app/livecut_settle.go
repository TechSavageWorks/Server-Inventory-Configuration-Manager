package main

import (
	"strings"
	"time"
)

// A rollback the target was never told of (rule 377). Older versions, or a
// target that did not answer at that moment, leave its record of the cutover
// as finished although the old server runs again. Such a record must neither
// refuse what is right now nor let a later cutover skip a step. It is only
// taken as rolled back when the old server's own job proves it.

// tookOver says whether the cutover finished here and was not rolled back.
func (v *lcView) tookOver() bool {
	return v != nil && v.Done && v.RolledBack.IsZero()
}

// lcLastCopiesOver says that drives of the plan still count as finished for
// good because of cutover v, although v ended without taking over or was
// rolled back (or has to be settled now). A last copy made later, by a person,
// is left alone.
func lcLastCopiesOver(plan *vsPlan, v *lcView) bool {
	if plan == nil || v == nil || v.Job != plan.Job || v.Running || v.Paused != nil {
		return false
	}
	end := v.Finished
	if v.RolledBack.After(end) {
		end = v.RolledBack
	}
	for _, p := range plan.Pairs {
		if p.Dest != "" && p.State != "running" && (p.FinalOK || p.LastFinal) && !p.LastPass.After(end) {
			return true
		}
	}
	return false
}

// lcPrepStale says whether a preparation of this computer is older than the
// last copy of a drive it was made after: Prepare runs only once every drive
// had its last copy, so it belongs to an earlier cutover.
func lcPrepStale(plan *vsPlan, preparedAt time.Time) bool {
	if plan == nil || preparedAt.IsZero() {
		return false
	}
	for _, p := range plan.Pairs {
		if p.Dest != "" && p.FinalAt.After(preparedAt) {
			return true
		}
	}
	return false
}

// lcReplicates says whether a job in this state copies rounds.
func lcReplicates(state string) bool {
	return state == replStateIdle || state == replStateSyncing || state == replStateError
}

// lcUnrecordedRollback says why the old server's answer does not prove that
// the cutover v recorded here was rolled back, or "" when it does. src is
// what its agent answers, st its job, here this computer's own name. Times
// are compared only within the old server's own clock.
func lcUnrecordedRollback(v *lcView, src lmState, st replJobStatus, here string) string {
	switch {
	case !src.Answering || src.Error != "":
		return "The old server does not answer, so it cannot confirm that it was rolled back."
	case src.Moved || src.OtherMove || src.RunsFromCopy || src.Computer == "" || here == "" || !lmNewAgent(src.Version):
		return "It cannot be confirmed that the computer answering is the old server and not the moved one."
	case strings.EqualFold(acShort(src.Computer), acShort(here)):
		return "This computer has the old server's name, so it may be the moved server."
	case v != nil && v.calledOff(v.Job):
		// A failover never told the old server of a cutover, so its job has
		// no such time to compare with (rule 710).
		if st.State == "" || st.State == replStateCutover || st.State == replStateCutDone {
			return "The old server's job is cut over or not known."
		}
		return ""
	case !lcReplicates(st.State):
		return "The old server's job does not replicate."
	case st.CutoverAt.IsZero() || st.RecoveryPoint.IsZero() || !st.RecoveryPoint.After(st.CutoverAt):
		return "The old server has not finished a round since that cutover."
	}
	if v == nil {
		return ""
	}
	exact := false
	for _, s := range v.Steps {
		for _, m := range s.Marks {
			if m.CutoverAt.IsZero() {
				continue
			}
			exact = true
			if st.CutoverAt.Before(m.CutoverAt) {
				return "The old server's job does not know this cutover."
			}
		}
	}
	// Without the old server's own time in the record, the two clocks may
	// differ a little.
	if !exact && st.CutoverAt.Before(v.Started.Add(-10*time.Minute)) {
		return "The old server's job does not know this cutover."
	}
	return ""
}

// lcOtherCutover says whether the old server is stopped by another cutover
// than the one v recorded, so nothing v finished counts for it.
func lcOtherCutover(v *lcView, cutAt time.Time) bool {
	if v == nil || cutAt.IsZero() {
		return false
	}
	for _, s := range v.Steps {
		for _, m := range s.Marks {
			if !m.CutoverAt.IsZero() && !m.CutoverAt.Equal(cutAt) {
				return true
			}
		}
	}
	return false
}
