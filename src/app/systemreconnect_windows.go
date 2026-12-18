//go:build windows

package main

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// Only a detached stage on its original paused plan can be restored outside
// the job editor. Call under the plan lock before and after the folder walk.
func (s *vsState) canReconnectLocked(agent, job string) bool {
	p := s.plan
	if p == nil || agent == "" || job == "" || p.Agent != agent || p.Job != job || p.Source == "" ||
		!p.Paused || p.JobUnavailable || s.running || s.verifying || s.expanding || len(s.active) != 0 {
		return false
	}
	systems := 0
	for _, pair := range p.Pairs {
		if pair.State == "running" {
			return false
		}
		if pair.System {
			systems++
		}
	}
	c := vsSystemPair(p)
	return systems == 1 && c.Dest == "" && c.UsedBytes > 0 && c.SourceBytes > 0 &&
		!c.LastPass.IsZero() && (c.SyncedBytes > 0 || c.DestUsed > 0)
}

// Only the paired agent's current answer can confirm Pause. A file-only job
// has no physical mappings to change, so it needs neither a disk inventory
// nor a save of the source job. Verify the intended receiver independently.
func vsReconnectJobHere(view replJobView, job, computer string, addresses []string) bool {
	s := view.Spec
	if job == "" || s.ID != job || view.Status.State != replStatePaused || !s.FilesOnly ||
		len(s.Disks) != 0 || len(s.Also) != 0 || s.Receiver.Then != nil || s.CutoverAt != nil {
		return false
	}
	host, _, err := net.SplitHostPort(s.Receiver.Address)
	if err != nil || host == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		for _, addr := range addresses {
			if ip.Equal(net.ParseIP(addr)) {
				return true
			}
		}
		return false
	}
	return computer != "" && strings.EqualFold(strings.Split(host, ".")[0], computer)
}

func (a *application) vsReconnectSystem(ctx context.Context, plan *vsPlan) *userMsg {
	system := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	console := a.replConsole()
	if len(system) != 2 || system[1] != ':' || console == nil {
		return &userMsg{Say: "Could not confirm the Windows target or source pairing."}
	}
	client, err := console.Client(plan.Agent)
	if err != nil {
		return &userMsg{Say: "Could not reach the paired source.", Details: err.Error()}
	}
	check := func() *userMsg {
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		jobs, err := client.Jobs(readCtx)
		if err != nil {
			return &userMsg{Say: "The source did not confirm the paused job.", Do: "Check the agent and try again.", Details: err.Error()}
		}
		for _, j := range jobs.Jobs {
			if j.Spec.ID == plan.Job && vsReconnectJobHere(j, plan.Job, targetLocalComputerName(), vmLocalAddresses()) {
				return nil
			}
		}
		return &userMsg{Say: "The source could not confirm a paused file-only job for this target.", Do: "Check the original job and destination."}
	}
	if m := check(); m != nil {
		return m
	}
	facts := vsLocalSystemFacts(vsSystemPair(plan), system)
	if m := vsRestoreStage(ctx, plan, system, facts); m != nil {
		return m
	}
	return check()
}

// Use the plan's last file and volume readings, with the normal growth and
// swap reserves. No credit for deleting VHDX files or for an empty stage.
func vsRestoreStage(ctx context.Context, plan *vsPlan, system string, facts vsSystemFacts) *userMsg {
	if err := vsInspectSystemStage(ctx, plan, system, &facts); err != nil {
		return &userMsg{Say: "Could not verify the original Windows folder.", Details: err.Error()}
	}
	if facts.Staged <= 0 || vsSystemPair(plan).StageID == "" {
		return &userMsg{Say: "No reusable Windows files were found in the original folder.", Do: "Check the staging folder before continuing."}
	}
	return vsSetSystemMethod(plan, "files", system, facts)
}
