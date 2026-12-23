package main

import (
	"errors"
	"time"
)

// A cutover whose time passed while the application was closed is never
// started late by itself (rule 408): people may be working on the old server
// again. Its time moves to CutoverMissed, copies carry on, and the row offers
// Cut over now and Clear the missed time. One that comes due while the
// application is open starts as before, also when a sign-in or a free place
// makes it wait.

// cutoverMissedAfter is how late a scheduled cutover may still start after
// the application was closed, as for live server moves.
const cutoverMissedAfter = lcTimeGrace

// cutoverIsMissed says whether a cutover set for at is too late to start by
// itself now.
func cutoverIsMissed(at, now time.Time) bool {
	return !at.IsZero() && now.Sub(at) > cutoverMissedAfter
}

// cutoverMissedText is what the rows say about a missed cutover, or "".
func cutoverMissedText(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return "The cutover scheduled for " + uiWhen(at) + " was not started: the application was closed or it was paused at that time. Nothing was stopped."
}

// mbHoldMissedCutovers runs when the plans are loaded. A VM whose first copy
// has not finished is left to mbMissedCutovers, which cancels it with a note.
func mbHoldMissedCutovers(plans []*mbPlan, now time.Time) (held bool) {
	for _, plan := range plans {
		for _, vm := range plan.VMs {
			if vm.State == mbDone || !vm.Seeded && !mbOffline(vm) || !cutoverIsMissed(vm.CutoverAt, now) {
				continue
			}
			vm.CutoverMissed, vm.CutoverAt, held = vm.CutoverAt, time.Time{}, true
		}
	}
	return held
}

// startMissedLocked schedules a missed cutover for now, from the recovery
// point chosen for it. Caller holds r.mu.
func (r *mbRunner) startMissedLocked(vm *mbVM) error {
	if !vm.CutoverPoint.IsZero() {
		if _, ok := mbPointKnown(vm, vm.CutoverPoint); !ok {
			return errors.New("the recovery point of " + uiWhen(vm.CutoverPoint) + " chosen for this cutover is no longer kept; use Cut over and choose another")
		}
	}
	vm.CutoverAt, vm.CutoverMissed = r.now().UTC(), time.Time{}
	return nil
}

// sqlHoldMissed holds a database's cutover that is too late to start by
// itself. One without a first copy is left to dueLocked, which cancels it.
func sqlHoldMissed(d *sqlDB, now time.Time) bool {
	if d.State == sqlDone || d.State == sqlRolledBack || d.Seeded.IsZero() && d.Method != sqlMethodBackup || !cutoverIsMissed(d.CutoverAt, now) {
		return false
	}
	d.CutoverMissed, d.CutoverAt, d.CutoverPressed = d.CutoverAt, time.Time{}, false
	return true
}
