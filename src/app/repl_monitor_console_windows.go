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
	b.SourceStop = b.Owned && owner.valid() && owner.Source == pin && owner.Target == target && owner.Job == v.Spec.ID &&
		v.MonitorVersion == rmProtocol && row.Live.Reachable && !row.Live.Checked.IsZero() && !row.Live.Checked.After(now) && now.Sub(row.Live.Checked) <= rdyFreshFor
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
	released := rmReleasedAfter(owner, previous, pin, v.Spec.ID)
	if released {
		b.Record = nil
		b.Owned = false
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
	case released && previous.watching():
		b.Reason = "The source stopped monitoring. Wait for the Target Service to acknowledge it before enrolling again."
	case b.Record != nil && (owner == nil || b.Record.Owner != *owner) || b.Record == nil && owner != nil && !released:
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
			case (v.Spec.FilesOnly || v.Recovery != nil && v.Recovery.Files) && !recoveryHasDrives(plan),
				plan == nil && info.VolSyncPlan != nil && info.VolSyncPlan.Job == v.Spec.ID:
				b.Available, b.Reason = false, "Confirm the source and the complete drive plan on the Target Service before moving alerts."
			case plan != nil && (plan.Native != nil || plan.JobUnavailable) || info.LiveCutRunning || info.BootHereRunning:
				b.Available, b.Reason = false, "Check the saved target plan and any active reservations before delegating monitoring."
			}
		}
	}
	b.SourceStop = b.SourceStop && !b.Available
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

// Revoke only the exact active generation displayed to the operator. The
// source decides the comparison atomically and retains a release marker.
func rmStopAtSource(ctx context.Context, client rmSourceAPI, v replJobView, expected string) (rmOwner, error) {
	prev := v.Status.Monitor
	if prev == nil || !prev.Active || !prev.valid() || prev.ID != expected || prev.Job != v.Spec.ID ||
		prev.Target != vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint) {
		return rmOwner{}, errRMChanged
	}
	next := *prev
	next.Active, next.ID, next.Generation = false, replNewID(), prev.Generation+1
	if err := client.changeMonitorOwner(ctx, rmOwnerChange{Expected: expected, Owner: next}); err != nil {
		return rmOwner{}, errors.New("the source did not confirm the stop. Console monitoring stays off. Refresh the job to check the owner")
	}
	return next, nil
}

func (a *application) rmDelegate(ctx context.Context, row replAgentRow, v replJobView, input rmConsoleChange) error {
	if a.serviceMode {
		return errors.New("select monitoring from an operator console")
	}
	b := a.rmBackground(row, v, time.Now())
	enable := input.Action == "enable"
	sourceStop := input.Action == "stop-at-source"
	canChange := sourceStop && b.SourceStop || !sourceStop && b.Available
	planChanged := enable && (input.Revision != b.Revision || input.PlanRevision != b.PlanRevision)
	if !canChange || input.Expected != b.Expected || !enable && !b.Owned || planChanged {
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
	var c replTargetAPI
	var id string
	var err error
	if !sourceStop {
		c, id, err = a.rmDestination(v)
		if err != nil {
			return err
		}
	}
	s := input.Settings
	s.Agent, s.Job = row.ID, v.Spec.ID
	if enable {
		in := a.recoveryInput(row.ID, v, row.Live.Reachable, row.Live.Checked, time.Now())
		if in.TargetProblem != "" {
			return errors.New(in.TargetProblem)
		}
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
	if sourceStop {
		client, err := a.rmClient(row.ID)
		source, ok := client.(rmSourceAPI)
		if err != nil || !ok {
			return errors.New("refresh the paired source before stopping background checks")
		}
		call, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		release, err := rmStopAtSource(call, source, v, b.Expected)
		if err != nil {
			return err
		}
		local.ReviewedOwner = release.ID
		if err = store.SetSettings(local, time.Now()); err != nil {
			return err
		}
		if console := a.replConsole(); console != nil {
			console.RefreshOne(call, row.ID)
		}
		a.vmwareLog("Background alerts for %s stopped at the source. The old service will see the stop when it reconnects.", v.Spec.Name)
		return nil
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
			link.AddOnly = true
			if err = c.UpsertSourceLink(call, link); err != nil {
				return errors.New("the service could not add this pairing. Check for a different source at the same address. Console monitoring stays off")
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
