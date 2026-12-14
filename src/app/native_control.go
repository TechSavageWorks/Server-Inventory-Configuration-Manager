package main

// All provider calls run in the console process under the operator's current
// Windows identity. The only operations understood by the source and target
// services are read, durable pause and release of the same reviewed job.
import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

type nativeRequest struct {
	Action      string       `json:"action"`
	Agent       string       `json:"agent"`
	Job         string       `json:"job"`
	Target      string       `json:"target,omitempty"`
	Choice      nativeChoice `json:"choice"`
	Token       string       `json:"token,omitempty"`
	Confirm     string       `json:"confirm,omitempty"`
	Acknowledge bool         `json:"acknowledge,omitempty"`
}

type nativeObservation struct {
	nativeIdentity
	Topology string `json:"topology,omitempty"`
	State    string `json:"state"`
	Detail   string `json:"detail"`
	// Remaining is initial data for Storage Replica, send queue for SQL.
	// A missing counter is never treated as a zero.
	Remaining    *int64   `json:"remaining,omitempty"`
	Redo         *int64   `json:"redo,omitempty"`
	Copied       *int64   `json:"copied,omitempty"`
	SeedSize     *int64   `json:"seedSize,omitempty"`
	SeedRate     *int64   `json:"seedRate,omitempty"`
	Queue        *int64   `json:"queue,omitempty"`
	Replay       *int64   `json:"replay,omitempty"`
	SourceDrives []string `json:"sourceDrives,omitempty"`
	TargetDrives []string `json:"targetDrives,omitempty"`
}

type nativeResponse struct {
	OK        bool               `json:"ok"`
	State     string             `json:"state"`
	Detail    string             `json:"detail"`
	Menu      *nativeMenu        `json:"menu,omitempty"`
	Plan      *nativePlan        `json:"plan,omitempty"`
	Evidence  *nativeObservation `json:"evidence,omitempty"`
	Checked   time.Time          `json:"checked"`
	Held      bool               `json:"held"`
	CanReturn bool               `json:"canReturn"`
	Token     string             `json:"token,omitempty"`
	Expires   time.Time          `json:"expires,omitempty"`
}

type nativeSnapshot struct {
	Source rtFacts
	Job    replJobView
	Target nativeTargetState
}

func (s nativeSnapshot) verify(r nativeRequest) error {
	if err := nativeEndpoints(s.Source, s.Target.Facts); err != nil {
		return err
	}
	plan := s.Target.Plan
	pin := vmNormalizeThumbprint(s.Job.Spec.Receiver.Thumbprint)
	if pin == "" || s.Target.Pin != pin || plan == nil || r.Job == "" || r.Agent == "" || s.Job.Spec.ID != r.Job || plan.Agent != r.Agent || plan.Job != r.Job {
		return errors.New("check the selected job and the paired destination before continuing")
	}
	if s.Target.Busy {
		return errors.New("wait for the target to finish its current operation")
	}
	if plan.Native == nil {
		if s.Job.Status.Native != nil {
			return errors.New("the source still holds a native copy. Reconnect the original target and check both saved plans")
		}
		return nil
	}
	p := plan.Native.Plan
	if !p.valid() || !nativeIdle(s.Job) || !plan.Paused || plan.JobUnavailable || p.Agent != plan.Agent || p.Job != plan.Job || p.MapRevision != nativeMapping(plan) ||
		p.JobRevision != replRehearsalRequest(s.Job).Revision || !strings.EqualFold(p.Source, s.Source.DNSName) || !strings.EqualFold(p.Target, s.Target.Facts.DNSName) ||
		s.Job.Status.Native != nil && *s.Job.Status.Native != p {
		return errors.New("the saved native copy no longer matches both servers. Leave the job paused and verify its identity")
	}
	return nil
}

type nativeReview struct {
	Agent, Job, Target, Action string
	Plan                       nativePlan
	Phase, State               string
	Revision                   uint64
	Until                      time.Time
}
type nativeReviews struct {
	mu    sync.Mutex
	items map[string]nativeReview
}

func nativeID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// Review tokens are kept only in the originating console. Consume the
// approval even on a refusal, so retry always means fresh evidence.
func (m *nativeReviews) issue(r nativeRequest, p nativePlan, phase, state string, revision uint64, now time.Time) (nativeResponse, error) {
	token, err := nativeID()
	if err != nil {
		return nativeResponse{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.items == nil {
		m.items = make(map[string]nativeReview)
	}
	for k, v := range m.items {
		if !v.Until.After(now) || v.Agent == r.Agent && v.Job == r.Job {
			delete(m.items, k)
		}
	}
	if len(m.items) >= 32 {
		return nativeResponse{}, errors.New("wait for earlier reviews to expire")
	}
	until := now.Add(5 * time.Minute)
	m.items[token] = nativeReview{r.Agent, r.Job, r.Target, r.Action, p, phase, state, revision, until}
	return nativeResponse{OK: true, State: "review", Plan: &p, Token: token, Expires: until, Checked: now, Held: phase != ""}, nil
}

func (m *nativeReviews) take(r nativeRequest, now time.Time) (nativeReview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.items[r.Token]
	delete(m.items, r.Token)
	if !ok || !v.Until.After(now) || !r.Acknowledge || !strings.EqualFold(strings.TrimSpace(r.Confirm), v.Plan.Target) ||
		v.Agent != r.Agent || v.Job != r.Job || v.Target != r.Target || r.Action == "apply" && v.Action != "review" || r.Action == "return" && v.Action != "review-return" {
		return nativeReview{}, errors.New("review these exact settings again and confirm the destination server name")
	}
	return v, nil
}

type nativeControl struct {
	reviews  *nativeReviews
	read     func(context.Context) (nativeSnapshot, error)
	source   func(context.Context, nativeTransition) error
	target   func(context.Context, nativeTransition) error
	provider func(context.Context, string, nativePlan) (nativeObservation, error)
	now      func() time.Time
}

func (c nativeControl) fetch(ctx context.Context, r nativeRequest) (nativeSnapshot, error) {
	s, err := c.read(ctx)
	if err == nil {
		err = s.verify(r)
	}
	return s, err
}

func nativeCheckPaths(p nativePlan, e nativeObservation, drives *vsPlan) error {
	if p.Method == nativeStorage || e.State == "clear" {
		return nil
	}
	for _, target := range []bool{false, true} {
		paths := e.SourceDrives
		if target {
			paths = e.TargetDrives
		}
		mapped := nativeLetters(drives, target)
		if len(paths) == 0 || len(mapped) == 0 {
			return errors.New("the database and log drives could not be confirmed")
		}
		for _, d := range paths {
			if !nativeLetter(d) || containsFold(mapped, d) {
				return errors.New("keep database and log drives outside the file copy on both servers")
			}
		}
	}
	return nil
}

func (c nativeControl) check(ctx context.Context, p nativePlan, drives *vsPlan, probe bool) (nativeObservation, error) {
	action := "status"
	if probe {
		action = "check"
	}
	e, err := c.provider(ctx, action, p)
	if err != nil {
		return e, err
	}
	if probe && e.State != "ready" {
		return e, errors.New(vmNonEmpty(e.Detail, "the provider did not confirm it can start this copy"))
	}
	if !probe && e.State != "healthy" && e.State != "copying" && e.State != "attention" && e.State != "partial" && e.State != "clear" {
		return e, errors.New("the provider returned an unknown copy state")
	}
	if p.nativeIdentity != (nativeIdentity{}) && p.nativeIdentity != e.nativeIdentity {
		return e, errors.New("the provider now reports different disks, servers or database identities")
	}
	p.nativeIdentity = e.nativeIdentity
	if !p.valid() {
		return e, errors.New("could not confirm the provider's copy identity")
	}
	if err := nativeCheckPaths(p, e, drives); err != nil {
		return e, err
	}
	return e, nil
}

func (c nativeControl) canReturn(h *nativeReservation, e nativeObservation) bool {
	if h == nil {
		return false
	}
	// A console which lost a reply must not race an operation on another
	// console. A stopped process leaves a recoverable, time-bounded hold.
	if (h.Phase == "setting-up" || h.Phase == "returning") && c.now().Before(h.Changed.Add(nativeHoldWindow)) {
		return false
	}
	return e.State == "clear" || e.State == "healthy" || h.Plan.Method == nativeStorage && e.State == "partial"
}

func (c nativeControl) show(h *nativeReservation, e nativeObservation, why string) nativeResponse {
	return nativeResponse{OK: true, State: e.State, Detail: vmNonEmpty(why, e.Detail), Plan: &h.Plan, Held: true, Evidence: &e, Checked: c.now(), CanReturn: c.canReturn(h, e)}
}

func (c nativeControl) run(ctx context.Context, r nativeRequest) (nativeResponse, error) {
	var zero nativeResponse
	if r.Action == "apply" || r.Action == "return" {
		review, err := c.reviews.take(r, c.now())
		if err != nil {
			return zero, err
		}
		return c.commit(ctx, r, review)
	}
	s, err := c.fetch(ctx, r)
	if err != nil {
		return zero, err
	}
	plan := s.Target.Plan
	h := plan.Native
	switch r.Action {
	case "options":
		if h == nil {
			menu := nativeOptions(s.Source, s.Target.Facts, s.Job, plan)
			menu.Paused = menu.Paused && plan.Paused && !plan.JobUnavailable
			return nativeResponse{OK: true, State: "options", Menu: &menu, Checked: c.now()}, nil
		}
		fallthrough
	case "refresh", "review-return":
		if h == nil {
			return zero, errors.New("no native copy is reserved on this target")
		}
		e, err := c.check(ctx, h.Plan, plan, false)
		if err != nil {
			if r.Action == "review-return" {
				return zero, err
			}
			return c.show(h, nativeObservation{State: "attention"}, "Leave the job paused. "+err.Error()), nil
		}
		if r.Action != "review-return" {
			return c.show(h, e, ""), nil
		}
		if !c.canReturn(h, e) {
			return zero, errors.New("wait for setup, synchronization or recovery to finish and refresh the copy")
		}
		v, err := c.reviews.issue(r, h.Plan, h.Phase, e.State, h.Revision, c.now())
		v.Evidence = &e
		return v, err
	case "review":
		if h != nil {
			return zero, errors.New(nativeHeld)
		}
		id, err := nativeID()
		if err != nil {
			return zero, err
		}
		p, err := nativeCandidate(r.Choice, id, s.Source, s.Target.Facts, s.Job, plan)
		if err != nil {
			return zero, err
		}
		e, err := c.check(ctx, p, plan, true)
		if err != nil {
			return zero, fmt.Errorf("the file plan is unchanged. %w", err)
		}
		p.nativeIdentity = e.nativeIdentity
		v, err := c.reviews.issue(r, p, "", e.State, 0, c.now())
		v.Evidence = &e
		return v, err
	}
	return zero, errors.New("choose a native copy action")
}

func (c nativeControl) move(ctx context.Context, held nativeReservation, to string) (nativeReservation, error) {
	err := c.target(ctx, nativeTransition{Plan: held.Plan, From: held.Phase, Revision: held.Revision, To: to})
	if err != nil {
		return nativeReservation{}, err
	}
	return nativeReservation{Plan: held.Plan, Phase: to, Revision: held.Revision + 1, Changed: c.now()}, nil
}

// A release is safe only after a positive provider check. Keep the target
// reserved while releasing the agent. A retry can finish a one-sided save.
func (c nativeControl) finish(ctx context.Context, r nativeRequest, claim nativeReservation, reason string) (nativeResponse, error) {
	p := claim.Plan
	var zero nativeResponse
	s, err := c.fetch(ctx, r)
	if err != nil {
		return zero, err
	}
	h := s.Target.Plan.Native
	if h == nil || h.Plan != p || h.Phase != "returning" || h.Revision != claim.Revision {
		return zero, errors.New(nativeHeld)
	}
	if s.Job.Status.Native != nil {
		if err := c.source(ctx, nativeTransition{Plan: p, From: "held"}); err != nil {
			return zero, fmt.Errorf("the destination is still reserved. Confirm the paused source: %w", err)
		}
	}
	if _, err := c.move(ctx, claim, ""); err != nil {
		return zero, err
	}
	return nativeResponse{OK: true, State: "files", Detail: reason + " The job is paused. Review the file plan before resuming.", Checked: c.now()}, nil
}

func (c nativeControl) attention(ctx context.Context, claim nativeReservation, why error) (nativeResponse, error) {
	p := claim.Plan
	if _, err := c.move(ctx, claim, "attention"); err != nil {
		return nativeResponse{}, fmt.Errorf("confirm the saved target pause. %v. %w", why, err)
	}
	return nativeResponse{OK: true, State: "attention", Held: true, Plan: &p, Detail: "The job stays paused. " + why.Error(), Checked: c.now()}, nil
}

func (c nativeControl) commit(ctx context.Context, r nativeRequest, review nativeReview) (nativeResponse, error) {
	var zero nativeResponse
	p := review.Plan
	s, err := c.fetch(ctx, r)
	if err != nil {
		return zero, err
	}
	plan := s.Target.Plan
	if r.Action == "return" {
		h := plan.Native
		if h == nil || h.Plan != p || review.Phase != h.Phase || review.Revision != h.Revision {
			return zero, errors.New("the reserved operation changed. Refresh it first")
		}
		e, err := c.check(ctx, p, plan, false)
		if err != nil {
			return zero, err
		}
		if !c.canReturn(h, e) || e.State != review.State {
			return zero, errors.New("the replication state changed. Check the current copy and review again")
		}
		claim, err := c.move(ctx, *h, "returning")
		if err != nil {
			return zero, err
		}
		reason := "The provider confirmed the copy is no longer configured."
		if p.Method == nativeStorage {
			if e.State != "clear" {
				if s.Job.Status.Native == nil {
					return c.attention(ctx, claim, errors.New("confirm the source reservation before removing a partnership"))
				}
				// Verify the original direction and all four stable IDs in the
				// provider again before removing only this job's named groups.
				if _, err := c.provider(ctx, "detach", p); err != nil {
					return c.attention(ctx, claim, err)
				}
			}
			after, err := c.check(ctx, p, plan, false)
			if err != nil {
				return c.attention(ctx, claim, err)
			}
			if after.State != "clear" {
				return c.attention(ctx, claim, errors.New("verify the original volumes are accessible and the partnership and its groups are gone"))
			}
			reason = "Windows confirmed both original drives are available. The next copy will compare all files."
		} else if e.State == "healthy" {
			reason = "The application keeps managing its healthy copy. No database was removed or activated. Keep its drives outside the file plan."
		}
		return c.finish(ctx, r, claim, reason)
	}
	now, err := nativeCandidate(p.nativeChoice, p.ID, s.Source, s.Target.Facts, s.Job, plan)
	if err != nil {
		return zero, err
	}
	now.nativeIdentity = p.nativeIdentity
	if now != p {
		return zero, errors.New("the selected drives or job changed. Check again")
	}
	if _, err = c.check(ctx, p, plan, true); err != nil {
		return zero, err
	}
	claim, err := c.move(ctx, nativeReservation{Plan: p}, "setting-up")
	if err != nil {
		return zero, err
	}
	if err = c.source(ctx, nativeTransition{Plan: p, To: "held"}); err != nil {
		// The reply may have been lost. No provider operation has run.
		return c.attention(ctx, claim, fmt.Errorf("verify the source reservation and refresh before returning to file copies: %w", err))
	}
	s, err = c.fetch(ctx, r)
	if err != nil {
		return c.attention(ctx, claim, err)
	}
	if h := s.Target.Plan.Native; h == nil || h.Plan != p || h.Phase != "setting-up" || h.Revision != claim.Revision || s.Job.Status.Native == nil || *s.Job.Status.Native != p {
		return c.attention(ctx, claim, errors.New("both servers must confirm the same saved pause"))
	}
	// A provider may commit a change and then lose the response. Never
	// repeat a start to find out. Query the actual relationship instead.
	_, startErr := c.provider(ctx, "start", p)
	e, checkErr := c.check(ctx, p, s.Target.Plan, false)
	if checkErr != nil {
		return c.attention(ctx, claim, checkErr)
	}
	if e.State == "clear" && startErr != nil && errors.Is(startErr, errNativeNotStarted) {
		claim, err = c.move(ctx, claim, "returning")
		if err != nil {
			return zero, err
		}
		return c.finish(ctx, r, claim, "Setup stopped before any change. "+startErr.Error())
	}
	if e.State != "healthy" && e.State != "copying" {
		if startErr == nil {
			startErr = errors.New(vmNonEmpty(e.Detail, "check the provider before returning to file copies"))
		}
		return c.attention(ctx, claim, startErr)
	}
	claim, err = c.move(ctx, claim, "active")
	if err != nil {
		return zero, err
	}
	return c.show(&claim, e, ""), nil
}

// Only a positively identified pre-mutation refusal can trigger automatic
// release. A timeout or an ambiguous provider response never qualifies.
var errNativeNotStarted = errors.New("the provider did not start the copy")
