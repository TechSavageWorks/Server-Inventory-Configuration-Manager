package main

import (
	"errors"
	"strings"
	"syscall"
	"time"
)

// A drive whose copy failed is copied again by itself (rule 377). Quick
// copies follow only a drive that is done, and Full check every can be a day
// or off, so a short network cut left a drive stopped until a person pressed
// Sync now (lab, 2026-12-22).

// vsRefusedWait is for an account the old server refused: more tries could
// lock it out.
const vsRefusedWait = time.Hour

// vsReconnectWaits are the waits after each failed connection in a row; the
// last one repeats.
var vsReconnectWaits = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}

// vsNoAnswer says whether an error means that the old server could not be
// reached, as opposed to an answer that refused.
func vsNoAnswer(err error) bool {
	var code syscall.Errno
	if !errors.As(err, &code) {
		return false
	}
	switch code {
	case 51, 53, 54, 55, 58, 59, 64, 67, 121, 1203, 1222, 1225, 1231, 1232, 1233, 1234, 1236, 1256, 1722, 1726:
		return true
	}
	return false
}

// vsRefused says whether the old server answered and did not accept the
// account (replConnectIPC words the usual refusals itself).
func vsRefused(err error) bool {
	var code syscall.Errno
	if !errors.As(err, &code) {
		return err != nil && strings.Contains(err.Error(), "was refused by")
	}
	switch code {
	case 5, 65, 86, 1240, 1326, 1327, 1328, 1329, 1330, 1331, 1385, 1789, 1793, 1907, 1909, 2202, 2239, 2240, 2241, 2242:
		return true
	}
	return false
}

// vsConnectFailed records on a drive that its connection failed, and when it
// is tried again.
func vsConnectFailed(q *vsPair, err error, now time.Time) {
	wait := vsRetryEvery
	switch {
	case vsNoAnswer(err):
		n := q.Reconnects
		if n >= len(vsReconnectWaits) {
			n = len(vsReconnectWaits) - 1
		}
		wait = vsReconnectWaits[n]
		q.Reconnects++
	case vsRefused(err):
		wait = vsRefusedWait
	}
	q.RetryAt = now.Add(wait)
}

// vsRefusedDrives are the drives whose last try failed only because the old
// server refused the account.
func vsRefusedDrives(plan *vsPlan) (letters []string) {
	for _, p := range plan.Pairs {
		if p.Dest != "" && p.State == "failed" && strings.Contains(p.Error, "was refused by") && !p.FinalOK && !p.LastFinal {
			letters = append(letters, p.Letter)
		}
	}
	return letters
}

// vsRetryHeld says a failed drive still waits for its next try.
func vsRetryHeld(p vsPair, now time.Time) bool {
	return p.State == "failed" && now.Before(p.RetryAt)
}

// vsFailedRetryDue: a failed drive of a job that copies by itself is due
// again after its wait, whatever Full check every says. A last copy is never
// repeated here, and vsPassWhyNot still refuses on a target that took over.
func vsFailedRetryDue(plan *vsPlan, p vsPair, now time.Time) bool {
	if plan == nil || plan.Job == "" || plan.Native != nil || plan.Paused || plan.JobUnavailable || !vsWatchOn(plan) && plan.Every == 0 {
		return false
	}
	return p.State == "failed" && p.Dest != "" && !p.FinalOK && !p.LastFinal && !p.Full && !vsStillFilling(p, now) && !vsRetryHeld(p, now)
}

// vsRoomWait is why a drive that stopped for room (Full) still can't go on
// with what its target holds now, or "" (rule 744).
func vsRoomWait(p vsPair, used, total int64) string {
	if spaceLow(uint64(total-used), uint64(total)) {
		return spaceLowText("The drive "+p.Dest+" copies into", uint64(total-used), uint64(total))
	}
	return vsTooLarge(p, vsLessBase(p, used), total-used, total)
}

// vsRoomDue: a drive that waits for room copies again as soon as there is
// some. Before, only Full check every did that, which may be a day or off. With
// little more than the reserve it waits a while first, or it would stop and
// start every half minute.
func vsRoomDue(plan *vsPlan, p vsPair, used, total int64, now time.Time) bool {
	if !p.Full || p.State != "waiting" || p.Dest == "" || p.FinalOK || p.LastFinal || total <= 0 || vsStillFilling(p, now) ||
		plan == nil || plan.Job == "" || plan.Native != nil || plan.Paused || plan.JobUnavailable || !vsWatchOn(plan) && plan.Every == 0 && !p.Resume {
		return false
	}
	if vsRoomWait(p, used, total) != "" {
		return false
	}
	reserve := int64(spaceReserve(uint64(total)))
	return total-used >= reserve+reserve/4 || now.Sub(p.LastPass) >= vsRetryEvery
}
