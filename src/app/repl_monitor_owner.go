package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// This protocol delegates observation only. Protocol support is advertised
// independently of the app version so an older component cannot silently
// interpret a service setting as permission to act in the interactive app.
const rmProtocol = 1

type rmOwner struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	Job        string `json:"job"`
	Generation uint64 `json:"generation"`
	ID         string `json:"id"`
	Active     bool   `json:"active"`
	Revision   string `json:"revision"`
}

type rmOwnerChange struct {
	Expected string  `json:"expected"`
	Owner    rmOwner `json:"owner"`
}

func rmOwnerID(p *rmOwner) string {
	if p == nil {
		return ""
	}
	return p.ID
}

func rmValidPin(s string) bool { return s != "" && vmNormalizeThumbprint(s) == s }

func (o rmOwner) valid() bool {
	_, err := hex.DecodeString(o.ID)
	_, revErr := hex.DecodeString(o.Revision)
	return err == nil && len(o.ID) == 16 && revErr == nil && len(o.Revision) == 64 && o.Generation > 0 &&
		rmValidPin(o.Source) && rmValidPin(o.Target) && o.Job != "" && len(o.Job) <= 128
}

// Exclude names, rates and round progress. Include all data-bearing
// endpoints, service choices, copy policy and the RPO used for alerts.
func rmSourceRevision(spec replJobSpec) string {
	view := replJobView{Spec: spec}
	data := fmt.Sprintf("%s|%s|%d", replCopyIdentity(spec), rdyRevision(rdyInput{View: view}), spec.RPOMinutes)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
}

func rmPlanRevision(view replJobView, p *vsPlan) string {
	return rdyRevision(rdyInput{View: view, Plan: p})
}

// A source can answer one console poll and disappear again between two
// monitor beats. Preserve that observation in the prompt as well.
type rmConfirmation struct {
	Kind, Source, Plan string
	Observed           time.Time
}

// Bind an operator prompt to one incident, destination, source revision,
// chosen policy and copy. New successful beats and later outages invalidate
// an old prompt. Consecutive missed beats within an incident do not.
func rmConfirmKey(st rmStatus, s rmSettings, v replJobView, prompt rmConfirmation) string {
	data, _ := json.Marshal([]any{s, prompt, st.State, st.LastBeat, st.DownSince, st.Decision,
		rmSourceRevision(v.Spec), v.Status.Monitor, v.Status.RoundSeq, v.Status.RecoveryPoint, v.Status.Checkpoint})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func rmTransitionBlock(v replJobView) string {
	s := v.Status
	switch {
	case v.MonitorVersion != rmProtocol || !v.RecoveryTracking:
		return "Update the source agent before using background alerts."
	case s.State == replStateCutDone || !v.FailedOverAt.IsZero():
		return "The copy has already taken over. Check both roles."
	case s.Native != nil:
		return "The job is reserved for native replication."
	case s.State == replStateCutover || s.State == replStateHeld || s.Rehearsing || s.RestoringServices || v.Spec.CutoverAt != nil:
		return "The job is held, scheduled for cutover or changing roles."
	}
	return ""
}

// Agent-side compare-and-swap. An acknowledged release leaves a generation
// behind, so an old console cannot replay an enable after a later stop.
// The only changed field is Monitor. A failed write never publishes a claim.
func (a *replAgent) setMonitorOwner(c rmOwnerChange) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := c.Owner
	j := a.jobs[o.Job]
	if !o.valid() || j == nil || a.sourcePin != o.Source || vmNormalizeThumbprint(j.spec.Receiver.Thumbprint) != o.Target || a.stopping {
		return errors.New("the monitor does not match this source, job and destination")
	}
	prev := j.status.Monitor
	if prev != nil && *prev == o {
		return nil
	}
	if rmOwnerID(prev) != c.Expected || c.Expected == o.ID || prev == nil && o.Generation != 1 || prev != nil && o.Generation != prev.Generation+1 {
		return errors.New("the monitor owner changed, refresh both ends")
	}
	if o.Active {
		if j.pending != nil || j.cutover || a.nativeHeldLocked() || a.rehearsingLocked() || o.Revision != rmSourceRevision(j.spec) {
			return errors.New("the source job changed or is reserved, refresh it before retrying")
		}
		if why := rmTransitionBlock(a.viewLocked(j, time.Now())); why != "" {
			return errors.New(why)
		}
	} else if prev == nil || !prev.Active || prev.Target != o.Target {
		return errors.New("this service does not own an active monitor")
	}
	j.status.Monitor = &o
	if err := a.saveLocked(); err != nil {
		j.status.Monitor = prev
		return errors.New("the agent could not persist the monitor change")
	}
	return nil
}
