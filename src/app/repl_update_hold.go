package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// One press of Update agent always ends in an updated agent, also when a job
// copies continuously (rule 375). Sending the program takes longer than the
// pause between two rounds, and agents before replUpdateHoldCapability start
// the next round while it is still arriving and then refuse it as busy. So the
// console holds the agent's jobs between two rounds, sends the program and
// lets them go on. A round is never stopped for it.

// replUpdateHoldCapability: the agent starts no new round while an update
// arrives, so the console does not need to pause its jobs.
const replUpdateHoldCapability = "update-hold"

// replUpdateDrainAfter: an agent with several jobs may never have a moment in
// which none of them copies. After this long, the jobs that are between rounds
// are held until the last running round ends.
const replUpdateDrainAfter = 10 * time.Minute

// replUpdateCutoverMargin keeps an update away from a scheduled cutover.
const replUpdateCutoverMargin = 30 * time.Minute

func replHoldsForUpdate(capabilities []string) bool {
	for _, c := range capabilities {
		if c == replUpdateHoldCapability {
			return true
		}
	}
	return false
}

func replJobCopying(job replJobView) bool {
	return job.Status.State == replStateSyncing || job.Status.State == replStateCutover
}

// replUpdateHoldable reports whether the console may pause the job while it
// updates the agent and resume it afterwards without changing anything else.
func replUpdateHoldable(job replJobView, now time.Time) bool {
	switch job.Status.State {
	case replStateIdle, replStateError:
	case replStateNeverRun:
		if job.Spec.FirstRoundAt != nil {
			return false // resuming would start it before its plan does
		}
	default:
		return false
	}
	if job.Status.PauseAfterRound || job.Status.Native != nil || job.Spec.ReturnID != "" || job.Spec.ReviewOnInterrupt {
		return false
	}
	return job.Status.NextRun.IsZero() || job.Status.NextRun.Before(now.Add(replSelfUpdateUploadLimit))
}

// replUpdateCutoverNear names a job whose cutover runs, was asked for, or is
// scheduled too close: pausing the job would cancel it.
func replUpdateCutoverNear(jobs []replJobView, now time.Time) string {
	for _, job := range jobs {
		if replCutoverRuns(job.Status) || job.Status.State != replStateCutDone && job.Spec.CutoverAt != nil && job.Spec.CutoverAt.Before(now.Add(replUpdateCutoverMargin)) {
			return job.Spec.Name
		}
	}
	return ""
}

// replUpdateHolds remembers, on disk, the jobs this console paused for an
// agent update, so they are resumed even when the console closed in between.
// mu is held for a whole update; the console's poll only tries it.
type replUpdateHolds struct {
	mu   sync.Mutex
	path string
	Jobs map[string][]string `json:"jobs"` // agent ID to job IDs
}

func loadReplUpdateHolds(path string) *replUpdateHolds {
	h := &replUpdateHolds{path: path}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, h)
	}
	if h.Jobs == nil {
		h.Jobs = map[string][]string{}
	}
	return h
}

func (h *replUpdateHolds) save() error {
	raw, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	if err = os.WriteFile(h.path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(h.path+".tmp", h.path)
}

func (h *replUpdateHolds) has(agent, job string) bool {
	for _, id := range h.Jobs[agent] {
		if id == job {
			return true
		}
	}
	return false
}

// hold pauses the agent's jobs that are between rounds. Each is written down
// before it is paused.
func (h *replUpdateHolds) hold(ctx context.Context, api replAgentAPI, agent string, jobs []replJobView, now time.Time) error {
	for _, job := range jobs {
		if !replUpdateHoldable(job, now) || h.has(agent, job.Spec.ID) {
			continue
		}
		h.Jobs[agent] = append(h.Jobs[agent], job.Spec.ID)
		if err := h.save(); err != nil {
			return fmt.Errorf("remember which jobs wait for the update: %w", err)
		}
		// Between rounds this pauses at once. When a round has just started,
		// it finishes first: it is never stopped.
		action := "pause-consistent"
		if !job.Status.Consistent {
			action = "pause"
		}
		if err := api.Action(ctx, job.Spec.ID, action); err != nil {
			return fmt.Errorf("hold %s for the update: %w", job.Spec.Name, err)
		}
	}
	return nil
}

// release resumes what hold paused. A job that a person resumed, removed or
// cut over meanwhile is left as it is. Jobs whose agent does not answer stay
// written down and are resumed by a later call.
func (h *replUpdateHolds) release(ctx context.Context, api replAgentAPI, agent string) error {
	held := h.Jobs[agent]
	if len(held) == 0 {
		return nil
	}
	now, err := api.Jobs(ctx)
	if err != nil {
		return err
	}
	var left []string
	var failed error
	for _, id := range held {
		for _, job := range now.Jobs {
			if job.Spec.ID != id || job.Status.State != replStatePaused && !job.Status.PauseAfterRound {
				continue
			}
			if err := api.Action(ctx, id, "resume"); err != nil {
				left, failed = append(left, id), err
			}
		}
	}
	if len(left) == 0 {
		delete(h.Jobs, agent)
	} else {
		h.Jobs[agent] = left
	}
	if err := h.save(); err != nil {
		return err
	}
	return failed
}

// replResumeHeldNow resumes every job held for an update while the console
// closes, and keeps trying until ctx ends: an agent that just got the update
// needs a moment to start again. It reads the file, so it does not wait for an
// update that is being sent. What is left is resumed when the console opens.
func replResumeHeldNow(ctx context.Context, path string, pause time.Duration, client func(agent string) (replAgentAPI, error)) int {
	holds := loadReplUpdateHolds(path)
	for {
		for agent := range holds.Jobs {
			api, err := client(agent)
			if err != nil {
				continue
			}
			callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			_ = holds.release(callCtx, api, agent)
			cancel()
		}
		if len(holds.Jobs) == 0 {
			return 0
		}
		select {
		case <-ctx.Done():
			return len(holds.Jobs)
		case <-time.After(pause):
		}
	}
}

// replSendHeldUpdate sends the update between two rounds and keeps the next
// round from starting until it has arrived. The caller releases the jobs.
func replSendHeldUpdate(ctx context.Context, api replAgentAPI, holds *replUpdateHolds, agent string, now time.Time, send func() error) error {
	hello, err := api.Hello(ctx)
	if err != nil {
		return err
	}
	jobs, err := api.Jobs(ctx)
	if err != nil {
		return err
	}
	busy := func(jobs []replJobView) error {
		for _, job := range jobs {
			if replJobCopying(job) {
				return fmt.Errorf("%w: %s is copying now", errReplAgentUpdateBusy, job.Spec.Name)
			}
		}
		if name := replUpdateCutoverNear(jobs, now); name != "" {
			return fmt.Errorf("%w: %s is cut over now or soon", errReplAgentUpdateBusy, name)
		}
		return nil
	}
	if err = busy(jobs.Jobs); err != nil {
		return err
	}
	if !replHoldsForUpdate(hello.Capabilities) {
		if err = holds.hold(ctx, api, agent, jobs.Jobs, now); err != nil {
			return err
		}
		if jobs, err = api.Jobs(ctx); err != nil {
			return err
		}
		if err = busy(jobs.Jobs); err != nil {
			return err // a round started just before; the next gap is used
		}
	}
	return send()
}

// replUpdateDrain reports whether the idle jobs of a waiting agent are held
// now, so that a moment without any copy comes. A first copy can run for days,
// so nothing is held for one.
func replUpdateDrain(row replAgentRow, asked, now time.Time) bool {
	if !row.Live.Reachable || now.Sub(asked) < replUpdateDrainAfter || replUpdateCutoverNear(row.Live.Jobs, now) != "" {
		return false
	}
	copying, idle := 0, 0
	for _, job := range row.Live.Jobs {
		switch {
		case job.Status.State == replStateCutover:
			return false
		case job.Status.State == replStateSyncing:
			if job.Status.InitialCopyAt.IsZero() {
				return false
			}
			copying++
		case replUpdateHoldable(job, now):
			idle++
		}
	}
	return copying > 0 && idle > 0
}

func replUpdateIsBusy(err error) bool {
	return errors.Is(err, errReplAgentUpdateBusy)
}

func replUpdateBusyLog(host string, err error) string {
	return host + ": " + strings.TrimPrefix(err.Error(), errReplAgentUpdateBusy.Error()+": ") + ", so its update waits until that round ends and then runs by itself."
}

// replTargetForHost finds the one target row host names. Two matches are no
// match: another customer's server may share the name.
func replTargetForHost(rows []replTargetRow, host string) (replTargetRow, bool) {
	var found []replTargetRow
	for _, row := range rows {
		if ffSameServer(replAgentHost(row.Address), host) || ffSameServer(row.Name, host) {
			found = append(found, row)
		}
	}
	if len(found) != 1 {
		return replTargetRow{}, false
	}
	return found[0], true
}

func replTargetWasOlder(row replTargetRow, console string) bool {
	return row.Live.Info != nil && replAgentOlder(row.Live.Info.Version, console)
}

// replTargetUpdated: the same target, with the same certificate, now answers
// with this console's version.
func replTargetUpdated(before, now replTargetRow, console string) bool {
	return replTargetWasOlder(before, console) && now.ID == before.ID && now.Thumbprint == before.Thumbprint &&
		now.Live.Reachable && now.Live.Info != nil && now.Live.Info.Version == console
}

// replReceiverRefused says that the target's own setup ran and gave its
// reason for not starting the service, so the answer is not a lost one.
func replReceiverRefused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "The receiver was not started: ")
}

// replSetupReason is what the user reads when a target could not be set up:
// the setup's own reason when it is one short sentence, otherwise what to
// check. The whole text is always under Details.
func replSetupReason(err error) string {
	reason := strings.TrimSpace(err.Error())
	reason = strings.TrimSpace(strings.TrimPrefix(reason, "The receiver was not started:"))
	var post *replPostConnectError
	if lost := errors.As(err, &post) && !replReceiverRefused(err); lost || reason == "" || len(reason) > 240 || strings.ContainsAny(reason, "\r\n") {
		return "Check that PowerShell remoting answers on it and that the account is an administrator there, then try again."
	}
	return strings.ToUpper(reason[:1]) + reason[1:]
}

// replNoHyperV is what the user reads when a server picked to run the new VMs
// can't run any (rule 706). The setup looks for Hyper-V before it sends
// anything, so nothing is left on that server.
func replNoHyperV(host string, err error) *userMsg {
	if err == nil {
		return nil
	}
	switch text := err.Error(); {
	case strings.Contains(text, "NOHYPERVTOOLS: "):
		return &userMsg{
			Say:     host + " has Hyper-V but not its PowerShell tools, which make the new VMs. Nothing was installed on it.",
			Do:      "Add the feature Hyper-V Module for Windows PowerShell on " + host + ", then try again.",
			Details: text,
		}
	case strings.Contains(text, "NOHYPERV: "):
		return &userMsg{
			Say:     host + " is not a Hyper-V host, so it cannot run the new VMs. Nothing was installed on it.",
			Do:      "Choose a server that has the Hyper-V role.",
			Details: text,
		}
	}
	return nil
}

// replReachName is the name to reach a known target by. PowerShell remoting
// refuses an address (rule 185), so a target recorded by its address is
// reached by the computer name it reported, when that name leads to it.
func replReachName(host, name string, lookup func(string) ([]string, error)) string {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil || !replComputerNamePattern.MatchString(name) || net.ParseIP(name) != nil {
		return host
	}
	found, err := lookup(name)
	if err != nil {
		return host
	}
	for _, address := range found {
		if ip.Equal(net.ParseIP(address)) {
			return name
		}
	}
	return host
}
