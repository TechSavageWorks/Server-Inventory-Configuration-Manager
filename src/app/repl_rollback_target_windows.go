//go:build windows

package main

import (
	"path/filepath"
	"time"
)

// lmCleanTarget runs after Roll back returned the old server to service
// (rule 291). When this computer is the target of that job's stopped live
// cutover and was prepared to start as the old server but has not restarted
// into it, the preparation is removed, so a later restart cannot bring up a
// second copy of a server that runs again; and the stopped cutover is marked
// rolled back, so the next Cut over runs every step again. It returns what
// it did, in plain words, for the dialog ("" when nothing here belonged to
// the job).
func (a *application) lmCleanTarget(job string) string {
	if job == "" || permIsNativeVHDBoot() {
		return ""
	}
	note := ""
	if r := a.sfLoadRecord(); r != nil && !r.Removed && r.Job == job && r.RestartAt.IsZero() {
		if m := a.sfUndo(); m != nil {
			note = "This computer is still set to swap in the old server's files at its next restart (" + m.Say + "). Do not restart it; choose Roll back again as an administrator."
		} else {
			note = "This computer's preparation to start as the old server was removed, so restarting it keeps it as it is."
		}
	} else if rec := a.bhLoadRecord(); rec != nil && rec.Job == job && rec.RestartAt.IsZero() && bhUndoAllowed(rec) == nil {
		folder, _, receiver, err := a.bhCopies()
		if err == nil {
			_, err = a.bhScript("Undo", filepath.Join(folder, rec.Copy), rec.Entry, "", nil)
		}
		if err != nil {
			note = "This computer still has a boot entry that starts it as the old server (" + err.Error() + "). Do not restart it; choose Roll back again as an administrator."
		} else {
			rec.Removed = true
			_ = a.bhSaveRecord(*rec)
			if receiver != nil {
				receiver.Release(rec.Copies())
			}
			note = "This computer's boot entry for the old server's copy was removed, so restarting it keeps it as it is."
		}
	}
	if a.livecut.rolledBack("", job, time.Now()) { // job IDs are unique; the agent record may have been paired again
		if note != "" {
			note += " "
		}
		note += "The next Cut over runs every step again."
	}
	return note
}
