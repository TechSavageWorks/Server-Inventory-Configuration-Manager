//go:build windows

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

type accessInput struct {
	Choice  *accessChoice `json:"access"`
	Version int           `json:"accessVersion"`
}

// Replication polling only needs a short index. Never contact Hyper-V,
// start a process, or project the sealed media or operator tickets here.
func (s *rvStore) accessIndex() []map[string]any {
	var out []map[string]any
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	for _, r := range s.records {
		if !r.Access.active() {
			continue
		}
		item := map[string]any{"id": r.ID, "agent": r.Agent, "job": r.Job, "reverseJob": r.ReverseJob, "state": r.Access.State, "pending": r.Access.Pending, "version": r.Access.Version}
		if b := r.Access.Startup; b != nil && r.Access.Choice.Restore {
			item["startupState"] = b.State
			item["startupJob"] = r.Job
			if b.Grant.Original {
				item["startupJob"] = r.ReverseJob
			}
		}
		if r.Return != nil && r.Return.Protected != nil {
			item["forward"] = r.Return.Protected.Job
		}
		out = append(out, item)
	}
	return out
}

func (a *application) accessDriver() accessProvider {
	if a.reverse.access != nil {
		return a.reverse.access
	}
	return hyperVClientAccess
}

func accessReadPeer(ctx context.Context, client replAgentAPI, query accessQuery) (accessPeer, error) {
	reader, ok := client.(interface {
		accessInfo(context.Context, accessQuery) (accessPeer, error)
	})
	if !ok {
		return accessPeer{}, errAccessPeer
	}
	p, err := reader.accessInfo(ctx, query)
	if err != nil {
		return accessPeer{}, errAccessPeer
	}
	return p, nil
}

// Rule 328: the agent reads the address profile only after every machine
// check passed (one system disk, one adapter, the paired receiver), and any
// refusal reaches the console as the same error. Read once more without the
// profile: if that also fails, the machines are the problem, not the
// addresses, and the administrator must not be sent to the adapter settings.
func accessPeerCause(ctx context.Context, client replAgentAPI, q accessQuery, err error) error {
	if !q.Profile {
		return err
	}
	q.Profile = false
	if _, again := accessReadPeer(ctx, client, q); again != nil {
		return errAccessPeer
	}
	return errBootNetwork
}

func accessRole(r rvRecord) string {
	if r.Return == nil {
		return accessReplacement
	}
	return accessOriginal
}

// A copied certificate, Windows name and IP can appear on either server.
// Check the actual agent connection, the hardware boot disk, the other
// machine's power and the full policy before granting any access.
func (r rvRecord) accessServing(ctx context.Context, c *replConsole, driver accessProvider, role, state string) (accessPair, error) {
	a := r.Access
	var empty accessPair
	if a == nil || !a.at(state) {
		return empty, errAccessUnknown
	}
	source, ok := c.Record(r.Agent)
	if !ok || nativeHash(vmNormalizeThumbprint(source.Thumbprint)) != a.Source {
		return empty, errAccessPeer
	}
	client, err := c.Client(r.Agent)
	if err != nil {
		return empty, errAccessPeer
	}
	host := r.Server
	if role == accessOriginal && r.Return != nil {
		host = r.Return.Boundary.Host
	}
	h, err := client.Hello(ctx)
	if err != nil || !rvAgentMatches(h, host) {
		return empty, errAccessPeer
	}
	query := accessQuery{}
	if a.Startup != nil && a.Startup.Grant.role() == role && a.Startup.State == bootConfirmed {
		query.Startup = a.Startup.Grant.Tag
	}
	info, err := accessReadPeer(ctx, client, query)
	if err != nil {
		return empty, err
	}
	p, err := a.inspect(ctx, driver, r.ID)
	if err != nil {
		return empty, err
	}
	if !p.permits(role) {
		return empty, errAccessPower
	}
	if !a.owner(p, role, info, false) {
		return empty, errAccessPeer
	}
	if query.Startup != "" && (!r.bootBound(p) || !a.Startup.verifies(info.Started, time.Now()) || a.Startup.Evidence == nil ||
		info.Started.Result != a.Startup.Evidence.Result || !info.Started.Started.Equal(a.Startup.Evidence.Started)) {
		return empty, errBootChanged
	}
	return p, nil
}

func (r rvRecord) accessCopy(ctx context.Context, driver accessProvider, client replAgentAPI, spec replJobSpec, role string) (accessPair, error) {
	a := r.Access
	var empty accessPair
	if !accessJob(spec) {
		return empty, errAccessPeer
	}
	choice := a.Choice
	if err := choice.normalize(spec.Receiver.Address); err != nil {
		return empty, err
	}
	// While clients are still connected, detect drift before interrupting
	// them. The final approval repeats this after both adapters are closed.
	review := a.Choice.Restore && !a.at(accessClosed)
	info, err := accessReadPeer(ctx, client, accessQuery{Job: spec.ID, Revision: rvRevision(spec), Profile: review})
	if err != nil {
		return empty, err
	}
	if review && (info.Profile == nil || info.Profile.normalize() != nil || nativeHash(info.Profile) != nativeHash(a.Profile)) {
		return empty, errBootChanged
	}
	p, err := a.inspect(ctx, driver, r.ID)
	if err != nil {
		return empty, err
	}
	if !a.owner(p, role, info, true) {
		return empty, errAccessPeer
	}
	return p, nil
}

// Read-only review. Repeat all live checks on Enable and compare to the
// precise plan shown. Never accept VM identifiers, hashes or rules from
// the browser. The receiver has to be running on the intended standby.
func (s *rvStore) accessReview(ctx context.Context, c *replConsole, driver accessProvider, agent, job, id string, choice accessChoice, q rvConfirmation, writers *accessWriterReview) (rvRecord, accessPair, string, error) {
	var r rvRecord
	var empty accessPair
	source, ok := c.Record(agent)
	if !ok || job == "" || !rmValidPin(vmNormalizeThumbprint(source.Thumbprint)) {
		return r, empty, "", errAccessPeer
	}
	client, err := c.Client(agent)
	if err != nil {
		return r, empty, "", errAccessPeer
	}
	h, err := client.Hello(ctx)
	if err != nil || !rvAgentMatches(h, h.Computer) {
		return r, empty, "", errAccessPeer
	}
	jobs, err := client.Jobs(ctx)
	if err != nil {
		return r, empty, "", errAccessPeer
	}
	var v replJobView
	for _, current := range jobs.Jobs {
		if current.Spec.ID == job {
			v = current
		}
	}
	spec := v.Spec
	if !accessJob(spec) || v.Status.Native != nil || v.Status.State == replStateCutDone || v.Status.State == replStateCutover || !v.Status.CutoverAt.IsZero() {
		return r, empty, "", errors.New("use a current, unscheduled Windows job with one system disk and one paired raw disk receiver")
	}
	if choice.Background && !bootSupports(h) {
		return r, empty, "", errors.New("use a matching agent with background startup checks")
	}
	if err = choice.normalize(source.Address, spec.Receiver.Address); err != nil {
		return r, empty, "", err
	}
	pin := nativeHash(vmNormalizeThumbprint(source.Thumbprint))
	revision := rvRevision(spec)
	role := accessOriginal
	if id != "" {
		r, ok = s.Get(id)
		if !ok || r.Agent != agent || r.Access != nil || r.rvCurrent(q) != nil || r.State != rvStateProtecting || r.Return.Step != rvCopying ||
			r.Return.Hold != "" || !r.Return.FrozenAt.IsZero() || pin != r.Return.Boundary.Source || revision != r.Return.ReverseRevision ||
			!rvAgentMatches(h, r.Server) || r.ReverseJob != job || !rvMatchesJob(r, spec) {
			return r, empty, "", errors.New("open the current guided reverse copy before the write freeze")
		}
		role = accessReplacement
	} else {
		if _, exists := s.Open(agent, job); exists || spec.ReturnID != "" || c.Seen(agent, job).Boundary != nil {
			return r, empty, "", errors.New("choose a forward job before cutover or enable isolation in the current guided reverse copy")
		}
		r = rvRecord{ID: rvNewID(), State: rvStateAccess, Agent: agent, Job: job, Server: h.Computer, Name: spec.Name, CreatedAt: time.Now().UTC()}
		// Rule 329: settle what the cutover stops before the isolation binds
		// the job's revision, so nothing on the old server writes after the
		// final copy.
		next, added, warning := accessWriterPlan(spec, choice)
		if len(added) > 0 {
			if err = checkCutoverServices(next.StopServices); err != nil {
				return r, empty, "", errors.New("the job's stop list could not take " + strings.Join(added, ", ") + ": " + err.Error() + ". Edit the job's services to stop, then review again")
			}
			saved, err := client.SaveJob(ctx, next)
			if err != nil || !lrContains(saved.Spec.StopServices, added[0]) {
				return r, empty, "", errors.New("the job could not be set to stop " + strings.Join(added, ", ") + " before the final copy. Check the old server's agent, then review again")
			}
			spec = saved.Spec
			revision = rvRevision(spec)
		}
		if writers != nil {
			writers.Added, writers.Warning = added, warning
		}
	}
	info, err := accessReadPeer(ctx, client, accessQuery{Job: job, Revision: revision, Profile: choice.Restore})
	if err != nil {
		return r, empty, "", accessPeerCause(ctx, client, accessQuery{Job: job, Revision: revision, Profile: choice.Restore}, err)
	}
	a := &clientAccess{Choice: choice, JobRevision: revision, Source: pin, State: accessRemoved, OriginalDisk: info.Boot, ReplacementDisk: info.Target}
	if choice.Restore {
		if info.Profile == nil || info.Profile.normalize() != nil || info.Profile.contains(choice.TestIP) {
			return r, empty, "", errBootNetwork
		}
		profile := info.Profile.clone()
		a.Profile = &profile
	}
	if role == accessReplacement {
		a.OriginalDisk, a.ReplacementDisk = info.Target, info.Boot
	}
	p, err := driver(ctx, a.request())
	if err != nil {
		return r, empty, "", err
	}
	a.Host, a.Network, a.Hardware = p.Host, p.Original.Network, p.pin()
	a.Resources = p.resources()
	r.Access = a
	if choice.Applications {
		if _, err := applicationEndpoint(c, r); err != nil {
			return r, empty, "", err
		}
	}
	if !a.owner(p, role, info, true) {
		return r, empty, "", errAccessPeer
	}
	if !a.exact(p, r.ID, accessRemoved) {
		return r, empty, "", errors.New("use two adapters with no existing access rules")
	}
	if !s.accessAvailable(r) {
		return r, empty, "", errAccessReserved
	}
	token := nativeHash([]any{agent, job, id, r.Name, r.Server, q.Revision, a})
	return r, p, token, nil
}

func accessConfirm(q rvConfirmation, name string) bool {
	return name != "" && q.Sole && q.Services && trialText(q.Reference) && strings.EqualFold(strings.TrimSpace(q.Confirm), name)
}

func (a *application) rvManageAccess(ctx context.Context, s *rvStore, c *replConsole, agent, job, id, action string, input accessInput, q rvConfirmation) (map[string]any, error) {
	driver := a.accessDriver()
	if action == "access-preview" || action == "access-enable" {
		if input.Choice == nil {
			return nil, errors.New("review the two Hyper-V VMs and the application ports")
		}
		var writers accessWriterReview
		r, p, token, err := s.accessReview(ctx, c, driver, agent, job, id, *input.Choice, q, &writers)
		if err != nil {
			return nil, err
		}
		if r.Access.Choice.Background || r.Access.Choice.Applications {
			if _, err = a.backgroundPair(c, r); err != nil {
				return nil, err
			}
		}
		if r.Access.Choice.Restore {
			check, e := a.bootBridge()(ctx, bootRequest(p, "probe", nil, ""))
			if e != nil || !check.OK {
				return nil, errBootExchange
			}
		}
		state := accessOriginal
		if r.Return != nil {
			state = accessReplacement
		}
		if action == "access-preview" {
			return map[string]any{"ok": true, "reviewed": token, "name": r.Name, "access": r.Access, "serving": state, "stops": writers.Added, "stopNote": accessWriterNote(writers.Added), "warning": writers.Warning}, nil
		}
		if !accessConfirm(q, r.Name) || q.Reviewed != token {
			return nil, errors.New("review the current adapter pair, confirm the serving machine and type the original job name")
		}
		if err = s.accessChange(ctx, driver, &r, p, state, q.Reference); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "record": r.view()}, nil
	}
	r, ok := s.Get(id)
	if !ok || r.accessCurrent(input.Version) != nil {
		return nil, errors.New("reopen the current client isolation record")
	}
	policy := r.Access
	if action == "access-check" {
		p, err := policy.inspect(ctx, driver, r.ID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "record": r.view(), "originalPower": p.Original.Power, "replacementPower": p.Replacement.Power, "checked": time.Now().UTC()}, nil
	}
	if !accessConfirm(q, r.Name) {
		return nil, errors.New("verify the current ownership and scope, enter a ticket reference and type the original job name")
	}
	var p accessPair
	var err error
	var next string
	switch action {
	case "access-manual":
		if err = a.bootManualCheck(ctx, s, c, &r, q); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "record": r.view()}, nil
	case "access-block", "access-remove":
		next = accessClosed
		if action == "access-remove" {
			if policy.bootBlocked() || policy.Choice.Background && policy.Startup != nil && policy.Startup.State == bootWaiting {
				return nil, errors.New("wait for the current startup check to finish before removing isolation")
			}
			if r.Return != nil && r.State != rvStateCancelled && r.State != rvStateDone {
				return nil, errors.New("finish the guided return or cancel before the reverse copy starts. Preserve isolation until then")
			}
			next = accessRemoved
		}
		p, err = driver(ctx, policy.request())
	case "access-test", "access-open":
		role := accessRole(r)
		next = "test-" + role
		if action == "access-open" {
			next = role
		}
		if !r.canOpenAccess(next) || r.Return != nil && r.rvCurrent(q) != nil {
			return nil, r.accessRefusal(next, q, applicationResult, time.Now())
		}
		if role == accessReplacement {
			if !r.accessReceipt(c.Seen(r.Agent, r.Job)) {
				return nil, errors.New("wait for the verified final cutover and check the original is off before testing the replacement")
			}
			if action == "access-open" && !policy.Choice.Applications && (!trialTag.MatchString(q.Read) || q.Read != q.Expected || !trialTag.MatchString(q.Write) || q.Write != q.ReadBack || q.Write == q.Read) {
				return nil, errors.New("read the known value from the test client, then write and read back a different value before opening access")
			}
		}
		if policy.expiredApproval(time.Now()) {
			return nil, errBootExpired
		}
		if policy.Choice.Applications {
			if policy.Startup == nil || policy.Startup.State != bootConfirmed {
				return nil, errors.New("automatic application checks require a verified automatic startup")
			}
			if _, err := applicationEndpoint(c, r); err != nil {
				return nil, err
			}
			if action == "access-test" {
				if _, err := a.backgroundPair(c, r); err != nil {
					return nil, err
				}
				if err := applicationAvailable(r); err != nil {
					return nil, err
				}
			}
			if action == "access-open" {
				if result := applicationResult(r); !result.Passed {
					return nil, errors.New(result.Message)
				}
				if err := checkApplicationServices(ctx, c, r.Agent); err != nil {
					return nil, err
				}
			}
		}
		p, err = r.accessServing(ctx, c, driver, role, policy.State)
	default:
		return nil, errors.New("choose a client isolation action")
	}
	if err != nil {
		return nil, err
	}
	if action == "access-open" && policy.Choice.Applications {
		if result := applicationResult(r); !result.Passed {
			return nil, errors.New(result.Message)
		}
	}
	if err = s.accessChange(ctx, driver, &r, p, next, q.Reference); err != nil {
		return nil, err
	}
	if action == "access-test" && policy.Choice.Applications {
		if err := queueApplication(applicationDir(vmReceiverServiceDataDir()), r); err != nil {
			return nil, errors.New("only the test client was admitted. Could not queue a new check. Inspect the local Target Service and reconcile previous attempts. Keep ordinary clients blocked")
		}
	}
	return map[string]any{"ok": true, "record": r.view()}, nil
}

func (a *application) rvAccessReply(w http.ResponseWriter, out map[string]any, err error) {
	if err != nil {
		a.replFail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}
