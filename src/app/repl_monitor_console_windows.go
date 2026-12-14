//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

func (a *application) rmBackground(row replAgentRow, v replJobView, now time.Time) rmBackgroundView {
	t, ok := a.recoveryTarget(v)
	return rmBackgroundFor(row, v, t, ok, now)
}

func rmBackgroundFor(row replAgentRow, v replJobView, t replTargetRow, found bool, now time.Time) rmBackgroundView {
	owner := v.Status.Monitor
	b := rmBackgroundView{Owned: owner != nil && owner.Active, Expected: rmOwnerID(owner), Revision: rmSourceRevision(v.Spec)}
	pin := vmNormalizeThumbprint(row.Thumbprint)
	target := vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint)
	info := t.Live.Info
	if !found || pin == "" || target == "" || vmNormalizeThumbprint(t.Thumbprint) != target {
		b.Reason = "Pair the job's exact destination in Target Services to enable background alerts."
		return b
	}
	if info != nil {
		for _, rec := range info.Monitors {
			if rec.Owner.Source == pin && rec.Owner.Job == v.Spec.ID && rec.Owner.Target == target {
				r := rec
				b.Record = &r
				b.Owned = b.Owned || r.watching()
				break
			}
		}
	}
	previous := rmServiceRecord{}
	if b.Record != nil {
		previous = *b.Record
	}
	if rmReleasedElsewhere(owner, previous, pin, target) {
		b.Record = nil
	}
	switch {
	case !t.Live.Reachable || t.Live.Checked.IsZero() || t.Live.Checked.After(now) || now.Sub(t.Live.Checked) > rdyFreshFor || info == nil:
		b.Reason = "The paired Target Service is unavailable. Refresh it to confirm monitoring."
	case info.MonitorVersion != rmProtocol || v.MonitorVersion != rmProtocol:
		b.Reason = "Update the Target Service and source agent for background alerts."
	case info.MonitorProblem != "":
		b.Reason = info.MonitorProblem
	case b.Record != nil && b.Record.Pending:
		b.Reason = "The Target Service is waiting for the agent to confirm the monitoring change."
	case b.Record != nil && (owner == nil || b.Record.Owner != *owner) || b.Record == nil && owner != nil && !rmReleasedElsewhere(owner, previous, pin, target):
		b.Reason = "The source and target report different monitoring generations. Refresh both before making a change."
	default:
		var plan *vsPlan
		if p := info.VolSyncPlan; p != nil && p.Job == v.Spec.ID && (p.Agent == row.ID || b.Record != nil && b.Record.Settings.Agent == p.Agent) {
			plan = p
		}
		b.PlanRevision = rmPlanRevision(v, plan)
		b.Available = true
		if !b.Owned {
			switch {
			case !row.Live.Reachable || row.Live.Checked.IsZero() || row.Live.Checked.After(now) || now.Sub(row.Live.Checked) > rdyFreshFor:
				b.Available, b.Reason = false, "Refresh the source before moving monitoring to the Target Service."
			case rmTransitionBlock(v) != "":
				b.Available, b.Reason = false, rmTransitionBlock(v)
			case v.Spec.FilesOnly && plan == nil || plan != nil && (plan.Native != nil || plan.JobUnavailable) || info.LiveCutRunning || info.BootHereRunning:
				b.Available, b.Reason = false, "Check the saved target plan and any active reservations before delegating monitoring."
			}
		}
	}
	return b
}

func (b rmBackgroundView) blocksLocal(s rmSettings) bool {
	return b.Owned || b.Expected != s.ReviewedOwner || b.Record != nil && (b.Record.Pending || b.Record.Owner.ID != b.Expected)
}

func (b rmBackgroundView) present(v *rmView, now time.Time) {
	v.Background = &b
	if !b.blocksLocal(v.Settings) {
		return
	}
	v.Ready, v.CanFailNow = false, false
	v.Kind, v.KindWhy = "", ""
	v.FailNowWhy = "Background alerts never start a replacement."
	v.Why = ""
	v.NextBeat = time.Time{}
	v.Short, v.Summary = "Review monitoring", "Monitoring changed on another console. Select a setting to resume local monitoring."
	if b.Owned {
		v.Short, v.Summary = "Service alerts", "Target Service · Alerts only."
		if r := b.Record; r != nil {
			v.Settings, v.Status = r.Settings, r.Status
			if r.Status.State == rmDown {
				v.Short = "Server unreachable"
			}
			if r.Status.State == rmCutOff || r.Status.State == rmAgentOnly || r.Status.State == rmMonitorHold {
				v.Short = "Service alert"
			}
			if r.Status.Detail != "" {
				v.Summary += " " + r.Status.Detail
			}
			if !r.Status.LastCheck.IsZero() {
				v.NextBeat = r.Status.LastCheck.Add(time.Duration(r.Settings.Beat) * time.Second)
				if now.After(v.NextBeat.Add(time.Duration(r.Settings.Beat)*time.Second)) || now.Before(r.Status.LastCheck) {
					v.Short = "Last known"
					v.Summary += " The service check is stale."
				}
			}
		}
	}
	if b.Reason != "" {
		v.Short = "Check monitoring"
		v.Summary += " " + b.Reason
	}
}

func (a *application) rmDestination(v replJobView) (replTargetAPI, string, error) {
	target, ok := a.recoveryTarget(v)
	want := vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint)
	if ok && want != "" && vmNormalizeThumbprint(target.Thumbprint) == want {
		if target.ID == "" {
			if c, yes := a.localTargetServiceClient(); yes && c.thumbprint == want {
				return c, "", nil
			}
		} else if targets := a.replTargets(); targets != nil {
			c, err := targets.Client(target.ID)
			if real, ok := c.(*replTargetClient); ok && real.thumbprint != want {
				return nil, "", errRMChanged
			}
			return c, target.ID, err
		}
	}
	return nil, "", errors.New("refresh the exact paired Target Service before changing monitoring")
}

type rmConsoleChange struct {
	Action        string     `json:"action"`
	Agent         string     `json:"agent"`
	Job           string     `json:"job"`
	Settings      rmSettings `json:"settings"`
	Confirm       string     `json:"confirm"`
	Isolated      bool       `json:"isolated"`
	Confirmation  string     `json:"confirmation"`
	RolesReviewed bool       `json:"rolesReviewed"`
	Expected      string     `json:"expected"`
	Revision      string     `json:"revision"`
	PlanRevision  string     `json:"planRevision"`
}

func (a *application) rmDelegate(ctx context.Context, row replAgentRow, v replJobView, input rmConsoleChange) error {
	if a.serviceMode {
		return errors.New("select monitoring from an operator console")
	}
	b := a.rmBackground(row, v, time.Now())
	enable := input.Action == "enable"
	if !b.Available || input.Expected != b.Expected || !enable && !b.Owned || enable && (input.Revision != b.Revision || input.PlanRevision != b.PlanRevision) {
		if b.Reason != "" {
			return errors.New(b.Reason)
		}
		return errRMChanged
	}
	store := a.rmStoreGet()
	st := store.Status(row.ID, v.Spec.ID)
	if st.State == rmFailing || st.State == rmFailedOver || st.State == rmBack || st.ReviewRoles {
		return errors.New("check the current roles before changing the monitor")
	}
	c, id, err := a.rmDestination(v)
	if err != nil {
		return err
	}
	s := input.Settings
	s.Agent, s.Job = row.ID, v.Spec.ID
	if enable {
		if s, err = rmAlertSettings(s); err != nil {
			return err
		}
	}
	// Disable the old poller first. If a response is lost the console must
	// remain quiet even during restart, until the operator reviews ownership.
	local := store.Settings(row.ID, v.Spec.ID)
	local.Mode, local.ReviewedOwner = rmModeOff, b.Expected
	if err := store.SetSettings(local, time.Now()); err != nil {
		return err
	}
	change := rmServiceChange{Action: input.Action, Agent: row.ID, Job: v.Spec.ID, Source: vmNormalizeThumbprint(row.Thumbprint), Target: vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint), Expected: b.Expected, Revision: b.Revision, PlanRevision: b.PlanRevision, Settings: s}
	body, err := json.Marshal(change)
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	for attempt := 0; attempt < 2; attempt++ {
		code, _, raw, callErr := c.Proxy(call, http.MethodPost, "monitor", "", body)
		if callErr != nil {
			return errors.New("the service response was lost. Console monitoring stays off. Refresh both servers to check the owner")
		}
		var reply struct {
			OK          bool            `json:"ok"`
			Error       string          `json:"error"`
			NeedsSource bool            `json:"needsSource"`
			Record      rmServiceRecord `json:"record"`
		}
		if json.Unmarshal(raw, &reply) != nil {
			return errors.New("the service did not return a monitoring decision, refresh both servers")
		}
		if code == http.StatusConflict && reply.NeedsSource && enable && attempt == 0 {
			// The operator explicitly requested delegation. Use the existing
			// machine-sealed source link API, never a value sent by the browser.
			link, ok := a.sourceLinkForAgent(row.ID)
			if !ok || vmNormalizeThumbprint(link.Thumbprint) != change.Source {
				return errRMChanged
			}
			if err = c.UpsertSourceLink(call, link); err != nil {
				return errors.New("the service could not save the existing source pairing")
			}
			continue
		}
		if code != http.StatusOK || !reply.OK {
			if reply.Error != "" {
				return errors.New(reply.Error)
			}
			return errors.New("the target did not accept monitoring. Local monitoring remains off")
		}
		o := reply.Record.Owner
		if !o.valid() || o.Source != change.Source || o.Target != change.Target || o.Job != change.Job || o.Active != enable || o.ID == b.Expected {
			return errRMChanged
		}
		local.ReviewedOwner = o.ID
		if err := store.SetSettings(local, time.Now()); err != nil {
			return err
		}
		if id == "" {
			a.refreshLocalTarget(call)
		} else if targets := a.replTargets(); targets != nil {
			targets.RefreshOne(call, id)
		}
		if console := a.replConsole(); console != nil {
			console.RefreshOne(call, row.ID)
		}
		return nil
	}
	return errRMChanged
}
