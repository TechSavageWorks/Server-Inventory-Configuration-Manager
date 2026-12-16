package main

import (
	"errors"
	"strings"
	"time"
)

type rvConfirmation struct {
	// Populated only by the console from the protected service record.
	application *applicationProof

	Protected bool   `json:"protected"`
	Expected  string `json:"expected"`
	Evidence  string `json:"evidence"`
	Reviewed  string `json:"reviewed"`
	Confirm   string `json:"confirm"`
	Reference string `json:"reference"`
	Revision  int    `json:"revision"`
	Sole      bool   `json:"sole"`
	Services  bool   `json:"services"`
	Read      string `json:"read"`
	Write     string `json:"write"`
	ReadBack  string `json:"readBack"`
	Forward   string `json:"forward"`
}

func (r rvRecord) rvCurrent(q rvConfirmation) error {
	if r.Return == nil || r.Return.Version != q.Revision || r.State == rvStateCancelled || r.State == rvStateDone {
		return errors.New("this return has changed. Reopen it to see the current step")
	}
	return nil
}

func (r *rvRecord) rvApprove(q rvConfirmation, step string, now time.Time) error {
	if err := r.rvCurrent(q); err != nil {
		return err
	}
	f := r.Return
	if f.Step != step || !q.Sole || step == rvCopying && f.Hold != "" {
		return errors.New("confirm the current roles and isolation before continuing")
	}
	p, err := rvApproved(*r, q.Evidence, q.Reviewed, q.Confirm, q.Reference, now)
	if err != nil {
		return err
	}
	if f.Hold != "" {
		f.advance(step, f.Writer, q.Reference, now)
		f.Hold = ""
	}
	if step == rvReview {
		f.Initial = p
		f.advance(rvSeeding, "replacement", p.Report, now)
	} else {
		f.Final = p
		f.advance(rvStarting, "unknown", p.Report, now)
	}
	return nil
}

// Record the intent before contacting the agent. A lost response is
// reconciled by reading jobs, never by creating another job.
func (s *rvStore) rvSeed(r *rvRecord, q rvConfirmation, now time.Time, save func() (replJobView, error)) error {
	if err := r.rvApprove(q, rvReview, now); err != nil {
		return err
	}
	// Persist the expected agent behavior before a possibly lost reply.
	r.Return.ReviewOnInterrupt = r.Access != nil && r.Access.Choice.Applications
	if err := s.Put(*r); err != nil {
		return err
	}
	v, err := save()
	if err != nil {
		return errors.New("the reverse job was requested. Check the saved job on the replacement before continuing")
	}
	if err = r.rvAcceptJob(v, now); err != nil {
		return err
	}
	return s.Put(*r)
}

func (s *rvStore) rvFindSeed(r *rvRecord, q rvConfirmation, jobs []replJobView, now time.Time) error {
	if err := r.rvCurrent(q); err != nil {
		return err
	}
	var found *replJobView
	for i := range jobs {
		v := &jobs[i]
		if v.Spec.ReturnID != r.ID && vmNormalizeThumbprint(v.Spec.Receiver.Thumbprint) != r.Thumbprint {
			continue
		}
		if found != nil || !rvMatchesJob(*r, v.Spec) {
			return errors.New("the replacement has a different or ambiguous reverse job. Preserve both copies")
		}
		found = v
	}
	if found == nil {
		return errors.New("a matching saved job is not confirmed. Check the replacement before retrying. No new job was sent")
	}
	if err := r.rvAcceptJob(*found, now); err != nil {
		return err
	}
	return s.Put(*r)
}

// Check the agent's reservations before recording a copy request. A cloned
// job can still reserve its receiver address even while it is paused.
func (r rvRecord) rvCheckReceiverJobs(jobs []replJobView, confirmOwner func() error) error {
	address, err := vmReceiverAddress(r.Receiver)
	if err != nil || !rmValidPin(r.Thumbprint) || r.ID == "" {
		return errors.New("check the failback receiver address and pairing")
	}
	inherited := false
	for _, v := range jobs {
		spec := v.Spec
		pin := vmNormalizeThumbprint(spec.Receiver.Thumbprint)
		if spec.ReturnID == r.ID || pin == r.Thumbprint {
			return errors.New("a job already uses this operation or receiver. Check the saved reverse job instead")
		}
		other, err := vmReceiverAddress(spec.Receiver.Address)
		if err != nil || !strings.EqualFold(other, address) {
			continue
		}
		// Older consoles could record intent before the agent refused a
		// reused address. Only the exact paused forward job on its own
		// destination can allow a new review. Never reuse its address.
		if confirmOwner == nil || inherited || r.Return == nil || r.Access == nil || !r.Access.at(accessReplacement) ||
			!accessJob(spec) || spec.ID != r.Job || spec.ReturnID != "" || v.Status.State != replStatePaused ||
			rvRevision(spec) != r.Return.Boundary.Revision || r.Access.JobRevision != r.Return.Boundary.Revision ||
			r.Return.Boundary.Target != nativeHash(pin) || spec.Disks[0].TargetDevice != r.Access.ReplacementDisk {
			return errors.New("a saved job uses this receiver address. Keep that job and choose a different address for the failback receiver")
		}
		inherited = true
	}
	if inherited {
		return confirmOwner()
	}
	return nil
}

// Only a fresh, authenticated job list with no matching operation or media
// can reopen review. The operation ID stays fixed. A late first request and
// the one operator-approved retry cannot create two jobs on the agent.
func (s *rvStore) rvRetryReview(r *rvRecord, q rvConfirmation, jobs []replJobView, now time.Time, confirmOwner func() error) error {
	if err := r.rvCurrent(q); err != nil {
		return err
	}
	f := r.Return
	if f.Step != rvSeeding || f.Initial == nil || f.Retried || !q.Sole || !trialText(q.Reference) ||
		!strings.EqualFold(strings.TrimSpace(q.Confirm), r.Server) || q.Reference == f.Initial.Report {
		return errors.New("verify ownership and record the investigation before reopening a copy request once")
	}
	if err := r.rvCheckReceiverJobs(jobs, confirmOwner); err != nil {
		return err
	}
	f.Retried = true
	f.advance(rvReview, "replacement", q.Reference, now)
	return s.Put(*r)
}

// All existing cutover and shutdown checks have to pass first. Once a
// restart might have been sent there is no transition back to issuing it.
func (s *rvStore) rvSwitch(r *rvRecord, q rvConfirmation, seen replSeenJob, now time.Time, restart func() error) error {
	if err := r.requireAccess(accessClosed); err != nil {
		return err
	}
	b, err := r.rvReverseProof(seen, now)
	if err != nil {
		return err
	}
	if ac := r.Access; ac != nil && ac.Choice.Restore {
		if ac.Startup == nil || ac.Startup.State != bootWaiting || ac.bootBlocked() || ac.Profile == nil {
			return errBootChanged
		}
		g := ac.Startup.Grant
		if !g.valid() || !g.Original || g.Operation != r.ID || g.Revision != b.Revision || g.Source != b.Source ||
			g.Profile != nativeHash(ac.Profile) || g.From != ac.ReplacementDisk || g.To != ac.OriginalDisk || b.Point.Before(g.Issued) {
			return errBootChanged
		}
	}
	review := rvClone(*r)
	review.Return.Reverse = b
	if err = review.rvApprove(q, rvCopying, now); err != nil {
		return err
	}
	*r = review
	f := r.Return
	if err = s.Put(*r); err != nil {
		return err
	}
	err = restart()
	if errors.Is(err, errBootWatch) || errors.Is(err, errBootReceipt) || errors.Is(err, errBootService) || errors.Is(err, errBootIntent) {
		return err
	}
	if r.Access != nil && r.Access.Choice.Restore {
		// The receiver can exit before its reply arrives. Both paths wait
		// for independent boot evidence and never send another request.
		return nil
	}
	if err != nil {
		return errors.New("the start of the original is unconfirmed. Keep client access blocked, inspect both servers and reconcile ownership. No restart will be repeated")
	}
	f.advance(rvClient, "unconfirmed", "", now)
	return s.Put(*r)
}

func (r rvRecord) rvFreezeConfirmed(q rvConfirmation) bool {
	f := r.Return
	return f != nil && f.Step == rvCopying && q.Sole && q.Services && trialText(q.Reference) && strings.EqualFold(strings.TrimSpace(q.Confirm), r.Server) && f.Hold == "" && f.FrozenAt.IsZero()
}

func (s *rvStore) rvRecordDecision(r *rvRecord, action string, q rvConfirmation, now time.Time) error {
	if err := r.rvCurrent(q); err != nil {
		return err
	}
	f := r.Return
	if !trialText(q.Reference) {
		return errors.New("enter the owner’s ticket or report reference")
	}
	switch action {
	case "freeze":
		if !r.rvFreezeConfirmed(q) || r.requireAccess(accessClosed) != nil {
			return errors.New("verify only the replacement was serving clients and drain its writers before the final copy")
		}
		f.FrozenAt = now.UTC()
		f.advance(rvCopying, "frozen", q.Reference, now)
	case "resolve":
		if f.ReviewOnInterrupt {
			return errReturnPaused
		}
		if f.Step != rvCopying || f.Hold == "" || f.Hold == q.Reference || !q.Sole || !strings.EqualFold(strings.TrimSpace(q.Confirm), r.Server) {
			return errors.New("record an independent resolution and verify replacement ownership before resuming")
		}
		f.Hold = ""
		writer := "replacement"
		if !f.FrozenAt.IsZero() {
			writer = "frozen"
		}
		f.advance(f.Step, writer, q.Reference, now)
	case "hold":
		if f.Step != rvReview && f.Step != rvCopying {
			return errors.New("this step needs an ownership check")
		}
		f.Hold = q.Reference
		f.advance(f.Step, "unconfirmed", q.Reference, now)
	case "reconcile":
		if err := r.requireAccess(accessClosed); err != nil {
			return err
		}
		// A manual recovery after an uncertain reply never sends a command.
		if f.Step != rvStarting || !q.Sole || !q.Services || !strings.EqualFold(strings.TrimSpace(q.Confirm), f.Boundary.Host) {
			return errors.New("verify the original is running from its own disks and the replacement is isolated")
		}
		f.advance(rvClient, "original", q.Reference, now)
	case "client":
		if err := r.requireAccess(accessTestOriginal); err != nil {
			return err
		}
		if f.Step != rvClient || !q.Sole || !q.Services || !strings.EqualFold(strings.TrimSpace(q.Confirm), f.Boundary.Host) || f.Final == nil {
			return errors.New("check sole ownership, names and services before confirming the client report")
		}
		readOK := trialTag.MatchString(q.Read) && q.Expected == q.Read
		if f.Final.LastCommit != "" && (!readOK || nativeHash(q.Read) != f.Final.LastCommit) {
			return errors.New("read and confirm the last acknowledged ID on the original")
		}
		if a := r.Access; a != nil && a.Choice.Applications {
			// The service already performed and verified the new writes.
			// Operator-entered IDs cannot replace or repeat those checks.
			if q.Write != "" || q.ReadBack != "" || q.application == nil || !a.startupOK(accessOriginal) || a.expiredApproval(now) ||
				!q.application.ready(nativeHash(applicationRequest(*r)), now) {
				return errors.New("review the verified share and database results for this test admission. Keep clients blocked")
			}
		} else if !readOK || !trialTag.MatchString(q.Write) || q.Read == q.Write || q.Write != q.ReadBack {
			return errors.New("read the expected value, then verify a distinct new write and readback")
		}
		f.ClientAt = now.UTC()
		f.advance(rvProtect, "original", q.Reference, now)
	default:
		return errors.New("choose a return step")
	}
	return s.Put(*r)
}
