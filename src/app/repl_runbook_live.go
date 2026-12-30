package main

import (
	"fmt"
	"strings"
	"time"
)

// A console can see several target services. Never put another agent's
// mappings or a guessed target into an operator's cutover instructions.
func replRunbookPlan(plans []*vsPlan, agent, job string) (*vsPlan, bool) {
	if agent == "" || job == "" {
		return nil, false
	}
	var match *vsPlan
	for _, p := range plans {
		if p == nil || p.Agent != agent || p.Job != job {
			continue
		}
		if match != nil {
			return nil, true
		}
		match = p
	}
	return match, false
}

// A file-only agent round contains no data. Derive freshness from the
// oldest completed drive copy, even when the agent is reporting success.
func replRunbookLive(j *replRunbookJob, v replJobView, plan *vsPlan) {
	j.Receiver = "live"
	method := "Virtual disk with mapped data drives"
	if v.Spec.FilesOnly {
		method = "Windows staged as files"
	}
	services := strings.Join(v.Spec.StopServices, ", ")
	if services == "" {
		services = "None selected. Confirm how writes will be stopped."
	}
	j.Facts = [][2]string{{"Server", j.Server}, {"Target", v.Spec.Receiver.Address}, {"Method", method}, {"Agent state", j.State}, {"Services to stop", services}}
	j.State = "Review the file plan"
	j.Before = []string{
		"Confirm the source and target names, the Windows staging method and the location of each data drive. Stop if a destination contains unrelated data.",
		"Review available space, driver support, adapter assignments and the approved IP and DNS changes. Record current values for rollback.",
		"Confirm a recoverable backup, a maintenance window and an application owner for testing.",
		"Refresh the target and review each drive. Resolve missing files, failed copies and pending work before switching.",
	}
	j.Test = []string{"Rehearse startup and application checks on an isolated disposable restore. Keep the live target reserved for replication."}
	j.Cutover = []string{
		"Stop new writes and confirm that remaining application sessions are closed. Ensure the original server will be isolated before the target assumes its identity.",
		"Open " + v.Spec.Name + " in Replicate servers. Review the cutover plan and confirm Cut over.",
		"Watch the final copy of every drive. The file pass checks the whole directory tree. Resolve any failure before continuing.",
		"Confirm source isolation, network settings and any approved DNS updates. Monitor the target through restart from its console.",
	}
	if v.Spec.FilesOnly {
		j.Cutover = append(j.Cutover, "Windows Recovery swaps in the staged installation. Wait for Windows to start and check the drive letters.")
	} else {
		j.Cutover = append(j.Cutover, "Verify that the target starts from the prepared virtual disk and the mapped data drives are available.")
	}
	j.Verify = []string{
		"Compare the hostname, addresses, DNS records and drive letters with the plan.",
		"Test services, share permissions and application data with the owner. Confirm backups are running on the new server.",
		"Collect the new inventory and compare it with the original. Record exceptions and keep the source offline until acceptance.",
	}
	j.Back = []string{
		"Before user writes resume, isolate the target, restore the approved DNS and address settings, then restart the original server and its services. Verify access.",
		"If users have written new data, stop writes and preserve both copies. Reconcile the new data with the application owner before switching back.",
	}
	if plan == nil || v.Spec.FilesOnly != vsFilesSystem(plan) {
		j.Facts = append(j.Facts, [2]string{"Drive details", "Unavailable or conflicting. Refresh the matching target before cutover."})
		j.Cutover = []string{"Hold cutover. Refresh the target and regenerate this runbook after verifying the correct job and drive mappings."}
		return
	}
	schedule := "Manual"
	if plan.Every > 0 {
		schedule = fmt.Sprintf("Every %d minutes", plan.Every)
	}
	if vsWatchOn(plan) {
		schedule += ", watch for NTFS changes between copies"
	}
	shutdown := "Operator must isolate the source"
	if plan.Shutdown {
		shutdown = "Source shutdown requested. Verify it completes."
	}
	j.Facts = append(j.Facts, [2]string{"File schedule", schedule}, [2]string{"Source shutdown", shutdown})
	for _, adapter := range plan.Network {
		j.Facts = append(j.Facts, [2]string{"Network adapter", adapter.Settings.Name + " (" + adapter.Capture + ") to " + adapter.MAC})
	}
	if !plan.Updated.IsZero() {
		j.Facts = append(j.Facts, [2]string{"Target plan last updated", uiWhen(plan.Updated)})
	}
	var oldest time.Time
	clean := true
	mapped := 0
	for _, p := range plan.Pairs {
		if p.Dest == "" {
			continue
		}
		mapped++
		j.Disks = append(j.Disks, p.Letter+": to "+p.Dest)
		detail := vmNonEmpty(p.State, "Waiting")
		if !p.LastOK.IsZero() {
			detail += ", last successful copy " + uiWhen(p.LastOK)
			if oldest.IsZero() || p.LastOK.Before(oldest) {
				oldest = p.LastOK
			}
		}
		if vsWatchOn(plan) && p.WatchStatus != nil {
			w := p.WatchStatus
			detail += ", journal " + w.Mode
			if w.Pending >= 0 {
				detail += fmt.Sprintf(", %d paths pending at last check", w.Pending)
			}
			if !w.CheckedAt.IsZero() {
				detail += " (" + uiWhen(w.CheckedAt) + ")"
			}
			if w.Mode != "idle" || w.Pending != 0 {
				clean = false
			}
		}
		if p.Failed > 0 {
			detail += fmt.Sprintf(", %d failures", p.Failed)
		}
		if p.SnapMissed {
			detail += ", open files outstanding"
		}
		if p.Full {
			detail += ", insufficient space"
		}
		if half := vsHalfNow(p); half != "" {
			detail += ". " + half
			clean = false
		}
		if p.State != "done" || p.Failed != 0 || p.Full || p.SnapMissed || p.LastOK.IsZero() || p.Resume || !p.LastOK.Equal(p.LastPass) {
			clean = false
		}
		j.Facts = append(j.Facts, [2]string{"Drive " + p.Letter + ":", detail})
	}
	if mapped > 0 && clean {
		j.State = "File passes complete. Recheck before cutover."
		j.Facts = append(j.Facts, [2]string{"Oldest successful file pass", uiWhen(oldest)})
	} else {
		j.State = "File copy needs review"
	}
}
