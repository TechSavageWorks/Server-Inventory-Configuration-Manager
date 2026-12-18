package main

import "strings"

// Rule 329: client isolation blocks the clients at cutover, but not a
// program on the old server itself. Anything that writes there after the
// final copy is acknowledged and then lost (Phase 7 lab run 2, step 5: 200
// writes). The application check names the database it proves; its service
// joins the job's stop list, so the cutover's own stop, recovery and
// rollback paths (rules 291, 298) stop it before the final copy and start it
// again on undo. The share's writers are its network clients, which the
// isolation already blocks; the Server service itself is protected
// (replServiceBlock) and stays running.
var accessWriterServices = []string{"MSSQLSERVER"}

const accessWritersWarning = "Nothing on the old server is stopped before the final copy, so anything a program on that server writes after it is not copied and is lost. Add the services that write data to this job's stop list, or check that nothing on the server itself writes."

// accessWriterPlan is the stop list a forward cutover under client
// isolation uses. It returns the job with the writer services added (and no
// "nothing to stop" decision left beside them), the services it added, and
// a warning when the cutover still stops nothing.
func accessWriterPlan(spec replJobSpec, choice accessChoice) (replJobSpec, []string, string) {
	next := spec
	var added []string
	if choice.Applications {
		for _, name := range accessWriterServices {
			if !lrContains(spec.StopServices, name) {
				added = append(added, name)
			}
		}
	}
	if len(added) > 0 {
		next.StopServices = lrMergeStops(spec.StopServices, added)
		next.NoStopFor = ""
	}
	warning := ""
	if len(next.StopServices) == 0 {
		warning = accessWritersWarning
	}
	return next, added, warning
}

// accessWriterReview is what the isolation review tells the page.
type accessWriterReview struct {
	Added   []string
	Warning string
}

// accessWriterNote is the review's plain line about what the cutover stops.
func accessWriterNote(added []string) string {
	if len(added) == 0 {
		return ""
	}
	return "Before the final copy the cutover stops " + strings.Join(added, ", ") + " on the old server, so nothing there writes after it. Undo starts it again."
}
