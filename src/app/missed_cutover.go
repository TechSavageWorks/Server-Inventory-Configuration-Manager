package main

import (
	"errors"
	"strings"
	"time"
)

// A cutover whose time passed while the application was closed is never
// started late by itself (rule 408): people may be working on the old server
// again. Its time moves to CutoverMissed, copies carry on, and the row offers
// Cut over now and Clear the missed time. One that comes due while the
// application is open and can't start (a host that isn't read, a pause, a test
// VM) is held the same way after cutoverMissedAfter (rule 501); only waiting
// for a free place never holds it.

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
	return "The cutover scheduled for " + uiWhen(at) + " was not started: the application was closed, or the migration was paused or could not run at that time. Nothing was stopped."
}

// cutoverStoppedText is the same for a cutover that stopped by itself before
// the old server was shut down (rule 605).
func cutoverStoppedText(at time.Time, why string) string {
	if at.IsZero() || why == "" {
		return cutoverMissedText(at)
	}
	return "The cutover of " + uiWhen(at) + " stopped before the old server was shut down: " + strings.TrimSuffix(why, ".") + ". Copies carry on."
}

// mbKeepStoppedCutover keeps why the last cutover stopped when a copy round
// starts after it. Before, that round took the reason off the row, so a
// cutover refused at night looked as if nobody had asked for it. It runs at
// the round's start, because a round that is held or stopped says it too.
func mbKeepStoppedCutover(vm *mbVM) {
	if vm.CutoverFailed.IsZero() || vm.CutoverWhy == "" || vm.Down != nil || !vm.CutoverAt.IsZero() {
		return
	}
	vm.CutoverMissed, vm.CutoverFailed = vm.CutoverFailed, time.Time{}
}

// mbHoldMissedCutovers runs when the plans are loaded. A VM whose first copy
// has not finished is left to mbMissedCutovers, which cancels it with a note.
func mbHoldMissedCutovers(plans []*mbPlan, now time.Time) (held bool) {
	for _, plan := range plans {
		for _, vm := range plan.VMs {
			if vm.State == mbDone || !vm.Seeded && !mbOffline(vm) || !cutoverIsMissed(vm.CutoverAt, now) {
				continue
			}
			vm.CutoverMissed, vm.CutoverAt, vm.CutoverWhy, held = vm.CutoverAt, time.Time{}, "", true
		}
	}
	return held
}

// holdBlockedCutoversLocked holds the cutovers that something other than a full
// plan has kept from starting for cutoverMissedAfter. Before 3.6.76 one started
// whenever that ended, days later too: reading the old host in Discovery then
// shut a server down in working hours. Caller holds r.mu.
func (r *mbRunner) holdBlockedCutoversLocked(now time.Time) bool {
	held := false
	for _, plan := range r.plans {
		ready, asked := "", false
		for _, vm := range plan.VMs {
			if !vm.Seeded && !mbOffline(vm) || r.active[plan.ID+"|"+vm.ID].VM != nil || !cutoverIsMissed(vm.CutoverAt, now) {
				continue
			}
			if !asked && r.ready != nil {
				ready, asked = r.ready(plan), true
			}
			why := mbCutoverOverdue(plan, vm, now, ready)
			if why == "" {
				continue
			}
			vm.CutoverMissed, vm.CutoverAt, vm.CutoverWhy, held = vm.CutoverAt, time.Time{}, "", true
			r.log(plan.Name + ": " + vm.Name + ": " + why + " It does not start by itself any more: choose Cut over now.")
		}
	}
	return held
}

// holdDueLocked runs before a pause ends. A cutover whose time passed during
// the pause must not start because somebody resumed the copies: it is held
// like one that passed while the application was closed (rule 654). Caller
// holds r.mu.
func (r *mbRunner) holdDueLocked(plan *mbPlan, resumed func(*mbVM) bool) {
	now := r.now()
	for _, vm := range plan.VMs {
		if !plan.Paused && !vm.Paused || !resumed(vm) || vm.State == mbDone || vm.State == mbCutting || vm.CutoverAt.IsZero() || vm.CutoverAt.After(now) || r.active[plan.ID+"|"+vm.ID].VM != nil {
			continue
		}
		vm.CutoverMissed, vm.CutoverAt, vm.CutoverWhy = vm.CutoverAt, time.Time{}, ""
		r.logFor(vm.Name, "Its cutover's time passed while it was paused, so only the copies carry on. Choose Cut over now to start it.")
	}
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
// A held old database says that the cutover did start: its time is over, and
// Roll back is the way on (rule 561).
func sqlHoldMissed(d *sqlDB, now time.Time) bool {
	if d.SourceHeld != "" {
		d.CutoverMissed = time.Time{}
		if cutoverIsMissed(d.CutoverAt, now) {
			d.CutoverAt, d.CutoverPressed = time.Time{}, false
		}
		return false
	}
	if d.State == sqlDone || d.State == sqlRolledBack || d.Seeded.IsZero() && d.Method != sqlMethodBackup || !cutoverIsMissed(d.CutoverAt, now) {
		return false
	}
	d.CutoverMissed, d.CutoverAt, d.CutoverPressed = d.CutoverAt, time.Time{}, false
	return true
}
