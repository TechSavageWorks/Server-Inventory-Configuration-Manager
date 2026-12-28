package main

import (
	"reflect"
	"strings"
)

// replSettingsNotKept names the settings the agent did not keep from a job
// it was asked to save (AGENTS rule 263). An older agent reads a job with
// fields it does not know and drops them without an error, so the console
// compares what it sent with what the agent answers. Only a setting turned
// on or filled in that comes back off or empty counts: the agent may still
// tidy values (a default RPO, a trimmed service name).
func replSettingsNotKept(sent, kept replJobSpec) []string {
	out := []string{}
	add := func(dropped bool, name string) {
		if dropped {
			out = append(out, name)
		}
	}
	for _, requested := range sent.Disks {
		if requested.TargetDevice == "" {
			continue
		}
		found := false
		for _, disk := range kept.Disks {
			if disk.Source == requested.Source && disk.Target == requested.Target && disk.TargetDevice == requested.TargetDevice {
				found = true
			}
		}
		if !found {
			add(true, "the reviewed destination disk identity")
			break
		}
	}
	add(len(sent.Also) > 0 && len(kept.Also) < len(sent.Also), "the other targets")
	add(len(sent.Receiver.Alternates) > 0 && len(kept.Receiver.Alternates) == 0, "the receiver's other addresses")
	add(sent.IntervalMinutes > 0 && kept.IntervalMinutes == 0, "the interval between rounds")
	add(sent.FirstRoundAt != nil && kept.FirstRoundAt == nil, "the plan's start time (the first copy starts now)")
	add(!reflect.DeepEqual(sent.Throttle, vmThrottleSchedule{}) && reflect.DeepEqual(kept.Throttle, vmThrottleSchedule{}), "the bandwidth limits")
	add(sent.Compress && !kept.Compress, "compression")
	add(sent.CompressLevel != "" && kept.CompressLevel == "", "the compression level")
	add(sent.AllowLive && !kept.AllowLive, "copying while the server runs")
	add(sent.NoStopFor != "" && sent.NoStopFor != kept.NoStopFor, "the decision that no services need to stop")
	add(len(sent.StopServices) > 0 && len(kept.StopServices) < len(sent.StopServices), "the services to stop at cutover")
	add(sent.ShutdownAfterCutover && !kept.ShutdownAfterCutover, "shutting the server down after cutover")
	add(sent.KeepJournalSize && !kept.KeepJournalSize, "leaving the size of the change journals alone")
	add(sent.FullReadAtCutover && !kept.FullReadAtCutover, "reading every used block at cutover")
	add(sent.FilesOnly && !kept.FilesOnly, "copying the drives as files")
	add(sent.FixedDisks && !kept.FixedDisks, "fixed-size disks")
	add(sent.Space != nil && kept.Space == nil, "the free space to keep")
	add(sent.CutoverAt != nil && kept.CutoverAt == nil, "the scheduled cutover")
	return out
}

// replNotKeptText says which settings an agent dropped and what to do.
func replNotKeptText(names []string, agentVersion string) string {
	if len(names) == 0 {
		return ""
	}
	who := "The source agent"
	if v := strings.TrimSpace(agentVersion); v != "" {
		who = "The source agent (version " + v + ")"
	}
	return who + " saved the job but did not keep " + strings.Join(names, ", ") + ". It is probably older than this console: update the agent, then save the job again. Until then the job runs without these settings."
}
